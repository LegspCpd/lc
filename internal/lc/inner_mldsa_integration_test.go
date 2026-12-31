package lc

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cloudflare/circl/sign/mldsa/mldsa65"
)

// startInnerMLDSAIntegration loads independent ML-DSA-65 seeds from temporary
// files and exercises the same TLS-to-SOCKS path as a production client. The
// hooks can change only pin material to check fail-closed behavior end to end.
func startInnerMLDSAIntegration(t *testing.T, mutate func(*ServerConfig, *ClientConfig)) (string, *Server, *Client) {
	t.Helper()
	dir := t.TempDir()
	if _, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0"); err != nil {
		t.Fatalf("InitState: %v", err)
	}
	sc, err := LoadServerConfig(filepath.Join(dir, "server.json"))
	if err != nil {
		t.Fatalf("LoadServerConfig: %v", err)
	}
	cc, err := LoadClientConfig(filepath.Join(dir, "client.json"))
	if err != nil {
		t.Fatalf("LoadClientConfig: %v", err)
	}
	serverSeed := filepath.Join(dir, "server.mldsa.key")
	clientSeed := filepath.Join(dir, "client.mldsa.key")
	serverPublic, err := WriteMLDSA65KeyFile(serverSeed)
	if err != nil {
		t.Fatalf("generate server ML-DSA-65 identity: %v", err)
	}
	clientPublic, err := WriteMLDSA65KeyFile(clientSeed)
	if err != nil {
		t.Fatalf("generate client ML-DSA-65 identity: %v", err)
	}
	transport := TransportConfig{Mode: TransportHTTPS, Path: StreamPath, Fingerprint: FingerprintGo, InnerHybridPQ: true}
	sc.Transport = transport
	sc.MLDSAIdentityFile = serverSeed
	sc.MLDSAClients = map[string]string{cc.ClientID: clientPublic}
	cc.Transport = transport
	cc.MLDSAPrivateKeyFile = clientSeed
	cc.ServerMLDSAPublicKey = serverPublic
	if mutate != nil {
		mutate(&sc, &cc)
	}
	relay, err := NewServer(sc)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewUnstartedServer(relay.Handler())
	ts.EnableHTTP2 = true
	ts.TLS = &tls.Config{NextProtos: []string{"h2", "http/1.1"}}
	ts.StartTLS()
	t.Cleanup(ts.Close)

	cc.ServerURL = ts.URL + StreamPath
	cc.ServerName = "example.com"
	cc.CAFile = filepath.Join(dir, "test-ca.pem")
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ts.Certificate().Raw})
	if err = os.WriteFile(cc.CAFile, certPEM, 0o600); err != nil {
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
	t.Cleanup(func() { _ = proxyListener.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = client.Serve(ctx, proxyListener) }()
	return proxyListener.Addr().String(), relay, client
}

func TestInnerMLDSASOCKSRelayEndToEnd(t *testing.T) {
	echoAddr := startTCPEcho(t)
	payload := make([]byte, 73745)
	for i := range payload {
		payload[i] = byte((i*29 + 7) % 251)
	}
	proxyAddr, relay, _ := startInnerMLDSAIntegration(t, nil)
	conn, err := dialSOCKSConnect(proxyAddr, echoAddr, 10*time.Second)
	if err != nil {
		t.Fatalf("SOCKS CONNECT through ML-DSA-65 authenticated inner handshake: %v", err)
	}
	defer conn.Close()
	writeDone := make(chan error, 1)
	go func() {
		if _, writeErr := conn.Write(payload); writeErr != nil {
			writeDone <- writeErr
			return
		}
		if half, ok := conn.(interface{ CloseWrite() error }); ok {
			writeDone <- half.CloseWrite()
		} else {
			writeDone <- nil
		}
	}()
	if err = conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("reading relayed echo: %v (received %d of %d)", err, len(got), len(payload))
	}
	if err = <-writeDone; err != nil {
		t.Fatalf("write/half-close: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("echo mismatch through ML-DSA-65 relay: got %d bytes, want %d", len(got), len(payload))
	}
	if relay.innerMLDSA == nil {
		t.Fatal("integration relay did not retain its ML-DSA-65 authentication bundle")
	}
}

func TestInnerMLDSAWrongPinRejectedEndToEnd(t *testing.T) {
	echoAddr := startTCPEcho(t)
	wrongPublic, _, err := mldsa65.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate unrelated ML-DSA-65 pin: %v", err)
	}
	wrongEncoded := base64.StdEncoding.EncodeToString(wrongPublic.Bytes())
	for _, tc := range []struct {
		name   string
		mutate func(*ServerConfig, *ClientConfig)
	}{
		{
			name: "server pin",
			mutate: func(_ *ServerConfig, cc *ClientConfig) {
				cc.ServerMLDSAPublicKey = wrongEncoded
			},
		},
		{
			name: "client whitelist",
			mutate: func(sc *ServerConfig, cc *ClientConfig) {
				sc.MLDSAClients[cc.ClientID] = wrongEncoded
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			proxyAddr, _, _ := startInnerMLDSAIntegration(t, tc.mutate)
			conn, dialErr := dialSOCKSConnect(proxyAddr, echoAddr, 10*time.Second)
			if dialErr == nil {
				_ = conn.Close()
				t.Fatal("ML-DSA-65 handshake with an unrelated pin unexpectedly succeeded")
			}
		})
	}
}
