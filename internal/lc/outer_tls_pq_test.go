package lc

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestNormalizeTransportHybridPQPolicy(t *testing.T) {
	for _, tc := range []struct {
		name        string
		mode        string
		fingerprint string
		wantError   bool
	}{
		{name: "go https", mode: TransportHTTPS, fingerprint: FingerprintGo},
		{name: "default fingerprint is go", mode: TransportGRPC},
		{name: "go QUIC", mode: TransportQUIC, fingerprint: FingerprintGo},
		{name: "chrome rejected", mode: TransportHTTPS, fingerprint: FingerprintChrome, wantError: true},
		{name: "firefox rejected", mode: TransportWS, fingerprint: FingerprintFirefox, wantError: true},
		{name: "safari rejected", mode: TransportHTTPUpgrade, fingerprint: FingerprintSafari, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := TransportConfig{Mode: tc.mode, Fingerprint: tc.fingerprint, TLSHybridPQ: true}
			got, err := NormalizeTransport(in, StreamPath)
			if tc.wantError {
				if err == nil {
					t.Fatalf("NormalizeTransport accepted unsupported policy: %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeTransport: %v", err)
			}
			if !got.TLSHybridPQ || got.Fingerprint != FingerprintGo {
				t.Fatalf("normalized policy lost or wrong fingerprint: %+v", got)
			}
		})
	}
	// The new policy defaults off and must not alter legacy browser profiles
	// that leave it unset.
	legacy, err := NormalizeTransport(TransportConfig{Mode: TransportHTTPS, Fingerprint: FingerprintChrome}, StreamPath)
	if err != nil || legacy.TLSHybridPQ {
		t.Fatalf("legacy browser profile changed: %+v, %v", legacy, err)
	}
}

func TestRequireHybridPQOuterTLSConfiguration(t *testing.T) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if err := RequireHybridPQOuterTLS(cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.MinVersion != tls.VersionTLS13 || len(cfg.CurvePreferences) != 1 || cfg.CurvePreferences[0] != tls.X25519MLKEM768 || !cfg.SessionTicketsDisabled {
		t.Fatalf("policy not fully applied: min=%x curves=%v ticketsDisabled=%v", cfg.MinVersion, cfg.CurvePreferences, cfg.SessionTicketsDisabled)
	}
	if err := RequireHybridPQOuterTLS(nil); err == nil {
		t.Fatal("nil TLS configuration was accepted")
	}
}

func hybridPQTestClient(t *testing.T, ts *httptest.Server, required, classicalOnly bool) *http.Client {
	t.Helper()
	pool := x509.NewCertPool()
	pool.AddCert(ts.Certificate())
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: pool}
	if classicalOnly {
		cfg.CurvePreferences = []tls.CurveID{tls.X25519}
	}
	if required {
		if err := RequireHybridPQOuterTLS(cfg); err != nil {
			t.Fatalf("client policy: %v", err)
		}
	}
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: cfg}, Timeout: 5 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	return client
}

func hybridPQHTTPServer(t *testing.T, required, classicalOnly bool) *httptest.Server {
	t.Helper()
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	cfg := &tls.Config{MinVersion: tls.VersionTLS13}
	if classicalOnly {
		cfg.CurvePreferences = []tls.CurveID{tls.X25519}
	}
	if required {
		if err := RequireHybridPQOuterTLS(cfg); err != nil {
			t.Fatalf("server policy: %v", err)
		}
	}
	ts.TLS = cfg
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts
}

func hybridPQGet(client *http.Client, url string) error {
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.Body.Close()
}

func TestHybridPQOuterTLSHandshakePolicy(t *testing.T) {
	requiredServer := hybridPQHTTPServer(t, true, false)
	classicalServer := hybridPQHTTPServer(t, false, true)

	if err := hybridPQGet(hybridPQTestClient(t, requiredServer, true, false), requiredServer.URL); err != nil {
		t.Fatalf("both ends requiring the hybrid group should interoperate: %v", err)
	}
	if err := hybridPQGet(hybridPQTestClient(t, classicalServer, false, false), classicalServer.URL); err != nil {
		t.Fatalf("classical control should interoperate: %v", err)
	}
	if err := hybridPQGet(hybridPQTestClient(t, requiredServer, false, true), requiredServer.URL); err == nil {
		t.Fatal("classical-only client unexpectedly satisfied the server's hybrid-group requirement")
	}
	if err := hybridPQGet(hybridPQTestClient(t, classicalServer, true, false), classicalServer.URL); err == nil {
		t.Fatal("hybrid-only client unexpectedly connected to a classical-only server")
	}
}

func TestHybridPQOuterTLSAllStandardTLSCarriers(t *testing.T) {
	echoAddr := startTCPEcho(t)
	payload := make([]byte, maxFramePayload+29)
	for i := range payload {
		payload[i] = byte((i*59 + 17) % 251)
	}
	for _, mode := range []string{TransportHTTPS, TransportGRPC, TransportWS, TransportHTTPUpgrade, TransportQUIC} {
		t.Run(mode, func(t *testing.T) {
			proxyAddr, relay := startTransportIntegration(t, mode, FingerprintGo, TransportConfig{TLSHybridPQ: true})
			conn, err := dialSOCKSConnect(proxyAddr, echoAddr, 20*time.Second)
			if err != nil {
				t.Fatalf("SOCKS CONNECT: %v", err)
			}
			defer conn.Close()
			if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Write(payload); err != nil {
				t.Fatalf("write: %v", err)
			}
			got := make([]byte, len(payload))
			if _, err := io.ReadFull(conn, got); err != nil {
				t.Fatalf("read echo: %v", err)
			}
			if string(got) != string(payload) {
				t.Fatal("echo payload mismatch")
			}
			for _, usage := range relay.TransportUsage() {
				if usage.Mode == mode && usage.Accepted > 0 {
					return
				}
			}
			t.Fatalf("no accepted stream recorded for %s", mode)
		})
	}
}
