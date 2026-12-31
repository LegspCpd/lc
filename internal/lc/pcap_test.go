package lc

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type pcapTestRecord struct {
	seconds  uint32
	fraction uint32
	frame    []byte
	original uint32
}

func testPCAP(order binary.ByteOrder, nanoseconds bool, linkType uint32, records ...pcapTestRecord) []byte {
	header := make([]byte, 24)
	magic := uint32(0xa1b2c3d4)
	if nanoseconds {
		magic = 0xa1b23c4d
	}
	order.PutUint32(header[0:4], magic)
	order.PutUint16(header[4:6], 2)
	order.PutUint16(header[6:8], 4)
	order.PutUint32(header[16:20], 262144)
	order.PutUint32(header[20:24], linkType)
	var capture bytes.Buffer
	capture.Write(header)
	for _, record := range records {
		var prefix [16]byte
		order.PutUint32(prefix[0:4], record.seconds)
		order.PutUint32(prefix[4:8], record.fraction)
		order.PutUint32(prefix[8:12], uint32(len(record.frame)))
		original := record.original
		if original == 0 {
			original = uint32(len(record.frame))
		}
		order.PutUint32(prefix[12:16], original)
		capture.Write(prefix[:])
		capture.Write(record.frame)
	}
	return capture.Bytes()
}

func testTCPSegment(sourcePort, destinationPort uint16, headerLength int, payload []byte) []byte {
	segment := make([]byte, headerLength+len(payload))
	binary.BigEndian.PutUint16(segment[0:2], sourcePort)
	binary.BigEndian.PutUint16(segment[2:4], destinationPort)
	segment[12] = byte(headerLength / 4 << 4)
	segment[13] = 0x10
	copy(segment[headerLength:], payload)
	return segment
}

func testUDPSegment(sourcePort, destinationPort uint16, payload []byte) []byte {
	segment := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(segment[0:2], sourcePort)
	binary.BigEndian.PutUint16(segment[2:4], destinationPort)
	binary.BigEndian.PutUint16(segment[4:6], uint16(len(segment)))
	copy(segment[8:], payload)
	return segment
}

func testIPv4Packet(protocol byte, source, destination [4]byte, flagsAndFragment uint16, segment []byte) []byte {
	packet := make([]byte, 20+len(segment))
	packet[0] = 0x45
	binary.BigEndian.PutUint16(packet[2:4], uint16(len(packet)))
	binary.BigEndian.PutUint16(packet[6:8], flagsAndFragment)
	packet[8] = 64
	packet[9] = protocol
	copy(packet[12:16], source[:])
	copy(packet[16:20], destination[:])
	copy(packet[20:], segment)
	return packet
}

func testEthernetFrame(etherType uint16, network []byte) []byte {
	frame := make([]byte, 14+len(network))
	for i := 0; i < 6; i++ {
		frame[i] = 0x02
		frame[6+i] = 0x10
	}
	binary.BigEndian.PutUint16(frame[12:14], etherType)
	copy(frame[14:], network)
	return frame
}

func testIPv6Packet(nextHeader byte, source, destination [16]byte, payload []byte) []byte {
	packet := make([]byte, 40+len(payload))
	packet[0] = 0x60
	binary.BigEndian.PutUint16(packet[4:6], uint16(len(payload)))
	packet[6] = nextHeader
	packet[7] = 64
	copy(packet[8:24], source[:])
	copy(packet[24:40], destination[:])
	copy(packet[40:], payload)
	return packet
}

func testMixedRecords(t *testing.T) []pcapTestRecord {
	t.Helper()
	source4, destination4 := [4]byte{10, 0, 0, 1}, [4]byte{198, 51, 100, 2}
	tcp := testEthernetFrame(0x0800, testIPv4Packet(6, source4, destination4, 0x4000, testTCPSegment(40000, 443, 20, bytes.Repeat([]byte{'a'}, 100))))
	if len(tcp) != 154 {
		t.Fatalf("test TCP frame length = %d", len(tcp))
	}
	tcpLarger := testEthernetFrame(0x0800, testIPv4Packet(6, source4, destination4, 0x4000, testTCPSegment(40000, 443, 20, bytes.Repeat([]byte{'b'}, 300))))
	tcpOutOfOrder := testEthernetFrame(0x0800, testIPv4Packet(6, source4, destination4, 0x4000, testTCPSegment(40000, 443, 20, bytes.Repeat([]byte{'c'}, 50))))
	var source6, destination6 [16]byte
	source6[0], source6[1], source6[2], source6[3] = 0x20, 0x01, 0x0d, 0xb8
	destination6[0], destination6[1], destination6[2], destination6[3] = 0x20, 0x01, 0x0d, 0xb8
	source6[15], destination6[15] = 1, 2
	extension := []byte{17, 0, 0, 0, 0, 0, 0, 0}
	udp6Payload := append(extension, testUDPSegment(53000, 53, bytes.Repeat([]byte{'d'}, 20))...)
	udp6 := testEthernetFrame(0x86dd, testIPv6Packet(60, source6, destination6, udp6Payload))
	inner := testIPv4Packet(6, [4]byte{192, 0, 2, 9}, [4]byte{192, 0, 2, 10}, 0x4000, testTCPSegment(12345, 8443, 20, nil))
	vlan := make([]byte, 18+len(inner))
	binary.BigEndian.PutUint16(vlan[12:14], 0x8100)
	binary.BigEndian.PutUint16(vlan[14:16], 7)
	binary.BigEndian.PutUint16(vlan[16:18], 0x0800)
	copy(vlan[18:], inner)
	arp := testEthernetFrame(0x0806, make([]byte, 28))
	icmp := testEthernetFrame(0x0800, testIPv4Packet(1, source4, destination4, 0, make([]byte, 8)))
	fragment := testEthernetFrame(0x0800, testIPv4Packet(17, source4, destination4, 0x2000, make([]byte, 8)))
	truncated := testEthernetFrame(0x0800, testIPv4Packet(6, source4, destination4, 0, testTCPSegment(1234, 443, 20, nil)))
	return []pcapTestRecord{
		{seconds: 10, frame: tcp},
		{seconds: 10, fraction: 250000, frame: tcpLarger},
		{seconds: 10, fraction: 100000, frame: tcpOutOfOrder},
		{seconds: 11, frame: udp6},
		{seconds: 11, fraction: 1000, frame: vlan},
		{seconds: 11, fraction: 2000, frame: arp},
		{seconds: 11, fraction: 3000, frame: icmp},
		{seconds: 11, fraction: 4000, frame: fragment},
		{seconds: 11, fraction: 999999, frame: truncated, original: uint32(len(truncated) + 32)},
	}
}

func testMixedPCAP(t *testing.T) ([]byte, TrafficReport) {
	t.Helper()
	capture := testPCAP(binary.LittleEndian, false, 1, testMixedRecords(t)...)
	report, err := AnalyzePCAP(bytes.NewReader(capture), TrafficReportOptions{})
	if err != nil {
		t.Fatalf("AnalyzePCAP: %v", err)
	}
	return capture, report
}

func TestAnalyzePCAPMixedFlows(t *testing.T) {
	_, report := testMixedPCAP(t)
	if report.Schema != TrafficReportSchema {
		t.Fatalf("schema = %q", report.Schema)
	}
	capture := report.Capture
	if capture.LinkType != 1 || capture.Packets != 9 || capture.AnalyzedPackets != 5 ||
		capture.IgnoredPackets != 2 || capture.FragmentPackets != 1 || capture.TruncatedPackets != 1 {
		t.Fatalf("capture counters = %+v", capture)
	}
	if capture.WireBytes != 972 || capture.FirstTimestampNS != 10_000_000_000 ||
		capture.LastTimestampNS != 11_999_999_000 || capture.DurationNS != 1_999_999_000 {
		t.Fatalf("capture sizes/timing = %+v", capture)
	}
	if len(report.Flows) != 3 {
		t.Fatalf("got %d flows: %+v", len(report.Flows), report.Flows)
	}
	tcp := report.Flows[0]
	if tcp.Transport != "tcp" || tcp.Source != "10.0.0.1" || tcp.Destination != "198.51.100.2" ||
		tcp.SourcePort != 40000 || tcp.DestinationPort != 443 || tcp.Packets != 3 ||
		tcp.WireBytes != 612 || tcp.PayloadBytes != 450 || tcp.OutOfOrder != 1 {
		t.Fatalf("TCP aggregate = %+v", tcp)
	}
	if tcp.WireLength.Samples != 3 || tcp.WireLength.Min != 104 || tcp.WireLength.Max != 354 ||
		tcp.WireLength.Mean != 204 || tcp.WireLength.P50 != 154 || tcp.WireLength.P90 != 354 || tcp.WireLength.P99 != 354 {
		t.Fatalf("TCP wire lengths = %+v", tcp.WireLength)
	}
	if tcp.PayloadLength.Samples != 3 || tcp.PayloadLength.Min != 50 || tcp.PayloadLength.Max != 300 ||
		tcp.PayloadLength.Mean != 150 || tcp.PayloadLength.P50 != 100 || tcp.PayloadLength.P99 != 300 {
		t.Fatalf("TCP payload lengths = %+v", tcp.PayloadLength)
	}
	if tcp.InterPacketGaps.Samples != 1 || tcp.InterPacketGaps.Min != 250_000_000 ||
		tcp.InterPacketGaps.Max != 250_000_000 || tcp.InterPacketGaps.Mean != 250_000_000 {
		t.Fatalf("TCP non-negative gaps = %+v", tcp.InterPacketGaps)
	}
	udp := report.Flows[1]
	if udp.Transport != "udp" || udp.Source != "2001:db8::1" || udp.Destination != "2001:db8::2" ||
		udp.SourcePort != 53000 || udp.DestinationPort != 53 || udp.Packets != 1 ||
		udp.WireBytes != 90 || udp.PayloadBytes != 20 || udp.InterPacketGaps.Samples != 0 ||
		udp.WireLength.P50 != 90 || udp.PayloadLength.P50 != 20 {
		t.Fatalf("IPv6 UDP flow = %+v", udp)
	}
	vlan := report.Flows[2]
	if vlan.Transport != "tcp" || vlan.Source != "192.0.2.9" || vlan.Destination != "192.0.2.10" ||
		vlan.SourcePort != 12345 || vlan.DestinationPort != 8443 || vlan.WireBytes != 58 || vlan.PayloadLength.Max != 0 {
		t.Fatalf("VLAN zero-payload TCP flow = %+v", vlan)
	}
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal report: %v", err)
	}
	for _, key := range []string{`"schema":"lc-traffic-report/v1"`, `"inter_packet_gaps_ns"`, `"payload_length"`, `"out_of_order":1`} {
		if !bytes.Contains(encoded, []byte(key)) {
			t.Errorf("JSON report missing %s", key)
		}
	}
	var text bytes.Buffer
	if err = WriteTrafficReport(&text, report); err != nil {
		t.Fatalf("WriteTrafficReport: %v", err)
	}
	for _, fragment := range []string{
		"link_type=1 packets=9 analyzed=5 ignored=2 truncated=1 fragments=1 wire_bytes=972",
		"tcp 10.0.0.1:40000 -> 198.51.100.2:443 packets=3 wire_bytes=612 payload_bytes=450",
		"gap_p50_ms=250.000", "out_of_order=1", "[2001:db8::1]:53000 -> [2001:db8::2]:53",
		"descriptive statistics only", "tcp 192.0.2.9:12345 -> 192.0.2.10:8443",
	} {
		if !strings.Contains(text.String(), fragment) {
			t.Errorf("text report missing %q\n%s", fragment, text.String())
		}
	}
}

func TestAnalyzePCAPBigEndianNanosecondAndLinkTypes(t *testing.T) {
	ipv4 := testIPv4Packet(17, [4]byte{203, 0, 113, 1}, [4]byte{192, 0, 2, 8}, 0, testUDPSegment(1111, 2222, []byte{1, 2, 3}))
	var source6, destination6 [16]byte
	source6[0], destination6[0], source6[15], destination6[15] = 0x20, 0x20, 1, 2
	ipv6 := testIPv6Packet(17, source6, destination6, testUDPSegment(3333, 4444, []byte{4, 5}))
	sll4 := make([]byte, 16+len(ipv4))
	binary.BigEndian.PutUint16(sll4[14:16], 0x0800)
	copy(sll4[16:], ipv4)
	sll6 := make([]byte, 20+len(ipv6))
	binary.BigEndian.PutUint16(sll6[0:2], 0x86dd)
	copy(sll6[20:], ipv6)
	null4 := make([]byte, 4+len(ipv4))
	// DLT_NULL stores the address family in the capturing host's byte order.
	binary.BigEndian.PutUint32(null4[0:4], 2)
	copy(null4[4:], ipv4)
	loop6 := make([]byte, 4+len(ipv6))
	binary.BigEndian.PutUint32(loop6[0:4], 28)
	copy(loop6[4:], ipv6)
	tests := []struct {
		name      string
		linkType  uint32
		frame     []byte
		transport string
		port      uint16
	}{
		{name: "raw-ipv4", linkType: 101, frame: ipv4, transport: "udp", port: 2222},
		{name: "raw-legacy-ipv4", linkType: 12, frame: ipv4, transport: "udp", port: 2222},
		{name: "dlt-ipv4", linkType: 228, frame: ipv4, transport: "udp", port: 2222},
		{name: "dlt-ipv6", linkType: 229, frame: ipv6, transport: "udp", port: 4444},
		{name: "sll-ipv4", linkType: 113, frame: sll4, transport: "udp", port: 2222},
		{name: "sll2-ipv6", linkType: 276, frame: sll6, transport: "udp", port: 4444},
		{name: "null-ipv4", linkType: 0, frame: null4, transport: "udp", port: 2222},
		{name: "loop-ipv6", linkType: 108, frame: loop6, transport: "udp", port: 4444},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			capture := testPCAP(binary.BigEndian, true, test.linkType, pcapTestRecord{seconds: 41, fraction: 123_456_789, frame: test.frame})
			report, err := AnalyzePCAP(bytes.NewReader(capture), TrafficReportOptions{})
			if err != nil {
				t.Fatalf("AnalyzePCAP: %v", err)
			}
			if report.Capture.LinkType != test.linkType || report.Capture.AnalyzedPackets != 1 ||
				report.Capture.FirstTimestampNS != 41_123_456_789 || len(report.Flows) != 1 {
				t.Fatalf("report = %+v", report)
			}
			flow := report.Flows[0]
			if flow.Transport != test.transport || flow.DestinationPort != test.port || flow.PayloadBytes != uint64(map[uint16]uint64{2222: 3, 4444: 2}[test.port]) {
				t.Fatalf("flow = %+v", flow)
			}
		})
	}
}

func TestTrafficReportRejectsUnsafeOrUnsupportedInput(t *testing.T) {
	validFrame := testIPv4Packet(17, [4]byte{192, 0, 2, 1}, [4]byte{192, 0, 2, 2}, 0, testUDPSegment(1000, 2000, nil))
	valid := testPCAP(binary.LittleEndian, false, 101, pcapTestRecord{seconds: 1, frame: validFrame})
	if _, err := AnalyzePCAP(bytes.NewReader(valid), TrafficReportOptions{}); err != nil {
		t.Fatalf("baseline valid input failed: %v", err)
	}
	tests := []struct {
		name     string
		capture  []byte
		options  TrafficReportOptions
		contains string
	}{
		{name: "empty", capture: nil, contains: "global header"},
		{name: "short-global", capture: make([]byte, 23), contains: "global header"},
		{name: "pcapng-invalid-magic", capture: append([]byte{0x0a, 0x0d, 0x0d, 0x0a}, make([]byte, 20)...), contains: "invalid byte-order magic"},
		{name: "bad-magic", capture: bytes.Repeat([]byte{0x42}, 24), contains: "not a classic pcap or pcapng capture"},
		{name: "negative-packets", capture: valid, options: TrafficReportOptions{PacketLimit: -1}, contains: "packet limit"},
		{name: "excessive-packets", capture: valid, options: TrafficReportOptions{PacketLimit: maxTrafficPacketLimit + 1}, contains: "packet limit"},
		{name: "negative-flows", capture: valid, options: TrafficReportOptions{FlowLimit: -1}, contains: "flow limit"},
		{name: "excessive-flows", capture: valid, options: TrafficReportOptions{FlowLimit: maxTrafficFlowLimit + 1}, contains: "flow limit"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := AnalyzePCAP(bytes.NewReader(test.capture), test.options)
			if err == nil || !strings.Contains(err.Error(), test.contains) {
				t.Fatalf("error = %v, want substring %q", err, test.contains)
			}
		})
	}
	if _, err := AnalyzePCAP(nil, TrafficReportOptions{}); err == nil {
		t.Fatal("nil reader accepted")
	}
	errorReader := errorReaderForTest{err: errors.New("read exploded")}
	if _, err := AnalyzePCAP(errorReader, TrafficReportOptions{}); err == nil || !strings.Contains(err.Error(), "read exploded") {
		t.Fatalf("reader error = %v", err)
	}
}

type errorReaderForTest struct{ err error }

func (r errorReaderForTest) Read([]byte) (int, error) { return 0, r.err }

func TestAnalyzePCAPRecordValidationAndLimits(t *testing.T) {
	frame := testIPv4Packet(17, [4]byte{192, 0, 2, 1}, [4]byte{192, 0, 2, 2}, 0, testUDPSegment(1000, 2000, []byte{9}))
	otherFrame := testIPv4Packet(17, [4]byte{192, 0, 2, 1}, [4]byte{192, 0, 2, 2}, 0, testUDPSegment(1001, 2001, []byte{1}))
	missingData := append([]byte(nil), testPCAP(binary.LittleEndian, false, 101)...)
	var missingPrefix [16]byte
	binary.LittleEndian.PutUint32(missingPrefix[8:12], uint32(len(frame)))
	binary.LittleEndian.PutUint32(missingPrefix[12:16], uint32(len(frame)))
	missingData = append(missingData, missingPrefix[:]...)
	tests := []struct {
		name     string
		capture  []byte
		options  TrafficReportOptions
		contains string
	}{
		{
			name: "bad-major-version",
			capture: func() []byte {
				capture := append([]byte(nil), testPCAP(binary.LittleEndian, false, 101)...)
				capture[4] = 1
				return capture
			}(),
			contains: "major version",
		},
		{
			name: "zero-snapshot",
			capture: func() []byte {
				capture := append([]byte(nil), testPCAP(binary.LittleEndian, false, 101)...)
				for i := 16; i < 20; i++ {
					capture[i] = 0
				}
				return capture
			}(),
			contains: "snapshot length",
		},
		{
			name: "excessive-snapshot",
			capture: func() []byte {
				capture := append([]byte(nil), testPCAP(binary.LittleEndian, false, 101)...)
				binary.LittleEndian.PutUint32(capture[16:20], maxPCAPCapturedLength+1)
				return capture
			}(),
			contains: "snapshot length",
		},
		{
			name: "unsupported-link",
			capture: func() []byte {
				capture := append([]byte(nil), testPCAP(binary.LittleEndian, false, 101)...)
				binary.LittleEndian.PutUint32(capture[20:24], 147)
				return capture
			}(),
			contains: "unsupported pcap link type 147",
		},
		{
			name: "packet-limit",
			capture: testPCAP(binary.LittleEndian, false, 101,
				pcapTestRecord{seconds: 1, frame: frame}, pcapTestRecord{seconds: 2, frame: frame}),
			options: TrafficReportOptions{PacketLimit: 1}, contains: "packet limit 1 exceeded",
		},
		{
			name: "flow-limit",
			capture: testPCAP(binary.LittleEndian, false, 101,
				pcapTestRecord{seconds: 1, frame: frame}, pcapTestRecord{seconds: 2, frame: otherFrame}),
			options: TrafficReportOptions{FlowLimit: 1}, contains: "flow limit 1 exceeded",
		},
		{name: "short-record-prefix", capture: append(testPCAP(binary.LittleEndian, false, 101), make([]byte, 15)...), contains: "truncated record header"},
		{name: "short-packet-data", capture: missingData, contains: "data is truncated"},
		{
			name:     "bad-microsecond-fraction",
			capture:  testPCAP(binary.LittleEndian, false, 101, pcapTestRecord{seconds: 1, fraction: 1_000_000, frame: frame}),
			contains: "invalid microsecond timestamp fraction",
		},
		{
			name:     "bad-nanosecond-fraction",
			capture:  testPCAP(binary.BigEndian, true, 101, pcapTestRecord{seconds: 1, fraction: 1_000_000_000, frame: frame}),
			contains: "invalid nanosecond timestamp fraction",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := AnalyzePCAP(bytes.NewReader(test.capture), test.options)
			if err == nil || !strings.Contains(err.Error(), test.contains) {
				t.Fatalf("error = %v, want substring %q", err, test.contains)
			}
		})
	}
}

func TestAnalyzePCAPIgnoresFragmentsAndMalformedPackets(t *testing.T) {
	udp := testUDPSegment(4444, 53, []byte{1, 2, 3})
	var source6, destination6 [16]byte
	source6[15], destination6[15] = 1, 2
	ipv6Fragment := testIPv6Packet(44, source6, destination6, make([]byte, 16))
	ipv6Ignored := testIPv6Packet(59, source6, destination6, nil)
	udpOnly := make([]byte, 12)
	binary.BigEndian.PutUint16(udpOnly[4:6], 12)
	ipv4Truncated := make([]byte, 24)
	ipv4Truncated[0] = 0x45
	binary.BigEndian.PutUint16(ipv4Truncated[2:4], 60)
	ipv4Truncated[9] = 17
	ipv4FragmentOffset := make([]byte, 28)
	ipv4FragmentOffset[0] = 0x45
	binary.BigEndian.PutUint16(ipv4FragmentOffset[2:4], 28)
	binary.BigEndian.PutUint16(ipv4FragmentOffset[6:8], 1)
	ipv4FragmentOffset[9] = 17
	udpShortLength := testIPv4Packet(17, [4]byte{192, 0, 2, 1}, [4]byte{192, 0, 2, 2}, 0, udp)
	udpShortLength[24], udpShortLength[25] = 0, 4
	tcpTooShort := testIPv4Packet(6, [4]byte{192, 0, 2, 1}, [4]byte{192, 0, 2, 2}, 0, make([]byte, 12))
	records := []pcapTestRecord{
		{seconds: 1, frame: ipv6Fragment},
		{seconds: 1, frame: ipv6Ignored},
		{seconds: 1, frame: udpOnly},
		{seconds: 1, frame: ipv4Truncated},
		{seconds: 1, frame: ipv4FragmentOffset},
		{seconds: 1, frame: udpShortLength},
		{seconds: 1, frame: tcpTooShort},
	}
	report, err := AnalyzePCAP(bytes.NewReader(testPCAP(binary.LittleEndian, false, 101, records...)), TrafficReportOptions{})
	if err != nil {
		t.Fatalf("AnalyzePCAP: %v", err)
	}
	if report.Capture.Packets != 7 || report.Capture.FragmentPackets != 2 || report.Capture.IgnoredPackets != 5 ||
		report.Capture.AnalyzedPackets != 0 || len(report.Flows) != 0 {
		t.Fatalf("counters = %+v, flows = %v", report.Capture, report.Flows)
	}
	var text bytes.Buffer
	if err = WriteTrafficReport(&text, report); err != nil {
		t.Fatalf("WriteTrafficReport: %v", err)
	}
	if !strings.Contains(text.String(), "No complete TCP/UDP flows") || !strings.Contains(text.String(), "not an anti-detection verdict") {
		t.Fatalf("unexpected empty report: %s", text.String())
	}
}

func TestTrafficDistributionNearestRank(t *testing.T) {
	values := make([]uint64, 100)
	for i := range values {
		values[i] = uint64(100 - i)
	}
	got := trafficDistribution(values)
	if got.Samples != 100 || got.Min != 1 || got.Max != 100 || got.Mean != 50.5 ||
		got.P50 != 50 || got.P90 != 90 || got.P99 != 99 {
		t.Fatalf("distribution = %+v", got)
	}
	if empty := trafficDistribution(nil); empty != (TrafficDistribution{}) {
		t.Fatalf("empty distribution = %+v", empty)
	}
	if err := WriteTrafficReport(nil, TrafficReport{}); err == nil {
		t.Fatal("nil report writer accepted")
	}
	var report bytes.Buffer
	if err := WriteTrafficReport(&report, TrafficReport{}); err != nil || !strings.Contains(report.String(), "No complete TCP/UDP flows") {
		t.Fatalf("zero report = %q, %v", report.String(), err)
	}
}
