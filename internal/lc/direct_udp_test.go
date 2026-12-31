package lc

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClientConfigDirectUDPJSONAndValidation(t *testing.T) {
	raw, err := json.Marshal(ClientConfig{DirectUDPTargets: []string{"127.0.0.1:5353"}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"lc_direct_udp_targets":["127.0.0.1:5353"]`)) {
		t.Fatalf("unexpected config JSON: %s", raw)
	}
	var decoded ClientConfig
	if err := decodeStrict(raw, &decoded); err != nil {
		t.Fatalf("decode UDP direct rules: %v", err)
	}
	if len(decoded.DirectUDPTargets) != 1 || decoded.DirectUDPTargets[0] != "127.0.0.1:5353" {
		t.Fatalf("decoded UDP rules = %#v", decoded.DirectUDPTargets)
	}
	// A TCP allowlist neither enables UDP bypass nor gets copied to UDP.
	var legacy ClientConfig
	if err := decodeStrict([]byte(`{"listen":"127.0.0.1:1080","lc_direct_targets":["example.com:443"]}`), &legacy); err != nil {
		t.Fatalf("legacy-shaped config: %v", err)
	}
	if len(legacy.DirectUDPTargets) != 0 || len(legacy.DirectTargets) != 1 {
		t.Fatalf("TCP rules leaked into UDP allowlist: %+v", legacy)
	}
}

func TestNewClientRejectsInvalidDirectUDPRules(t *testing.T) {
	dir := t.TempDir()
	if _, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0"); err != nil {
		t.Fatalf("InitState: %v", err)
	}
	cfg, err := LoadClientConfig(filepath.Join(dir, "client.json"))
	if err != nil {
		t.Fatalf("LoadClientConfig: %v", err)
	}
	cfg.DirectUDPTargets = []string{"example.com:not-a-port"}
	client, err := NewClient(cfg)
	if err == nil {
		_ = client.Close()
		t.Fatal("invalid UDP direct rule was accepted by NewClient")
	}
	if !strings.Contains(err.Error(), "lc_direct_udp_targets[0]") {
		t.Fatalf("error does not identify the UDP field: %v", err)
	}
}

// startDirectUDPIntegrationClient is the regular TLS/HTTP2 relay fixture with
// an explicit UDP allowlist, used to verify direct and relay traffic can share
// one SOCKS5 UDP association without pre-opening a relay session.
func startDirectUDPIntegrationClient(t *testing.T, rules []string) (*Client, string) {
	t.Helper()
	dir := t.TempDir()
	if _, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0"); err != nil {
		t.Fatalf("InitState: %v", err)
	}
	sc, err := LoadServerConfig(filepath.Join(dir, "server.json"))
	if err != nil {
		t.Fatalf("LoadServerConfig: %v", err)
	}
	relay, err := NewServer(sc)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewUnstartedServer(relay.Handler())
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	cc, err := LoadClientConfig(filepath.Join(dir, "client.json"))
	if err != nil {
		t.Fatalf("LoadClientConfig: %v", err)
	}
	cc.ServerURL = ts.URL + StreamPath
	cc.ServerName = "example.com"
	cc.CAFile = filepath.Join(dir, "test-ca.pem")
	cc.DirectUDPTargets = rules
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw})
	if err := os.WriteFile(cc.CAFile, certPEM, 0o600); err != nil {
		t.Fatalf("write test CA: %v", err)
	}
	client, err := NewClient(cc)
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	proxyListener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("SOCKS listener: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = client.Serve(ctx, proxyListener) }()
	return client, proxyListener.Addr().String()
}

func openTestUDPAssociation(t *testing.T, proxyAddr string) (net.Conn, *net.UDPConn, *net.UDPAddr) {
	t.Helper()
	control, err := dialSOCKSGreeting(proxyAddr, 10*time.Second)
	if err != nil {
		t.Fatalf("SOCKS greeting: %v", err)
	}
	t.Cleanup(func() { _ = control.Close() })
	if _, err := control.Write([]byte{5, 3, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatalf("UDP ASSOCIATE request: %v", err)
	}
	bindText, err := readSOCKSReply(control)
	if err != nil {
		t.Fatalf("UDP ASSOCIATE reply: %v", err)
	}
	bindAddr, err := net.ResolveUDPAddr("udp", bindText)
	if err != nil {
		t.Fatalf("resolve UDP relay address %q: %v", bindText, err)
	}
	if err := control.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	clientUDP, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.ParseIP("127.0.0.1"), Port: 0})
	if err != nil {
		t.Fatalf("client UDP socket: %v", err)
	}
	t.Cleanup(func() { _ = clientUDP.Close() })
	return control, clientUDP, bindAddr
}

func exchangeSOCKS5UDP(t *testing.T, socket *net.UDPConn, relay *net.UDPAddr, target string, payload []byte, timeout time.Duration) (string, []byte) {
	t.Helper()
	header, err := encodeTarget(target)
	if err != nil {
		t.Fatalf("encode UDP target %q: %v", target, err)
	}
	packet := append([]byte{0, 0, 0}, header...)
	packet = append(packet, payload...)
	if _, err := socket.WriteToUDP(packet, relay); err != nil {
		t.Fatalf("send UDP datagram to %s: %v", target, err)
	}
	if err := socket.SetReadDeadline(time.Now().Add(timeout)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 65535)
	n, src, err := socket.ReadFromUDP(buf)
	if err != nil {
		t.Fatalf("receive UDP reply from %s: %v", target, err)
	}
	if src.Port != relay.Port || !src.IP.Equal(relay.IP) {
		t.Fatalf("reply came from %s, want local relay %s", src, relay)
	}
	if n < 4 || buf[0] != 0 || buf[1] != 0 || buf[2] != 0 {
		t.Fatalf("reply from %s has invalid SOCKS UDP header", target)
	}
	source, used, err := decodeTarget(buf[3:n])
	if err != nil {
		t.Fatalf("decode reply source from %s: %v", target, err)
	}
	return source, append([]byte(nil), buf[3+used:n]...)
}

func TestSOCKS5DirectUDPBypassesRelayAndFallsBackPerDatagram(t *testing.T) {
	directEcho := startUDPEcho(t)
	relayEcho := startUDPEcho(t)
	directTarget := directEcho.LocalAddr().String()
	relayTarget := relayEcho.LocalAddr().String()
	if directTarget == relayTarget {
		t.Fatal("test fixtures unexpectedly share an address")
	}
	client, proxyAddr := startDirectUDPIntegrationClient(t, []string{directTarget})
	_, socket, relay := openTestUDPAssociation(t, proxyAddr)

	first := []byte("first direct UDP payload")
	source, got := exchangeSOCKS5UDP(t, socket, relay, directTarget, first, 5*time.Second)
	if source != directTarget || !bytes.Equal(got, first) {
		t.Fatalf("direct reply source=%q payload=%q", source, got)
	}
	if sess, ok := client.currentSession(); ok || sess != nil {
		t.Fatal("matched UDP datagram unexpectedly acquired a relay session")
	}
	second := bytes.Repeat([]byte("direct-boundary-"), 80)
	if source, got = exchangeSOCKS5UDP(t, socket, relay, directTarget, second, 5*time.Second); source != directTarget || !bytes.Equal(got, second) {
		t.Fatalf("second direct reply source=%q length=%d", source, len(got))
	}
	if sess, ok := client.currentSession(); ok || sess != nil {
		t.Fatal("second matched UDP datagram unexpectedly acquired a relay session")
	}

	remotePayload := []byte("unmatched UDP uses authenticated relay")
	source, got = exchangeSOCKS5UDP(t, socket, relay, relayTarget, remotePayload, 20*time.Second)
	if source != relayTarget || !bytes.Equal(got, remotePayload) {
		t.Fatalf("relayed reply source=%q payload=%q", source, got)
	}
	if sess, ok := client.currentSession(); !ok || sess == nil {
		t.Fatal("unmatched UDP datagram did not use a relay session")
	}

	// The association can still choose the local route after the fallback has
	// established its reusable relay session.
	after := []byte("direct remains local after fallback")
	source, got = exchangeSOCKS5UDP(t, socket, relay, directTarget, after, 5*time.Second)
	if source != directTarget || !bytes.Equal(got, after) {
		t.Fatalf("post-fallback direct reply source=%q payload=%q", source, got)
	}
}

func TestDirectUDPAssociationClosesWithClient(t *testing.T) {
	echo := startUDPEcho(t)
	target := echo.LocalAddr().String()
	client, proxyAddr := startDirectUDPIntegrationClient(t, []string{target})
	control, socket, relay := openTestUDPAssociation(t, proxyAddr)
	source, got := exchangeSOCKS5UDP(t, socket, relay, target, []byte("before close"), 5*time.Second)
	if source != target || string(got) != "before close" {
		t.Fatalf("direct reply before close: source=%q payload=%q", source, got)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("close client: %v", err)
	}
	if err := control.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var one [1]byte
	if _, err := control.Read(one[:]); err == nil {
		t.Fatal("UDP control connection remained open after client close")
	} else if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		t.Fatal("direct UDP association was not closed promptly by client close")
	}
}
