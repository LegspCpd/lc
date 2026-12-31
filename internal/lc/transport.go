package lc

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
	"unicode"

	utls "github.com/refraction-networking/utls"
)

// Transport modes. All of them still carry LC-1 inside a mutually
// authenticated, encrypted stream. They differ only in how that stream is
// framed on the wire.
const (
	TransportHTTPS       = "https"
	TransportGRPC        = "grpc"
	TransportWS          = "ws"
	TransportHTTPUpgrade = "httpupgrade"
	TransportQUIC        = "quic"
)

// QUICALPN names the application protocol carried by an lc QUIC connection.
// It is deliberately distinct from h3 so generic HTTP/3 clients never reach
// the LC-1 handshake. QUIC uses Go's TLS stack and a pinned server certificate;
// the inner LC-1 handshake separately authenticates the client and server.
const QUICALPN = "lc-quic-v1"

// Experimental outer UDP packet envelopes for QUIC. "salamander" keeps the
// original lc AEAD envelope for compatibility. "salamander-native" selects
// the upstream Salamander XOR construction for packet-level compatibility
// with tools that implement it; neither value makes LC-1 a Hysteria peer.
const (
	QUICPacketObfuscationNone             = "none"
	QUICPacketObfuscationSalamander       = "salamander"
	QUICPacketObfuscationNativeSalamander = "salamander-native"
	MinQUICPacketPasswordBytes            = 16
	MaxQUICPacketPasswordBytes            = 128
	MinQUICNativeSalamanderPSKBytes       = 4
	MaxQUICNativeSalamanderPSKBytes       = 1024
)

// Traffic-shaping bounds. Zero disables each feature. Extra padding is drawn
// from 0..PaddingBlocks in whole 256-byte buckets, subject to record headroom.
const (
	MaxPaddingBlocks = 64
	MinIdleCoverMS   = 100
	MaxIdleCoverMS   = 60000
	MaxJitterMS      = 500
	// MaxQUICDatagramJitterMS bounds the optional, sender-local pre-send
	// delay for each native QUIC datagram message. Zero keeps it disabled.
	MaxQUICDatagramJitterMS = 500
	MaxChaffBurst           = 16
	MaxOpeningPad           = 8
	MaxCoverPayload         = 2048
)

// Traffic profiles. "legacy" (and the empty value written by releases before
// v2.10) preserves the old opt-in shaping fields exactly. A new profile is a
// coordinated pair setting: both ends must run a release that recognizes
// FrameChaff. It is not negotiated on the wire with legacy peers.
const (
	TrafficLegacy  = "legacy"
	TrafficBrowser = "browser"
)

// Fingerprints select the offered TLS ClientHello. "golang" uses the standard
// library; all other values use uTLS presets. They are client-side personas,
// not attestations of a real browser.
const (
	FingerprintGo      = "golang"
	FingerprintChrome  = "chrome"
	FingerprintFirefox = "firefox"
	FingerprintSafari  = "safari"
	FingerprintEdge    = "edge"
	FingerprintIOS     = "ios"
)

// TransportConfig controls the outer carrier, TLS fingerprint, and optional
// LC-1 traffic shaping. It is embedded in both server.json and client.json.
// Empty fields mean the legacy HTTPS/HTTP2 carrier with the Go TLS stack, the
// configured path, and no extra padding or chaff.
type TransportConfig struct {
	Mode        string `json:"mode,omitempty"`
	Path        string `json:"path,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	// TLSHybridPQ requires the Go standard TLS stack and restricts new outer
	// TLS 1.3 handshakes to the hybrid X25519MLKEM768 key exchange. It does
	// not make authentication or the inner LC-1 handshake post-quantum.
	TLSHybridPQ bool `json:"lc_tls_hybrid_pq,omitempty"`
	// InnerHybridPQ replaces the classic LC-1 inner handshake with an opt-in,
	// non-negotiated combination of ephemeral X25519 and ML-KEM-768. Both ends
	// must enable it. Authentication remains Ed25519; the outer TLS key
	// exchange is controlled independently by TLSHybridPQ.
	InnerHybridPQ   bool   `json:"lc_inner_hybrid_pq,omitempty"`
	TrafficProfile  string `json:"lc_traffic_profile,omitempty"`
	JitterMS        int    `json:"lc_jitter_ms,omitempty"`
	ChaffBurst      int    `json:"lc_chaff_burst,omitempty"`
	OpeningPadCount int    `json:"lc_opening_padding,omitempty"`
	// PaddingBlocks adds 0..N random extra 256-byte zero blocks to each record.
	PaddingBlocks int `json:"padding_blocks"`
	// IdleCoverMS enables authenticated dummy frames after an idle period.
	// Non-zero values must be between MinIdleCoverMS and MaxIdleCoverMS.
	IdleCoverMS int `json:"idle_cover_ms"`
	// QUICPacketObfuscation selects the experimental outer UDP envelope for a
	// QUIC carrier. Empty or "none" keeps ordinary QUIC packets.
	QUICPacketObfuscation string `json:"lc_quic_packet_obfuscation,omitempty"`
	// QUICPacketPassword is a pre-shared packet-envelope secret, never a
	// replacement for TLS or LC-1 authentication. Leading/trailing whitespace
	// is trimmed. It is intentionally included in authenticated panel bundles.
	QUICPacketPassword string `json:"lc_quic_packet_password,omitempty"`
	// QUICDatagrams opts SOCKS5 UDP associations into RFC 9221 native QUIC
	// datagrams. Both peers must enable it; default false preserves the
	// reliable LC-1 UDP stream. It is available only on the QUIC carrier.
	QUICDatagrams bool `json:"lc_quic_datagrams,omitempty"`
	// QUICDatagramFragmentSize opt-ins application-layer fragmentation of
	// native QUIC UDP datagrams larger than this many bytes. Zero keeps the
	// default unfragmented RFC 9221 behaviour. Both peers must enable it, and
	// it requires QUICDatagrams on the QUIC carrier.
	QUICDatagramFragmentSize int `json:"lc_quic_datagram_fragment_size,omitempty"`
	// QUICDatagramFragmentRedundancy is the number of extra copies sent for
	// each LC1F fragment. Zero preserves one copy per fragment. Values 1..2
	// require fragmentation and trade extra unreliable traffic for tolerance
	// of isolated datagram loss. There is no acknowledgement or retransmission.
	QUICDatagramFragmentRedundancy int `json:"lc_quic_datagram_fragment_redundancy,omitempty"`
	// QUICDatagramFEC adds one experimental LC1E XOR parity frame per
	// fragmented native datagram. Together with all but one LC1F data frame
	// it reconstructs one missing data frame within the reassembly window.
	// It requires LC1F fragmentation; zero/false preserves the old sender
	// format. This is single-erasure FEC, not retransmission or a general
	// packet-loss guarantee.
	QUICDatagramFEC bool `json:"lc_quic_datagram_fec,omitempty"`
	// QUICDatagramPadding opt-ins an LC1P envelope that zero-pads every native
	// datagram to exactly QUICDatagramFragmentSize bytes. It is deterministic
	// length padding inside QUIC protection, not encryption or timing cover.
	// A receiver must enable it to accept LC1P; enabled receivers still accept
	// plain LC1D/LC1F from senders that have not opted in.
	QUICDatagramPadding bool `json:"lc_quic_datagram_padding,omitempty"`
	// QUICDatagramJitterMS delays each outbound native QUIC datagram message
	// by an independently sampled duration in [0, value] milliseconds before
	// its first fragment or copy is sent. Zero disables this sender-local
	// timing shaping. It is not negotiated and does not alter the wire format.
	QUICDatagramJitterMS int `json:"lc_quic_datagram_jitter_ms,omitempty"`
}

// NormalizeTransport canonicalizes aliases and fills defaults. legacyPath is
// the existing stream_path (or URL path) used when Path is omitted.
func NormalizeTransport(in TransportConfig, legacyPath string) (TransportConfig, error) {
	out := TransportConfig{
		Mode:                           strings.ToLower(strings.TrimSpace(in.Mode)),
		Path:                           strings.TrimSpace(in.Path),
		Fingerprint:                    strings.ToLower(strings.TrimSpace(in.Fingerprint)),
		TLSHybridPQ:                    in.TLSHybridPQ,
		InnerHybridPQ:                  in.InnerHybridPQ,
		TrafficProfile:                 strings.ToLower(strings.TrimSpace(in.TrafficProfile)),
		PaddingBlocks:                  in.PaddingBlocks,
		IdleCoverMS:                    in.IdleCoverMS,
		JitterMS:                       in.JitterMS,
		ChaffBurst:                     in.ChaffBurst,
		OpeningPadCount:                in.OpeningPadCount,
		QUICPacketObfuscation:          strings.ToLower(strings.TrimSpace(in.QUICPacketObfuscation)),
		QUICPacketPassword:             strings.TrimSpace(in.QUICPacketPassword),
		QUICDatagrams:                  in.QUICDatagrams,
		QUICDatagramFragmentSize:       in.QUICDatagramFragmentSize,
		QUICDatagramFragmentRedundancy: in.QUICDatagramFragmentRedundancy,
		QUICDatagramFEC:                in.QUICDatagramFEC,
		QUICDatagramPadding:            in.QUICDatagramPadding,
		QUICDatagramJitterMS:           in.QUICDatagramJitterMS,
	}
	switch out.Mode {
	case "", "https", "h2", "http2":
		out.Mode = TransportHTTPS
	case "grpc":
		out.Mode = TransportGRPC
	case "ws", "websocket":
		out.Mode = TransportWS
	case "httpupgrade", "http-upgrade":
		out.Mode = TransportHTTPUpgrade
	case "quic":
		out.Mode = TransportQUIC
	default:
		return TransportConfig{}, fmt.Errorf("lc: unsupported transport mode %q", in.Mode)
	}
	switch out.Fingerprint {
	case "", "go", "golang":
		out.Fingerprint = FingerprintGo
	case "chrome", "firefox", "safari", "edge", "ios":
	default:
		return TransportConfig{}, fmt.Errorf("lc: unsupported TLS fingerprint %q", in.Fingerprint)
	}
	if out.Mode == TransportQUIC && out.Fingerprint != FingerprintGo {
		return TransportConfig{}, errors.New("lc: QUIC transport requires the golang TLS stack; browser uTLS fingerprints are only available to TCP carriers")
	}
	if out.TLSHybridPQ && out.Fingerprint != FingerprintGo {
		return TransportConfig{}, errors.New("lc: lc_tls_hybrid_pq requires the golang TLS fingerprint; browser uTLS profiles do not enforce this key-exchange policy")
	}
	switch out.QUICPacketObfuscation {
	case "", QUICPacketObfuscationNone:
		out.QUICPacketObfuscation = ""
	case QUICPacketObfuscationSalamander, QUICPacketObfuscationNativeSalamander:
	default:
		return TransportConfig{}, fmt.Errorf("lc: unsupported lc_quic_packet_obfuscation %q", in.QUICPacketObfuscation)
	}
	if out.QUICPacketObfuscation != "" && out.Mode != TransportQUIC {
		return TransportConfig{}, errors.New("lc: lc_quic_packet_obfuscation requires the QUIC carrier")
	}
	if out.QUICPacketObfuscation == "" && out.QUICPacketPassword != "" {
		return TransportConfig{}, errors.New("lc: lc_quic_packet_password requires an enabled QUIC packet envelope")
	}
	if out.QUICPacketObfuscation == QUICPacketObfuscationSalamander {
		if size := len(out.QUICPacketPassword); size < MinQUICPacketPasswordBytes || size > MaxQUICPacketPasswordBytes {
			return TransportConfig{}, fmt.Errorf("lc: QUIC packet password must be %d-%d bytes after trimming whitespace", MinQUICPacketPasswordBytes, MaxQUICPacketPasswordBytes)
		}
	}
	if out.QUICPacketObfuscation == QUICPacketObfuscationNativeSalamander {
		if size := len(out.QUICPacketPassword); size < MinQUICNativeSalamanderPSKBytes || size > MaxQUICNativeSalamanderPSKBytes {
			return TransportConfig{}, fmt.Errorf("lc: native Salamander PSK must be %d-%d bytes after trimming whitespace", MinQUICNativeSalamanderPSKBytes, MaxQUICNativeSalamanderPSKBytes)
		}
	}
	if out.QUICDatagrams && out.Mode != TransportQUIC {
		return TransportConfig{}, errors.New("lc: lc_quic_datagrams requires the QUIC carrier")
	}
	if out.QUICDatagramFragmentSize != 0 {
		if !out.QUICDatagrams || out.Mode != TransportQUIC {
			return TransportConfig{}, errors.New("lc: lc_quic_datagram_fragment_size requires lc_quic_datagrams on the QUIC carrier")
		}
		if out.QUICDatagramFragmentSize < MinQUICDatagramFragmentSize || out.QUICDatagramFragmentSize > MaxQUICDatagramFragmentSize {
			return TransportConfig{}, fmt.Errorf("lc: lc_quic_datagram_fragment_size must be %d-%d bytes", MinQUICDatagramFragmentSize, MaxQUICDatagramFragmentSize)
		}
	}
	if out.QUICDatagramFragmentRedundancy != 0 {
		if !out.QUICDatagrams || out.Mode != TransportQUIC || out.QUICDatagramFragmentSize == 0 {
			return TransportConfig{}, errors.New("lc: lc_quic_datagram_fragment_redundancy requires enabled LC1F fragmentation on the QUIC carrier")
		}
		if out.QUICDatagramFragmentRedundancy < 1 || out.QUICDatagramFragmentRedundancy > MaxQUICDatagramFragmentRedundancy {
			return TransportConfig{}, fmt.Errorf("lc: lc_quic_datagram_fragment_redundancy must be 1-%d extra copies per fragment", MaxQUICDatagramFragmentRedundancy)
		}
	}
	if out.QUICDatagramFEC {
		if !out.QUICDatagrams || out.Mode != TransportQUIC || out.QUICDatagramFragmentSize == 0 {
			return TransportConfig{}, errors.New("lc: lc_quic_datagram_fec requires enabled LC1F fragmentation on the QUIC carrier")
		}
	}
	if out.QUICDatagramPadding {
		if !out.QUICDatagrams || out.Mode != TransportQUIC || out.QUICDatagramFragmentSize == 0 {
			return TransportConfig{}, errors.New("lc: lc_quic_datagram_padding requires enabled LC1F fragmentation on the QUIC carrier")
		}
		if out.QUICDatagramFragmentSize < MinQUICDatagramPaddingSize {
			return TransportConfig{}, fmt.Errorf("lc: lc_quic_datagram_fragment_size must be %d-%d bytes when lc_quic_datagram_padding is enabled", MinQUICDatagramPaddingSize, MaxQUICDatagramFragmentSize)
		}
	}
	if out.QUICDatagramJitterMS < 0 || out.QUICDatagramJitterMS > MaxQUICDatagramJitterMS {
		return TransportConfig{}, fmt.Errorf("lc: lc_quic_datagram_jitter_ms must be between 0 and %d", MaxQUICDatagramJitterMS)
	}
	if out.QUICDatagramJitterMS != 0 && (!out.QUICDatagrams || out.Mode != TransportQUIC) {
		return TransportConfig{}, errors.New("lc: lc_quic_datagram_jitter_ms requires lc_quic_datagrams on the QUIC carrier")
	}
	if out.Path == "" {
		out.Path = legacyPath
	}
	if out.Path == "" {
		out.Path = StreamPath
	}
	if len(out.Path) > 1024 || !strings.HasPrefix(out.Path, "/") || strings.ContainsAny(out.Path, "?#\\") {
		return TransportConfig{}, errors.New("lc: transport path must start with / and contain no query, fragment, or backslash")
	}
	for _, r := range out.Path {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return TransportConfig{}, errors.New("lc: transport path contains whitespace or a control character")
		}
	}
	switch out.TrafficProfile {
	case "", TrafficLegacy:
		// Keep the canonical legacy spelling empty. Older panel tests compare
		// normalized configs structurally, and the persisted shape must remain
		// stable across non-browser carriers. An explicit legacy input becomes
		// empty too; both have exactly the same opt-in behavior.
		out.TrafficProfile = ""
		if out.JitterMS != 0 || out.ChaffBurst != 0 || out.OpeningPadCount != 0 {
			return TransportConfig{}, errors.New("lc: jitter, chaff bursts and opening padding require lc_traffic_profile=browser; legacy preserves the opt-in wire format")
		}
	case TrafficBrowser:
		// A fresh browser profile enables every shaping mechanism. This is a
		// heuristic profile, not a claim of capture-fitted browser traffic.
		if out.PaddingBlocks == 0 {
			out.PaddingBlocks = 12
		}
		if out.IdleCoverMS == 0 {
			out.IdleCoverMS = 1800
		}
		if out.JitterMS == 0 {
			out.JitterMS = 4
		}
		if out.ChaffBurst == 0 {
			out.ChaffBurst = 3
		}
		if out.OpeningPadCount == 0 {
			out.OpeningPadCount = 3
		}
	default:
		return TransportConfig{}, fmt.Errorf("lc: unsupported lc_traffic_profile %q", in.TrafficProfile)
	}
	if out.PaddingBlocks < 0 || out.PaddingBlocks > MaxPaddingBlocks {
		return TransportConfig{}, fmt.Errorf("lc: padding_blocks must be between 0 and %d", MaxPaddingBlocks)
	}
	if out.IdleCoverMS != 0 && (out.IdleCoverMS < MinIdleCoverMS || out.IdleCoverMS > MaxIdleCoverMS) {
		return TransportConfig{}, fmt.Errorf("lc: idle_cover_ms must be 0 or between %d and %d", MinIdleCoverMS, MaxIdleCoverMS)
	}
	if out.JitterMS < 0 || out.JitterMS > MaxJitterMS {
		return TransportConfig{}, fmt.Errorf("lc: lc_jitter_ms must be between 0 and %d", MaxJitterMS)
	}
	if out.ChaffBurst < 0 || out.ChaffBurst > MaxChaffBurst {
		return TransportConfig{}, fmt.Errorf("lc: lc_chaff_burst must be between 0 and %d", MaxChaffBurst)
	}
	if out.OpeningPadCount < 0 || out.OpeningPadCount > MaxOpeningPad {
		return TransportConfig{}, fmt.Errorf("lc: lc_opening_padding must be between 0 and %d", MaxOpeningPad)
	}
	return out, nil
}

type fingerprintProfile struct {
	id        utls.ClientHelloID
	userAgent string
}

func profileFor(name string) (fingerprintProfile, error) {
	switch name {
	case FingerprintChrome:
		return fingerprintProfile{utls.HelloChrome_Auto, "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/133.0.0.0 Safari/537.36"}, nil
	case FingerprintFirefox:
		return fingerprintProfile{utls.HelloFirefox_Auto, "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:120.0) Gecko/20100101 Firefox/120.0"}, nil
	case FingerprintSafari:
		return fingerprintProfile{utls.HelloSafari_Auto, "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/16.0 Safari/605.1.15"}, nil
	case FingerprintEdge:
		return fingerprintProfile{utls.HelloEdge_Auto, "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/85.0.4183.121 Safari/537.36 Edg/85.0.564.68"}, nil
	case FingerprintIOS:
		return fingerprintProfile{utls.HelloIOS_Auto, "Mozilla/5.0 (iPhone; CPU iPhone OS 14_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/14.0 Mobile/15E148 Safari/604.1"}, nil
	default:
		return fingerprintProfile{}, fmt.Errorf("lc: unsupported TLS fingerprint %q", name)
	}
}

func browserUserAgent(tc TransportConfig) string {
	if tc.Fingerprint == FingerprintGo {
		return UserAgent
	}
	if p, err := profileFor(tc.Fingerprint); err == nil {
		return p.userAgent
	}
	return UserAgent
}

// dialUTLS opens a TCP connection and performs a preset TLS ClientHello with a
// single forced ALPN protocol. Each connection gets a fresh ClientHelloSpec.
func (c *Client) dialUTLS(ctx context.Context, network, addr string, alpn string) (net.Conn, error) {
	profile, err := profileFor(c.transportCfg.Fingerprint)
	if err != nil {
		return nil, err
	}
	spec, err := utls.UTLSIdToSpec(profile.id)
	if err != nil {
		return nil, fmt.Errorf("lc: build TLS fingerprint: %w", err)
	}
	foundALPN := false
	for _, ext := range spec.Extensions {
		if a, ok := ext.(*utls.ALPNExtension); ok {
			a.AlpnProtocols = []string{alpn}
			foundALPN = true
		}
	}
	if !foundALPN {
		spec.Extensions = append(spec.Extensions, &utls.ALPNExtension{AlpnProtocols: []string{alpn}})
	}
	d := net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	raw, err := d.DialContext(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(10 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = raw.SetDeadline(deadline)
	u := utls.UClient(raw, &utls.Config{
		ServerName: c.cfg.ServerName,
		RootCAs:    c.tlsConfig.RootCAs,
		NextProtos: []string{alpn},
	}, utls.HelloCustom)
	if err = u.ApplyPreset(&spec); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("lc: apply TLS fingerprint: %w", err)
	}
	if err = u.HandshakeContext(ctx); err != nil {
		_ = raw.Close()
		return nil, fmt.Errorf("lc: TLS fingerprint handshake: %w", err)
	}
	_ = raw.SetDeadline(time.Time{})
	state := u.ConnectionState()
	if !state.HandshakeComplete || state.Version != tls.VersionTLS13 || state.NegotiatedProtocol != alpn {
		_ = raw.Close()
		return nil, fmt.Errorf("lc: TLS carrier negotiated version=%x alpn=%q, want TLS 1.3 and %q", state.Version, state.NegotiatedProtocol, alpn)
	}
	return u, nil
}

// dialRawTLS is used by the HTTP/1.1 Upgrade carriers. It always negotiates
// only http/1.1 so the server never tries to interpret the upgrade as HTTP/2.
func (c *Client) dialRawTLS(ctx context.Context) (net.Conn, error) {
	if c.transportCfg.Fingerprint != FingerprintGo {
		return c.dialUTLS(ctx, "tcp", c.endpointURL.Host, "http/1.1")
	}
	cfg := c.tlsConfig.Clone()
	cfg.NextProtos = []string{"http/1.1"}
	d := tls.Dialer{NetDialer: &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}, Config: cfg}
	conn, err := d.DialContext(ctx, "tcp", c.endpointURL.Host)
	if err != nil {
		return nil, err
	}
	tc, ok := conn.(*tls.Conn)
	if !ok {
		_ = conn.Close()
		return nil, errors.New("lc: TLS dialer returned an unexpected connection type")
	}
	state := tc.ConnectionState()
	if !state.HandshakeComplete || state.Version != tls.VersionTLS13 || state.NegotiatedProtocol != "http/1.1" {
		_ = conn.Close()
		return nil, errors.New("lc: raw carrier did not negotiate TLS 1.3 with HTTP/1.1")
	}
	return conn, nil
}
