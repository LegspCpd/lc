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

// Traffic-shaping bounds. Zero disables each feature. Extra padding is drawn
// from 0..PaddingBlocks in whole 256-byte buckets, subject to record headroom.
const (
	MaxPaddingBlocks = 64
	MinIdleCoverMS   = 100
	MaxIdleCoverMS   = 60000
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
	// PaddingBlocks adds 0..N random extra 256-byte zero blocks to each record.
	PaddingBlocks int `json:"padding_blocks"`
	// IdleCoverMS enables authenticated dummy frames after an idle period.
	// Non-zero values must be between MinIdleCoverMS and MaxIdleCoverMS.
	IdleCoverMS int `json:"idle_cover_ms"`
}

// NormalizeTransport canonicalizes aliases and fills defaults. legacyPath is
// the existing stream_path (or URL path) used when Path is omitted.
func NormalizeTransport(in TransportConfig, legacyPath string) (TransportConfig, error) {
	out := TransportConfig{
		Mode:          strings.ToLower(strings.TrimSpace(in.Mode)),
		Path:          strings.TrimSpace(in.Path),
		Fingerprint:   strings.ToLower(strings.TrimSpace(in.Fingerprint)),
		PaddingBlocks: in.PaddingBlocks,
		IdleCoverMS:   in.IdleCoverMS,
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
	if out.PaddingBlocks < 0 || out.PaddingBlocks > MaxPaddingBlocks {
		return TransportConfig{}, fmt.Errorf("lc: padding_blocks must be between 0 and %d", MaxPaddingBlocks)
	}
	if out.IdleCoverMS != 0 && (out.IdleCoverMS < MinIdleCoverMS || out.IdleCoverMS > MaxIdleCoverMS) {
		return TransportConfig{}, fmt.Errorf("lc: idle_cover_ms must be 0 or between %d and %d", MinIdleCoverMS, MaxIdleCoverMS)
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
