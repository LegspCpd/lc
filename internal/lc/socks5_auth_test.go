package lc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func startSOCKS5Negotiation(t *testing.T, auth *socks5Auth) (net.Conn, <-chan bool) {
	t.Helper()
	// A real loopback TCP pair buffers a whole malformed write even when the
	// server rejects an early field without consuming the trailing octets.
	// net.Pipe's synchronous Write would instead race the server's close.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	client, err := net.DialTimeout("tcp4", listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatal(err)
	}
	server, err := listener.(*net.TCPListener).AcceptTCP()
	if err != nil {
		_ = client.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = client.Close()
		_ = server.Close()
	})
	deadline := time.Now().Add(5 * time.Second)
	if err := client.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if err := server.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	result := make(chan bool, 1)
	go func() {
		ok := negotiateSOCKS5(server, auth)
		_ = server.Close()
		result <- ok
	}()
	return client, result
}

func requireNegotiationReply(t *testing.T, conn net.Conn, want ...byte) {
	t.Helper()
	got := make([]byte, len(want))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("read SOCKS5 negotiation reply: %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("SOCKS5 negotiation reply = %x, want %x", got, want)
	}
}

func requireNegotiationResult(t *testing.T, result <-chan bool, want bool) {
	t.Helper()
	select {
	case got := <-result:
		if got != want {
			t.Fatalf("SOCKS5 negotiation accepted = %v, want %v", got, want)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("SOCKS5 negotiation did not finish")
	}
}

func usernamePasswordRequest(username, password []byte) []byte {
	out := []byte{socksAuthVersion, byte(len(username))}
	out = append(out, username...)
	out = append(out, byte(len(password)))
	return append(out, password...)
}

func TestNewSOCKS5AuthValidation(t *testing.T) {
	for _, tc := range []struct {
		name, username, password string
		wantErr                  bool
	}{
		{"both omitted preserves no-auth default", "", "", false},
		{"short ASCII", "alice", "s3cret", false},
		{"multi-byte within byte limit", strings.Repeat("密", 85), strings.Repeat("码", 85), false},
		{"maximum octets", strings.Repeat("u", 255), strings.Repeat("p", 255), false},
		{"username without password", "alice", "", true},
		{"password without username", "", "s3cret", true},
		{"username over octet limit", strings.Repeat("u", 256), "s3cret", true},
		{"password over octet limit", "alice", strings.Repeat("p", 256), true},
		{"multi-byte over byte limit", strings.Repeat("密", 86), "s3cret", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := newSOCKS5Auth(tc.username, tc.password)
			if tc.wantErr {
				if err == nil {
					t.Fatal("invalid credential pair was accepted")
				}
				if tc.password != "" && strings.Contains(err.Error(), tc.password) {
					t.Fatal("validation error leaked password")
				}
				if tc.username != "" && strings.Contains(err.Error(), tc.username) {
					t.Fatal("validation error leaked username")
				}
				return
			}
			if err != nil {
				t.Fatalf("valid pair rejected: %v", err)
			}
			if tc.username == "" {
				if got != nil {
					t.Fatal("default omitted credentials should disable authentication")
				}
				return
			}
			if got == nil || !got.accepts([]byte(tc.username), []byte(tc.password)) {
				t.Fatal("valid credentials were not accepted")
			}
			if got.accepts([]byte(tc.username), []byte(tc.password+"x")) {
				t.Fatal("incorrect password was accepted")
			}
		})
	}
	var disabled *socks5Auth
	if disabled.accepts([]byte{}, []byte{}) {
		t.Fatal("nil credential unexpectedly accepted a login")
	}
}

func TestSOCKS5DefaultKeepsNoAuthCompatibility(t *testing.T) {
	conn, result := startSOCKS5Negotiation(t, nil)
	if _, err := conn.Write([]byte{socksVersion, 2, 0x02, socksMethodNoAuth}); err != nil {
		t.Fatal(err)
	}
	requireNegotiationReply(t, conn, socksVersion, socksMethodNoAuth)
	requireNegotiationResult(t, result, true)

	conn, result = startSOCKS5Negotiation(t, nil)
	if _, err := conn.Write([]byte{socksVersion, 1, socksMethodUsernamePassword}); err != nil {
		t.Fatal(err)
	}
	requireNegotiationReply(t, conn, socksVersion, socksMethodNoAcceptable)
	requireNegotiationResult(t, result, false)
}

func TestSOCKS5RequiredAuthSelectsUsernamePasswordEvenWhenNoAuthOffered(t *testing.T) {
	auth, err := newSOCKS5Auth("alice", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	conn, result := startSOCKS5Negotiation(t, auth)
	if _, err := conn.Write([]byte{socksVersion, 2, socksMethodNoAuth, socksMethodUsernamePassword}); err != nil {
		t.Fatal(err)
	}
	requireNegotiationReply(t, conn, socksVersion, socksMethodUsernamePassword)
	if _, err := conn.Write(usernamePasswordRequest([]byte("alice"), []byte("correct horse battery staple"))); err != nil {
		t.Fatal(err)
	}
	requireNegotiationReply(t, conn, socksAuthVersion, socksAuthSuccess)
	requireNegotiationResult(t, result, true)
}

func TestSOCKS5RequiredAuthRejectsBadOffersAndCredentials(t *testing.T) {
	auth, err := newSOCKS5Auth("alice", "correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		username   string
		password   string
		wantReply  []byte
		wantAccept bool
	}{
		{"wrong password", "alice", "wrong", []byte{socksAuthVersion, socksAuthFailure}, false},
		{"wrong username", "bob", "correct horse battery staple", []byte{socksAuthVersion, socksAuthFailure}, false},
		{"wrong both", "mallory", "hunter2", []byte{socksAuthVersion, socksAuthFailure}, false},
		{"username with correct prefix and suffix", "alicex", "correct horse battery staple", []byte{socksAuthVersion, socksAuthFailure}, false},
		{"exact match", "alice", "correct horse battery staple", []byte{socksAuthVersion, socksAuthSuccess}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, result := startSOCKS5Negotiation(t, auth)
			if _, err := conn.Write([]byte{socksVersion, 1, socksMethodUsernamePassword}); err != nil {
				t.Fatal(err)
			}
			requireNegotiationReply(t, conn, socksVersion, socksMethodUsernamePassword)
			if _, err := conn.Write(usernamePasswordRequest([]byte(tc.username), []byte(tc.password))); err != nil {
				t.Fatal(err)
			}
			requireNegotiationReply(t, conn, tc.wantReply...)
			requireNegotiationResult(t, result, tc.wantAccept)
		})
	}

	t.Run("no acceptable method", func(t *testing.T) {
		conn, result := startSOCKS5Negotiation(t, auth)
		if _, err := conn.Write([]byte{socksVersion, 1, socksMethodNoAuth}); err != nil {
			t.Fatal(err)
		}
		requireNegotiationReply(t, conn, socksVersion, socksMethodNoAcceptable)
		requireNegotiationResult(t, result, false)
	})
}

func TestSOCKS5RequiredAuthRejectsMalformedRequest(t *testing.T) {
	auth, err := newSOCKS5Auth("alice", "secret")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		bytes []byte
		reply bool
	}{
		{"unsupported subnegotiation version", []byte{0x02, 1, 'a', 1, 'b'}, true},
		{"zero username length", []byte{socksAuthVersion, 0}, true},
		{"zero password length", []byte{socksAuthVersion, 1, 'a', 0}, true},
		{"truncated before password length", []byte{socksAuthVersion, 1, 'a'}, false},
		{"truncated password", []byte{socksAuthVersion, 1, 'a', 2, 'x'}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, result := startSOCKS5Negotiation(t, auth)
			if _, err := conn.Write([]byte{socksVersion, 1, socksMethodUsernamePassword}); err != nil {
				t.Fatal(err)
			}
			requireNegotiationReply(t, conn, socksVersion, socksMethodUsernamePassword)
			if tc.reply {
				// The server may reject an early field and close without
				// reading trailing bytes; the reply/result are the contract.
				_, _ = conn.Write(tc.bytes)
				requireNegotiationReply(t, conn, socksAuthVersion, socksAuthFailure)
			} else {
				if _, err := conn.Write(tc.bytes); err != nil {
					t.Fatal(err)
				}
				// Closing our end lets the server observe EOF instead of waiting.
				if err := conn.Close(); err != nil {
					t.Fatal(err)
				}
			}
			requireNegotiationResult(t, result, false)
		})
	}
}

func TestSOCKS5AuthAcceptsMaximumLengthOctets(t *testing.T) {
	username := strings.Repeat("u", 255)
	password := strings.Repeat("p", 255)
	auth, err := newSOCKS5Auth(username, password)
	if err != nil {
		t.Fatal(err)
	}
	conn, result := startSOCKS5Negotiation(t, auth)
	if _, err := conn.Write([]byte{socksVersion, 1, socksMethodUsernamePassword}); err != nil {
		t.Fatal(err)
	}
	requireNegotiationReply(t, conn, socksVersion, socksMethodUsernamePassword)
	if _, err := conn.Write(usernamePasswordRequest([]byte(username), []byte(password))); err != nil {
		t.Fatal(err)
	}
	requireNegotiationReply(t, conn, socksAuthVersion, socksAuthSuccess)
	requireNegotiationResult(t, result, true)
}

// dialSOCKS5UserPass performs a complete RFC 1929 greeting. It offers no-auth
// first to verify that a credentialed server still selects username/password.
func dialSOCKS5UserPass(proxyAddr, username, password string, timeout time.Duration) (net.Conn, error) {
	conn, err := net.DialTimeout("tcp", proxyAddr, timeout)
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := conn.Write([]byte{socksVersion, 2, socksMethodNoAuth, socksMethodUsernamePassword}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	var method [2]byte
	if _, err := io.ReadFull(conn, method[:]); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if method[0] != socksVersion || method[1] != socksMethodUsernamePassword {
		_ = conn.Close()
		return nil, errors.New("SOCKS5 server did not select username/password authentication")
	}
	if _, err := conn.Write(usernamePasswordRequest([]byte(username), []byte(password))); err != nil {
		_ = conn.Close()
		return nil, err
	}
	var reply [2]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if reply[0] != socksAuthVersion || reply[1] != socksAuthSuccess {
		_ = conn.Close()
		return nil, errors.New("SOCKS5 username/password authentication failed")
	}
	return conn, nil
}

func dialAuthenticatedSOCKSConnect(proxyAddr, username, password, target string, timeout time.Duration) (net.Conn, error) {
	conn, err := dialSOCKS5UserPass(proxyAddr, username, password, timeout)
	if err != nil {
		return nil, err
	}
	addr, err := encodeTarget(target)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := conn.Write(append([]byte{socksVersion, socksConnect, 0}, addr...)); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if _, err := readSOCKSReply(conn); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func TestSOCKS5AuthenticatedTCPEndToEnd(t *testing.T) {
	proxyAddr := startIntegrationWithAuth(t, "local-user", "local-pass-測試")
	echoAddr := startTCPEcho(t)
	for _, tc := range []struct {
		name, username, password string
	}{
		{"wrong password", "local-user", "wrong"},
		{"wrong username", "other", "local-pass-測試"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, err := dialAuthenticatedSOCKSConnect(proxyAddr, tc.username, tc.password, echoAddr, 5*time.Second)
			if err == nil {
				_ = conn.Close()
				t.Fatal("SOCKS5 CONNECT succeeded with invalid local credentials")
			}
			if !strings.Contains(err.Error(), "authentication failed") {
				t.Fatalf("unexpected authentication failure: %v", err)
			}
		})
	}
	if conn, err := dialSOCKSConnect(proxyAddr, echoAddr, 5*time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("credentialed listener accepted the legacy unauthenticated greeting")
	}

	conn, err := dialAuthenticatedSOCKSConnect(proxyAddr, "local-user", "local-pass-測試", echoAddr, 10*time.Second)
	if err != nil {
		t.Fatalf("authenticated SOCKS5 CONNECT: %v", err)
	}
	defer conn.Close()
	payload := []byte("authenticated-local-SOCKS5-to-LC1-echo")
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write echo: %v", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo = %q, want %q", got, payload)
	}
}

func TestSOCKS5AuthenticatedUDPAssociateEndToEnd(t *testing.T) {
	proxyAddr := startIntegrationWithAuth(t, "udp-user", "udp-pass")
	echo := startUDPEcho(t)
	control, err := dialSOCKS5UserPass(proxyAddr, "udp-user", "udp-pass", 10*time.Second)
	if err != nil {
		t.Fatalf("authenticated SOCKS5 greeting: %v", err)
	}
	defer control.Close()
	if _, err := control.Write([]byte{socksVersion, socksUDP, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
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
	payload := []byte("authenticated SOCKS5 UDP datagram")
	packet := append([]byte{0, 0, 0}, target...)
	packet = append(packet, payload...)
	if _, err := clientUDP.WriteToUDP(packet, bindAddr); err != nil {
		t.Fatalf("send datagram: %v", err)
	}
	if err := clientUDP.SetReadDeadline(time.Now().Add(20 * time.Second)); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, 65535)
	n, src, err := clientUDP.ReadFromUDP(reply)
	if err != nil {
		t.Fatalf("receive datagram: %v", err)
	}
	if src.Port != bindAddr.Port || !src.IP.Equal(bindAddr.IP) {
		t.Fatalf("reply came from %s, want SOCKS relay %s", src, bindAddr)
	}
	if n < 4 || reply[0] != 0 || reply[1] != 0 || reply[2] != 0 {
		t.Fatal("invalid SOCKS UDP response header")
	}
	source, used, err := decodeTarget(reply[3:n])
	if err != nil {
		t.Fatalf("source address: %v", err)
	}
	if source != echo.LocalAddr().String() || !bytes.Equal(reply[3+used:n], payload) {
		t.Fatalf("UDP response source or payload changed: source=%q", source)
	}
}

func TestClientConfigSOCKS5FieldsStrictAndPrivateCopy(t *testing.T) {
	dir := t.TempDir()
	raw := `{"listen":"127.0.0.1:0","lc_socks_username":"alice","lc_socks_password":"secret","server_url":"https://example.com/x","server_name":"example.com","server_public_key":"","client_id":"","client_private_key_file":"client.key"}`
	path := filepath.Join(dir, "client.json")
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadClientConfig(path)
	if err != nil {
		t.Fatalf("LoadClientConfig with local SOCKS5 fields: %v", err)
	}
	if cfg.SocksUsername != "alice" || cfg.SocksPassword != "secret" {
		t.Fatal("local SOCKS5 fields were not loaded")
	}
	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"lc_socks_username":"alice"`) || !strings.Contains(string(data), `"lc_socks_password":"secret"`) {
		t.Fatal("configured fields do not round-trip through strict JSON")
	}
	unknown := strings.Replace(raw, `"listen":`, `"lc_socks_unknown":true,"listen":`, 1)
	if err := os.WriteFile(path, []byte(unknown), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadClientConfig(path); err == nil {
		t.Fatal("unknown local SOCKS5 field was accepted")
	}

	// Validate the successful constructor path as well: the caller's value is
	// left intact, while the client keeps only its private immutable copy.
	valid, _ := startFleetChildConfig(t)
	valid.SocksUsername = "alice"
	valid.SocksPassword = "secret"
	client, err := NewClient(valid)
	if err != nil {
		t.Fatalf("NewClient with valid identity and local credentials: %v", err)
	}
	defer func() {
		if err := client.Close(); err != nil {
			t.Errorf("Client.Close: %v", err)
		}
	}()
	if valid.SocksUsername != "alice" || valid.SocksPassword != "secret" {
		t.Fatal("NewClient mutated the caller's credential-bearing config")
	}
	if client.cfg.SocksUsername != "" || client.cfg.SocksPassword != "" {
		t.Fatal("client retained a second copy of local proxy credentials")
	}
	if !client.socksAuth.accepts([]byte("alice"), []byte("secret")) {
		t.Fatal("constructed client lost its private local credential copy")
	}

	for _, tc := range []struct{ name, username, password string }{
		{"username without password", "alice", ""},
		{"password without username", "", "secret"},
		{"oversized password", "alice", strings.Repeat("p", 256)},
	} {
		t.Run("NewClient/"+tc.name, func(t *testing.T) {
			bad := valid
			bad.SocksUsername, bad.SocksPassword = tc.username, tc.password
			if c, err := NewClient(bad); err == nil {
				_ = c.Close()
				t.Fatal("NewClient accepted malformed local credentials")
			}
		})
	}
}

func TestFleetRejectsIncompleteLocalCredentials(t *testing.T) {
	_, childPath := startFleetChildConfig(t)
	for _, tc := range []struct{ name, username, password string }{
		{"username without password", "alice", ""},
		{"password without username", "", "secret"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := fleetTestConfig(fleetStrategyPriority, FleetNodeConfig{Name: "healthy", ConfigFile: childPath})
			cfg.SocksUsername, cfg.SocksPassword = tc.username, tc.password
			if f, err := NewFleet(cfg); err == nil {
				_ = f.Close()
				t.Fatal("NewFleet accepted malformed local credentials")
			} else if !strings.Contains(err.Error(), "must both be non-empty") {
				t.Fatalf("unexpected NewFleet validation error: %v", err)
			}
		})
	}
}

func TestFleetWithoutTopCredentialsIgnoresChildPair(t *testing.T) {
	child, _ := startFleetChildConfig(t)
	child.SocksUsername = "ignored-child-user"
	child.SocksPassword = "ignored-child-password"
	raw, err := json.Marshal(child)
	if err != nil {
		t.Fatal(err)
	}
	childPath := filepath.Join(t.TempDir(), "child-with-ignored-auth.json")
	if err := os.WriteFile(childPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := fleetTestConfig(fleetStrategyPriority, FleetNodeConfig{Name: "child-auth-ignored", ConfigFile: childPath})
	fleet, err := NewFleet(cfg)
	if err != nil {
		t.Fatalf("NewFleet without top-level credentials: %v", err)
	}
	defer func() {
		if err := fleet.Close(); err != nil {
			t.Errorf("Fleet.Close: %v", err)
		}
	}()
	if fleet.socksAuth != nil {
		t.Fatal("child credentials enabled authentication at the fleet listener")
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- fleet.Serve(ctx, ln) }()
	conn, err := dialSOCKSConnect(ln.Addr().String(), startTCPEcho(t), 10*time.Second)
	if err != nil {
		t.Fatalf("default fleet entry rejected no-auth greeting because of ignored child fields: %v", err)
	}
	payload := []byte("top-level unauthenticated fleet endpoint")
	if _, err := conn.Write(payload); err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		_ = conn.Close()
		t.Fatalf("read echo: %v", err)
	}
	_ = conn.Close()
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo = %q, want %q", got, payload)
	}
	cancel()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}

// Fleet's real backend uses the shared top-level credential pair. These tests
// use the actual TLS/LC-1 clients behind fleet, not injected plain handlers.
func TestFleetLocalSOCKS5Authentication(t *testing.T) {
	healthy, healthyPath := startFleetChildConfig(t)
	// Even if a child carries credentials, only the fleet-level pair is used.
	childCredential := healthy
	childCredential.SocksUsername = "ignored-child-user"
	childCredential.SocksPassword = "ignored-child-password"
	raw, err := json.Marshal(childCredential)
	if err != nil {
		t.Fatal(err)
	}
	childCredentialPath := filepath.Join(t.TempDir(), "child-with-ignored-auth.json")
	if err := os.WriteFile(childCredentialPath, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := fleetTestConfig(fleetStrategyRoundRobin, FleetNodeConfig{Name: "healthy", ConfigFile: healthyPath},
		FleetNodeConfig{Name: "child-auth-ignored", ConfigFile: childCredentialPath})
	cfg.SocksUsername = "fleet-user"
	cfg.SocksPassword = "fleet-pass"
	fleet, err := NewFleet(cfg)
	if err != nil {
		t.Fatalf("NewFleet with local auth: %v", err)
	}
	defer func() {
		if err := fleet.Close(); err != nil {
			t.Errorf("Fleet.Close: %v", err)
		}
	}()
	if fleet.cfg.SocksUsername != "" || fleet.cfg.SocksPassword != "" {
		t.Fatal("fleet retained a second copy of local proxy credentials")
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- fleet.Serve(ctx, ln) }()
	echoAddr := startTCPEcho(t)
	if conn, err := dialSOCKSConnect(ln.Addr().String(), echoAddr, 5*time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("fleet listener accepted unauthenticated SOCKS5 greeting")
	}
	if conn, err := dialAuthenticatedSOCKSConnect(ln.Addr().String(), "fleet-user", "wrong", echoAddr, 5*time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("fleet listener accepted wrong local SOCKS5 credentials")
	}
	if fleet.next != 0 {
		t.Fatalf("rejected local greetings advanced fleet selection %d times; want 0", fleet.next)
	}
	conn, err := dialAuthenticatedSOCKSConnect(ln.Addr().String(), "fleet-user", "fleet-pass", echoAddr, 15*time.Second)
	if err != nil {
		t.Fatalf("authenticated SOCKS5 CONNECT through fleet: %v", err)
	}
	payload := []byte("authenticated fleet connection to healthy relay")
	if _, err := conn.Write(payload); err != nil {
		_ = conn.Close()
		t.Fatalf("write echo: %v", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(15 * time.Second)); err != nil {
		_ = conn.Close()
		t.Fatal(err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		_ = conn.Close()
		t.Fatalf("read echo: %v", err)
	}
	_ = conn.Close()
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo = %q, want %q", got, payload)
	}
	if fleet.next != 1 {
		t.Fatalf("one authenticated connection advanced fleet selection %d times; want 1", fleet.next)
	}
	cancel()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}
