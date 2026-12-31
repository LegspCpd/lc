package lc

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha512"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/cloudflare/circl/sign/mldsa/mldsa65"
)

type innerMLDSATestIdentity struct {
	innerPQIdentity
	serverPQPub  *mldsa65.PublicKey
	serverPQPriv *mldsa65.PrivateKey
	clientPQPub  *mldsa65.PublicKey
	clientPQPriv *mldsa65.PrivateKey
}

func newInnerMLDSATestIdentity(t *testing.T) innerMLDSATestIdentity {
	t.Helper()
	id := innerMLDSATestIdentity{innerPQIdentity: newInnerPQIdentity(t)}
	var err error
	if id.serverPQPub, id.serverPQPriv, err = mldsa65.GenerateKey(rand.Reader); err != nil {
		t.Fatalf("generate server ML-DSA-65 identity: %v", err)
	}
	if id.clientPQPub, id.clientPQPriv, err = mldsa65.GenerateKey(rand.Reader); err != nil {
		t.Fatalf("generate client ML-DSA-65 identity: %v", err)
	}
	return id
}

func (id innerMLDSATestIdentity) serverConfig() ServerHandshakeConfig {
	cfg := id.innerPQIdentity.serverConfig(true)
	cfg.InnerMLDSA = &innerMLDSAServerKeys{
		private: id.serverPQPriv,
		allowed: map[string]*mldsa65.PublicKey{string(id.clientPub): id.clientPQPub},
	}
	return cfg
}

func (id innerMLDSATestIdentity) clientConfig() ClientHandshakeConfig {
	cfg := id.innerPQIdentity.clientConfig(true)
	cfg.InnerMLDSA = &innerMLDSAClientKeys{private: id.clientPQPriv, serverPublic: id.serverPQPub}
	return cfg
}

func TestInnerMLDSAHandshakeAndEncryptedRecords(t *testing.T) {
	// Freeze the independently implemented wire sizes and domain identifiers.
	if innerMLDSAClientHelloSize != 4662 || innerMLDSAServerHelloSize != 4566 {
		t.Fatalf("unexpected ML-DSA hybrid hello sizes: client=%d server=%d", innerMLDSAClientHelloSize, innerMLDSAServerHelloSize)
	}
	if innerMLDSAClientEdSigOffset != 1289 || innerMLDSAClientPQSigOffset != 1353 ||
		innerMLDSAServerEdSigOffset != 1193 || innerMLDSAServerPQSigOffset != 1257 {
		t.Fatal("unexpected ML-DSA hybrid signature layout")
	}
	id := newInnerMLDSATestIdentity(t)
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	deadline := time.Now().Add(20 * time.Second)
	_ = serverSide.SetDeadline(deadline)
	_ = clientSide.SetDeadline(deadline)
	recorded := &recordingHandshakeConn{Conn: clientSide}
	serverCh := make(chan handshakeResult, 1)
	go func() {
		conn, err := serverHandshake(serverSide, id.serverConfig())
		serverCh <- handshakeResult{conn: conn, err: err}
	}()
	clientConn, err := clientHandshake(recorded, id.clientConfig())
	if err != nil {
		t.Fatalf("ML-DSA hybrid clientHandshake: %v", err)
	}
	serverResult := waitHandshakeResult(t, serverCh)
	if serverResult.err != nil {
		t.Fatalf("ML-DSA hybrid serverHandshake: %v", serverResult.err)
	}
	serverConn := serverResult.conn
	defer clientConn.Close()
	defer serverConn.Close()
	if serverConn.clientID != ClientID(id.clientPub) {
		t.Fatal("ML-DSA hybrid server did not bind the authenticated client identity")
	}
	wire := recorded.bytesWritten()
	wantWire := innerMLDSAClientHelloSize + finishedSize
	if len(wire) != wantWire {
		t.Fatalf("ML-DSA hybrid client handshake bytes = %d, want %d", len(wire), wantWire)
	}
	if !bytes.Equal(wire[:4], []byte("LCMH")) || wire[4] != 1 ||
		binary.BigEndian.Uint16(wire[5:7]) != innerMLDSAVersion ||
		binary.BigEndian.Uint16(wire[7:9]) != innerMLDSASuite {
		t.Fatalf("unexpected ML-DSA hybrid ClientHello header: %x", wire[:9])
	}
	if finish := wire[innerMLDSAClientHelloSize:]; !bytes.Equal(finish[:5], []byte{'L', 'C', 'M', 'F', 3}) {
		t.Fatalf("unexpected ML-DSA hybrid client Finished header: %x", finish[:5])
	}

	payload := bytes.Repeat([]byte{0x00, 0x11, 0x7f, 0xff, 0xa5}, 5000)
	writeErr := make(chan error, 1)
	go func() { writeErr <- clientConn.WriteFrame(FrameData, 7, payload) }()
	frame, err := serverConn.ReadFrame()
	if err != nil {
		t.Fatalf("server ReadFrame over ML-DSA hybrid session: %v", err)
	}
	if err := <-writeErr; err != nil {
		t.Fatalf("client WriteFrame over ML-DSA hybrid session: %v", err)
	}
	if frame.Type != FrameData || frame.StreamID != 7 || !bytes.Equal(frame.Payload, payload) {
		t.Fatal("client-to-server record changed in transit over ML-DSA hybrid session")
	}
	go func() { writeErr <- serverConn.WriteFrame(FrameWindowUpdate, 7, []byte{0, 0, 1, 0}) }()
	frame, err = clientConn.ReadFrame()
	if err != nil {
		t.Fatalf("client ReadFrame over ML-DSA hybrid session: %v", err)
	}
	if err := <-writeErr; err != nil {
		t.Fatalf("server WriteFrame over ML-DSA hybrid session: %v", err)
	}
	if frame.Type != FrameWindowUpdate || frame.StreamID != 7 || !bytes.Equal(frame.Payload, []byte{0, 0, 1, 0}) {
		t.Fatal("server-to-client record changed in transit over ML-DSA hybrid session")
	}
}

func rejectInnerMLDSAHandshake(t *testing.T, clientCfg ClientHandshakeConfig, serverCfg ServerHandshakeConfig) {
	t.Helper()
	serverSide, clientSide := net.Pipe()
	defer serverSide.Close()
	defer clientSide.Close()
	_ = serverSide.SetDeadline(time.Now().Add(10 * time.Second))
	_ = clientSide.SetDeadline(time.Now().Add(10 * time.Second))
	serverDone := make(chan error, 1)
	go func() {
		_, err := serverHandshake(serverSide, serverCfg)
		_ = serverSide.Close()
		serverDone <- err
	}()
	conn, err := clientHandshake(clientSide, clientCfg)
	if err == nil {
		_ = conn.Close()
		t.Fatal("mismatched inner handshake unexpectedly succeeded on client")
	}
	_ = clientSide.Close()
	select {
	case serverErr := <-serverDone:
		if serverErr == nil {
			t.Fatal("server accepted a mismatched inner handshake")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("mismatched server handshake did not reject promptly")
	}
}

func TestInnerMLDSANoDowngradeAndIndependentPins(t *testing.T) {
	id := newInnerMLDSATestIdentity(t)
	other := newInnerMLDSATestIdentity(t)
	clientEdOnly := id.innerPQIdentity.clientConfig(true)
	clientClassic := id.innerPQIdentity.clientConfig(false)
	serverEdOnly := id.innerPQIdentity.serverConfig(true)
	serverClassic := id.innerPQIdentity.serverConfig(false)
	wrongServerPin := id.clientConfig()
	wrongServerPin.InnerMLDSA = &innerMLDSAClientKeys{private: wrongServerPin.InnerMLDSA.private, serverPublic: other.serverPQPub}
	wrongClientPin := id.serverConfig()
	wrongClientPin.InnerMLDSA = &innerMLDSAServerKeys{
		private: wrongClientPin.InnerMLDSA.private,
		allowed: map[string]*mldsa65.PublicKey{string(id.clientPub): other.clientPQPub},
	}
	// Whichever endpoint notices the fixed-header mismatch first may close the
	// other end of the pipe; require mutual rejection, not one transport error.
	for _, tc := range []struct {
		name   string
		client ClientHandshakeConfig
		server ServerHandshakeConfig
	}{
		{name: "v3 client v2 hybrid server", client: id.clientConfig(), server: serverEdOnly},
		{name: "v3 client classic server", client: id.clientConfig(), server: serverClassic},
		{name: "v2 hybrid client v3 server", client: clientEdOnly, server: id.serverConfig()},
		{name: "classic client v3 server", client: clientClassic, server: id.serverConfig()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rejectInnerMLDSAHandshake(t, tc.client, tc.server)
		})
	}
	t.Run("wrong pinned ML-DSA server identity", func(t *testing.T) {
		serverSide, clientSide := net.Pipe()
		defer serverSide.Close()
		defer clientSide.Close()
		_ = serverSide.SetDeadline(time.Now().Add(10 * time.Second))
		_ = clientSide.SetDeadline(time.Now().Add(10 * time.Second))
		serverDone := make(chan error, 1)
		go func() {
			_, err := serverHandshake(serverSide, id.serverConfig())
			_ = serverSide.Close()
			serverDone <- err
		}()
		conn, err := clientHandshake(clientSide, wrongServerPin)
		if conn != nil {
			_ = conn.Close()
		}
		if err == nil || !strings.Contains(err.Error(), "invalid hybrid ML-DSA-65 server signature") {
			t.Fatalf("client error = %v, want invalid hybrid ML-DSA-65 server signature", err)
		}
		_ = clientSide.Close()
		select {
		case serverErr := <-serverDone:
			if serverErr == nil {
				t.Fatal("server accepted a client that rejected its ML-DSA-65 signature")
			}
		case <-time.After(10 * time.Second):
			t.Fatal("wrong server ML-DSA pin did not reject promptly")
		}
	})
	t.Run("wrong pinned ML-DSA client identity", func(t *testing.T) {
		serverSide, clientSide := net.Pipe()
		defer serverSide.Close()
		defer clientSide.Close()
		_ = serverSide.SetDeadline(time.Now().Add(10 * time.Second))
		_ = clientSide.SetDeadline(time.Now().Add(10 * time.Second))
		serverDone := make(chan error, 1)
		go func() {
			_, err := serverHandshake(serverSide, wrongClientPin)
			_ = serverSide.Close()
			serverDone <- err
		}()
		conn, err := clientHandshake(clientSide, id.clientConfig())
		if conn != nil {
			_ = conn.Close()
		}
		_ = clientSide.Close()
		select {
		case serverErr := <-serverDone:
			if serverErr == nil || !strings.Contains(serverErr.Error(), "invalid hybrid ML-DSA-65 client signature") {
				t.Fatalf("server error = %v, want invalid client ML-DSA-65 signature", serverErr)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("wrong client ML-DSA pin did not reject promptly")
		}
	})
}

func TestInnerMLDSARejectsTamperedTranscript(t *testing.T) {
	for _, tc := range []struct {
		name   string
		offset int
		want   string
	}{
		{name: "server ML-DSA-65 signature", offset: innerMLDSAServerPQSigOffset, want: "invalid hybrid ML-DSA-65 server signature"},
		{name: "server Ed25519 signature", offset: innerMLDSAServerEdSigOffset, want: "invalid hybrid ML-DSA server Ed25519 signature"},
		{name: "server Finished tag", offset: innerMLDSAServerHelloSize + 5, want: "hybrid ML-DSA server Finished verification failed"},
	} {
		t.Run("server->client/"+tc.name, func(t *testing.T) {
			id := newInnerMLDSATestIdentity(t)
			serverSide, clientSide := net.Pipe()
			defer serverSide.Close()
			defer clientSide.Close()
			_ = serverSide.SetDeadline(time.Now().Add(10 * time.Second))
			_ = clientSide.SetDeadline(time.Now().Add(10 * time.Second))
			tampered := &tamperFirstWriteConn{Conn: serverSide, offset: tc.offset}
			serverDone := make(chan error, 1)
			go func() {
				_, err := serverHandshake(tampered, id.serverConfig())
				_ = serverSide.Close()
				serverDone <- err
			}()
			conn, err := clientHandshake(clientSide, id.clientConfig())
			if err == nil {
				_ = conn.Close()
				t.Fatal("client accepted a tampered ML-DSA hybrid server transcript")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("client error = %q, want %q", err, tc.want)
			}
			_ = clientSide.Close()
			select {
			case <-serverDone:
			case <-time.After(10 * time.Second):
				t.Fatal("tampered server handshake did not return")
			}
		})
	}
	for _, tc := range []struct {
		name   string
		offset int
		want   string
	}{
		{name: "client ML-DSA-65 signature", offset: innerMLDSAClientPQSigOffset + mldsa65.SignatureSize - 1, want: "invalid hybrid ML-DSA-65 client signature"},
		{name: "client Ed25519 signature", offset: innerMLDSAClientEdSigOffset, want: "invalid hybrid ML-DSA client Ed25519 signature"},
	} {
		t.Run("client->server/"+tc.name, func(t *testing.T) {
			id := newInnerMLDSATestIdentity(t)
			serverSide, clientSide := net.Pipe()
			defer serverSide.Close()
			defer clientSide.Close()
			_ = serverSide.SetDeadline(time.Now().Add(10 * time.Second))
			_ = clientSide.SetDeadline(time.Now().Add(10 * time.Second))
			tampered := &tamperFirstWriteConn{Conn: clientSide, offset: tc.offset}
			serverDone := make(chan error, 1)
			go func() {
				_, err := serverHandshake(serverSide, id.serverConfig())
				_ = serverSide.Close()
				serverDone <- err
			}()
			conn, _ := clientHandshake(tampered, id.clientConfig())
			if conn != nil {
				_ = conn.Close()
			}
			_ = clientSide.Close()
			select {
			case err := <-serverDone:
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("server error = %v, want %q", err, tc.want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("tampered client handshake did not return")
			}
		})
	}
}

func TestInnerMLDSAKeyScheduleDomainSeparation(t *testing.T) {
	base := append(bytes.Repeat([]byte{0x11}, 32), bytes.Repeat([]byte{0x22}, 32)...)
	transcript := sha512.Sum512(bytes.Repeat([]byte{0x33}, 64))
	nameHash := serverNameDigest("example.com")
	want, err := deriveInnerMLDSATrafficKeys(base, transcript[:], nameHash)
	if err != nil {
		t.Fatalf("derive base ML-DSA hybrid keys: %v", err)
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
			got, deriveErr := deriveInnerMLDSATrafficKeys(tc.edit(base), transcript[:], nameHash)
			if deriveErr != nil {
				t.Fatal(deriveErr)
			}
			if hmac.Equal(got.clientFin, want.clientFin) || hmac.Equal(got.serverFin, want.serverFin) {
				t.Fatal("changing one hybrid shared secret did not change both ML-DSA schedule confirmations")
			}
		})
	}
	otherTranscript := append([]byte(nil), transcript[:]...)
	otherTranscript[0] ^= 0x01
	if got, deriveErr := deriveInnerMLDSATrafficKeys(base, otherTranscript, nameHash); deriveErr != nil || hmac.Equal(got.clientFin, want.clientFin) || hmac.Equal(got.serverFin, want.serverFin) {
		t.Fatalf("ML-DSA schedule did not bind transcript: %v", deriveErr)
	}
	edHybrid, err := deriveInnerPQTrafficKeys(base, transcript[:], nameHash)
	if err != nil {
		t.Fatal(err)
	}
	if hmac.Equal(edHybrid.clientFin, want.clientFin) || hmac.Equal(edHybrid.serverFin, want.serverFin) {
		t.Fatal("v2 hybrid and v3 ML-DSA schedules are not domain-separated")
	}
	classic, err := deriveTrafficKeys(base[:32], transcript[:], nameHash)
	if err != nil {
		t.Fatal(err)
	}
	if hmac.Equal(classic.clientFin, want.clientFin) || hmac.Equal(classic.serverFin, want.serverFin) {
		t.Fatal("classic and ML-DSA hybrid key schedules are not domain-separated")
	}
	if _, err = deriveInnerMLDSATrafficKeys(base[:63], transcript[:], nameHash); err == nil {
		t.Fatal("truncated ML-DSA hybrid shared secret was accepted")
	}
}
