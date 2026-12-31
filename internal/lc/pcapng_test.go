package lc

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type pcapngTestOption struct {
	code  uint16
	value []byte
}

func testPCAPNGBlock(order binary.ByteOrder, blockType uint32, body []byte) []byte {
	padded := (len(body) + 3) &^ 3
	block := make([]byte, 12+padded)
	order.PutUint32(block[0:4], blockType)
	order.PutUint32(block[4:8], uint32(len(block)))
	copy(block[8:], body)
	order.PutUint32(block[len(block)-4:], uint32(len(block)))
	return block
}

func testPCAPNGSection(order binary.ByteOrder) []byte {
	body := make([]byte, 16)
	order.PutUint32(body[0:4], 0x1a2b3c4d)
	order.PutUint16(body[4:6], 1)
	order.PutUint16(body[6:8], 0)
	order.PutUint64(body[8:16], ^uint64(0))
	return testPCAPNGBlock(order, pcapngBlockSectionHeader, body)
}

func testPCAPNGOptions(order binary.ByteOrder, options []pcapngTestOption) []byte {
	var out []byte
	for _, option := range options {
		var header [4]byte
		order.PutUint16(header[0:2], option.code)
		order.PutUint16(header[2:4], uint16(len(option.value)))
		out = append(out, header[:]...)
		out = append(out, option.value...)
		for len(out)%4 != 0 {
			out = append(out, 0)
		}
	}
	return append(out, 0, 0, 0, 0)
}

func testPCAPNGIDB(order binary.ByteOrder, linkType uint16, options ...pcapngTestOption) []byte {
	body := make([]byte, 8)
	order.PutUint16(body[0:2], linkType)
	order.PutUint32(body[4:8], 262144)
	body = append(body, testPCAPNGOptions(order, options)...)
	return testPCAPNGBlock(order, pcapngBlockInterfaceDescription, body)
}

func testPCAPNGEPB(order binary.ByteOrder, interfaceID uint32, timestamp uint64, frame []byte, original uint32, options ...pcapngTestOption) []byte {
	if original == 0 {
		original = uint32(len(frame))
	}
	body := make([]byte, 20)
	order.PutUint32(body[0:4], interfaceID)
	order.PutUint32(body[4:8], uint32(timestamp>>32))
	order.PutUint32(body[8:12], uint32(timestamp))
	order.PutUint32(body[12:16], uint32(len(frame)))
	order.PutUint32(body[16:20], original)
	body = append(body, frame...)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	body = append(body, testPCAPNGOptions(order, options)...)
	return testPCAPNGBlock(order, pcapngBlockEnhancedPacket, body)
}

// testPCAPNGPacketBlock encodes the obsolete Packet Block (type 2), which has
// a 16-bit interface identifier and a 16-bit drops count before the timestamp.
func testPCAPNGPacketBlock(order binary.ByteOrder, interfaceID uint16, timestamp uint64, frame []byte, original uint32) []byte {
	if original == 0 {
		original = uint32(len(frame))
	}
	body := make([]byte, 20)
	order.PutUint16(body[0:2], interfaceID)
	order.PutUint32(body[4:8], uint32(timestamp>>32))
	order.PutUint32(body[8:12], uint32(timestamp))
	order.PutUint32(body[12:16], uint32(len(frame)))
	order.PutUint32(body[16:20], original)
	body = append(body, frame...)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	return testPCAPNGBlock(order, pcapngBlockPacket, body)
}

func testPCAPNGSimplePacket(order binary.ByteOrder, frame []byte) []byte {
	body := make([]byte, 4)
	order.PutUint32(body[0:4], uint32(len(frame)))
	body = append(body, frame...)
	for len(body)%4 != 0 {
		body = append(body, 0)
	}
	return testPCAPNGBlock(order, pcapngBlockSimplePacket, body)
}

func TestAnalyzePCAPNGMatchesClassicMixedFlows(t *testing.T) {
	classicCapture, classicReport := testMixedPCAP(t)
	parts := [][]byte{testPCAPNGSection(binary.LittleEndian), testPCAPNGIDB(binary.LittleEndian, 1)}
	for _, record := range testMixedRecords(t) {
		// Classic test records use microsecond fractions, which is also the
		// pcapng default when no if_tsresol option is present.
		timestamp := uint64(record.seconds)*1_000_000 + uint64(record.fraction)
		parts = append(parts, testPCAPNGEPB(binary.LittleEndian, 0, timestamp, record.frame, record.original))
	}
	pcapngCapture := bytes.Join(parts, nil)

	report, err := AnalyzePCAP(bytes.NewReader(pcapngCapture), TrafficReportOptions{})
	if err != nil {
		t.Fatalf("AnalyzePCAP(pcapng): %v", err)
	}
	if !reflect.DeepEqual(report, classicReport) {
		t.Fatalf("pcapng report differs from classic report:\npcapng=%+v\nclassic=%+v", report, classicReport)
	}

	dir := t.TempDir()
	pcapngPath := filepath.Join(dir, "mixed.pcapng")
	if err := os.WriteFile(pcapngPath, pcapngCapture, 0o600); err != nil {
		t.Fatalf("write pcapng file: %v", err)
	}
	fileReport, err := AnalyzePCAPFile(pcapngPath, TrafficReportOptions{})
	if err != nil {
		t.Fatalf("AnalyzePCAPFile(pcapng): %v", err)
	}
	if !reflect.DeepEqual(fileReport, classicReport) {
		t.Fatal("AnalyzePCAPFile(pcapng) differs from the classic report")
	}

	comparison, err := CompareTrafficCaptures(bytes.NewReader(classicCapture), bytes.NewReader(pcapngCapture), TrafficReportOptions{})
	if err != nil {
		t.Fatalf("CompareTrafficCaptures(classic, pcapng): %v", err)
	}
	if comparison.Baseline != classicReport.Capture || comparison.Candidate != classicReport.Capture {
		t.Fatalf("comparison capture stats differ: baseline=%+v candidate=%+v", comparison.Baseline, comparison.Candidate)
	}
	metrics := map[string]TrafficHistogramDistance{
		"wire_length":       comparison.WireLength,
		"payload_length":    comparison.PayloadLength,
		"inter_packet_gaps": comparison.InterPacketGaps,
	}
	for name, metric := range metrics {
		if metric.BaselineSamples == 0 || metric.BaselineSamples != metric.CandidateSamples {
			t.Fatalf("%s sample counts differ: baseline=%d candidate=%d", name, metric.BaselineSamples, metric.CandidateSamples)
		}
		if metric.TotalVariation == nil || *metric.TotalVariation != 0 {
			t.Fatalf("%s total variation = %v, want zero", name, metric.TotalVariation)
		}
	}

	classicPath := filepath.Join(dir, "mixed.pcap")
	if err := os.WriteFile(classicPath, classicCapture, 0o600); err != nil {
		t.Fatalf("write classic pcap: %v", err)
	}
	fileComparison, err := CompareTrafficFiles(classicPath, pcapngPath, TrafficReportOptions{})
	if err != nil {
		t.Fatalf("CompareTrafficFiles(classic, pcapng): %v", err)
	}
	if fileComparison.WireLength.TotalVariation == nil || *fileComparison.WireLength.TotalVariation != 0 {
		t.Fatalf("file comparison wire_length total variation = %v", fileComparison.WireLength.TotalVariation)
	}
	if fileComparison.PayloadLength.TotalVariation == nil || *fileComparison.PayloadLength.TotalVariation != 0 {
		t.Fatalf("file comparison payload_length total variation = %v", fileComparison.PayloadLength.TotalVariation)
	}
	if fileComparison.InterPacketGaps.TotalVariation == nil || *fileComparison.InterPacketGaps.TotalVariation != 0 {
		t.Fatalf("file comparison gaps total variation = %v", fileComparison.InterPacketGaps.TotalVariation)
	}
}

func TestAnalyzePCAPNGTimestampResolutionsAndOffsets(t *testing.T) {
	frame := testIPv4Packet(17, [4]byte{203, 0, 113, 1}, [4]byte{192, 0, 2, 8}, 0, testUDPSegment(1111, 2222, []byte{1, 2, 3}))

	t.Run("big-endian nanoseconds with offset", func(t *testing.T) {
		order := binary.BigEndian
		offset := make([]byte, 8)
		order.PutUint64(offset, 1_700_000_000)
		capture := bytes.Join([][]byte{
			testPCAPNGSection(order),
			testPCAPNGIDB(order, 101,
				pcapngTestOption{code: pcapngOptionTimestampResolution, value: []byte{9}},
				pcapngTestOption{code: pcapngOptionTimestampOffset, value: offset}),
			testPCAPNGEPB(order, 0, 123_456_789, frame, 0),
			testPCAPNGEPB(order, 0, 250_000_000, frame, 0),
		}, nil)
		report, err := AnalyzePCAP(bytes.NewReader(capture), TrafficReportOptions{})
		if err != nil {
			t.Fatalf("AnalyzePCAP: %v", err)
		}
		captureStats := report.Capture
		if captureStats.LinkType != 101 || captureStats.Packets != 2 || captureStats.AnalyzedPackets != 2 {
			t.Fatalf("unexpected capture stats: %+v", captureStats)
		}
		wantFirst := uint64(1_700_000_000)*1_000_000_000 + 123_456_789
		wantLast := uint64(1_700_000_000)*1_000_000_000 + 250_000_000
		if captureStats.FirstTimestampNS != wantFirst || captureStats.LastTimestampNS != wantLast || captureStats.DurationNS != 126_543_211 {
			t.Fatalf("timestamps = first %d last %d duration %d", captureStats.FirstTimestampNS, captureStats.LastTimestampNS, captureStats.DurationNS)
		}
		if len(report.Flows) != 1 {
			t.Fatalf("flows = %d, want 1", len(report.Flows))
		}
		flow := report.Flows[0]
		if flow.Transport != "udp" || flow.SourcePort != 1111 || flow.DestinationPort != 2222 || flow.Packets != 2 {
			t.Fatalf("unexpected flow: %+v", flow)
		}
		if flow.InterPacketGaps.Samples != 1 || flow.InterPacketGaps.Min != 126_543_211 || flow.InterPacketGaps.Max != 126_543_211 {
			t.Fatalf("unexpected gaps: %+v", flow.InterPacketGaps)
		}
	})

	t.Run("binary sub-nanosecond truncation", func(t *testing.T) {
		order := binary.LittleEndian
		capture := bytes.Join([][]byte{
			testPCAPNGSection(order),
			testPCAPNGIDB(order, 101, pcapngTestOption{code: pcapngOptionTimestampResolution, value: []byte{0x80 | 20}}),
			testPCAPNGEPB(order, 0, 1, frame, 0),
			testPCAPNGEPB(order, 0, 1<<20, frame, 0),
		}, nil)
		report, err := AnalyzePCAP(bytes.NewReader(capture), TrafficReportOptions{})
		if err != nil {
			t.Fatalf("AnalyzePCAP: %v", err)
		}
		if report.Capture.FirstTimestampNS != 953 {
			t.Fatalf("first timestamp = %d, want 953", report.Capture.FirstTimestampNS)
		}
		if report.Capture.LastTimestampNS != 1_000_000_000 {
			t.Fatalf("last timestamp = %d, want 1000000000", report.Capture.LastTimestampNS)
		}
		if report.Capture.DurationNS != 999_999_047 {
			t.Fatalf("duration = %d, want 999999047", report.Capture.DurationNS)
		}
	})

	t.Run("obsolete packet block", func(t *testing.T) {
		order := binary.LittleEndian
		capture := bytes.Join([][]byte{
			testPCAPNGSection(order),
			testPCAPNGIDB(order, 101),
			testPCAPNGPacketBlock(order, 0, 5_000_000, frame, 0),
		}, nil)
		report, err := AnalyzePCAP(bytes.NewReader(capture), TrafficReportOptions{})
		if err != nil {
			t.Fatalf("AnalyzePCAP: %v", err)
		}
		if report.Capture.Packets != 1 || report.Capture.AnalyzedPackets != 1 || report.Capture.FirstTimestampNS != 5_000_000_000 {
			t.Fatalf("unexpected capture stats: %+v", report.Capture)
		}
		if len(report.Flows) != 1 || report.Flows[0].Packets != 1 {
			t.Fatalf("unexpected flows: %+v", report.Flows)
		}
	})
}

func TestAnalyzePCAPNGSectionsInterfacesAndUnknownBlocks(t *testing.T) {
	orderLE, orderBE := binary.LittleEndian, binary.BigEndian
	ipv4 := testIPv4Packet(17, [4]byte{192, 0, 2, 1}, [4]byte{198, 51, 100, 7}, 0, testUDPSegment(5353, 9999, []byte("probe")))
	ethernet := testEthernetFrame(0x0800, ipv4)
	nameOption := pcapngTestOption{code: 2, value: []byte("eth0")}
	dnsBlock := testPCAPNGBlock(orderLE, 4, []byte{0, 0, 0, 0, 0, 0, 0, 0})
	customBlock := testPCAPNGBlock(orderLE, 0x00000bad, bytes.Repeat([]byte{0xaa}, 12))

	sectionOne := bytes.Join([][]byte{
		testPCAPNGSection(orderLE),
		testPCAPNGIDB(orderLE, 1, nameOption),
		dnsBlock,
		customBlock,
		testPCAPNGEPB(orderLE, 0, 10_000_000, ethernet, 0),
	}, nil)
	sectionTwo := bytes.Join([][]byte{
		testPCAPNGSection(orderBE),
		testPCAPNGIDB(orderBE, 101),
		testPCAPNGEPB(orderBE, 0, 10_500_000, ipv4, 0),
	}, nil)
	capture := bytes.Join([][]byte{sectionOne, sectionTwo}, nil)
	report, err := AnalyzePCAP(bytes.NewReader(capture), TrafficReportOptions{})
	if err != nil {
		t.Fatalf("AnalyzePCAP: %v", err)
	}
	if report.Capture.LinkType != 1 || report.Capture.Packets != 2 || report.Capture.AnalyzedPackets != 2 || report.Capture.IgnoredPackets != 0 {
		t.Fatalf("unexpected capture stats: %+v", report.Capture)
	}
	wantWire := uint64(len(ethernet) + len(ipv4))
	if report.Capture.WireBytes != wantWire {
		t.Fatalf("wire bytes = %d, want %d", report.Capture.WireBytes, wantWire)
	}
	if report.Capture.FirstTimestampNS != 10_000_000_000 || report.Capture.LastTimestampNS != 10_500_000_000 || report.Capture.DurationNS != 500_000_000 {
		t.Fatalf("unexpected timestamps: %+v", report.Capture)
	}
	if len(report.Flows) != 1 {
		t.Fatalf("flows = %d, want 1: %+v", len(report.Flows), report.Flows)
	}
	flow := report.Flows[0]
	if flow.Packets != 2 || flow.WireBytes != wantWire || flow.SourcePort != 5353 || flow.DestinationPort != 9999 {
		t.Fatalf("unexpected merged flow: %+v", flow)
	}
	if flow.InterPacketGaps.Samples != 1 || flow.InterPacketGaps.Min != 500_000_000 {
		t.Fatalf("unexpected gaps: %+v", flow.InterPacketGaps)
	}
}

func TestAnalyzePCAPNGRejectsMalformedInput(t *testing.T) {
	frame := testIPv4Packet(17, [4]byte{192, 0, 2, 1}, [4]byte{192, 0, 2, 2}, 0, testUDPSegment(1000, 2000, []byte{1, 2, 3, 4}))
	otherFrame := testIPv4Packet(17, [4]byte{192, 0, 2, 1}, [4]byte{192, 0, 2, 2}, 0, testUDPSegment(1001, 2000, []byte{5, 6}))
	order := binary.LittleEndian
	section := testPCAPNGSection(order)
	iface := testPCAPNGIDB(order, 101)
	packet := testPCAPNGEPB(order, 0, 1_000_000, frame, 0)

	prefix := func(parts ...[]byte) []byte {
		return bytes.Join(append([][]byte{section}, parts...), nil)
	}
	if _, err := AnalyzePCAP(bytes.NewReader(bytes.Join([][]byte{section, iface, packet}, nil)), TrafficReportOptions{}); err != nil {
		t.Fatalf("valid pcapng baseline rejected: %v", err)
	}

	badMagic := append([]byte(nil), section...)
	order.PutUint32(badMagic[8:12], 0x11223344)
	badVersion := append([]byte(nil), section...)
	order.PutUint16(badVersion[12:14], 2)

	shortSectionBody := make([]byte, 8)
	order.PutUint32(shortSectionBody[0:4], 0x1a2b3c4d)
	order.PutUint16(shortSectionBody[4:6], 1)
	shortSection := testPCAPNGBlock(order, pcapngBlockSectionHeader, shortSectionBody)

	var badLength [8]byte
	order.PutUint32(badLength[0:4], pcapngBlockInterfaceDescription)
	order.PutUint32(badLength[4:8], 14)
	var belowMinimum [8]byte
	order.PutUint32(belowMinimum[0:4], pcapngBlockInterfaceDescription)
	order.PutUint32(belowMinimum[4:8], 8)
	var hugeLength [8]byte
	order.PutUint32(hugeLength[0:4], pcapngBlockInterfaceDescription)
	order.PutUint32(hugeLength[4:8], maxPCAPNGBlockLength+4)

	mismatchedTrailer := append([]byte(nil), iface...)
	mismatchedTrailer[len(mismatchedTrailer)-4] ^= 0xff

	var interfaceFlood bytes.Buffer
	interfaceFlood.Write(section)
	for i := 0; i < maxPCAPNGInterfaces+1; i++ {
		interfaceFlood.Write(iface)
	}

	endOptionBody := make([]byte, 8)
	order.PutUint16(endOptionBody[0:2], 101)
	order.PutUint32(endOptionBody[4:8], 262144)
	endOptionBody = append(endOptionBody, 0, 0, 4, 0, 0, 0, 0, 0)

	oversizedOptionBody := make([]byte, 8)
	order.PutUint16(oversizedOptionBody[0:2], 101)
	order.PutUint32(oversizedOptionBody[4:8], 262144)
	oversizedOptionBody = append(oversizedOptionBody, 1, 0, 100, 0, 0, 0, 0, 0)

	badOriginal := append([]byte(nil), packet...)
	order.PutUint32(badOriginal[24:28], uint32(len(frame)-1))
	oversized := append([]byte(nil), packet...)
	order.PutUint32(oversized[20:24], maxPCAPCapturedLength+1)
	order.PutUint32(oversized[24:28], maxPCAPCapturedLength+1)
	truncatedBody := make([]byte, 20)
	order.PutUint32(truncatedBody[12:16], 100)
	order.PutUint32(truncatedBody[16:20], 100)

	negativeOffset := make([]byte, 8)
	order.PutUint64(negativeOffset, ^uint64(0))
	const maxInt64 = int64(1<<63 - 1)
	hugeOffset := make([]byte, 8)
	order.PutUint64(hugeOffset, uint64(maxInt64))

	cases := []struct {
		name    string
		capture []byte
		options TrafficReportOptions
		want    string
	}{
		{name: "invalid byte-order magic", capture: badMagic, want: "invalid byte-order magic"},
		{name: "unsupported major version", capture: badVersion, want: "unsupported pcapng major version 2"},
		{name: "section header too short", capture: shortSection, want: "section header block is too short"},
		{name: "truncated section header", capture: section[:12], want: "section header block is truncated"},
		{name: "truncated block header", capture: prefix([]byte{1, 2, 3, 4}), want: "truncated pcapng block header"},
		{name: "block length not multiple of four", capture: prefix(badLength[:]), want: "invalid pcapng block total length 14"},
		{name: "block length below minimum", capture: prefix(belowMinimum[:]), want: "invalid pcapng block total length 8"},
		{name: "block length safety limit", capture: prefix(hugeLength[:]), want: "exceeds safety limit"},
		{name: "trailer mismatch", capture: prefix(mismatchedTrailer), want: "trailer mismatch"},
		{name: "truncated block body", capture: prefix(iface[:len(iface)-6]), want: "pcapng block is truncated"},
		{name: "unsupported link type", capture: prefix(testPCAPNGIDB(order, 147)), want: "unsupported pcapng link type 147"},
		{name: "interface block too short", capture: prefix(testPCAPNGBlock(order, pcapngBlockInterfaceDescription, make([]byte, 4))), want: "block is shorter than 8 bytes"},
		{name: "timestamp resolution option length", capture: prefix(testPCAPNGIDB(order, 101, pcapngTestOption{code: pcapngOptionTimestampResolution, value: []byte{9, 0}})), want: "if_tsresol option must contain exactly one byte"},
		{name: "timestamp offset option length", capture: prefix(testPCAPNGIDB(order, 101, pcapngTestOption{code: pcapngOptionTimestampOffset, value: make([]byte, 4)})), want: "if_tsoffset option must contain exactly eight bytes"},
		{name: "end of options length", capture: prefix(testPCAPNGBlock(order, pcapngBlockInterfaceDescription, endOptionBody)), want: "end-of-options marker has a nonzero length"},
		{name: "option value exceeds block", capture: prefix(testPCAPNGBlock(order, pcapngBlockInterfaceDescription, oversizedOptionBody)), want: "option value exceeds the interface block"},
		{name: "interface limit", capture: interfaceFlood.Bytes(), want: "pcapng interface limit 4096 exceeded"},
		{name: "unknown interface", capture: prefix(iface, testPCAPNGEPB(order, 1, 1_000_000, frame, 0)), want: "references unknown interface 1"},
		{name: "packet block too short", capture: prefix(iface, testPCAPNGBlock(order, pcapngBlockEnhancedPacket, make([]byte, 8))), want: "packet block is shorter than 20 bytes"},
		{name: "captured exceeds original", capture: prefix(iface, badOriginal), want: "captured length exceeds original length"},
		{name: "captured exceeds safety limit", capture: prefix(iface, oversized), want: "exceeds safety limit"},
		{name: "packet data truncated", capture: prefix(iface, testPCAPNGBlock(order, pcapngBlockEnhancedPacket, truncatedBody)), want: "packet data is truncated"},
		{name: "simple packet block", capture: prefix(iface, testPCAPNGSimplePacket(order, frame)), want: "Simple Packet Block is not supported"},
		{name: "timestamp overflow", capture: prefix(iface, testPCAPNGEPB(order, 0, ^uint64(0), frame, 0)), want: "timestamp overflows nanoseconds"},
		{name: "binary resolution exponent", capture: prefix(testPCAPNGIDB(order, 101, pcapngTestOption{code: pcapngOptionTimestampResolution, value: []byte{0x80 | 64}}), testPCAPNGEPB(order, 0, 1, frame, 0)), want: "binary timestamp resolution exponent exceeds 63"},
		{name: "decimal resolution exponent", capture: prefix(testPCAPNGIDB(order, 101, pcapngTestOption{code: pcapngOptionTimestampResolution, value: []byte{20}}), testPCAPNGEPB(order, 0, 1, frame, 0)), want: "decimal timestamp resolution exponent 20 is unsupported"},
		{name: "negative offset precedes epoch", capture: prefix(testPCAPNGIDB(order, 101, pcapngTestOption{code: pcapngOptionTimestampOffset, value: negativeOffset}), testPCAPNGEPB(order, 0, 0, frame, 0)), want: "negative timestamp offset precedes the Unix epoch"},
		{name: "timestamp offset overflow", capture: prefix(testPCAPNGIDB(order, 101, pcapngTestOption{code: pcapngOptionTimestampOffset, value: hugeOffset}), testPCAPNGEPB(order, 0, 0, frame, 0)), want: "timestamp offset overflows nanoseconds"},
		{name: "packet limit", capture: prefix(iface, packet, packet), options: TrafficReportOptions{PacketLimit: 1}, want: "packet limit 1 exceeded"},
		{name: "flow limit", capture: prefix(iface, packet, testPCAPNGEPB(order, 0, 1_100_000, otherFrame, 0)), options: TrafficReportOptions{FlowLimit: 1}, want: "flow limit 1 exceeded"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := AnalyzePCAP(bytes.NewReader(tc.capture), tc.options)
			if err == nil {
				t.Fatalf("AnalyzePCAP accepted invalid input; want error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}

	if _, err := analyzePCAPNG(bytes.NewReader(iface), TrafficReportOptions{}, DefaultTrafficPacketLimit, DefaultTrafficFlowLimit); err == nil || !strings.Contains(err.Error(), "before the section header block") {
		t.Fatalf("analyzePCAPNG without a section header: err = %v", err)
	}
}
