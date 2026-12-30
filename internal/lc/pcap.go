package lc

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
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

// TrafficCaptureStats describes classic-pcap records, including records that
// could not be analyzed. WireBytes is the sum of original on-wire lengths.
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

// TrafficReport is an offline, content-free summary of a classic pcap file.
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

// AnalyzePCAPFile reads a classic pcap file without executing or transmitting
// any captured data. Only Ethernet, Linux cooked, BSD loopback and raw-IP
// link types are accepted; IPv4/IPv6 TCP and UDP are summarized.
func AnalyzePCAPFile(path string, options TrafficReportOptions) (TrafficReport, error) {
	if path == "" {
		return TrafficReport{}, errors.New("lc traffic: a pcap file is required")
	}
	file, err := os.Open(path)
	if err != nil {
		return TrafficReport{}, fmt.Errorf("lc traffic: open capture: %w", err)
	}
	defer file.Close()
	return AnalyzePCAP(file, options)
}

// AnalyzePCAP streams classic pcap records from r. It never follows pointers
// or paths from the capture format and never retains packet payloads. The
// caller remains responsible for closing r. pcapng is rejected explicitly.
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
	var global [24]byte
	if _, err = io.ReadFull(r, global[:]); err != nil {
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
	report := TrafficReport{
		Schema:  TrafficReportSchema,
		Capture: TrafficCaptureStats{LinkType: encoding.order.Uint32(global[20:24])},
	}
	if !supportedPCAPLinkType(report.Capture.LinkType) {
		return TrafficReport{}, fmt.Errorf("lc traffic: unsupported pcap link type %d", report.Capture.LinkType)
	}
	flows := make(map[trafficFlowKey]*trafficFlowAccumulator)
	var record [16]byte
	for {
		_, err = io.ReadFull(r, record[:])
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if errors.Is(err, io.ErrUnexpectedEOF) {
				return TrafficReport{}, fmt.Errorf("lc traffic: truncated record header after %d packets", report.Capture.Packets)
			}
			return TrafficReport{}, fmt.Errorf("lc traffic: read record header: %w", err)
		}
		if report.Capture.Packets >= uint64(packetLimit) {
			return TrafficReport{}, fmt.Errorf("lc traffic: packet limit %d exceeded", packetLimit)
		}
		seconds := encoding.order.Uint32(record[0:4])
		fraction := encoding.order.Uint32(record[4:8])
		timestampNS, err := pcapTimestamp(encoding, seconds, fraction)
		if err != nil {
			return TrafficReport{}, fmt.Errorf("lc traffic: packet %d: %w", report.Capture.Packets+1, err)
		}
		captured := encoding.order.Uint32(record[8:12])
		original := encoding.order.Uint32(record[12:16])
		if captured > original {
			return TrafficReport{}, fmt.Errorf("lc traffic: packet %d captured length exceeds original length", report.Capture.Packets+1)
		}
		if captured > maxPCAPCapturedLength {
			return TrafficReport{}, fmt.Errorf("lc traffic: packet %d captured length %d exceeds safety limit", report.Capture.Packets+1, captured)
		}
		frame := make([]byte, int(captured))
		if _, err = io.ReadFull(r, frame); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return TrafficReport{}, fmt.Errorf("lc traffic: packet %d data is truncated", report.Capture.Packets+1)
			}
			return TrafficReport{}, fmt.Errorf("lc traffic: read packet %d: %w", report.Capture.Packets+1, err)
		}
		capture := &report.Capture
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
			continue
		}
		packet, status := inspectPCAPFrame(frame, report.Capture.LinkType, encoding)
		switch status {
		case packetAnalyzed:
			capture.AnalyzedPackets++
			packet.wireLength = uint64(original)
			packet.timestampNS = timestampNS
			accumulator := flows[packet.key]
			if accumulator == nil {
				if len(flows) >= flowLimit {
					return TrafficReport{}, fmt.Errorf("lc traffic: flow limit %d exceeded", flowLimit)
				}
				accumulator = &trafficFlowAccumulator{key: packet.key, samples: options.samples}
				flows[packet.key] = accumulator
			}
			accumulator.add(packet)
		case packetFragment:
			capture.FragmentPackets++
		default:
			capture.IgnoredPackets++
		}
	}
	if report.Capture.Packets > 0 {
		report.Capture.DurationNS = report.Capture.LastTimestampNS - report.Capture.FirstTimestampNS
	}
	report.Flows = make([]TrafficFlowReport, 0, len(flows))
	for _, accumulator := range flows {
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
	return report, nil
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
	case magic[0] == 0x0a && magic[1] == 0x0d && magic[2] == 0x0d && magic[3] == 0x0a:
		return pcapEncoding{}, errors.New("lc traffic: pcapng is not supported; convert the capture to classic pcap first")
	default:
		return pcapEncoding{}, errors.New("lc traffic: not a classic pcap capture")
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
