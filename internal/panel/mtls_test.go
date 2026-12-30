package panel

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type panelMTLSTestCA struct {
	t       *testing.T
	cert    *x509.Certificate
	key     *ecdsa.PrivateKey
	certPEM []byte
	keyPEM  []byte
	serial  int64
}

func newPanelMTLSTestCA(t *testing.T, commonName string, notBefore, notAfter time.Time) *panelMTLSTestCA {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: commonName},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return &panelMTLSTestCA{
		t: t, cert: tmpl, key: key,
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		keyPEM:  pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}),
		serial:  1,
	}
}

func (ca *panelMTLSTestCA) issueClient(commonName string, usage []x509.ExtKeyUsage, notBefore, notAfter time.Time) (string, string) {
	ca.t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		ca.t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(ca.serial),
		Subject:               pkix.Name{CommonName: commonName},
		NotBefore:             notBefore,
		NotAfter:              notAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           usage,
		BasicConstraintsValid: true,
		DNSNames:              []string{commonName},
	}
	ca.serial++
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca.cert, &key.PublicKey, ca.key)
	if err != nil {
		ca.t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		ca.t.Fatal(err)
	}
	dir := ca.t.TempDir()
	certPath := filepath.Join(dir, "client.crt")
	keyPath := filepath.Join(dir, "client.key")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		ca.t.Fatal(err)
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		ca.t.Fatal(err)
	}
	return certPath, keyPath
}

func (ca *panelMTLSTestCA) writeFile(name string) string {
	ca.t.Helper()
	path := filepath.Join(ca.t.TempDir(), name)
	if err := os.WriteFile(path, ca.certPEM, 0o600); err != nil {
		ca.t.Fatal(err)
	}
	return path
}

func panelMTLSClient(t *testing.T, roots *x509.CertPool, certPath, keyPath string) *http.Client {
	t.Helper()
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: roots, ServerName: "relay.example.test"}
	if certPath != "" {
		cert, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			t.Fatal(err)
		}
		cfg.Certificates = []tls.Certificate{cert}
	}
	return &http.Client{
		Timeout:   5 * time.Second,
		Transport: &http.Transport{ForceAttemptHTTP2: true, TLSClientConfig: cfg},
	}
}

func TestPanelMTLSRequiresTrustedClientCertificate(t *testing.T) {
	now := time.Now()
	trustedCA := newPanelMTLSTestCA(t, "lc panel trusted test CA", now.Add(-time.Hour), now.Add(24*time.Hour))
	otherCA := newPanelMTLSTestCA(t, "lc panel untrusted test CA", now.Add(-time.Hour), now.Add(24*time.Hour))
	caPath := trustedCA.writeFile("trusted-ca.pem")
	app, err := NewApp(Options{
		DataDir: t.TempDir(), Host: "relay.example.test", RelayListen: ":8443",
		PanelTLSListen: "127.0.0.1:0", PanelTLSClientCAFile: caPath,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(app.Close)
	cfg := app.PanelTLSConfig()
	if cfg == nil || cfg.MinVersion != tls.VersionTLS13 || cfg.ClientAuth != tls.RequireAndVerifyClientCert || cfg.ClientCAs == nil {
		t.Fatalf("dashboard mTLS configuration = %+v", cfg)
	}
	if relayCfg := app.TLSConfig(); relayCfg.ClientAuth != tls.NoClientCert || relayCfg.ClientCAs != nil {
		t.Fatal("dashboard client CA altered relay TLS configuration")
	}

	serverCert, err := x509.ParseCertificate(cfg.Certificates[0].Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(serverCert)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{
		Handler: app.PanelHandler(), TLSConfig: cfg, ReadHeaderTimeout: 5 * time.Second,
		ErrorLog: log.New(io.Discard, "", 0),
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ServeTLS(listener, "", "") }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(ctx); err != nil {
			t.Errorf("shutdown dashboard mTLS server: %v", err)
		}
		select {
		case err := <-serveErr:
			if err != nil && !errors.Is(err, http.ErrServerClosed) {
				t.Errorf("serve dashboard mTLS: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Error("dashboard mTLS server did not stop")
		}
	})
	healthURL := "https://" + listener.Addr().String() + "/api/health"
	validCert, validKey := trustedCA.issueClient("lc-valid-client", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, now.Add(-5*time.Minute), now.Add(time.Hour))
	validClient := panelMTLSClient(t, roots, validCert, validKey)
	health, err := validClient.Get(healthURL)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, health.Body)
	_ = health.Body.Close()
	if health.StatusCode != http.StatusOK || health.ProtoMajor != 2 {
		t.Fatalf("mTLS health = HTTP/%d %d, want HTTP/2 200", health.ProtoMajor, health.StatusCode)
	}
	if got := health.Header.Get("Strict-Transport-Security"); got != "max-age=31536000" {
		t.Fatalf("mTLS HSTS = %q", got)
	}

	untrustedCert, untrustedKey := otherCA.issueClient("lc-untrusted-client", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, now.Add(-5*time.Minute), now.Add(time.Hour))
	serverOnlyCert, serverOnlyKey := trustedCA.issueClient("lc-server-only-client", []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, now.Add(-5*time.Minute), now.Add(time.Hour))
	expiredCert, expiredKey := trustedCA.issueClient("lc-expired-client", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, now.Add(-2*time.Hour), now.Add(-time.Hour))
	for _, tc := range []struct {
		name, certPath, keyPath string
	}{
		{name: "no certificate"},
		{name: "untrusted issuer", certPath: untrustedCert, keyPath: untrustedKey},
		{name: "wrong extended key usage", certPath: serverOnlyCert, keyPath: serverOnlyKey},
		{name: "expired certificate", certPath: expiredCert, keyPath: expiredKey},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := panelMTLSClient(t, roots, tc.certPath, tc.keyPath)
			resp, err := client.Get(healthURL)
			if err == nil {
				_, _ = io.Copy(io.Discard, resp.Body)
				_ = resp.Body.Close()
				t.Fatalf("dashboard accepted rejected client case: %s", resp.Status)
			}
		})
	}
}

func TestPanelMTLSClientCATrustBundleAndValidation(t *testing.T) {
	now := time.Now()
	first := newPanelMTLSTestCA(t, "lc first test CA", now.Add(-time.Hour), now.Add(24*time.Hour))
	second := newPanelMTLSTestCA(t, "lc second test CA", now.Add(-time.Hour), now.Add(24*time.Hour))
	expired := newPanelMTLSTestCA(t, "lc expired test CA", now.Add(-2*time.Hour), now.Add(-time.Hour))
	leafCert, _ := first.issueClient("lc-not-a-ca", []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, now.Add(-time.Hour), now.Add(time.Hour))
	leafPEM, err := os.ReadFile(leafCert)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name string, data []byte) string {
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	bundle := write("bundle.pem", append(append([]byte{}, first.certPEM...), second.certPEM...))
	pool, err := loadPanelClientCAPool(bundle)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(pool.Subjects()); got != 2 {
		t.Fatalf("trusted CA subjects = %d, want 2", got)
	}
	for _, tc := range []struct {
		name, path, want string
	}{
		{name: "missing file", path: filepath.Join(t.TempDir(), "absent.pem"), want: "read dashboard client CA"},
		{name: "empty file", path: write("empty.pem", []byte(" \n")), want: "contains no certificates"},
		{name: "non-PEM text", path: write("text.pem", []byte("not a certificate\n")), want: "invalid or trailing non-PEM data"},
		{name: "private key block", path: write("key.pem", first.keyPEM), want: "non-certificate PEM block"},
		{name: "non-CA leaf", path: write("leaf.pem", leafPEM), want: "not a CA with keyCertSign"},
		{name: "expired CA", path: expired.writeFile("expired-ca.pem"), want: "has expired"},
		{name: "valid followed by garbage", path: write("garbage.pem", append(append([]byte{}, first.certPEM...), []byte("garbage\n")...)), want: "invalid or trailing non-PEM data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := loadPanelClientCAPool(tc.path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("client CA load error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestPanelMTLSClientCARequiresHTTPSListener(t *testing.T) {
	caPath := newPanelMTLSTestCA(t, "lc listener test CA", time.Now().Add(-time.Hour), time.Now().Add(time.Hour)).writeFile("ca.pem")
	for _, tc := range []struct {
		name, path, want string
	}{
		{name: "CA without HTTPS listener", path: caPath, want: "requires the dashboard TLS listener"},
		{name: "bad CA with HTTPS listener", path: filepath.Join(t.TempDir(), "missing.pem"), want: "read dashboard client CA"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := Options{
				DataDir: t.TempDir(), Host: "relay.example.test", RelayListen: ":8443",
				PanelTLSClientCAFile: tc.path,
			}
			if tc.name == "bad CA with HTTPS listener" {
				opts.PanelTLSListen = "127.0.0.1:0"
			}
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
