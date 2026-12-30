package panel

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func panelTLSWriteAtomic(t *testing.T, path string, data []byte, mode os.FileMode) {
	t.Helper()
	tmp := path + ".new"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func panelTLSRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func panelTLSGeneratePair(t *testing.T, dir, host string) (string, string, string) {
	t.Helper()
	certPath := filepath.Join(dir, "server.crt")
	keyPath := filepath.Join(dir, "server.key")
	if err := ensureSelfSigned(certPath, keyPath, host); err != nil {
		t.Fatal(err)
	}
	certPEM := panelTLSRead(t, certPath)
	cert, err := x509.ParseCertificate(mustFirstPEMblock(t, certPEM))
	if err != nil {
		t.Fatal(err)
	}
	return certPath, keyPath, cert.SerialNumber.String()
}

func mustFirstPEMblock(t *testing.T, raw []byte) []byte {
	t.Helper()
	block, _ := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE" {
		t.Fatal("expected a PEM certificate")
	}
	return block.Bytes
}

func panelTLSInstallPair(t *testing.T, srcCert, srcKey, dstCert, dstKey string) {
	t.Helper()
	panelTLSWriteAtomic(t, dstCert, panelTLSRead(t, srcCert), 0o600)
	panelTLSWriteAtomic(t, dstKey, panelTLSRead(t, srcKey), 0o600)
}

type panelTLSClientMaterial struct {
	caPEM    []byte
	certPath string
	keyPath  string
}

func panelTLSNewAuthority(t *testing.T, name string, issue bool) panelTLSClientMaterial {
	t.Helper()
	now := time.Now()
	ca := newPanelMTLSTestCA(t, name, now.Add(-time.Hour), now.Add(24*time.Hour))
	material := panelTLSClientMaterial{caPEM: ca.certPEM}
	if issue {
		material.certPath, material.keyPath = ca.issueClient("dashboard-"+name,
			[]x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, now.Add(-time.Hour), now.Add(24*time.Hour))
	}
	return material
}

func panelTLSServe(t *testing.T, app *App) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{
		Handler:           app.PanelHandler(),
		TLSConfig:         app.PanelTLSConfig(),
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ServeTLS(listener, "", "") }()
	t.Cleanup(func() {
		_ = srv.Close()
		<-serveErr
	})
	return listener.Addr().String()
}

// panelTLSHealth opens a fresh TLS connection every time. Capturing the
// verified peer via VerifyPeerCertificate lets tests assert the actual
// certificate served by a running HTTP server, not just the loader's fields.
func panelTLSHealth(t *testing.T, addr, certPath, keyPath string) (int, string, http.Header, error) {
	t.Helper()
	cfg := &tls.Config{
		MinVersion: tls.VersionTLS13,
		NextProtos: []string{"http/1.1"},
		// Test-only: the generated dashboard certificates have no public root.
		InsecureSkipVerify: true,
	}
	var serial string
	cfg.VerifyPeerCertificate = func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
		cert, err := x509.ParseCertificate(rawCerts[0])
		if err != nil {
			return err
		}
		serial = cert.SerialNumber.String()
		return nil
	}
	if certPath != "" {
		pair, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Certificates = []tls.Certificate{pair}
	}
	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:   cfg,
			DisableKeepAlives: true,
			ForceAttemptHTTP2: false,
		},
	}
	resp, err := client.Get("https://" + addr + "/api/health")
	if err != nil {
		return 0, "", nil, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode, serial, resp.Header, nil
}

func panelTLSRequireAccepted(t *testing.T, addr, certPath, keyPath, wantSerial string) {
	t.Helper()
	status, serial, headers, err := panelTLSHealth(t, addr, certPath, keyPath)
	if err != nil {
		t.Fatalf("dashboard rejected a currently trusted client: %v", err)
	}
	if status != http.StatusOK || serial != wantSerial {
		t.Fatalf("dashboard health status=%d serial=%q, want 200 and %q", status, serial, wantSerial)
	}
	if got := headers.Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Fatalf("dashboard HSTS=%q", got)
	}
}

func TestPanelTLSReloadRejectsAmbiguousOrInvalidConfiguration(t *testing.T) {
	dir := t.TempDir()
	certPath, keyPath, _ := panelTLSGeneratePair(t, dir, "dashboard.example.test")
	base := func() Options {
		return Options{DataDir: t.TempDir(), Host: "relay.example.test", RelayListen: ":8443"}
	}
	for _, tc := range []struct {
		name string
		edit func(*Options)
		want string
	}{
		{name: "negative", edit: func(o *Options) {
			o.PanelTLSListen, o.PanelTLSCertFile, o.PanelTLSKeyFile, o.PanelTLSReloadSeconds = "127.0.0.1:0", certPath, keyPath, -1
		}, want: "between 1 and 86400 seconds"},
		{name: "too large", edit: func(o *Options) {
			o.PanelTLSListen, o.PanelTLSCertFile, o.PanelTLSKeyFile, o.PanelTLSReloadSeconds = "127.0.0.1:0", certPath, keyPath, 86401
		}, want: "between 1 and 86400 seconds"},
		{name: "listener required", edit: func(o *Options) {
			o.Host, o.RelayListen = "dashboard.example.test", ":8443"
			o.PanelTLSCertFile, o.PanelTLSKeyFile, o.PanelTLSReloadSeconds = certPath, keyPath, 5
		}, want: "reload requires the dashboard TLS listener"},
		{name: "relay credential alone is not reloadable", edit: func(o *Options) {
			o.PanelTLSListen, o.PanelTLSReloadSeconds = "127.0.0.1:0", 5
		}, want: "requires an explicit dashboard certificate/key or client CA"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := base()
			tc.edit(&opts)
			app, err := NewApp(opts)
			if app != nil {
				app.Close()
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("NewApp error=%v, want substring %q", err, tc.want)
			}
		})
	}

	t.Run("zero keeps ordinary static configuration", func(t *testing.T) {
		opts := base()
		opts.PanelTLSListen, opts.PanelTLSCertFile, opts.PanelTLSKeyFile = "127.0.0.1:0", certPath, keyPath
		app, err := NewApp(opts)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(app.Close)
		if cfg := app.PanelTLSConfig(); cfg == nil || cfg.GetConfigForClient != nil || app.panelTLSReload != nil {
			t.Fatal("disabled reload option changed the static dashboard TLS configuration")
		}
	})
}

func TestPanelTLSReloadRotatesDedicatedPairAndTrustAtomically(t *testing.T) {
	dir := t.TempDir()
	certLive, keyLive := filepath.Join(dir, "dashboard.crt"), filepath.Join(dir, "dashboard.key")
	caLive := filepath.Join(dir, "client-ca.pem")
	cert1, key1, serial1 := panelTLSGeneratePair(t, filepath.Join(dir, "initial"), "dashboard-one.example.test")
	panelTLSInstallPair(t, cert1, key1, certLive, keyLive)
	ca1 := panelTLSNewAuthority(t, "trusted-one", true)
	ca2 := panelTLSNewAuthority(t, "trusted-two", true)
	ca3 := panelTLSNewAuthority(t, "trusted-three", true)
	panelTLSWriteAtomic(t, caLive, ca1.caPEM, 0o600)
	app, err := NewApp(Options{
		DataDir: t.TempDir(), Host: "relay.example.test", RelayListen: ":8443",
		PanelTLSListen: "127.0.0.1:0", PanelTLSCertFile: certLive, PanelTLSKeyFile: keyLive,
		PanelTLSClientCAFile: caLive, PanelTLSReloadSeconds: 3600,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	if app.panelTLSReload == nil {
		t.Fatal("explicit dashboard credential sources did not enable the reloader")
	}
	addr := panelTLSServe(t, app)
	panelTLSRequireAccepted(t, addr, ca1.certPath, ca1.keyPath, serial1)

	cert2Dir := filepath.Join(dir, "second")
	if err := os.MkdirAll(cert2Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cert2, key2, serial2 := panelTLSGeneratePair(t, cert2Dir, "dashboard-two.example.test")
	if serial2 == serial1 {
		t.Fatal("test generation produced repeated serial numbers")
	}
	// Replace the pair in separate atomic renames. A reader between renames
	// could reject the mismatched pair; the next successful poll is complete.
	// Here the explicit reload happens after both renames.
	panelTLSInstallPair(t, cert2, key2, certLive, keyLive)
	panelTLSWriteAtomic(t, caLive, ca2.caPEM, 0o600)
	if err := app.panelTLSReload.reloadNow(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := panelTLSHealth(t, addr, ca1.certPath, ca1.keyPath); err == nil {
		t.Fatal("rotated trust bundle still accepted a removed client CA")
	}
	panelTLSRequireAccepted(t, addr, ca2.certPath, ca2.keyPath, serial2)

	// A complete replacement pair is staged, but the trust bundle is corrupt.
	// Neither half may become active: the previous pair and old trust remain.
	cert3Dir := filepath.Join(dir, "third")
	if err := os.MkdirAll(cert3Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cert3, key3, serial3 := panelTLSGeneratePair(t, cert3Dir, "dashboard-three.example.test")
	panelTLSInstallPair(t, cert3, key3, certLive, keyLive)
	panelTLSWriteAtomic(t, caLive, []byte("not a PEM trust bundle"), 0o600)
	if err := app.panelTLSReload.reloadNow(); err == nil {
		t.Fatal("partially invalid replacement was accepted")
	}
	panelTLSRequireAccepted(t, addr, ca2.certPath, ca2.keyPath, serial2)

	// Supplying a valid bundle completes the staged rotation on the next poll.
	panelTLSWriteAtomic(t, caLive, ca3.caPEM, 0o600)
	if err := app.panelTLSReload.reloadNow(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := panelTLSHealth(t, addr, ca2.certPath, ca2.keyPath); err == nil {
		t.Fatal("previous client CA stayed accepted after a valid complete reload")
	}
	panelTLSRequireAccepted(t, addr, ca3.certPath, ca3.keyPath, serial3)
}

func TestPanelTLSReloadPollsExplicitClientCAWithReusedRelayCertificate(t *testing.T) {
	dir := t.TempDir()
	caLive := filepath.Join(dir, "client-ca.pem")
	ca1 := panelTLSNewAuthority(t, "polling-one", true)
	ca2 := panelTLSNewAuthority(t, "polling-two", true)
	panelTLSWriteAtomic(t, caLive, ca1.caPEM, 0o600)
	app, err := NewApp(Options{
		DataDir: t.TempDir(), Host: "relay.example.test", RelayListen: ":8443",
		PanelTLSListen: "127.0.0.1:0", PanelTLSClientCAFile: caLive, PanelTLSReloadSeconds: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	if app.panelTLSReload == nil || app.panelTLSReload.reloadCert {
		t.Fatal("CA-only reloader must not claim to reload the reused relay certificate")
	}
	addr := panelTLSServe(t, app)
	_, serial, _, err := panelTLSHealth(t, addr, ca1.certPath, ca1.keyPath)
	if err != nil {
		t.Fatalf("initial CA-only mTLS handshake failed: %v", err)
	}
	relayCert, err := x509.ParseCertificate(app.tlsConfig.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if got := relayCert.SerialNumber.String(); got != serial {
		t.Fatalf("CA-only reload served serial %s, want unchanged relay certificate %s", serial, got)
	}
	// The watcher must pick up a CA-only replacement even though the relay
	// certificate is merely borrowed and never reloaded.
	panelTLSWriteAtomic(t, caLive, ca2.caPEM, 0o600)
	deadline := time.Now().Add(8 * time.Second)
	reloaded := false
	for time.Now().Before(deadline) {
		if _, observed, _, err := panelTLSHealth(t, addr, ca2.certPath, ca2.keyPath); err == nil {
			if observed != serial {
				t.Fatalf("CA-only reload changed the served dashboard certificate: got %s, want %s", observed, serial)
			}
			reloaded = true
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if !reloaded {
		t.Fatal("periodic reload did not install the valid replacement CA before deadline")
	}
	if _, _, _, err := panelTLSHealth(t, addr, ca1.certPath, ca1.keyPath); err == nil {
		t.Fatal("removed client CA remained accepted after periodic reload")
	}
}
