package lc

import (
	"bytes"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha512"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

type recordingHandshakeConn struct {
	net.Conn
	mu      sync.Mutex
	written []byte
}

func (c *recordingHandshakeConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	c.written = append(c.written, p...)
	c.mu.Unlock()
	return c.Conn.Write(p)
}

func (c *recordingHandshakeConn) bytesWritten() []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]byte(nil), c.written...)
}

// tamperFirstWrite changes one byte in the first write from a handshake peer.
// It is used only over an in-memory pipe to verify transcript authentication.
type tamperFirstWriteConn struct {
	net.Conn
	offset int
	wrote  bool
}

func (c *tamperFirstWriteConn) Write(p []byte) (int, error) {
	if !c.wrote {
		c.wrote = true
		modified := append([]byte(nil), p...)
		modified[c.offset] ^= 0x80
		return c.Conn.Write(modified)
	}
	return c.Conn.Write(p)
}

type innerPQIdentity struct {
	serverPub  ed25519.PublicKey
	serverPriv ed25519.PrivateKey
	clientPub  ed25519.PublicKey
	clientPriv ed25519.PrivateKey
}

func newInnerPQIdentity(t *testing.T) innerPQIdentity {
	t.Helper()
	var id innerPQIdentity
	var err error
	if id.serverPub, id.serverPriv, err = ed25519.GenerateKey(rand.Reader); err != nil {
		t.Fatal(err)
	}
	if id.clientPub, id.clientPriv, err = ed25519.GenerateKey(rand.Reader); err != nil {
		t.Fatal(err)
	}
	return id
}

func (id innerPQIdentity) serverConfig(hybrid bool) ServerHandshakeConfig {
	return ServerHandshakeConfig{
		ServerName:     "example.com",
		ServerPrivate:  id.serverPriv,
		AllowedClients: map[string]ed25519.PublicKey{string(id.clientPub): id.clientPub},
		InnerHybridPQ:  hybrid,
	}
}

func (id innerPQIdentity) clientConfig(hybrid bool) ClientHandshakeConfig {
	return ClientHandshakeConfig{
		ServerName:    "example.com",
		ServerPublic:  id.serverPub,
		ClientPrivate: id.clientPriv,
		InnerHybridPQ: hybrid,
	}
}

func waitHandshakeResult(t *testing.T, ch <-chan handshakeResult) handshakeResult {
	t.Helper()
	select {
	case result := <-ch:
		return result
	case <-time.After(10 * time.Second):
		t.Fatal("handshake peer did not return")
		return handshakeResult{}
	}
}

func TestInnerHybridPQHandshakeAndEncryptedRecords(t *testing.T) {
	id := newInnerPQIdentity(t)
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	deadline := time.Now().Add(10 * time.Second)
	_ = serverSide.SetDeadline(deadline)
	_ = clientSide.SetDeadline(deadline)
	recorded := &recordingHandshakeConn{Conn: clientSide}
	serverCh := make(chan handshakeResult, 1)
	go func() {
		conn, err := serverHandshake(serverSide, id.serverConfig(true))
		serverCh <- handshakeResult{conn: conn, err: err}
	}()
	clientConn, err := clientHandshake(recorded, id.clientConfig(true))
	if err != nil {
		t.Fatalf("hybrid clientHandshake: %v", err)
	}
	serverResult := waitHandshakeResult(t, serverCh)
	if serverResult.err != nil {
		t.Fatalf("hybrid serverHandshake: %v", serverResult.err)
	}
	serverConn := serverResult.conn
	defer clientConn.Close()
	defer serverConn.Close()
	if serverConn.clientID != ClientID(id.clientPub) {
		t.Fatal("hybrid server did not bind the authenticated client identity")
	}

	wire := recorded.bytesWritten()
	wantWire := innerPQClientHelloSize + finishedSize
	if len(wire) != wantWire {
		t.Fatalf("hybrid client handshake bytes = %d, want %d", len(wire), wantWire)
	}
	if !bytes.Equal(wire[:4], []byte("LCQH")) || wire[4] != 1 ||
		binary.BigEndian.Uint16(wire[5:7]) != innerPQVersion ||
		binary.BigEndian.Uint16(wire[7:9]) != innerPQSuite {
		t.Fatalf("unexpected hybrid ClientHello header: %x", wire[:9])
	}
	if finish := wire[innerPQClientHelloSize:]; !bytes.Equal(finish[:5], []byte{'L', 'C', 'Q', 'F', 3}) {
		t.Fatalf("unexpected hybrid client Finished header: %x", finish[:5])
	}

	payload := bytes.Repeat([]byte{0x00, 0x11, 0x7f, 0xff, 0xa5}, 5000)
	writeErr := make(chan error, 1)
	go func() { writeErr <- clientConn.WriteFrame(FrameData, 7, payload) }()
	frame, err := serverConn.ReadFrame()
	if err != nil {
		t.Fatalf("server ReadFrame over hybrid session: %v", err)
	}
	if err := <-writeErr; err != nil {
		t.Fatalf("client WriteFrame over hybrid session: %v", err)
	}
	if frame.Type != FrameData || frame.StreamID != 7 || !bytes.Equal(frame.Payload, payload) {
		t.Fatal("client-to-server record changed in transit over hybrid session")
	}

	go func() { writeErr <- serverConn.WriteFrame(FrameWindowUpdate, 7, []byte{0, 0, 1, 0}) }()
	frame, err = clientConn.ReadFrame()
	if err != nil {
		t.Fatalf("client ReadFrame over hybrid session: %v", err)
	}
	if err := <-writeErr; err != nil {
		t.Fatalf("server WriteFrame over hybrid session: %v", err)
	}
	if frame.Type != FrameWindowUpdate || frame.StreamID != 7 || !bytes.Equal(frame.Payload, []byte{0, 0, 1, 0}) {
		t.Fatal("server-to-client record changed in transit over hybrid session")
	}
}

func TestInnerHybridPQNoDowngradeOnModeMismatch(t *testing.T) {
	for _, tc := range []struct {
		name         string
		clientHybrid bool
		serverHybrid bool
	}{
		{name: "hybrid client classic server", clientHybrid: true, serverHybrid: false},
		{name: "classic client hybrid server", clientHybrid: false, serverHybrid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := newInnerPQIdentity(t)
			serverSide, clientSide := net.Pipe()
			defer serverSide.Close()
			defer clientSide.Close()
			_ = serverSide.SetDeadline(time.Now().Add(5 * time.Second))
			_ = clientSide.SetDeadline(time.Now().Add(5 * time.Second))
			serverDone := make(chan error, 1)
			go func() {
				_, err := serverHandshake(serverSide, id.serverConfig(tc.serverHybrid))
				_ = serverSide.Close()
				serverDone <- err
			}()
			if conn, err := clientHandshake(clientSide, id.clientConfig(tc.clientHybrid)); err == nil {
				_ = conn.Close()
				t.Fatal("mismatched inner handshake modes unexpectedly succeeded")
			}
			_ = clientSide.Close()
			select {
			case err := <-serverDone:
				if err == nil {
					t.Fatal("server accepted a mismatched inner handshake")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("mismatched server handshake did not reject promptly")
			}
		})
	}
}

func TestInnerHybridPQRejectsTamperedTranscript(t *testing.T) {
	for _, tc := range []struct {
		name   string
		offset int
		want   string
	}{
		// The first server write is ServerHello (1257 bytes) followed by
		// Finished (37 bytes). Byte 73 starts the ML-KEM-768 ciphertext;
		// byte 1257+5 starts the Finished HMAC.
		{name: "ML-KEM ciphertext", offset: 73, want: "invalid hybrid server signature"},
		{name: "server Finished tag", offset: innerPQServerHelloSize + 5, want: "hybrid server Finished verification failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := newInnerPQIdentity(t)
			serverSide, clientSide := net.Pipe()
			defer serverSide.Close()
			defer clientSide.Close()
			_ = serverSide.SetDeadline(time.Now().Add(5 * time.Second))
			_ = clientSide.SetDeadline(time.Now().Add(5 * time.Second))
			tampered := &tamperFirstWriteConn{Conn: serverSide, offset: tc.offset}
			serverDone := make(chan error, 1)
			go func() {
				_, err := serverHandshake(tampered, id.serverConfig(true))
				_ = serverSide.Close()
				serverDone <- err
			}()
			conn, err := clientHandshake(clientSide, id.clientConfig(true))
			if err == nil {
				_ = conn.Close()
				t.Fatal("client accepted a tampered hybrid server transcript")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("client error = %q, want %q", err, tc.want)
			}
			_ = clientSide.Close()
			select {
			case err := <-serverDone:
				if err == nil {
					t.Fatal("server accepted a session whose client rejected its transcript")
				}
			case <-time.After(5 * time.Second):
				t.Fatal("tampered server handshake did not return")
			}
		})
	}
}

func TestInnerHybridPQKeyScheduleDependsOnBothSecrets(t *testing.T) {
	base := append(bytes.Repeat([]byte{0x11}, 32), bytes.Repeat([]byte{0x22}, 32)...)
	transcript := sha512.Sum512(bytes.Repeat([]byte{0x33}, 64))
	nameHash := serverNameDigest("example.com")
	want, err := deriveInnerPQTrafficKeys(base, transcript[:], nameHash)
	if err != nil {
		t.Fatalf("derive base hybrid keys: %v", err)
	}
	for _, tc := range []struct {
		name string
		edit func([]byte) []byte
	}{
		{name: "X25519 secret", edit: func(in []byte) []byte {
			out := append([]byte(nil), in...)
			out[0] ^= 0x01
			return out
		}},
		{name: "ML-KEM secret", edit: func(in []byte) []byte {
			out := append([]byte(nil), in...)
			out[32] ^= 0x01
			return out
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, deriveErr := deriveInnerPQTrafficKeys(tc.edit(base), transcript[:], nameHash)
			if deriveErr != nil {
				t.Fatal(deriveErr)
			}
			if hmac.Equal(got.clientFin, want.clientFin) || hmac.Equal(got.serverFin, want.serverFin) {
				t.Fatal("changing one hybrid shared secret did not change both directional confirmations")
			}
		})
	}
	otherTranscript := append([]byte(nil), transcript[:]...)
	otherTranscript[0] ^= 0x01
	got, err := deriveInnerPQTrafficKeys(base, otherTranscript, nameHash)
	if err != nil {
		t.Fatal(err)
	}
	if hmac.Equal(got.clientFin, want.clientFin) || hmac.Equal(got.serverFin, want.serverFin) {
		t.Fatal("changing the transcript did not change both directional confirmations")
	}
	classic, err := deriveTrafficKeys(base[:32], transcript[:], nameHash)
	if err != nil {
		t.Fatal(err)
	}
	if hmac.Equal(classic.clientFin, want.clientFin) || hmac.Equal(classic.serverFin, want.serverFin) {
		t.Fatal("hybrid and classic key schedules are not domain-separated")
	}
	if _, err = deriveInnerPQTrafficKeys(base[:63], transcript[:], nameHash); err == nil {
		t.Fatal("truncated hybrid shared secret was accepted")
	}
}

func TestNormalizeTransportInnerHybridPQ(t *testing.T) {
	for _, tc := range []struct {
		name        string
		mode        string
		fingerprint string
	}{
		{name: "https chrome", mode: TransportHTTPS, fingerprint: FingerprintChrome},
		{name: "grpc default go", mode: TransportGRPC},
		{name: "ws firefox", mode: TransportWS, fingerprint: FingerprintFirefox},
		{name: "httpupgrade safari", mode: TransportHTTPUpgrade, fingerprint: FingerprintSafari},
		{name: "quic go", mode: TransportQUIC, fingerprint: FingerprintGo},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := TransportConfig{Mode: tc.mode, Fingerprint: tc.fingerprint, InnerHybridPQ: true}
			got, err := NormalizeTransport(in, StreamPath)
			if err != nil {
				t.Fatalf("NormalizeTransport rejected independent inner hybrid policy: %v", err)
			}
			if !got.InnerHybridPQ || got.TLSHybridPQ {
				t.Fatalf("normalized inner policy changed or enabled outer policy: %+v", got)
			}
		})
	}
	legacy, err := NormalizeTransport(TransportConfig{Mode: TransportHTTPS, Fingerprint: FingerprintGo}, StreamPath)
	if err != nil || legacy.InnerHybridPQ {
		t.Fatalf("default transport enabled inner hybrid handshake: %+v, %v", legacy, err)
	}
	// The outer Go-TLS-only requirement must not be relaxed by adding the
	// independently scoped inner policy.
	if _, err = NormalizeTransport(TransportConfig{Mode: TransportHTTPS, Fingerprint: FingerprintChrome, TLSHybridPQ: true, InnerHybridPQ: true}, StreamPath); err == nil {
		t.Fatal("outer hybrid policy unexpectedly accepted a browser uTLS profile")
	}
}

func TestInnerHybridPQAcrossTransportCarriers(t *testing.T) {
	echoAddr := startTCPEcho(t)
	payload := make([]byte, maxFramePayload+137)
	for i := range payload {
		payload[i] = byte((i*61 + 23) % 251)
	}
	for _, tc := range []struct {
		name        string
		mode        string
		fingerprint string
		transport   TransportConfig
	}{
		{name: "https-chrome", mode: TransportHTTPS, fingerprint: FingerprintChrome, transport: TransportConfig{InnerHybridPQ: true}},
		{name: "grpc-firefox", mode: TransportGRPC, fingerprint: FingerprintFirefox, transport: TransportConfig{InnerHybridPQ: true}},
		{name: "ws-safari", mode: TransportWS, fingerprint: FingerprintSafari, transport: TransportConfig{InnerHybridPQ: true}},
		{name: "httpupgrade-edge", mode: TransportHTTPUpgrade, fingerprint: FingerprintEdge, transport: TransportConfig{InnerHybridPQ: true}},
		{name: "quic-go", mode: TransportQUIC, fingerprint: FingerprintGo, transport: TransportConfig{InnerHybridPQ: true}},
		{name: "both-layers-https-go", mode: TransportHTTPS, fingerprint: FingerprintGo, transport: TransportConfig{TLSHybridPQ: true, InnerHybridPQ: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxyAddr, relay := startTransportIntegration(t, tc.mode, tc.fingerprint, tc.transport)
			conn, err := dialSOCKSConnect(proxyAddr, echoAddr, 20*time.Second)
			if err != nil {
				t.Fatalf("SOCKS CONNECT over hybrid inner session: %v", err)
			}
			defer conn.Close()
			if err = conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err = conn.Write(payload); err != nil {
				t.Fatalf("write over hybrid inner session: %v", err)
			}
			got := make([]byte, len(payload))
			if _, err = io.ReadFull(conn, got); err != nil {
				t.Fatalf("read echo over hybrid inner session: %v", err)
			}
			if !bytes.Equal(got, payload) {
				t.Fatal("echo payload mismatch over hybrid inner session")
			}
			for _, usage := range relay.TransportUsage() {
				if usage.Mode == tc.mode && usage.Accepted > 0 {
					return
				}
			}
			t.Fatalf("hybrid inner session was not recorded on carrier %s", tc.mode)
		})
	}
}
