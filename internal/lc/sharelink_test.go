package lc

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func linkTestCert(t *testing.T) []byte {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "lc link test"}, NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestShareLinkRoundTripAndImport(t *testing.T) {
	source := t.TempDir()
	res, err := InitState(source, "edge.example", "", "127.0.0.1:0", "127.0.0.1:2090")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadClientConfig(res.ClientConfig)
	if err != nil {
		t.Fatal(err)
	}
	ca := linkTestCert(t)
	cfg.CAFile = filepath.Join(source, "private-ca.pem")
	if err = os.WriteFile(cfg.CAFile, ca, 0o600); err != nil {
		t.Fatal(err)
	}
	url, err := CreateShareLink(cfg, "东京-01")
	if err != nil {
		t.Fatalf("CreateShareLink: %v", err)
	}
	if !strings.HasPrefix(url, "lc://") || strings.Contains(url, "client.key") || !strings.Contains(url, "#") {
		t.Fatalf("unexpected canonical link: %.24q", url)
	}
	// lc1:// is an accepted spelling of the same versioned payload.
	imported, err := ParseShareLink("lc1://" + strings.TrimPrefix(url, "lc://"))
	if err != nil {
		t.Fatalf("ParseShareLink alias: %v", err)
	}
	if imported.Name != "东京-01" || imported.Config.Name != "" || imported.Config.Listen != cfg.Listen ||
		imported.Config.ServerURL != cfg.ServerURL || imported.Config.Transport.TrafficProfile != TrafficBrowser ||
		imported.Config.CAFile != "ca.pem" {
		t.Fatalf("unexpected parsed client: %+v", imported.Config)
	}
	if _, err = ParseShareLink(strings.Replace(url, "lc://", "xx://", 1)); err == nil {
		t.Fatal("unknown scheme accepted")
	}
	dir := filepath.Join(t.TempDir(), "node")
	saved, err := ImportShareLink(url, dir, "")
	if err != nil {
		t.Fatalf("ImportShareLink: %v", err)
	}
	if saved.Config.Name != "东京-01" || saved.Config.CAFile != "ca.pem" {
		t.Fatalf("imported config metadata: %+v", saved.Config)
	}
	loaded, err := LoadClientConfig(filepath.Join(dir, "client.json"))
	if err != nil {
		t.Fatal(err)
	}
	client, err := NewClient(loaded)
	if err != nil {
		t.Fatalf("NewClient imported config: %v", err)
	}
	if client.cfg.ClientID != cfg.ClientID || client.transportCfg.TrafficProfile != TrafficBrowser {
		t.Fatalf("imported identity or shaping changed: %+v", client.transportCfg)
	}
	gotCA, err := os.ReadFile(filepath.Join(dir, "ca.pem"))
	if err != nil || string(gotCA) != string(ca) {
		t.Fatalf("imported CA bundle mismatch: %v", err)
	}
	keyBefore, _ := os.ReadFile(filepath.Join(dir, "client.key"))
	if _, err = ImportShareLink(url, dir, "overwrite"); err == nil {
		t.Fatal("import overwrote existing files")
	}
	keyAfter, _ := os.ReadFile(filepath.Join(dir, "client.key"))
	if string(keyAfter) != string(keyBefore) {
		t.Fatal("failed overwrite modified existing key")
	}
	// Changing the claimed client ID must fail consistency validation.
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(strings.Split(url, "#")[0], "lc://"))
	if err != nil {
		t.Fatal(err)
	}
	var forged ShareLink
	if err = json.Unmarshal(payload, &forged); err != nil {
		t.Fatal(err)
	}
	forged.ClientID = strings.Repeat("0", 32)
	raw, _ := json.Marshal(forged)
	if _, err = ParseShareLink("lc://" + base64.RawURLEncoding.EncodeToString(raw)); err == nil {
		t.Fatal("mismatched client identity accepted")
	}
}
