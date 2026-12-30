package lc

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrafficHistogramQuantizationAndDistance(t *testing.T) {
	for _, tc := range []struct {
		value uint64
		bin   int
	}{
		{0, 0}, {2047, 2047}, {2048, 2048}, {4095, 2048}, {4096, 2049},
		{1 << 63, 2048 + 52}, {^uint64(0), trafficHistogramBins - 1},
	} {
		if got := trafficHistogramBin(tc.value); got != tc.bin {
			t.Errorf("trafficHistogramBin(%d) = %d, want %d", tc.value, got, tc.bin)
		}
	}

	var baseline, candidate, empty trafficHistogram
	for _, value := range []uint64{2048, 4096} {
		baseline.add(value)
		candidate.add(value)
		candidate.add(value)
	}
	proportional := compareTrafficHistograms(&baseline, &candidate)
	if proportional.TotalVariation == nil || *proportional.TotalVariation != 0 ||
		proportional.BaselineSamples != 2 || proportional.CandidateSamples != 4 {
		t.Fatalf("proportional distance = %+v, want zero and samples 2/4", proportional)
	}

	var disjoint trafficHistogram
	disjoint.add(4096)
	separate := compareTrafficHistograms(&baseline, &disjoint)
	if separate.TotalVariation == nil || *separate.TotalVariation != 1 {
		t.Fatalf("disjoint distance = %+v, want one", separate)
	}

	var mixedA, mixedB trafficHistogram
	for _, value := range []uint64{100, 100, 100, 200} {
		mixedA.add(value)
	}
	mixedB.add(100)
	mixedB.add(300)
	mixed := compareTrafficHistograms(&mixedA, &mixedB)
	if mixed.TotalVariation == nil || math.Abs(*mixed.TotalVariation-0.25) > 1e-12 {
		t.Fatalf("mixed distance = %+v, want 0.25", mixed)
	}

	unavailable := compareTrafficHistograms(&baseline, &empty)
	if unavailable.TotalVariation != nil || unavailable.BaselineSamples != 2 || unavailable.CandidateSamples != 0 {
		t.Fatalf("empty distance = %+v, want unavailable with samples 2/0", unavailable)
	}
}

func trafficCompareTestCapture(payloadLengths ...int) []byte {
	source4, destination4 := [4]byte{10, 0, 0, 1}, [4]byte{198, 51, 100, 2}
	records := make([]pcapTestRecord, 0, len(payloadLengths))
	for i, length := range payloadLengths {
		tcp := testTCPSegment(40000, 443, 20, bytes.Repeat([]byte{'c'}, length))
		frame := testEthernetFrame(0x0800, testIPv4Packet(6, source4, destination4, 0x4000, tcp))
		fraction := uint32(0)
		if i > 0 {
			fraction = 500_000 // half a second after the previous packet
		}
		records = append(records, pcapTestRecord{seconds: 10, fraction: fraction, frame: frame})
	}
	return testPCAP(binary.LittleEndian, false, 1, records...)
}

func TestCompareTrafficCapturesIdenticalAndPartialOverlap(t *testing.T) {
	capture, report := testMixedPCAP(t)
	identical, err := CompareTrafficCaptures(bytes.NewReader(capture), bytes.NewReader(capture), TrafficReportOptions{})
	if err != nil {
		t.Fatalf("CompareTrafficCaptures identical: %v", err)
	}
	if identical.Schema != TrafficComparisonSchema || identical.Baseline != report.Capture || identical.Candidate != report.Capture {
		t.Fatalf("identical metadata = %+v, want schema and matching capture stats", identical)
	}
	for name, metric := range map[string]TrafficHistogramDistance{
		"wire": identical.WireLength, "payload": identical.PayloadLength, "gaps": identical.InterPacketGaps,
	} {
		if metric.TotalVariation == nil || *metric.TotalVariation != 0 || metric.BaselineSamples == 0 || metric.CandidateSamples == 0 || metric.BaselineSamples != metric.CandidateSamples {
			t.Errorf("%s identical distance = %+v, want equal nonzero samples and zero", name, metric)
		}
	}
	var reportedGapSamples uint64
	for _, flow := range report.Flows {
		reportedGapSamples += flow.InterPacketGaps.Samples
	}
	if reportedGapSamples == 0 || identical.InterPacketGaps.BaselineSamples != reportedGapSamples || identical.InterPacketGaps.CandidateSamples != reportedGapSamples {
		t.Fatalf("identical gap samples = %+v, want both equal to the report's non-negative per-flow gap samples %d", identical.InterPacketGaps, reportedGapSamples)
	}

	baseline := trafficCompareTestCapture(10, 20)
	overlap := trafficCompareTestCapture(10, 30)
	comparison, err := CompareTrafficCaptures(bytes.NewReader(baseline), bytes.NewReader(overlap), TrafficReportOptions{})
	if err != nil {
		t.Fatalf("CompareTrafficCaptures overlap: %v", err)
	}
	for name, metric := range map[string]TrafficHistogramDistance{
		"wire": comparison.WireLength, "payload": comparison.PayloadLength,
	} {
		if metric.TotalVariation == nil || math.Abs(*metric.TotalVariation-0.5) > 1e-12 || metric.BaselineSamples != 2 || metric.CandidateSamples != 2 {
			t.Errorf("%s partial-overlap distance = %+v, want 0.5 with samples 2/2", name, metric)
		}
	}
	if comparison.InterPacketGaps.TotalVariation == nil || *comparison.InterPacketGaps.TotalVariation != 0 {
		t.Fatalf("equal gaps distance = %+v, want zero", comparison.InterPacketGaps)
	}

	one, err := CompareTrafficCaptures(bytes.NewReader(trafficCompareTestCapture(10)), bytes.NewReader(trafficCompareTestCapture(40)), TrafficReportOptions{})
	if err != nil {
		t.Fatalf("CompareTrafficCaptures single packet: %v", err)
	}
	if one.WireLength.TotalVariation == nil || *one.WireLength.TotalVariation != 1 {
		t.Fatalf("single-packet wire distance = %+v, want one", one.WireLength)
	}
	if one.InterPacketGaps.TotalVariation != nil || one.InterPacketGaps.BaselineSamples != 0 || one.InterPacketGaps.CandidateSamples != 0 {
		t.Fatalf("single-packet gaps distance = %+v, want unavailable and zero samples", one.InterPacketGaps)
	}
}

func TestCompareTrafficJSONAndHumanOutput(t *testing.T) {
	comparison, err := CompareTrafficCaptures(bytes.NewReader(trafficCompareTestCapture(10, 20)), bytes.NewReader(trafficCompareTestCapture(10, 30)), TrafficReportOptions{})
	if err != nil {
		t.Fatalf("CompareTrafficCaptures: %v", err)
	}
	encoded, err := json.Marshal(comparison)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for _, want := range []string{
		`"schema":"lc-traffic-compare/v1"`, `"wire_length"`, `"payload_length"`,
		`"inter_packet_gaps_ns"`, `"baseline_samples":2`, `"total_variation":0.5`,
	} {
		if !bytes.Contains(encoded, []byte(want)) {
			t.Errorf("comparison JSON missing %s: %s", want, encoded)
		}
	}
	for _, secret := range []string{"10.0.0.1", "198.51.100.2", "40000", "\"flows\""} {
		if bytes.Contains(encoded, []byte(secret)) {
			t.Errorf("comparison JSON exposed capture detail %q: %s", secret, encoded)
		}
	}

	var human bytes.Buffer
	if err = WriteTrafficComparison(&human, comparison); err != nil {
		t.Fatalf("WriteTrafficComparison: %v", err)
	}
	for _, want := range []string{
		"Offline traffic metadata comparison", "wire_length", "payload_length", "inter_packet_gaps_ns",
		"baseline_samples=2 candidate_samples=2 total_variation=0.500000",
		"no pass/fail threshold", "not undetectability",
	} {
		if !strings.Contains(human.String(), want) {
			t.Errorf("human comparison missing %q: %s", want, human.String())
		}
	}
	if err = WriteTrafficComparison(nil, comparison); err == nil {
		t.Fatal("WriteTrafficComparison(nil) unexpectedly succeeded")
	}
	writeFailure := errors.New("comparison output failed")
	if err = WriteTrafficComparison(shortWriter{err: writeFailure}, comparison); !errors.Is(err, writeFailure) {
		t.Fatalf("WriteTrafficComparison(shortWriter) = %v, want underlying output failure", err)
	}
}

func TestCompareTrafficFilesAndRejectedInputs(t *testing.T) {
	dir := t.TempDir()
	baselinePath := filepath.Join(dir, "baseline.pcap")
	candidatePath := filepath.Join(dir, "candidate.pcap")
	if err := os.WriteFile(baselinePath, trafficCompareTestCapture(10, 20), 0o600); err != nil {
		t.Fatalf("write baseline: %v", err)
	}
	if err := os.WriteFile(candidatePath, trafficCompareTestCapture(10, 20), 0o600); err != nil {
		t.Fatalf("write candidate: %v", err)
	}
	comparison, err := CompareTrafficFiles(baselinePath, candidatePath, TrafficReportOptions{})
	if err != nil {
		t.Fatalf("CompareTrafficFiles: %v", err)
	}
	if comparison.WireLength.TotalVariation == nil || *comparison.WireLength.TotalVariation != 0 {
		t.Fatalf("file comparison wire distance = %+v, want zero", comparison.WireLength)
	}

	if _, err = CompareTrafficFiles("", candidatePath, TrafficReportOptions{}); err == nil {
		t.Fatal("CompareTrafficFiles with empty baseline unexpectedly succeeded")
	}
	if _, err = CompareTrafficFiles(filepath.Join(dir, "missing.pcap"), candidatePath, TrafficReportOptions{}); err == nil || !strings.Contains(err.Error(), "open baseline capture") {
		t.Fatalf("missing baseline error = %v", err)
	}
	if _, err = CompareTrafficFiles(baselinePath, filepath.Join(dir, "missing.pcap"), TrafficReportOptions{}); err == nil || !strings.Contains(err.Error(), "open candidate capture") {
		t.Fatalf("missing candidate error = %v", err)
	}
	if _, err = CompareTrafficCaptures(nil, bytes.NewReader(nil), TrafficReportOptions{}); err == nil {
		t.Fatal("CompareTrafficCaptures(nil) unexpectedly succeeded")
	}
	if _, err = CompareTrafficCaptures(bytes.NewReader(trafficCompareTestCapture(10, 20)), bytes.NewReader(nil), TrafficReportOptions{}); err == nil || !strings.Contains(err.Error(), "candidate") {
		t.Fatalf("candidate empty capture error = %v", err)
	}
	if _, err = CompareTrafficCaptures(bytes.NewReader(trafficCompareTestCapture(10)), bytes.NewReader(trafficCompareTestCapture(10, 20)), TrafficReportOptions{PacketLimit: 1}); err == nil || !strings.Contains(err.Error(), "candidate") || !strings.Contains(err.Error(), "packet limit 1 exceeded") {
		t.Fatalf("candidate packet-limit error = %v", err)
	}
}
