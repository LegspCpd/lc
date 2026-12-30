package panel

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPanelHTTPSDisabledByDefault(t *testing.T) {
	app, err := NewApp(Options{DataDir: t.TempDir(), Host: "relay.example.test", RelayListen: ":8443"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	if app.PanelTLSConfig() != nil {
		t.Fatal("dashboard TLS enabled without opting in")
	}
	recorder := httptest.NewRecorder()
	app.PanelHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:2095/api/health", nil))
	if recorder.Code != http.StatusOK {
		t.Fatalf("plaintext health = %d", recorder.Code)
	}
	if got := recorder.Header().Get("Strict-Transport-Security"); got != "" {
		t.Fatalf("plaintext response set HSTS %q", got)
	}
}

func TestPanelHTTPSReusesRelayCertificateByDefault(t *testing.T) {
	app, err := NewApp(Options{
		DataDir: t.TempDir(), Host: "relay.example.test", RelayListen: ":8443",
		PanelTLSListen: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	cfg := app.PanelTLSConfig()
	if cfg == nil {
		t.Fatal("dashboard TLS configuration missing")
	}
	if cfg.MinVersion != tls.VersionTLS13 {
		t.Fatalf("dashboard minimum TLS version = %x, want TLS 1.3", cfg.MinVersion)
	}
	relayCfg := app.TLSConfig()
	if len(cfg.Certificates) != 1 || len(cfg.Certificates[0].Certificate) == 0 || len(relayCfg.Certificates) != 1 || len(relayCfg.Certificates[0].Certificate) == 0 {
		t.Fatal("dashboard or relay certificate missing")
	}
	if !bytes.Equal(cfg.Certificates[0].Certificate[0], relayCfg.Certificates[0].Certificate[0]) {
		t.Fatal("dashboard did not reuse the relay certificate")
	}
}

func TestPanelHTTPSDedicatedCertificateAndSecureSession(t *testing.T) {
	certDir := t.TempDir()
	certPath := filepath.Join(certDir, "dashboard.crt")
	keyPath := filepath.Join(certDir, "dashboard.key")
	if err := ensureSelfSigned(certPath, keyPath, "panel.example.test"); err != nil {
		t.Fatal(err)
	}
	app, err := NewApp(Options{
		DataDir: t.TempDir(), Host: "relay.example.test", RelayListen: ":8443",
		PanelTLSListen: "127.0.0.1:0", PanelTLSCertFile: certPath, PanelTLSKeyFile: keyPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	cfg := app.PanelTLSConfig()
	if cfg == nil || cfg.MinVersion != tls.VersionTLS13 {
		t.Fatal("dashboard TLS 1.3 configuration missing")
	}
	if len(cfg.Certificates) != 1 || len(cfg.Certificates[0].Certificate) == 0 {
		t.Fatal("dedicated dashboard certificate missing")
	}
	relayCfg := app.TLSConfig()
	if bytes.Equal(cfg.Certificates[0].Certificate[0], relayCfg.Certificates[0].Certificate[0]) {
		t.Fatal("dedicated dashboard certificate was not selected")
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: app.PanelHandler(), TLSConfig: cfg, ReadHeaderTimeout: 5 * time.Second}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ServeTLS(listener, "", "") }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			t.Errorf("shutdown dashboard TLS server: %v", err)
		}
		select {
		case err := <-serveErr:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				t.Errorf("serve dashboard TLS: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("dashboard TLS server did not stop")
		}
	})

	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("dashboard certificate could not be added to trust roots")
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		Jar:     jar,
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			ForceAttemptHTTP2: true,
			TLSClientConfig: &tls.Config{
				MinVersion: tls.VersionTLS13,
				RootCAs:    roots,
				ServerName: "panel.example.test",
			},
		},
	}
	base := "https://" + listener.Addr().String()
	health, err := client.Get(base + "/api/health")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, health.Body)
	_ = health.Body.Close()
	if health.StatusCode != http.StatusOK {
		t.Fatalf("HTTPS health = %d", health.StatusCode)
	}
	if health.ProtoMajor != 2 {
		t.Fatalf("dashboard HTTPS negotiated HTTP/%d, want HTTP/2", health.ProtoMajor)
	}
	if got := health.Header.Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Fatalf("HTTPS HSTS = %q", got)
	}

	setupReq, err := http.NewRequest(http.MethodPost, base+"/api/setup", strings.NewReader(`{"password":"correct horse battery staple"}`))
	if err != nil {
		t.Fatal(err)
	}
	setupReq.Header.Set("Content-Type", "application/json")
	setupReq.Header.Set(csrfHeaderName, csrfHeaderValue)
	setup, err := client.Do(setupReq)
	if err != nil {
		t.Fatal(err)
	}
	setupBody, _ := io.ReadAll(setup.Body)
	_ = setup.Body.Close()
	if setup.StatusCode != http.StatusCreated {
		t.Fatalf("HTTPS setup = %d: %s", setup.StatusCode, setupBody)
	}
	var session *http.Cookie
	for _, cookie := range setup.Cookies() {
		if cookie.Name == sessionCookieName {
			session = cookie
			break
		}
	}
	if session == nil {
		t.Fatal("HTTPS setup did not issue a session cookie")
	}
	if !session.Secure || !session.HttpOnly || session.SameSite != http.SameSiteStrictMode || session.MaxAge <= 0 {
		t.Fatalf("HTTPS session cookie is not Secure+HttpOnly+SameSite=Strict: %+v", session)
	}
	overview, err := client.Get(base + "/api/overview")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, overview.Body)
	_ = overview.Body.Close()
	if overview.StatusCode != http.StatusOK {
		t.Fatalf("authenticated HTTPS overview = %d", overview.StatusCode)
	}
}

func TestPanelTLSRejectsIncompleteConfiguration(t *testing.T) {
	certPath := filepath.Join(t.TempDir(), "dashboard.crt")
	keyPath := filepath.Join(t.TempDir(), "dashboard.key")
	if err := ensureSelfSigned(certPath, keyPath, "panel.example.test"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		options Options
		want    string
	}{
		{name: "invalid listen", options: Options{PanelTLSListen: "127.0.0.1"}, want: "invalid dashboard TLS listen address"},
		{name: "certificate without listener", options: Options{PanelTLSCertFile: certPath, PanelTLSKeyFile: keyPath}, want: "requires the dashboard TLS listener"},
		{name: "certificate without key", options: Options{PanelTLSListen: "127.0.0.1:0", PanelTLSCertFile: certPath}, want: "configured together"},
		{name: "unreadable keypair", options: Options{PanelTLSListen: "127.0.0.1:0", PanelTLSCertFile: filepath.Join(t.TempDir(), "absent.crt"), PanelTLSKeyFile: filepath.Join(t.TempDir(), "absent.key")}, want: "load dashboard TLS keypair"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.options
			opts.DataDir = t.TempDir()
			opts.Host = "relay.example.test"
			opts.RelayListen = ":8443"
			app, err := NewApp(opts)
			if app != nil {
				app.Close()
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("NewApp error = %v, want substring %q", err, tc.want)
			}
		})
	}
}
