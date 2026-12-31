package lc

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/pem"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func startTransportIntegration(t *testing.T, mode, fingerprint string, shaping ...TransportConfig) (string, *Server) {
	t.Helper()
	proxyAddr, relay, _ := startTransportIntegrationWithClient(t, mode, fingerprint, shaping...)
	return proxyAddr, relay
}

func startTransportIntegrationWithClient(t *testing.T, mode, fingerprint string, shaping ...TransportConfig) (string, *Server, *Client) {
	t.Helper()
	var shapingConfig TransportConfig
	if len(shaping) > 0 {
		shapingConfig = shaping[0]
	}
	dir := t.TempDir()
	if _, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0"); err != nil {
		t.Fatalf("InitState: %v", err)
	}
	sc, err := LoadServerConfig(filepath.Join(dir, "server.json"))
	if err != nil {
		t.Fatalf("LoadServerConfig: %v", err)
	}
	sc.Transport = TransportConfig{Mode: mode, Path: StreamPath, Fingerprint: FingerprintGo, TLSHybridPQ: shapingConfig.TLSHybridPQ, InnerHybridPQ: shapingConfig.InnerHybridPQ, PaddingBlocks: shapingConfig.PaddingBlocks, IdleCoverMS: shapingConfig.IdleCoverMS,
		TrafficProfile: shapingConfig.TrafficProfile, JitterMS: shapingConfig.JitterMS, ChaffBurst: shapingConfig.ChaffBurst, OpeningPadCount: shapingConfig.OpeningPadCount,
		QUICPacketObfuscation: shapingConfig.QUICPacketObfuscation, QUICPacketPassword: shapingConfig.QUICPacketPassword, QUICDatagrams: shapingConfig.QUICDatagrams, QUICDatagramFragmentSize: shapingConfig.QUICDatagramFragmentSize, QUICDatagramFragmentRedundancy: shapingConfig.QUICDatagramFragmentRedundancy, QUICDatagramFEC: shapingConfig.QUICDatagramFEC, QUICDatagramPadding: shapingConfig.QUICDatagramPadding, QUICDatagramJitterMS: shapingConfig.QUICDatagramJitterMS}
	relay, err := NewServer(sc)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewUnstartedServer(relay.Handler())
	ts.EnableHTTP2 = true
	// httptest otherwise advertises only h2 when EnableHTTP2 is set; the real
	// relay advertises both protocols so HTTP/1.1 Upgrade carriers work too.
	ts.TLS = &tls.Config{NextProtos: []string{"h2", "http/1.1"}}
	if shapingConfig.TLSHybridPQ {
		if err = RequireHybridPQOuterTLS(ts.TLS); err != nil {
			t.Fatalf("RequireHybridPQOuterTLS: %v", err)
		}
	}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	if mode == TransportQUIC {
		quicServer, listenErr := relay.ListenQUIC(ts.Listener.Addr().String(), ts.TLS)
		if listenErr != nil {
			t.Fatalf("ListenQUIC: %v", listenErr)
		}
		serveCtx, cancelServe := context.WithCancel(context.Background())
		serveDone := make(chan error, 1)
		go func() { serveDone <- quicServer.Serve(serveCtx) }()
		t.Cleanup(func() {
			cancelServe()
			_ = quicServer.Close()
			<-serveDone
		})
	}

	cc, err := LoadClientConfig(filepath.Join(dir, "client.json"))
	if err != nil {
		t.Fatalf("LoadClientConfig: %v", err)
	}
	cc.ServerURL = ts.URL + StreamPath
	cc.ServerName = "example.com"
	cc.CAFile = filepath.Join(dir, "test-ca.pem")
	cc.Transport = TransportConfig{Mode: mode, Path: StreamPath, Fingerprint: fingerprint, TLSHybridPQ: shapingConfig.TLSHybridPQ, InnerHybridPQ: shapingConfig.InnerHybridPQ, PaddingBlocks: shapingConfig.PaddingBlocks, IdleCoverMS: shapingConfig.IdleCoverMS,
		TrafficProfile: shapingConfig.TrafficProfile, JitterMS: shapingConfig.JitterMS, ChaffBurst: shapingConfig.ChaffBurst, OpeningPadCount: shapingConfig.OpeningPadCount,
		QUICPacketObfuscation: shapingConfig.QUICPacketObfuscation, QUICPacketPassword: shapingConfig.QUICPacketPassword, QUICDatagrams: shapingConfig.QUICDatagrams, QUICDatagramFragmentSize: shapingConfig.QUICDatagramFragmentSize, QUICDatagramFragmentRedundancy: shapingConfig.QUICDatagramFragmentRedundancy, QUICDatagramFEC: shapingConfig.QUICDatagramFEC, QUICDatagramPadding: shapingConfig.QUICDatagramPadding, QUICDatagramJitterMS: shapingConfig.QUICDatagramJitterMS}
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
	return proxyListener.Addr().String(), relay, client
}

func TestAllTransportCarriersEndToEnd(t *testing.T) {
	cases := []struct {
		mode string
		fp   string
	}{
		{TransportHTTPS, FingerprintGo},
		{TransportHTTPS, FingerprintChrome},
		{TransportHTTPS, FingerprintFirefox},
		{TransportHTTPS, FingerprintSafari},
		{TransportHTTPS, FingerprintEdge},
		{TransportHTTPS, FingerprintIOS},
		{TransportGRPC, FingerprintGo},
		{TransportGRPC, FingerprintChrome},
		{TransportGRPC, FingerprintFirefox},
		{TransportGRPC, FingerprintSafari},
		{TransportGRPC, FingerprintEdge},
		{TransportGRPC, FingerprintIOS},
		{TransportWS, FingerprintGo},
		{TransportWS, FingerprintChrome},
		{TransportWS, FingerprintFirefox},
		{TransportWS, FingerprintSafari},
		{TransportWS, FingerprintEdge},
		{TransportWS, FingerprintIOS},
		{TransportHTTPUpgrade, FingerprintGo},
		{TransportHTTPUpgrade, FingerprintChrome},
		{TransportHTTPUpgrade, FingerprintFirefox},
		{TransportHTTPUpgrade, FingerprintSafari},
		{TransportHTTPUpgrade, FingerprintEdge},
		{TransportHTTPUpgrade, FingerprintIOS},
		{TransportQUIC, FingerprintGo},
	}
	echoAddr := startTCPEcho(t)
	payload := make([]byte, 147456+17)
	for i := range payload {
		payload[i] = byte((i*67 + 29) % 251)
	}
	for _, tc := range cases {
		t.Run(tc.mode+"/"+tc.fp, func(t *testing.T) {
			proxyAddr, relay := startTransportIntegration(t, tc.mode, tc.fp)
			conn, err := dialSOCKSConnect(proxyAddr, echoAddr, 15*time.Second)
			if err != nil {
				t.Fatalf("SOCKS CONNECT: %v", err)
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
			if err := conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(conn)
			if err != nil {
				t.Fatalf("reading echo: %v (received %d of %d)", err, len(got), len(payload))
			}
			if err := <-writeDone; err != nil {
				t.Fatalf("write/half-close: %v", err)
			}
			if !bytes.Equal(got, payload) {
				t.Fatalf("echo mismatch: got %d bytes, want %d", len(got), len(payload))
			}
			var accepted uint64
			for _, usage := range relay.TransportUsage() {
				if usage.Mode == tc.mode {
					accepted = usage.Accepted
				}
			}
			if accepted == 0 {
				t.Fatalf("selected carrier %s recorded no accepted streams", tc.mode)
			}
		})
	}
}

func TestTrafficShapingAcrossCarriersEndToEnd(t *testing.T) {
	echoAddr := startTCPEcho(t)
	payload := make([]byte, maxFramePayload+29)
	for i := range payload {
		payload[i] = byte((i*53 + 11) % 253)
	}
	shaping := TransportConfig{PaddingBlocks: MaxPaddingBlocks, IdleCoverMS: MinIdleCoverMS}
	carriers := []struct {
		mode string
		fp   string
	}{
		{TransportHTTPS, FingerprintChrome},
		{TransportGRPC, FingerprintChrome},
		{TransportWS, FingerprintChrome},
		{TransportHTTPUpgrade, FingerprintChrome},
		{TransportQUIC, FingerprintGo},
	}
	for _, carrier := range carriers {
		mode := carrier.mode
		t.Run(mode, func(t *testing.T) {
			proxyAddr, relay := startTransportIntegration(t, mode, carrier.fp, shaping)
			conn, err := dialSOCKSConnect(proxyAddr, echoAddr, 15*time.Second)
			if err != nil {
				t.Fatalf("SOCKS CONNECT: %v", err)
			}
			writeDone := make(chan error, 1)
			go func() {
				if _, writeErr := conn.Write(payload); writeErr != nil {
					writeDone <- writeErr
					return
				}
				half, ok := conn.(interface{ CloseWrite() error })
				if !ok {
					writeDone <- nil
					return
				}
				writeDone <- half.CloseWrite()
			}()
			if err := conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(conn)
			_ = conn.Close()
			if err != nil {
				t.Fatalf("reading shaped echo: %v (received %d of %d)", err, len(got), len(payload))
			}
			if err := <-writeDone; err != nil {
				t.Fatalf("shaped write/half-close: %v", err)
			}
			if !bytes.Equal(got, payload) {
				t.Fatalf("shaped echo mismatch: got %d bytes, want %d", len(got), len(payload))
			}
			used := false
			for _, usage := range relay.TransportUsage() {
				if usage.Mode == mode && usage.Accepted > 0 {
					used = true
				}
			}
			if !used {
				t.Fatalf("shaped session did not use carrier %s", mode)
			}
		})
	}
}

func TestBrowserShapingAcrossCarriersEndToEnd(t *testing.T) {
	echoAddr := startTCPEcho(t)
	payload := make([]byte, maxFramePayload+29)
	for i := range payload {
		payload[i] = byte((i*43 + 13) % 251)
	}
	// Explicit values keep unit CI fast while exercising every mechanism. The
	// browser profile defaults are checked separately in traffic_v2_test.go.
	shaping := TransportConfig{TrafficProfile: TrafficBrowser, JitterMS: 3, ChaffBurst: 4, OpeningPadCount: 4}
	carriers := []struct {
		mode string
		fp   string
	}{
		{TransportHTTPS, FingerprintChrome},
		{TransportGRPC, FingerprintChrome},
		{TransportWS, FingerprintChrome},
		{TransportHTTPUpgrade, FingerprintChrome},
		{TransportQUIC, FingerprintGo},
	}
	for _, carrier := range carriers {
		mode := carrier.mode
		t.Run(mode, func(t *testing.T) {
			proxyAddr, relay := startTransportIntegration(t, mode, carrier.fp, shaping)
			conn, err := dialSOCKSConnect(proxyAddr, echoAddr, 15*time.Second)
			if err != nil {
				t.Fatalf("SOCKS CONNECT: %v", err)
			}
			writeDone := make(chan error, 1)
			go func() {
				if _, writeErr := conn.Write(payload); writeErr != nil {
					writeDone <- writeErr
					return
				}
				half, ok := conn.(interface{ CloseWrite() error })
				if !ok {
					writeDone <- nil
					return
				}
				writeDone <- half.CloseWrite()
			}()
			if err := conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
				t.Fatal(err)
			}
			got, err := io.ReadAll(conn)
			_ = conn.Close()
			if err != nil {
				t.Fatalf("reading browser-shaped echo: %v (received %d of %d)", err, len(got), len(payload))
			}
			if err := <-writeDone; err != nil {
				t.Fatalf("browser-shaped write/half-close: %v", err)
			}
			if !bytes.Equal(got, payload) {
				t.Fatalf("browser-shaped echo mismatch: got %d bytes, want %d", len(got), len(payload))
			}
			used := false
			for _, usage := range relay.TransportUsage() {
				if usage.Mode == mode && usage.Accepted > 0 {
					used = true
				}
			}
			if !used {
				t.Fatalf("browser-shaped session did not use carrier %s", mode)
			}
		})
	}
}
