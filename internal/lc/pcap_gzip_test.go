package lc

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func gzipTestBytes(t *testing.T, data []byte, header *gzip.Header) []byte {
	t.Helper()
	var compressed bytes.Buffer
	writer := gzip.NewWriter(&compressed)
	if header != nil {
		writer.Header = *header
	}
	if _, err := writer.Write(data); err != nil {
		t.Fatalf("write gzip member: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close gzip member: %v", err)
	}
	return compressed.Bytes()
}

func writeTrafficTestFile(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write capture fixture %q: %v", name, err)
	}
	return path
}

func testPCAPNGCapture(t *testing.T) []byte {
	t.Helper()
	parts := [][]byte{testPCAPNGSection(binary.LittleEndian), testPCAPNGIDB(binary.LittleEndian, 1)}
	for _, record := range testMixedRecords(t) {
		timestamp := uint64(record.seconds)*1_000_000 + uint64(record.fraction)
		parts = append(parts, testPCAPNGEPB(binary.LittleEndian, 0, timestamp, record.frame, record.original))
	}
	return bytes.Join(parts, nil)
}

func TestAnalyzePCAPFileReadsGzipClassicAndPCAPNG(t *testing.T) {
	classicCapture, want := testMixedPCAP(t)
	pcapngCapture := testPCAPNGCapture(t)
	dir := t.TempDir()

	for _, tc := range []struct {
		name        string
		capture     []byte
		withHeader  bool
		expectedErr bool
	}{
		{name: "classic", capture: classicCapture},
		{name: "classic-with-metadata", capture: classicCapture, withHeader: true},
		{name: "pcapng", capture: pcapngCapture},
		{name: "pcapng-with-metadata", capture: pcapngCapture, withHeader: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var header *gzip.Header
			if tc.withHeader {
				header = &gzip.Header{
					Comment: "capture fixture comment",
					Extra:   []byte{1, 2, 3, 4},
					Name:    "fixture.pcapng",
					ModTime: time.Unix(1_700_000_000, 0).UTC(),
					OS:      255,
				}
			}
			// The extension is deliberately not .gz: detection is by magic bytes.
			path := writeTrafficTestFile(t, dir, tc.name+".capture", gzipTestBytes(t, tc.capture, header))
			got, err := AnalyzePCAPFile(path, TrafficReportOptions{})
			if err != nil {
				t.Fatalf("AnalyzePCAPFile(gzip %s): %v", tc.name, err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("gzip %s report differs:\ngot=%+v\nwant=%+v", tc.name, got, want)
			}
		})
	}

	// A raw capture with a misleading .gz name is still read as raw bytes.
	rawGzipName := writeTrafficTestFile(t, dir, "raw-but-named.pcap.gz", classicCapture)
	got, err := AnalyzePCAPFile(rawGzipName, TrafficReportOptions{})
	if err != nil {
		t.Fatalf("AnalyzePCAPFile(raw named .gz): %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("raw capture named .gz differs from the expected report")
	}

	// The reader-based API stays a capture-byte API: callers that hand it
	// already-compressed bytes still get an ordinary format error.
	if _, err := AnalyzePCAP(bytes.NewReader(gzipTestBytes(t, classicCapture, nil)), TrafficReportOptions{}); err == nil {
		t.Fatal("AnalyzePCAP(compressed bytes) succeeded, want format error; compression belongs to the file boundary")
	}
}

func TestAnalyzePCAPFileReadsMultiMemberGzip(t *testing.T) {
	classicCapture, want := testMixedPCAP(t)
	// Concatenated gzip members are one decompressed byte stream. Split the
	// capture at arbitrary byte offsets, not at record boundaries.
	first := gzipTestBytes(t, classicCapture[:37], nil)
	second := gzipTestBytes(t, classicCapture[37:], nil)
	path := writeTrafficTestFile(t, t.TempDir(), "members.pcap.gz", append(first, second...))
	got, err := AnalyzePCAPFile(path, TrafficReportOptions{})
	if err != nil {
		t.Fatalf("AnalyzePCAPFile(multi-member gzip): %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatal("multi-member gzip report differs from the expected report")
	}
}

func TestCompareTrafficFilesWithGzipInputs(t *testing.T) {
	dir := t.TempDir()
	baselineRaw := trafficCompareTestCapture(100, 200, 300)
	candidateRaw := trafficCompareTestCapture(100, 260, 300)
	baselineRawPath := writeTrafficTestFile(t, dir, "baseline.pcap", baselineRaw)
	candidateRawPath := writeTrafficTestFile(t, dir, "candidate.pcap", candidateRaw)
	baselineGzipPath := writeTrafficTestFile(t, dir, "baseline.pcap.gz", gzipTestBytes(t, baselineRaw, nil))
	candidateGzipPath := writeTrafficTestFile(t, dir, "candidate.any", gzipTestBytes(t, candidateRaw, nil))

	rawComparison, err := CompareTrafficFiles(baselineRawPath, candidateRawPath, TrafficReportOptions{})
	if err != nil {
		t.Fatalf("CompareTrafficFiles(raw, raw): %v", err)
	}
	if rawComparison.WireLength.TotalVariation == nil {
		t.Fatal("raw comparison has no wire_length distance")
	}
	for _, tc := range []struct {
		name      string
		baseline  string
		candidate string
	}{
		{name: "both-gzip", baseline: baselineGzipPath, candidate: candidateGzipPath},
		{name: "gzip-raw", baseline: baselineGzipPath, candidate: candidateRawPath},
		{name: "raw-gzip", baseline: baselineRawPath, candidate: candidateGzipPath},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CompareTrafficFiles(tc.baseline, tc.candidate, TrafficReportOptions{})
			if err != nil {
				t.Fatalf("CompareTrafficFiles(%s): %v", tc.name, err)
			}
			if !reflect.DeepEqual(got, rawComparison) {
				t.Fatalf("comparison %s differs:\ngot=%+v\nwant=%+v", tc.name, got, rawComparison)
			}
		})
	}

	// Identical compressed captures must still have zero distance in every metric.
	identical, err := CompareTrafficFiles(baselineGzipPath, baselineGzipPath, TrafficReportOptions{})
	if err != nil {
		t.Fatalf("CompareTrafficFiles(gzip, same gzip): %v", err)
	}
	for name, metric := range map[string]TrafficHistogramDistance{
		"wire": identical.WireLength, "payload": identical.PayloadLength, "gaps": identical.InterPacketGaps,
	} {
		if metric.TotalVariation == nil || *metric.TotalVariation != 0 {
			t.Errorf("%s identical gzip comparison = %+v, want zero distance", name, metric)
		}
	}
}

func TestAnalyzePCAPFileRejectsDamagedGzip(t *testing.T) {
	classicCapture, _ := testMixedPCAP(t)
	good := gzipTestBytes(t, classicCapture, nil)
	corruptChecksum := append([]byte(nil), good...)
	corruptChecksum[len(corruptChecksum)-8] ^= 0xff

	for _, tc := range []struct {
		name      string
		data      []byte
		wantError error
	}{
		{name: "invalid-header", data: []byte{0x1f, 0x8b, 0x09, 0x00, 0, 0, 0, 0, 0, 0xff, 0, 0, 0, 0}, wantError: gzip.ErrHeader},
		{name: "truncated", data: good[:len(good)-6]},
		{name: "checksum", data: corruptChecksum, wantError: gzip.ErrChecksum},
		{name: "trailing-garbage", data: append(append([]byte(nil), good...), []byte("trailing-garbage-bytes")...), wantError: gzip.ErrHeader},
		{name: "empty-payload", data: gzipTestBytes(t, nil, nil)},
		{name: "non-capture-payload", data: gzipTestBytes(t, bytes.Repeat([]byte{0x42}, 64), nil)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTrafficTestFile(t, t.TempDir(), "fixture.gz", tc.data)
			report, err := AnalyzePCAPFile(path, TrafficReportOptions{})
			if err == nil {
				t.Fatalf("AnalyzePCAPFile(%s) succeeded with %+v, want non-nil error", tc.name, report)
			}
			if tc.wantError != nil && !errors.Is(err, tc.wantError) {
				t.Fatalf("AnalyzePCAPFile(%s) error = %v, want errors.Is(_, %v)", tc.name, err, tc.wantError)
			}
			if tc.name == "invalid-header" && !strings.Contains(err.Error(), "open capture") {
				t.Fatalf("invalid gzip header error = %v, want open capture context", err)
			}
		})
	}

	// CompareTrafficFiles must attribute a damaged side to baseline or candidate.
	badPath := writeTrafficTestFile(t, t.TempDir(), "bad.gz", []byte{0x1f, 0x8b, 0x09, 0x00, 0, 0, 0, 0, 0, 0xff, 0, 0, 0, 0})
	goodPath := writeTrafficTestFile(t, t.TempDir(), "good.gz", good)
	if _, err := CompareTrafficFiles(badPath, goodPath, TrafficReportOptions{}); err == nil || !strings.Contains(err.Error(), "baseline") || !errors.Is(err, gzip.ErrHeader) {
		t.Fatalf("CompareTrafficFiles(bad baseline) error = %v, want baseline context wrapping gzip.ErrHeader", err)
	}
	if _, err := CompareTrafficFiles(goodPath, badPath, TrafficReportOptions{}); err == nil || !strings.Contains(err.Error(), "candidate") || !errors.Is(err, gzip.ErrHeader) {
		t.Fatalf("CompareTrafficFiles(bad candidate) error = %v, want candidate context wrapping gzip.ErrHeader", err)
	}
}

func TestTrafficGzipDecompressedByteLimit(t *testing.T) {
	classicCapture, want := testMixedPCAP(t)
	path := writeTrafficTestFile(t, t.TempDir(), "capture.gz", gzipTestBytes(t, classicCapture, nil))

	// An exact budget is allowed and still parses to the expected report.
	exact, err := openTrafficCaptureFileLimited(path, int64(len(classicCapture)))
	if err != nil {
		t.Fatalf("open exact-limit gzip: %v", err)
	}
	exactBytes, err := io.ReadAll(exact)
	if err != nil {
		t.Fatalf("read exact-limit gzip: %v", err)
	}
	if err := exact.Close(); err != nil {
		t.Fatalf("close exact-limit gzip: %v", err)
	}
	if !bytes.Equal(exactBytes, classicCapture) {
		t.Fatal("exact-limit decompression changed the capture bytes")
	}

	// One byte less must fail at the file boundary rather than act as EOF.
	short, err := openTrafficCaptureFileLimited(path, int64(len(classicCapture)-1))
	if err != nil {
		t.Fatalf("open short-limit gzip: %v", err)
	}
	defer short.Close()
	shortBytes, err := io.ReadAll(short)
	if !errors.Is(err, errTrafficDecompressedLimit) {
		t.Fatalf("read over-limit gzip error = %v (read %d bytes), want errTrafficDecompressedLimit", err, len(shortBytes))
	}

	// The same bounded reader fails the analyzer with the limit error preserved,
	// never with a partial successful report.
	limited, err := openTrafficCaptureFileLimited(path, int64(len(classicCapture)-1))
	if err != nil {
		t.Fatalf("open limited gzip for analysis: %v", err)
	}
	defer limited.Close()
	report, err := AnalyzePCAP(limited, TrafficReportOptions{})
	if err == nil || !errors.Is(err, errTrafficDecompressedLimit) {
		t.Fatalf("AnalyzePCAP over-limit error = %v report=%+v, want errTrafficDecompressedLimit", err, report)
	}

	// A generous budget still produces the original report through the file layer.
	generous, err := openTrafficCaptureFileLimited(path, int64(len(classicCapture))+1)
	if err != nil {
		t.Fatalf("open generous-limit gzip: %v", err)
	}
	defer generous.Close()
	report, err = AnalyzePCAP(generous, TrafficReportOptions{})
	if err != nil {
		t.Fatalf("AnalyzePCAP generous-limit gzip: %v", err)
	}
	if !reflect.DeepEqual(report, want) {
		t.Fatal("generous-limit gzip report differs from the expected report")
	}

	if _, err := openTrafficCaptureFileLimited(path, 0); err == nil {
		t.Fatal("openTrafficCaptureFileLimited accepted a non-positive decompressed limit")
	}
}
