package lc

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// subscriptionFetchServer returns an HTTPS test server and a PEM file that
// trusts only that server's ephemeral certificate.
func subscriptionFetchServer(t *testing.T, handler http.Handler) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewUnstartedServer(handler)
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	raw := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if raw == nil {
		t.Fatal("could not encode the test TLS certificate")
	}
	caFile := filepath.Join(t.TempDir(), "test-ca.pem")
	if err := os.WriteFile(caFile, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return srv, caFile
}

func subscriptionFetchPack(t *testing.T, format string) []byte {
	t.Helper()
	_, a := subscriptionFixture(t, "a")
	_, b := subscriptionFixture(t, "b")
	first, err := CreateShareLink(a, "first")
	if err != nil {
		t.Fatal(err)
	}
	second, err := CreateShareLink(b, "second")
	if err != nil {
		t.Fatal(err)
	}
	pack, err := EncodeSubscription([]string{first, second}, format)
	if err != nil {
		t.Fatal(err)
	}
	return pack
}

func TestFetchSubscriptionHTTPSAndImport(t *testing.T) {
	for _, format := range []string{SubscriptionFormatBase64, SubscriptionFormatPlain} {
		t.Run(format, func(t *testing.T) {
			pack := subscriptionFetchPack(t, format)
			type observation struct {
				method, uri, authorization, acceptEncoding, userAgent string
			}
			seen := make(chan observation, 1)
			hits := &atomic.Int32{}
			srv, caFile := subscriptionFetchServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				seen <- observation{r.Method, r.RequestURI, r.Header.Get("Authorization"), r.Header.Get("Accept-Encoding"), r.Header.Get("User-Agent")}
				_, _ = w.Write(pack)
			}))
			// Deliberately poison ambient proxy variables. FetchSubscription's
			// transport must still reach this loopback server directly.
			t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
			t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")
			t.Setenv("ALL_PROXY", "http://127.0.0.1:1")
			bearerFile := filepath.Join(t.TempDir(), "token.txt")
			if err := os.WriteFile(bearerFile, []byte("  fetch-test-token  \n"), 0o600); err != nil {
				t.Fatal(err)
			}
			secretURL := srv.URL + "/pack?access=query-secret"
			data, err := FetchSubscription(context.Background(), secretURL, caFile, bearerFile, 5*time.Second)
			if err != nil {
				t.Fatalf("FetchSubscription: %v", err)
			}
			if !bytes.Equal(data, pack) {
				t.Fatal("fetched bytes do not equal the served pack")
			}
			if got := hits.Load(); got != 1 {
				t.Fatalf("served requests = %d, want exactly one GET", got)
			}
			got := <-seen
			if got.method != http.MethodGet || got.uri != "/pack?access=query-secret" {
				t.Fatalf("unexpected request %s %s", got.method, got.uri)
			}
			if got.authorization != "Bearer fetch-test-token" {
				t.Fatalf("Authorization = %q, want trimmed bearer token", got.authorization)
			}
			if got.acceptEncoding != "identity" || got.userAgent != "lc-subscription-fetch/1" {
				t.Fatalf("unexpected request headers: encoding=%q agent=%q", got.acceptEncoding, got.userAgent)
			}
			if strings.Contains(got.uri, "fetch-test-token") {
				t.Fatal("bearer token was placed in the request URL")
			}
			dest := filepath.Join(t.TempDir(), "imported")
			cfg, err := ImportFleetSubscription(data, dest, "127.0.0.1:7090")
			if err != nil {
				t.Fatalf("ImportFleetSubscription after fetch: %v", err)
			}
			if cfg.Listen != "127.0.0.1:7090" || len(cfg.Nodes) != 2 {
				t.Fatalf("unexpected imported fleet: %+v", cfg)
			}
			loaded, err := LoadFleetConfig(filepath.Join(dest, "fleet.json"))
			if err != nil {
				t.Fatalf("LoadFleetConfig after fetch: %v", err)
			}
			for i, wantName := range []string{"first", "second"} {
				info, err := os.Stat(loaded.Nodes[i].ConfigFile)
				if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
					t.Fatalf("imported config %d is not a private regular file: info=%v err=%v", i, info, err)
				}
				if loaded.Nodes[i].Name != wantName {
					t.Fatalf("imported node %d name = %q, want %q", i, loaded.Nodes[i].Name, wantName)
				}
			}
		})
	}
}

func TestFetchSubscriptionOptionalBearerAndInputValidation(t *testing.T) {
	pack := subscriptionFetchPack(t, SubscriptionFormatBase64)
	hits := &atomic.Int32{}
	auth := make(chan string, 1)
	srv, caFile := subscriptionFetchServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		auth <- r.Header.Get("Authorization")
		_, _ = w.Write(pack)
	}))
	if _, err := FetchSubscription(context.Background(), srv.URL+"/pack", caFile, "", 5*time.Second); err != nil {
		t.Fatalf("fetch without bearer: %v", err)
	}
	if got := <-auth; got != "" {
		t.Fatalf("unexpected Authorization header without bearer file: %q", got)
	}
	root := t.TempDir()
	invalidCA := filepath.Join(root, "not-a-ca.pem")
	oversizeCA := filepath.Join(root, "oversize-ca.pem")
	emptyBearer := filepath.Join(root, "empty-token")
	invalidBearer := filepath.Join(root, "invalid-token")
	oversizeBearer := filepath.Join(root, "oversize-token")
	for path, data := range map[string][]byte{
		invalidCA:      []byte("not a certificate"),
		oversizeCA:     bytes.Repeat([]byte{'x'}, maxSubscriptionFetchCABytes+1),
		emptyBearer:    []byte(" \n\t"),
		invalidBearer:  []byte("bearer-secret value\n"),
		oversizeBearer: bytes.Repeat([]byte{'a'}, maxSubscriptionFetchTokenBytes+1),
	} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name, rawURL, ca, bearer string
		timeout                  time.Duration
	}{
		{"plain-http", "http://127.0.0.1:1/pack?access=query-secret", caFile, "", 5 * time.Second},
		{"userinfo", strings.Replace(srv.URL, "https://", "https://user:query-secret@", 1) + "/pack", caFile, "", 5 * time.Second},
		{"fragment", srv.URL + "/pack?access=query-secret#query-secret", caFile, "", 5 * time.Second},
		{"timeout-too-small", srv.URL + "/pack?access=query-secret", caFile, "", 999 * time.Millisecond},
		{"timeout-too-large", srv.URL + "/pack?access=query-secret", caFile, "", maxSubscriptionFetchTimeout + time.Second},
		{"missing-ca", srv.URL + "/pack?access=query-secret", filepath.Join(root, "missing.pem"), "", 5 * time.Second},
		{"invalid-ca", srv.URL + "/pack?access=query-secret", invalidCA, "", 5 * time.Second},
		{"oversize-ca", srv.URL + "/pack?access=query-secret", oversizeCA, "", 5 * time.Second},
		{"missing-bearer", srv.URL + "/pack?access=query-secret", caFile, filepath.Join(root, "missing-token"), 5 * time.Second},
		{"empty-bearer", srv.URL + "/pack?access=query-secret", caFile, emptyBearer, 5 * time.Second},
		{"invalid-bearer", srv.URL + "/pack?access=query-secret", caFile, invalidBearer, 5 * time.Second},
		{"oversize-bearer", srv.URL + "/pack?access=query-secret", caFile, oversizeBearer, 5 * time.Second},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := FetchSubscription(context.Background(), tc.rawURL, tc.ca, tc.bearer, tc.timeout)
			if err == nil || len(data) != 0 {
				t.Fatalf("invalid input was accepted: bytes=%d err=%v", len(data), err)
			}
			if strings.Contains(err.Error(), "query-secret") || strings.Contains(err.Error(), "bearer-secret") {
				t.Fatalf("error disclosed secret input: %v", err)
			}
		})
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("server hits = %d, want only the one successful fetch", got)
	}
}

func TestFetchSubscriptionRequiresTrustedTLS(t *testing.T) {
	pack := subscriptionFetchPack(t, SubscriptionFormatBase64)
	hits := &atomic.Int32{}
	srv, _ := subscriptionFetchServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write(pack)
	}))
	secretURL := srv.URL + "/pack?access=query-secret"
	for _, tc := range []struct{ name, ca string }{{"system-roots", ""}} {
		data, err := FetchSubscription(context.Background(), secretURL, tc.ca, "", 5*time.Second)
		if err == nil || len(data) != 0 {
			t.Fatalf("%s accepted an untrusted certificate: bytes=%d err=%v", tc.name, len(data), err)
		}
		if !strings.Contains(err.Error(), "certificate verification failed") {
			t.Fatalf("%s error = %v, want a certificate verification failure", tc.name, err)
		}
		if strings.Contains(err.Error(), "query-secret") {
			t.Fatalf("%s error leaked the URL query: %v", tc.name, err)
		}
	}
	unrelatedCA := subscriptionFetchUnrelatedCA(t)
	if data, err := FetchSubscription(context.Background(), secretURL, unrelatedCA, "", 5*time.Second); err == nil || len(data) != 0 {
		t.Fatalf("a different server's certificate was accepted: bytes=%d err=%v", len(data), err)
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("untrusted HTTPS requests reached the handler %d times", got)
	}
}

func subscriptionFetchUnrelatedCA(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "unrelated subscription fetch test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	raw := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	path := filepath.Join(t.TempDir(), "unrelated-ca.pem")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFetchSubscriptionRejectsResponseBoundaries(t *testing.T) {
	pack := subscriptionFetchPack(t, SubscriptionFormatPlain)
	var okHits, redirectHits atomic.Int32
	mux := http.NewServeMux()
	srv, caFile := subscriptionFetchServer(t, mux)
	bearerFile := filepath.Join(t.TempDir(), "token.txt")
	if err := os.WriteFile(bearerFile, []byte("do-not-forward-token"), 0o600); err != nil {
		t.Fatal(err)
	}
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		okHits.Add(1)
		_, _ = w.Write(pack)
	})
	mux.HandleFunc("/redirect", func(w http.ResponseWriter, r *http.Request) {
		redirectHits.Add(1)
		http.Redirect(w, r, "/ok?access=redirect-secret", http.StatusFound)
	})
	mux.HandleFunc("/status", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	mux.HandleFunc("/gzip", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(pack)
	})
	mux.HandleFunc("/empty", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("/malformed", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "not an lc subscription pack")
	})
	mux.HandleFunc("/declared-large", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(maxSubscriptionInputBytes+1))
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/stream-large", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		chunk := bytes.Repeat([]byte{'A'}, 32<<10)
		for remain := maxSubscriptionInputBytes + 1; remain > 0; {
			n := len(chunk)
			if remain < n {
				n = remain
			}
			if _, err := w.Write(chunk[:n]); err != nil {
				return
			}
			remain -= n
		}
	})
	cases := []struct {
		name, path, want string
	}{
		{"redirect", "/redirect", "HTTP 302"},
		{"non-200", "/status", "HTTP 503"},
		{"encoded", "/gzip", "Content-Encoding"},
		{"empty", "/empty", "response is empty"},
		{"malformed", "/malformed", "subscription"},
		{"declared-large", "/declared-large", "size limit"},
		{"stream-large", "/stream-large", "size limit"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := FetchSubscription(context.Background(), srv.URL+tc.path+"?access=query-secret", caFile, bearerFile, 5*time.Second)
			if err == nil || len(data) != 0 {
				t.Fatalf("boundary response was accepted: bytes=%d err=%v", len(data), err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want text %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "query-secret") || strings.Contains(err.Error(), "do-not-forward-token") || strings.Contains(err.Error(), "redirect-secret") {
				t.Fatalf("error leaked URL or bearer secret: %v", err)
			}
		})
	}
	if got := redirectHits.Load(); got != 1 {
		t.Fatalf("redirect endpoint hits = %d, want 1", got)
	}
	if got := okHits.Load(); got != 0 {
		t.Fatalf("redirect target was followed %d times", got)
	}
	if len(pack) == 0 {
		t.Fatal("test fixture pack is empty")
	}
}

func TestFetchSubscriptionDeadlineAndCancellation(t *testing.T) {
	started := make(chan struct{}, 2)
	srv, caFile := subscriptionFetchServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
			http.Error(w, "too slow", http.StatusGatewayTimeout)
		}
	}))
	secretURL := srv.URL + "/slow?access=query-secret"
	start := time.Now()
	data, err := FetchSubscription(context.Background(), secretURL, caFile, "", time.Second)
	if err == nil || len(data) != 0 {
		t.Fatalf("slow server was accepted: bytes=%d err=%v", len(data), err)
	}
	if !strings.Contains(err.Error(), "request timed out") {
		t.Fatalf("deadline error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 4*time.Second {
		t.Fatalf("one-second request waited %v", elapsed)
	}
	if strings.Contains(err.Error(), "query-secret") {
		t.Fatalf("timeout error leaked the URL query: %v", err)
	}
	<-started

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	data, err = FetchSubscription(ctx, secretURL, caFile, "", 5*time.Second)
	if err == nil || len(data) != 0 || !strings.Contains(err.Error(), "request canceled") {
		t.Fatalf("canceled context: bytes=%d err=%v", len(data), err)
	}
	if strings.Contains(err.Error(), "query-secret") {
		t.Fatalf("cancellation error leaked the URL query: %v", err)
	}
}
