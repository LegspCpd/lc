package lc

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

// TestQUICRejectsIncompleteInnerHandshake verifies that reaching the QUIC
// listener (and even opening a stream with the right ALPN) is not enough to
// enter the authenticated-session or traffic counters. It also checks that a
// failed inner handshake promptly closes the outer connection instead of
// keeping it registered until the idle timeout.
func TestQUICRejectsIncompleteInnerHandshake(t *testing.T) {
	dir := t.TempDir()
	if _, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0"); err != nil {
		t.Fatalf("InitState: %v", err)
	}
	sc, err := LoadServerConfig(filepath.Join(dir, "server.json"))
	if err != nil {
		t.Fatalf("LoadServerConfig: %v", err)
	}
	sc.Transport = TransportConfig{Mode: TransportQUIC, Path: StreamPath, Fingerprint: FingerprintGo}
	relay, err := NewServer(sc)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewUnstartedServer(relay.Handler())
	ts.StartTLS()
	t.Cleanup(ts.Close)
	server, err := relay.ListenQUIC("127.0.0.1:0", ts.TLS)
	if err != nil {
		t.Fatalf("ListenQUIC: %v", err)
	}
	serveCtx, cancelServe := context.WithCancel(context.Background())
	serveDone := make(chan error, 1)
	go func() { serveDone <- server.Serve(serveCtx) }()
	t.Cleanup(func() {
		cancelServe()
		_ = server.Close()
		<-serveDone
	})
	if server.Addr() == nil {
		t.Fatal("QUIC listener returned no local address")
	}

	roots := x509.NewCertPool()
	roots.AddCert(ts.Certificate())
	clientTLS, err := quicClientTLSConfig(&tls.Config{
		RootCAs: roots, ServerName: "example.com", MinVersion: tls.VersionTLS13,
	})
	if err != nil {
		t.Fatalf("quicClientTLSConfig: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, err := quic.DialAddr(ctx, server.Addr().String(), clientTLS, clientQUICConfig())
	if err != nil {
		t.Fatalf("dial QUIC: %v", err)
	}
	defer conn.CloseWithError(0, "test finished")
	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		t.Fatalf("open unauthenticated stream: %v", err)
	}
	// Deliberately stop in the middle of ClientHello, then half-close. The
	// outer TLS/ALPN handshake is genuine; only the pinned LC-1 authentication
	// is missing or malformed.
	if _, err := stream.Write([]byte("not an LC-1 ClientHello")); err != nil {
		t.Fatalf("write incomplete handshake: %v", err)
	}
	if err := stream.Close(); err != nil {
		t.Fatalf("close unauthenticated stream: %v", err)
	}
	select {
	case <-conn.Context().Done():
	case <-time.After(5 * time.Second):
		t.Fatal("server left a connection with a failed inner handshake open")
	}
	for _, usage := range relay.TransportUsage() {
		if usage.Mode != TransportQUIC {
			continue
		}
		if usage.Accepted != 0 || usage.Active != 0 {
			t.Fatalf("unauthenticated QUIC traffic was counted: %+v", usage)
		}
	}
}

// TestSOCKS5UDPAssociateOverQUIC sends real SOCKS5 UDP datagrams through the
// LC-1 UDP relay while the outer carrier itself is QUIC over UDP. The small
// and multi-block payloads exercise both fragmentation and reassembly of the
// inner record layer; QUIC's own stream flow control is independent.
func TestSOCKS5UDPAssociateOverQUIC(t *testing.T) {
	proxyAddr, relay := startTransportIntegration(t, TransportQUIC, FingerprintGo)
	echo := startUDPEcho(t)
	control, err := dialSOCKSGreeting(proxyAddr, 10*time.Second)
	if err != nil {
		t.Fatalf("SOCKS greeting: %v", err)
	}
	defer control.Close()
	if _, err := control.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatalf("UDP ASSOCIATE request: %v", err)
	}
	bindText, err := readSOCKSReply(control)
	if err != nil {
		t.Fatalf("UDP ASSOCIATE reply: %v", err)
	}
	bindAddr, err := net.ResolveUDPAddr("udp", bindText)
	if err != nil {
		t.Fatalf("relay UDP address %q: %v", bindText, err)
	}
	if err := control.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	clientUDP, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("client UDP socket: %v", err)
	}
	defer clientUDP.Close()
	target, err := encodeTarget(echo.LocalAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	payloads := [][]byte{
		[]byte("UDP over QUIC small datagram"),
		bytes.Repeat([]byte("lc-quic-udp-boundary-"), 180),
	}
	for i, payload := range payloads {
		packet := make([]byte, 0, 3+len(target)+len(payload))
		packet = append(packet, 0, 0, 0)
		packet = append(packet, target...)
		packet = append(packet, payload...)
		if _, err := clientUDP.WriteToUDP(packet, bindAddr); err != nil {
			t.Fatalf("send datagram %d: %v", i, err)
		}
		if err := clientUDP.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
			t.Fatal(err)
		}
		reply := make([]byte, 65535)
		n, src, err := clientUDP.ReadFromUDP(reply)
		if err != nil {
			t.Fatalf("receive datagram %d: %v", i, err)
		}
		if src.Port != bindAddr.Port || !src.IP.Equal(bindAddr.IP) {
			t.Fatalf("reply came from %s, want SOCKS relay %s", src, bindAddr)
		}
		if n < 4 || reply[0] != 0 || reply[1] != 0 || reply[2] != 0 {
			t.Fatalf("datagram %d has an invalid SOCKS UDP header", i)
		}
		source, used, err := decodeTarget(reply[3:n])
		if err != nil {
			t.Fatalf("datagram %d source address: %v", i, err)
		}
		if source != echo.LocalAddr().String() {
			t.Fatalf("datagram %d source = %q, want %q", i, source, echo.LocalAddr().String())
		}
		if !bytes.Equal(reply[3+used:n], payload) {
			t.Fatalf("datagram %d payload changed in transit", i)
		}
	}
	var accepted uint64
	for _, usage := range relay.TransportUsage() {
		if usage.Mode == TransportQUIC {
			accepted = usage.Accepted
		}
	}
	if accepted != 1 {
		t.Fatalf("QUIC accepted sessions = %d, want 1", accepted)
	}
}
