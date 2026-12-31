package lc

import (
	"fmt"
	"io"
	"net"
)

// WriteTrafficReport renders the human-readable form of an offline metadata
// report. JSON consumers should encode TrafficReport directly instead.
func WriteTrafficReport(w io.Writer, report TrafficReport) error {
	if w == nil {
		return fmt.Errorf("lc traffic: nil report writer")
	}
	capture := report.Capture
	if _, err := fmt.Fprintf(w,
		"LC traffic report (%s; offline classic pcap or pcapng; packet metadata only)\n"+
			"link_type=%d packets=%d analyzed=%d ignored=%d truncated=%d fragments=%d wire_bytes=%d duration_ms=%.3f\n",
		report.Schema, capture.LinkType, capture.Packets, capture.AnalyzedPackets, capture.IgnoredPackets,
		capture.TruncatedPackets, capture.FragmentPackets, capture.WireBytes, float64(capture.DurationNS)/1e6,
	); err != nil {
		return err
	}
	if len(report.Flows) == 0 {
		_, err := fmt.Fprintln(w, "No complete TCP/UDP flows were analyzed. Wire values concern capture records only; this is not an anti-detection verdict.")
		return err
	}
	if _, err := fmt.Fprintln(w, "Unidirectional flows (descending wire bytes; wire/payload sizes in bytes, gaps in milliseconds):"); err != nil {
		return err
	}
	for _, flow := range report.Flows {
		source := net.JoinHostPort(flow.Source, fmt.Sprintf("%d", flow.SourcePort))
		destination := net.JoinHostPort(flow.Destination, fmt.Sprintf("%d", flow.DestinationPort))
		if _, err := fmt.Fprintf(w,
			"%-3s %s -> %s packets=%d wire_bytes=%d payload_bytes=%d wire_p50=%d wire_p99=%d payload_p50=%d payload_p99=%d gap_p50_ms=%.3f gap_p90_ms=%.3f gap_p99_ms=%.3f out_of_order=%d\n",
			flow.Transport, source, destination, flow.Packets, flow.WireBytes, flow.PayloadBytes,
			flow.WireLength.P50, flow.WireLength.P99, flow.PayloadLength.P50, flow.PayloadLength.P99,
			float64(flow.InterPacketGaps.P50)/1e6, float64(flow.InterPacketGaps.P90)/1e6, float64(flow.InterPacketGaps.P99)/1e6,
			flow.OutOfOrder,
		); err != nil {
			return err
		}
	}
	_, err := fmt.Fprintln(w, "Counts and percentiles are descriptive statistics only; they do not establish a security or censorship-resistance property.")
	return err
}
