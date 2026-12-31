package lc

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"net/netip"
	"sort"
)

// Offline traffic reports summarize packet metadata only. They are intended
// for comparing captures of experimental carriers and shaping profiles; they
// do not prove that traffic is indistinguishable from another application.
const (
	TrafficReportSchema       = "lc-traffic-report/v1"
	DefaultTrafficPacketLimit = 1_000_000
	DefaultTrafficFlowLimit   = 65_536
	maxTrafficPacketLimit     = 10_000_000
	maxTrafficFlowLimit       = 262_144
	maxPCAPCapturedLength     = 1 << 20
	maxPCAPNGBlockLength      = 16 << 20
	maxPCAPNGInterfaces       = 4096
)

const (
	pcapngBlockSectionHeader         = 0x0a0d0d0a
	pcapngBlockInterfaceDescription  = 0x00000001
	pcapngBlockPacket                = 0x00000002
	pcapngBlockSimplePacket          = 0x00000003
	pcapngBlockEnhancedPacket        = 0x00000006
	pcapngOptionEndOfOptions         = 0
	pcapngOptionTimestampResolution  = 9
	pcapngOptionTimestampOffset      = 14
	pcapngDefaultTimestampResolution = 6
)

// TrafficReportOptions bounds the work and memory used on an untrusted file.
// Zero selects the corresponding default. Exceeding either limit is an error,
// not a partial report.
type TrafficReportOptions struct {
	PacketLimit int
	FlowLimit   int

	// samples is set only by the offline comparison path. Ordinary reports
	// retain the previous memory profile and never allocate these histograms.
	samples *trafficSamples
}

// TrafficDistribution describes a sample set in bytes or nanoseconds. P50,
// P90 and P99 are nearest-rank percentiles. An empty sample set is all zero.
type TrafficDistribution struct {
	Samples uint64  `json:"samples"`
	Min     uint64  `json:"min"`
	Max     uint64  `json:"max"`
	Mean    float64 `json:"mean"`
	P50     uint64  `json:"p50"`
	P90     uint64  `json:"p90"`
	P99     uint64  `json:"p99"`
}

// TrafficCaptureStats describes capture records, including records that could
// not be analyzed. WireBytes is the sum of original on-wire lengths.
type TrafficCaptureStats struct {
	LinkType         uint32 `json:"link_type"`
	Packets          uint64 `json:"packets"`
	AnalyzedPackets  uint64 `json:"analyzed_packets"`
	IgnoredPackets   uint64 `json:"ignored_packets"`
	TruncatedPackets uint64 `json:"truncated_packets"`
	FragmentPackets  uint64 `json:"fragment_packets"`
	WireBytes        uint64 `json:"wire_bytes"`
	FirstTimestampNS uint64 `json:"first_timestamp_ns"`
	LastTimestampNS  uint64 `json:"last_timestamp_ns"`
	DurationNS       uint64 `json:"duration_ns"`
}

// TrafficFlowReport is a unidirectional TCP/UDP flow keyed by both endpoints.
// WireLength includes the on-wire bytes; PayloadLength excludes link, IP and
// TCP/UDP headers, based on the packet headers rather than captured content.
// Gaps are intervals between successive packets of this direction; capture
// reordering is counted separately and does not create a negative interval.
type TrafficFlowReport struct {
	Transport       string              `json:"transport"`
	Source          string              `json:"source"`
	Destination     string              `json:"destination"`
	SourcePort      uint16              `json:"source_port"`
	DestinationPort uint16              `json:"destination_port"`
	Packets         uint64              `json:"packets"`
	WireBytes       uint64              `json:"wire_bytes"`
	PayloadBytes    uint64              `json:"payload_bytes"`
	WireLength      TrafficDistribution `json:"wire_length"`
	PayloadLength   TrafficDistribution `json:"payload_length"`
	InterPacketGaps TrafficDistribution `json:"inter_packet_gaps_ns"`
	OutOfOrder      uint64              `json:"out_of_order"`
}

// TrafficReport is an offline, content-free summary of a classic pcap or
// pcapng capture.
type TrafficReport struct {
	Schema  string              `json:"schema"`
	Capture TrafficCaptureStats `json:"capture"`
	Flows   []TrafficFlowReport `json:"flows"`
}

type pcapEncoding struct {
	order      binary.ByteOrder
	nanosecond bool
}

type trafficFlowKey struct {
	transport   uint8
	source      netip.Addr
	destination netip.Addr
	sourcePort  uint16
	destPort    uint16
}

type trafficPacket struct {
	key           trafficFlowKey
	wireLength    uint64
	payloadLength uint64
	timestampNS   uint64
}

type trafficFlowAccumulator struct {
	key            trafficFlowKey
	packets        uint64
	wireBytes      uint64
	payloadBytes   uint64
	wireLengths    []uint64
	payloadLengths []uint64
	gaps           []uint64
	lastTimestamp  uint64
	outOfOrder     uint64
	samples        *trafficSamples
}

// AnalyzePCAPFile reads a classic pcap or pcapng file without executing or transmitting
// any captured data. Only Ethernet, Linux cooked, BSD loopback and raw-IP
// link types are accepted; IPv4/IPv6 TCP and UDP are summarized.
func AnalyzePCAPFile(path string, options TrafficReportOptions) (TrafficReport, error) {
	if path == "" {
		return TrafficReport{}, errors.New("lc traffic: a pcap file is required")
	}
	file, err := openTrafficCaptureFile(path)
	if err != nil {
		return TrafficReport{}, fmt.Errorf("lc traffic: open capture: %w", err)
	}
	defer file.Close()
	return AnalyzePCAP(file, options)
}

// AnalyzePCAP streams classic pcap or pcapng records from r. It never follows
// pointers or paths from the capture format and never retains packet payloads.
// r must supply the already uncompressed capture bytes; AnalyzePCAPFile adds
// optional gzip decoding at the file boundary. The caller remains responsible
// for closing r.
func AnalyzePCAP(r io.Reader, options TrafficReportOptions) (TrafficReport, error) {
	if r == nil {
		return TrafficReport{}, errors.New("lc traffic: nil capture reader")
	}
	packetLimit, err := trafficLimit("packet", options.PacketLimit, DefaultTrafficPacketLimit, maxTrafficPacketLimit)
	if err != nil {
		return TrafficReport{}, err
	}
	flowLimit, err := trafficLimit("flow", options.FlowLimit, DefaultTrafficFlowLimit, maxTrafficFlowLimit)
	if err != nil {
		return TrafficReport{}, err
	}
	var magic [4]byte
	if _, err = io.ReadFull(r, magic[:]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return TrafficReport{}, errors.New("lc traffic: capture is shorter than the pcap global header")
		}
		return TrafficReport{}, fmt.Errorf("lc traffic: read global header: %w", err)
	}
	if binary.LittleEndian.Uint32(magic[:]) == pcapngBlockSectionHeader {
		return analyzePCAPNG(io.MultiReader(bytes.NewReader(magic[:]), r), options, packetLimit, flowLimit)
	}
	var global [24]byte
	copy(global[0:4], magic[:])
	if _, err = io.ReadFull(r, global[4:]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return TrafficReport{}, errors.New("lc traffic: capture is shorter than the pcap global header")
		}
		return TrafficReport{}, fmt.Errorf("lc traffic: read global header: %w", err)
	}
	encoding, err := decodePCAPMagic(global[:4])
	if err != nil {
		return TrafficReport{}, err
	}
	if major := encoding.order.Uint16(global[4:6]); major != 2 {
		return TrafficReport{}, fmt.Errorf("lc traffic: unsupported pcap major version %d", major)
	}
	if snap := encoding.order.Uint32(global[16:20]); snap == 0 || snap > maxPCAPCapturedLength {
		return TrafficReport{}, fmt.Errorf("lc traffic: pcap snapshot length %d is unsupported", snap)
	}
	linkType := encoding.order.Uint32(global[20:24])
	if !supportedPCAPLinkType(linkType) {
		return TrafficReport{}, fmt.Errorf("lc traffic: unsupported pcap link type %d", linkType)
	}
	analyzer := newPCAPAnalyzer(linkType, options, packetLimit, flowLimit)
	var record [16]byte
	for {
		_, err = io.ReadFull(r, record[:])
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return TrafficReport{}, fmt.Errorf("lc traffic: truncated record header after %d packets", analyzer.report.Capture.Packets)
			}
			return TrafficReport{}, fmt.Errorf("lc traffic: read record header: %w", err)
		}
		if analyzer.report.Capture.Packets >= uint64(packetLimit) {
			return TrafficReport{}, fmt.Errorf("lc traffic: packet limit %d exceeded", packetLimit)
		}
		seconds := encoding.order.Uint32(record[0:4])
		fraction := encoding.order.Uint32(record[4:8])
		timestampNS, err := pcapTimestamp(encoding, seconds, fraction)
		if err != nil {
			return TrafficReport{}, fmt.Errorf("lc traffic: packet %d: %w", analyzer.report.Capture.Packets+1, err)
		}
		captured := encoding.order.Uint32(record[8:12])
		original := encoding.order.Uint32(record[12:16])
		if captured > original {
			return TrafficReport{}, fmt.Errorf("lc traffic: packet %d captured length exceeds original length", analyzer.report.Capture.Packets+1)
		}
		if captured > maxPCAPCapturedLength {
			return TrafficReport{}, fmt.Errorf("lc traffic: packet %d captured length %d exceeds safety limit", analyzer.report.Capture.Packets+1, captured)
		}
		frame := make([]byte, int(captured))
		if _, err = io.ReadFull(r, frame); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return TrafficReport{}, fmt.Errorf("lc traffic: packet %d data is truncated", analyzer.report.Capture.Packets+1)
			}
			return TrafficReport{}, fmt.Errorf("lc traffic: read packet %d: %w", analyzer.report.Capture.Packets+1, err)
		}
		if err := analyzer.addPacket(frame, captured, original, timestampNS, linkType, encoding); err != nil {
			return TrafficReport{}, err
		}
	}
	return analyzer.finish(), nil
}

// pcapAnalyzer accumulates flow statistics shared by the classic pcap and
// pcapng readers.
type pcapAnalyzer struct {
	report      TrafficReport
	flows       map[trafficFlowKey]*trafficFlowAccumulator
	packetLimit int
	flowLimit   int
	samples     *trafficSamples
}

func newPCAPAnalyzer(linkType uint32, options TrafficReportOptions, packetLimit, flowLimit int) *pcapAnalyzer {
	return &pcapAnalyzer{
		report: TrafficReport{
			Schema:  TrafficReportSchema,
			Capture: TrafficCaptureStats{LinkType: linkType},
		},
		flows:       make(map[trafficFlowKey]*trafficFlowAccumulator),
		packetLimit: packetLimit,
		flowLimit:   flowLimit,
		samples:     options.samples,
	}
}

func (a *pcapAnalyzer) addPacket(frame []byte, captured, original uint32, timestampNS uint64, linkType uint32, encoding pcapEncoding) error {
	capture := &a.report.Capture
	if capture.Packets >= uint64(a.packetLimit) {
		return fmt.Errorf("lc traffic: packet limit %d exceeded", a.packetLimit)
	}
	capture.Packets++
	capture.WireBytes += uint64(original)
	if capture.Packets == 1 || timestampNS < capture.FirstTimestampNS {
		capture.FirstTimestampNS = timestampNS
	}
	if capture.Packets == 1 || timestampNS > capture.LastTimestampNS {
		capture.LastTimestampNS = timestampNS
	}
	if original > captured {
		capture.TruncatedPackets++
		return nil
	}
	packet, status := inspectPCAPFrame(frame, linkType, encoding)
	switch status {
	case packetAnalyzed:
		capture.AnalyzedPackets++
		packet.wireLength = uint64(original)
		packet.timestampNS = timestampNS
		accumulator := a.flows[packet.key]
		if accumulator == nil {
			if len(a.flows) >= a.flowLimit {
				return fmt.Errorf("lc traffic: flow limit %d exceeded", a.flowLimit)
			}
			accumulator = &trafficFlowAccumulator{key: packet.key, samples: a.samples}
			a.flows[packet.key] = accumulator
		}
		accumulator.add(packet)
	case packetFragment:
		capture.FragmentPackets++
	default:
		capture.IgnoredPackets++
	}
	return nil
}

func (a *pcapAnalyzer) finish() TrafficReport {
	report := a.report
	if report.Capture.Packets > 0 {
		report.Capture.DurationNS = report.Capture.LastTimestampNS - report.Capture.FirstTimestampNS
	}
	report.Flows = make([]TrafficFlowReport, 0, len(a.flows))
	for _, accumulator := range a.flows {
		report.Flows = append(report.Flows, accumulator.report())
	}
	sort.Slice(report.Flows, func(i, j int) bool {
		a, b := report.Flows[i], report.Flows[j]
		if a.WireBytes != b.WireBytes {
			return a.WireBytes > b.WireBytes
		}
		if a.Packets != b.Packets {
			return a.Packets > b.Packets
		}
		if a.Transport != b.Transport {
			return a.Transport < b.Transport
		}
		if a.Source != b.Source {
			return a.Source < b.Source
		}
		if a.SourcePort != b.SourcePort {
			return a.SourcePort < b.SourcePort
		}
		if a.Destination != b.Destination {
			return a.Destination < b.Destination
		}
		return a.DestinationPort < b.DestinationPort
	})
	return report
}

type pcapngInterface struct {
	linkType        uint32
	tsResolution    uint8
	tsOffsetSeconds int64
}

type pcapngPacket struct {
	interfaceID uint32
	timestamp   uint64
	captured    uint32
	original    uint32
	frame       []byte
}

// analyzePCAPNG reads a sectioned pcapng capture. Supported blocks are section
// headers, interface descriptions, enhanced packet blocks and the obsolete
// packet block. Unknown block types are skipped by their declared length;
// simple packet blocks are rejected because they carry no timestamp.
func analyzePCAPNG(r io.Reader, options TrafficReportOptions, packetLimit, flowLimit int) (TrafficReport, error) {
	analyzer := newPCAPAnalyzer(0, options, packetLimit, flowLimit)
	var order binary.ByteOrder
	var interfaces []pcapngInterface
	var haveSection, reportedLinkType bool
	var header [8]byte
	for {
		_, err := io.ReadFull(r, header[:])
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return TrafficReport{}, fmt.Errorf("lc traffic: truncated pcapng block header after %d packets", analyzer.report.Capture.Packets)
			}
			return TrafficReport{}, fmt.Errorf("lc traffic: read pcapng block header: %w", err)
		}
		if binary.LittleEndian.Uint32(header[0:4]) == pcapngBlockSectionHeader {
			sectionOrder, err := readPCAPNGSectionHeader(r, header[4:8], analyzer.report.Capture.Packets)
			if err != nil {
				return TrafficReport{}, err
			}
			order = sectionOrder
			interfaces = nil
			haveSection = true
			continue
		}
		if !haveSection {
			return TrafficReport{}, errors.New("lc traffic: pcapng block appears before the section header block")
		}
		blockType := order.Uint32(header[0:4])
		totalLength := order.Uint32(header[4:8])
		if err := validatePCAPNGBlockLength(totalLength); err != nil {
			return TrafficReport{}, err
		}
		bodyLength := int(totalLength) - 12
		buffer := make([]byte, bodyLength+4)
		if _, err := io.ReadFull(r, buffer); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return TrafficReport{}, fmt.Errorf("lc traffic: pcapng block is truncated after %d packets", analyzer.report.Capture.Packets)
			}
			return TrafficReport{}, fmt.Errorf("lc traffic: read pcapng block: %w", err)
		}
		if order.Uint32(buffer[bodyLength:]) != totalLength {
			return TrafficReport{}, errors.New("lc traffic: pcapng block length trailer mismatch")
		}
		body := buffer[:bodyLength]
		switch blockType {
		case pcapngBlockInterfaceDescription:
			iface, err := parsePCAPNGInterface(body, order)
			if err != nil {
				return TrafficReport{}, fmt.Errorf("lc traffic: pcapng interface description block: %w", err)
			}
			if !supportedPCAPLinkType(iface.linkType) {
				return TrafficReport{}, fmt.Errorf("lc traffic: unsupported pcapng link type %d", iface.linkType)
			}
			if len(interfaces) >= maxPCAPNGInterfaces {
				return TrafficReport{}, fmt.Errorf("lc traffic: pcapng interface limit %d exceeded", maxPCAPNGInterfaces)
			}
			if !reportedLinkType {
				analyzer.report.Capture.LinkType = iface.linkType
				reportedLinkType = true
			}
			interfaces = append(interfaces, iface)
		case pcapngBlockEnhancedPacket, pcapngBlockPacket:
			packet, err := parsePCAPNGPacketBlock(body, order, blockType == pcapngBlockEnhancedPacket)
			if err != nil {
				return TrafficReport{}, fmt.Errorf("lc traffic: pcapng packet block: %w", err)
			}
			if uint64(packet.interfaceID) >= uint64(len(interfaces)) {
				return TrafficReport{}, fmt.Errorf("lc traffic: pcapng packet references unknown interface %d", packet.interfaceID)
			}
			iface := interfaces[packet.interfaceID]
			timestampNS, err := pcapngTimestamp(packet.timestamp, iface)
			if err != nil {
				return TrafficReport{}, fmt.Errorf("lc traffic: pcapng packet timestamp: %w", err)
			}
			if err := analyzer.addPacket(packet.frame, packet.captured, packet.original, timestampNS, iface.linkType, pcapEncoding{order: order}); err != nil {
				return TrafficReport{}, err
			}
		case pcapngBlockSimplePacket:
			return TrafficReport{}, errors.New("lc traffic: pcapng Simple Packet Block is not supported because it has no timestamp")
		}
	}
	return analyzer.finish(), nil
}

func readPCAPNGSectionHeader(r io.Reader, lengthBytes []byte, packets uint64) (binary.ByteOrder, error) {
	var magic [4]byte
	if _, err := io.ReadFull(r, magic[:]); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("lc traffic: pcapng section header block is truncated after %d packets", packets)
		}
		return nil, fmt.Errorf("lc traffic: read pcapng section header: %w", err)
	}
	var order binary.ByteOrder
	switch {
	case magic == [4]byte{0x1a, 0x2b, 0x3c, 0x4d}:
		order = binary.BigEndian
	case magic == [4]byte{0x4d, 0x3c, 0x2b, 0x1a}:
		order = binary.LittleEndian
	default:
		return nil, errors.New("lc traffic: pcapng section header has an invalid byte-order magic")
	}
	totalLength := order.Uint32(lengthBytes)
	if err := validatePCAPNGBlockLength(totalLength); err != nil {
		return nil, err
	}
	bodyLength := int(totalLength) - 12
	if bodyLength < 16 {
		return nil, errors.New("lc traffic: pcapng section header block is too short")
	}
	buffer := make([]byte, bodyLength)
	if _, err := io.ReadFull(r, buffer); err != nil {
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, fmt.Errorf("lc traffic: pcapng section header block is truncated after %d packets", packets)
		}
		return nil, fmt.Errorf("lc traffic: read pcapng section header: %w", err)
	}
	if order.Uint32(buffer[bodyLength-4:]) != totalLength {
		return nil, errors.New("lc traffic: pcapng block length trailer mismatch")
	}
	body := buffer[:bodyLength-4]
	if major := order.Uint16(body[0:2]); major != 1 {
		return nil, fmt.Errorf("lc traffic: unsupported pcapng major version %d", major)
	}
	return order, nil
}

func validatePCAPNGBlockLength(total uint32) error {
	if total < 12 || total%4 != 0 {
		return fmt.Errorf("lc traffic: invalid pcapng block total length %d", total)
	}
	if total > maxPCAPNGBlockLength {
		return fmt.Errorf("lc traffic: pcapng block length %d exceeds safety limit", total)
	}
	return nil
}

func parsePCAPNGInterface(body []byte, order binary.ByteOrder) (pcapngInterface, error) {
	iface := pcapngInterface{tsResolution: pcapngDefaultTimestampResolution}
	if len(body) < 8 {
		return iface, errors.New("block is shorter than 8 bytes")
	}
	iface.linkType = uint32(order.Uint16(body[0:2]))
	options := body[8:]
	for len(options) >= 4 {
		code := order.Uint16(options[0:2])
		length := int(order.Uint16(options[2:4]))
		options = options[4:]
		if code == pcapngOptionEndOfOptions {
			if length != 0 {
				return iface, errors.New("end-of-options marker has a nonzero length")
			}
			break
		}
		if length > len(options) {
			return iface, errors.New("option value exceeds the interface block")
		}
		padded := (length + 3) &^ 3
		if padded > len(options) {
			return iface, errors.New("option padding exceeds the interface block")
		}
		value := options[:length]
		options = options[padded:]
		switch code {
		case pcapngOptionTimestampResolution:
			if length != 1 {
				return iface, errors.New("if_tsresol option must contain exactly one byte")
			}
			iface.tsResolution = value[0]
		case pcapngOptionTimestampOffset:
			if length != 8 {
				return iface, errors.New("if_tsoffset option must contain exactly eight bytes")
			}
			iface.tsOffsetSeconds = int64(order.Uint64(value))
		}
	}
	return iface, nil
}

func parsePCAPNGPacketBlock(body []byte, order binary.ByteOrder, enhanced bool) (pcapngPacket, error) {
	var packet pcapngPacket
	if len(body) < 20 {
		return packet, errors.New("packet block is shorter than 20 bytes")
	}
	if enhanced {
		packet.interfaceID = order.Uint32(body[0:4])
	} else {
		packet.interfaceID = uint32(order.Uint16(body[0:2]))
	}
	packet.timestamp = uint64(order.Uint32(body[4:8]))<<32 | uint64(order.Uint32(body[8:12]))
	packet.captured = order.Uint32(body[12:16])
	packet.original = order.Uint32(body[16:20])
	if packet.captured > packet.original {
		return packet, errors.New("captured length exceeds original length")
	}
	if packet.captured > maxPCAPCapturedLength {
		return packet, fmt.Errorf("captured length %d exceeds safety limit", packet.captured)
	}
	padded := (int(packet.captured) + 3) &^ 3
	if 20+padded > len(body) {
		return packet, errors.New("packet data is truncated")
	}
	packet.frame = body[20 : 20+int(packet.captured)]
	return packet, nil
}

// pcapngTimestamp converts an interface timestamp to Unix nanoseconds. The
// result is truncated toward zero when the interface resolution is finer than
// one nanosecond.
func pcapngTimestamp(raw uint64, iface pcapngInterface) (uint64, error) {
	const nanosecondsPerSecond = uint64(1_000_000_000)
	var denominator uint64
	resolution := iface.tsResolution
	if resolution&0x80 != 0 {
		exponent := uint(resolution & 0x7f)
		if exponent > 63 {
			return 0, errors.New("binary timestamp resolution exponent exceeds 63")
		}
		denominator = uint64(1) << exponent
	} else {
		if resolution > 19 {
			return 0, fmt.Errorf("decimal timestamp resolution exponent %d is unsupported", resolution)
		}
		denominator = 1
		for i := uint8(0); i < resolution; i++ {
			denominator *= 10
		}
	}
	high, low := bits.Mul64(raw, nanosecondsPerSecond)
	if high >= denominator {
		return 0, errors.New("timestamp overflows nanoseconds")
	}
	value, _ := bits.Div64(high, low, denominator)
	if iface.tsOffsetSeconds > 0 {
		offset, ok := mulUint64(uint64(iface.tsOffsetSeconds), nanosecondsPerSecond)
		if !ok || value > ^uint64(0)-offset {
			return 0, errors.New("timestamp offset overflows nanoseconds")
		}
		value += offset
	} else if iface.tsOffsetSeconds < 0 {
		magnitude := uint64(-(iface.tsOffsetSeconds + 1)) + 1
		offset, ok := mulUint64(magnitude, nanosecondsPerSecond)
		if !ok || value < offset {
			return 0, errors.New("negative timestamp offset precedes the Unix epoch")
		}
		value -= offset
	}
	return value, nil
}

func mulUint64(a, b uint64) (uint64, bool) {
	high, low := bits.Mul64(a, b)
	return low, high == 0
}

func trafficLimit(name string, value, fallback, maximum int) (int, error) {
	if value == 0 {
		return fallback, nil
	}
	if value < 0 || value > maximum {
		return 0, fmt.Errorf("lc traffic: %s limit must be between 1 and %d", name, maximum)
	}
	return value, nil
}

func decodePCAPMagic(magic []byte) (pcapEncoding, error) {
	switch {
	case magic[0] == 0xd4 && magic[1] == 0xc3 && magic[2] == 0xb2 && magic[3] == 0xa1:
		return pcapEncoding{order: binary.LittleEndian}, nil
	case magic[0] == 0xa1 && magic[1] == 0xb2 && magic[2] == 0xc3 && magic[3] == 0xd4:
		return pcapEncoding{order: binary.BigEndian}, nil
	case magic[0] == 0x4d && magic[1] == 0x3c && magic[2] == 0xb2 && magic[3] == 0xa1:
		return pcapEncoding{order: binary.LittleEndian, nanosecond: true}, nil
	case magic[0] == 0xa1 && magic[1] == 0xb2 && magic[2] == 0x3c && magic[3] == 0x4d:
		return pcapEncoding{order: binary.BigEndian, nanosecond: true}, nil
	default:
		return pcapEncoding{}, errors.New("lc traffic: not a classic pcap or pcapng capture")
	}
}

func pcapTimestamp(encoding pcapEncoding, seconds, fraction uint32) (uint64, error) {
	if encoding.nanosecond {
		if fraction >= 1_000_000_000 {
			return 0, errors.New("invalid nanosecond timestamp fraction")
		}
	} else {
		if fraction >= 1_000_000 {
			return 0, errors.New("invalid microsecond timestamp fraction")
		}
		fraction *= 1000
	}
	return uint64(seconds)*1_000_000_000 + uint64(fraction), nil
}

func supportedPCAPLinkType(linkType uint32) bool {
	switch linkType {
	case 0, 1, 12, 101, 108, 113, 228, 229, 276:
		return true
	default:
		return false
	}
}

type trafficPacketStatus uint8

const (
	packetIgnored trafficPacketStatus = iota
	packetAnalyzed
	packetFragment
)

func inspectPCAPFrame(frame []byte, linkType uint32, encoding pcapEncoding) (trafficPacket, trafficPacketStatus) {
	network := linkType
	var ethernetType uint16
	switch linkType {
	case 1:
		if len(frame) < 14 {
			return trafficPacket{}, packetIgnored
		}
		ethernetType = binary.BigEndian.Uint16(frame[12:14])
		offset := 14
		for hops := 0; hops < 2 && (ethernetType == 0x8100 || ethernetType == 0x88a8 || ethernetType == 0x9100); hops++ {
			if len(frame) < offset+4 {
				return trafficPacket{}, packetIgnored
			}
			ethernetType = binary.BigEndian.Uint16(frame[offset+2 : offset+4])
			offset += 4
		}
		if offset > len(frame) {
			return trafficPacket{}, packetIgnored
		}
		frame = frame[offset:]
		switch ethernetType {
		case 0x0800:
			network = 228
		case 0x86dd:
			network = 229
		default:
			return trafficPacket{}, packetIgnored
		}
	case 113:
		if len(frame) < 16 {
			return trafficPacket{}, packetIgnored
		}
		ethernetType = binary.BigEndian.Uint16(frame[14:16])
		frame = frame[16:]
		switch ethernetType {
		case 0x0800:
			network = 228
		case 0x86dd:
			network = 229
		default:
			return trafficPacket{}, packetIgnored
		}
	case 276:
		if len(frame) < 20 {
			return trafficPacket{}, packetIgnored
		}
		ethernetType = binary.BigEndian.Uint16(frame[0:2])
		frame = frame[20:]
		switch ethernetType {
		case 0x0800:
			network = 228
		case 0x86dd:
			network = 229
		default:
			return trafficPacket{}, packetIgnored
		}
	case 0, 108:
		if len(frame) < 4 {
			return trafficPacket{}, packetIgnored
		}
		order := encoding.order
		if linkType == 108 {
			order = binary.BigEndian
		}
		family := order.Uint32(frame[:4])
		frame = frame[4:]
		switch family {
		case 2:
			network = 228
		case 24, 28, 30:
			network = 229
		default:
			return trafficPacket{}, packetIgnored
		}
	}
	switch network {
	case 228:
		return inspectIPv4(frame)
	case 229:
		return inspectIPv6(frame)
	default:
		return inspectRawIP(frame)
	}
}

func inspectRawIP(frame []byte) (trafficPacket, trafficPacketStatus) {
	if len(frame) == 0 {
		return trafficPacket{}, packetIgnored
	}
	switch frame[0] >> 4 {
	case 4:
		return inspectIPv4(frame)
	case 6:
		return inspectIPv6(frame)
	default:
		return trafficPacket{}, packetIgnored
	}
}

func inspectIPv4(frame []byte) (trafficPacket, trafficPacketStatus) {
	if len(frame) < 20 || frame[0]>>4 != 4 {
		return trafficPacket{}, packetIgnored
	}
	headerLength := int(frame[0]&0x0f) * 4
	if headerLength < 20 || headerLength > len(frame) {
		return trafficPacket{}, packetIgnored
	}
	totalLength := int(binary.BigEndian.Uint16(frame[2:4]))
	if totalLength < headerLength || totalLength > len(frame) {
		return trafficPacket{}, packetIgnored
	}
	flagsAndFragment := binary.BigEndian.Uint16(frame[6:8])
	if flagsAndFragment&0x3fff != 0 {
		return trafficPacket{}, packetFragment
	}
	protocol := frame[9]
	if protocol != 6 && protocol != 17 {
		return trafficPacket{}, packetIgnored
	}
	key := trafficFlowKey{
		transport:   protocol,
		source:      netip.AddrFrom4([4]byte{frame[12], frame[13], frame[14], frame[15]}),
		destination: netip.AddrFrom4([4]byte{frame[16], frame[17], frame[18], frame[19]}),
	}
	return inspectTransport(key, frame[headerLength:totalLength])
}

func inspectIPv6(frame []byte) (trafficPacket, trafficPacketStatus) {
	if len(frame) < 40 || frame[0]>>4 != 6 {
		return trafficPacket{}, packetIgnored
	}
	payloadLength := int(binary.BigEndian.Uint16(frame[4:6]))
	if payloadLength == 0 || 40+payloadLength > len(frame) {
		return trafficPacket{}, packetIgnored
	}
	var sourceBytes, destinationBytes [16]byte
	copy(sourceBytes[:], frame[8:24])
	copy(destinationBytes[:], frame[24:40])
	key := trafficFlowKey{
		transport:   frame[6],
		source:      netip.AddrFrom16(sourceBytes),
		destination: netip.AddrFrom16(destinationBytes),
	}
	end := 40 + payloadLength
	offset := 40
	next := frame[6]
	for hops := 0; hops < 8; hops++ {
		switch next {
		case 6, 17:
			key.transport = next
			return inspectTransport(key, frame[offset:end])
		case 44:
			return trafficPacket{}, packetFragment
		case 0, 43, 60:
			if offset+2 > end {
				return trafficPacket{}, packetIgnored
			}
			length := (int(frame[offset+1]) + 1) * 8
			if length < 8 || offset+length > end {
				return trafficPacket{}, packetIgnored
			}
			next = frame[offset]
			offset += length
		case 51:
			if offset+2 > end {
				return trafficPacket{}, packetIgnored
			}
			length := (int(frame[offset+1]) + 2) * 4
			if length < 8 || offset+length > end {
				return trafficPacket{}, packetIgnored
			}
			next = frame[offset]
			offset += length
		default:
			return trafficPacket{}, packetIgnored
		}
	}
	return trafficPacket{}, packetIgnored
}

func inspectTransport(key trafficFlowKey, segment []byte) (trafficPacket, trafficPacketStatus) {
	switch key.transport {
	case 6:
		if len(segment) < 20 {
			return trafficPacket{}, packetIgnored
		}
		headerLength := int(segment[12]>>4) * 4
		if headerLength < 20 || headerLength > len(segment) {
			return trafficPacket{}, packetIgnored
		}
		key.sourcePort = binary.BigEndian.Uint16(segment[0:2])
		key.destPort = binary.BigEndian.Uint16(segment[2:4])
		return trafficPacket{key: key, payloadLength: uint64(len(segment) - headerLength)}, packetAnalyzed
	case 17:
		if len(segment) < 8 {
			return trafficPacket{}, packetIgnored
		}
		length := int(binary.BigEndian.Uint16(segment[4:6]))
		if length < 8 || length > len(segment) {
			return trafficPacket{}, packetIgnored
		}
		key.sourcePort = binary.BigEndian.Uint16(segment[0:2])
		key.destPort = binary.BigEndian.Uint16(segment[2:4])
		return trafficPacket{key: key, payloadLength: uint64(length - 8)}, packetAnalyzed
	default:
		return trafficPacket{}, packetIgnored
	}
}

func (a *trafficFlowAccumulator) add(packet trafficPacket) {
	a.packets++
	a.wireBytes += packet.wireLength
	a.payloadBytes += packet.payloadLength
	a.wireLengths = append(a.wireLengths, packet.wireLength)
	a.payloadLengths = append(a.payloadLengths, packet.payloadLength)
	if a.samples != nil {
		a.samples.wireLength.add(packet.wireLength)
		a.samples.payloadLength.add(packet.payloadLength)
	}
	if a.packets > 1 {
		if packet.timestampNS >= a.lastTimestamp {
			gap := packet.timestampNS - a.lastTimestamp
			a.gaps = append(a.gaps, gap)
			if a.samples != nil {
				a.samples.interPacketGaps.add(gap)
			}
		} else {
			a.outOfOrder++
		}
	}
	if a.packets == 1 || packet.timestampNS > a.lastTimestamp {
		a.lastTimestamp = packet.timestampNS
	}
}

func (a *trafficFlowAccumulator) report() TrafficFlowReport {
	transport := "tcp"
	if a.key.transport == 17 {
		transport = "udp"
	}
	return TrafficFlowReport{
		Transport:       transport,
		Source:          a.key.source.String(),
		Destination:     a.key.destination.String(),
		SourcePort:      a.key.sourcePort,
		DestinationPort: a.key.destPort,
		Packets:         a.packets,
		WireBytes:       a.wireBytes,
		PayloadBytes:    a.payloadBytes,
		WireLength:      trafficDistribution(a.wireLengths),
		PayloadLength:   trafficDistribution(a.payloadLengths),
		InterPacketGaps: trafficDistribution(a.gaps),
		OutOfOrder:      a.outOfOrder,
	}
}

func trafficDistribution(samples []uint64) TrafficDistribution {
	if len(samples) == 0 {
		return TrafficDistribution{}
	}
	sort.Slice(samples, func(i, j int) bool { return samples[i] < samples[j] })
	var sum uint64
	for _, sample := range samples {
		sum += sample
	}
	count := uint64(len(samples))
	return TrafficDistribution{
		Samples: count,
		Min:     samples[0],
		Max:     samples[len(samples)-1],
		Mean:    float64(sum) / float64(count),
		P50:     trafficPercentile(samples, 50),
		P90:     trafficPercentile(samples, 90),
		P99:     trafficPercentile(samples, 99),
	}
}

func trafficPercentile(sorted []uint64, percent int) uint64 {
	rank := (percent*len(sorted) + 99) / 100
	if rank < 1 {
		rank = 1
	}
	return sorted[rank-1]
}
