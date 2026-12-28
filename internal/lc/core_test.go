package lc

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestInitStateAndStrictConfig(t *testing.T) {
	dir := t.TempDir()
	res, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("InitState: %v", err)
	}
	sc, err := LoadServerConfig(res.ServerConfig)
	if err != nil {
		t.Fatalf("LoadServerConfig: %v", err)
	}
	if sc.ServerName != "example.com" || len(sc.Clients) != 1 || sc.Clients[res.ClientID] == "" {
		t.Fatalf("unexpected server config: %+v", sc)
	}
	if _, err := NewServer(sc); err != nil {
		t.Fatalf("NewServer on generated config: %v", err)
	}
	cc, err := LoadClientConfig(res.ClientConfig)
	if err != nil {
		t.Fatalf("LoadClientConfig: %v", err)
	}
	if cc.ClientID != res.ClientID || cc.ServerURL != "https://example.com"+StreamPath {
		t.Fatalf("unexpected client config: %+v", cc)
	}
	if _, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0"); err == nil {
		t.Fatal("InitState overwrote an existing state directory")
	}
}

func TestAddressRoundTrip(t *testing.T) {
	cases := []string{"127.0.0.1:443", "[2001:db8::1]:8443", "example.com:80"}
	for _, want := range cases {
		enc, err := encodeTarget(want)
		if err != nil {
			t.Fatalf("encodeTarget(%q): %v", want, err)
		}
		got, n, err := decodeTarget(append(enc, 0xaa, 0xbb))
		if err != nil {
			t.Fatalf("decodeTarget(%q): %v", want, err)
		}
		if got != want || n != len(enc) {
			t.Fatalf("roundtrip %q: got %q n=%d, want n=%d", want, got, n, len(enc))
		}
	}
	for _, bad := range []string{"", "example.com", "127.0.0.1:0", "[::1]", "host:65536"} {
		if _, err := encodeTarget(bad); err == nil {
			t.Fatalf("encodeTarget(%q) unexpectedly succeeded", bad)
		}
	}
	for _, bad := range [][]byte{nil, {1, 2, 3}, {3, 0}, {9, 1, 2}, {1, 127, 0, 0, 1, 0, 0}} {
		if _, _, err := decodeTarget(bad); err == nil {
			t.Fatalf("decodeTarget(%x) unexpectedly succeeded", bad)
		}
	}
}

func TestTicketSignatureReplayAndExpiry(t *testing.T) {
	dir := t.TempDir()
	res, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sc, err := LoadServerConfig(res.ServerConfig)
	if err != nil {
		t.Fatal(err)
	}
	relay, err := NewServer(sc)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := decodeKeyFile(res.ClientKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	relay.tickets.nowFn = func() time.Time { return now }
	token, err := makeTicket(priv, res.ClientID, "example.com", now)
	if err != nil {
		t.Fatalf("makeTicket: %v", err)
	}
	parsed, err := parseTicketHeader(token)
	if err != nil {
		t.Fatalf("parse ticket: %v", err)
	}
	if parsed.clientID != res.ClientID || parsed.issued != now.Unix() {
		t.Fatalf("unexpected parsed ticket: %+v", parsed)
	}
	if !relay.authenticate(token) {
		t.Fatal("valid ticket rejected")
	}
	if relay.authenticate(token) {
		t.Fatal("replayed ticket accepted")
	}
	expired, err := makeTicket(priv, res.ClientID, "example.com", now.Add(-time.Duration(TicketSkew+1)*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if relay.authenticate(expired) {
		t.Fatal("expired ticket accepted")
	}
	wrongName, err := makeTicket(priv, res.ClientID, "other.example", now)
	if err != nil {
		t.Fatal(err)
	}
	if relay.authenticate(wrongName) {
		t.Fatal("ticket for a different server name accepted")
	}
}

func TestUnauthorizedRequestUsesCover(t *testing.T) {
	dir := t.TempDir()
	res, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	sc, err := LoadServerConfig(res.ServerConfig)
	if err != nil {
		t.Fatal(err)
	}
	relay, err := NewServer(sc)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, StreamPath, strings.NewReader("not a ticket"))
	req.Header.Set("Authorization", "LC1 invalid")
	rec := httptest.NewRecorder()
	relay.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unauthorized stream request status = %d, want cover 404", rec.Code)
	}
	home := httptest.NewRecorder()
	relay.Handler().ServeHTTP(home, httptest.NewRequest(http.MethodGet, "/", nil))
	if home.Code != http.StatusOK || !strings.Contains(home.Body.String(), "It works!") {
		t.Fatalf("cover home response = %d %q", home.Code, home.Body.String())
	}
}

type handshakeResult struct {
	conn *Conn
	err  error
}

func TestHandshakeAndEncryptedRecords(t *testing.T) {
	serverPub, serverPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientPub, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	deadline := time.Now().Add(10 * time.Second)
	_ = serverSide.SetDeadline(deadline)
	_ = clientSide.SetDeadline(deadline)
	serverCh := make(chan handshakeResult, 1)
	go func() {
		c, hsErr := serverHandshake(serverSide, ServerHandshakeConfig{
			ServerName:     "example.com",
			ServerPrivate:  serverPriv,
			AllowedClients: map[string]ed25519.PublicKey{ClientID(clientPub): clientPub},
		})
		serverCh <- handshakeResult{conn: c, err: hsErr}
	}()
	clientConn, err := clientHandshake(clientSide, ClientHandshakeConfig{
		ServerName: "example.com", ServerPublic: serverPub, ClientPrivate: clientPriv,
	})
	if err != nil {
		t.Fatalf("clientHandshake: %v", err)
	}
	serverResult := <-serverCh
	if serverResult.err != nil {
		t.Fatalf("serverHandshake: %v", serverResult.err)
	}
	serverConn := serverResult.conn

	payload := bytes.Repeat([]byte{0x00, 0x11, 0x7f, 0xff}, 5000)
	writeErr := make(chan error, 1)
	go func() { writeErr <- clientConn.WriteFrame(FrameData, 7, payload) }()
	frame, err := serverConn.ReadFrame()
	if err != nil {
		t.Fatalf("server ReadFrame: %v", err)
	}
	if err := <-writeErr; err != nil {
		t.Fatalf("client WriteFrame: %v", err)
	}
	if frame.Type != FrameData || frame.StreamID != 7 || !bytes.Equal(frame.Payload, payload) {
		t.Fatal("client-to-server record changed in transit")
	}
	go func() { writeErr <- serverConn.WriteFrame(FrameWindowUpdate, 7, []byte{0, 0, 1, 0}) }()
	frame, err = clientConn.ReadFrame()
	if err != nil {
		t.Fatalf("client ReadFrame: %v", err)
	}
	if err := <-writeErr; err != nil {
		t.Fatalf("server WriteFrame: %v", err)
	}
	if frame.Type != FrameWindowUpdate || frame.StreamID != 7 || !bytes.Equal(frame.Payload, []byte{0, 0, 1, 0}) {
		t.Fatal("server-to-client record changed in transit")
	}
}

func TestInvalidServerPinFailsClient(t *testing.T) {
	_, serverPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	wrongPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientPub, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	_ = serverSide.SetDeadline(time.Now().Add(5 * time.Second))
	_ = clientSide.SetDeadline(time.Now().Add(5 * time.Second))
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		_, _ = serverHandshake(serverSide, ServerHandshakeConfig{
			ServerName: "example.com", ServerPrivate: serverPriv,
			AllowedClients: map[string]ed25519.PublicKey{ClientID(clientPub): clientPub},
		})
		_ = serverSide.Close()
	}()
	if _, err := clientHandshake(clientSide, ClientHandshakeConfig{
		ServerName: "example.com", ServerPublic: wrongPub, ClientPrivate: clientPriv,
	}); err == nil {
		t.Fatal("client accepted a server with the wrong pinned identity")
	}
	_ = clientSide.Close()
	<-serverDone
}
