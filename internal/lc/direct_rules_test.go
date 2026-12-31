package lc

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCompileDirectTargetRulesNormalizesAndDeduplicates(t *testing.T) {
	rules, err := compileDirectTargetRules([]string{
		"Example.COM.:443",
		"example.com:443",
		"*.Sub.Example.COM.:8443",
		"*.sub.example.com:8443",
		"192.168.1.10:80",
		"10.0.0.1/8:443",
		"10.0.0.0/8:443",
		"[2001:DB8::1]:8443",
		"2001:db8::/32:443",
		"*.example.org:*",
		"[::ffff:192.0.2.9]:8080",
	})
	if err != nil {
		t.Fatalf("compileDirectTargetRules: %v", err)
	}
	if len(rules) != 8 {
		t.Fatalf("normalized rule count = %d, want 8", len(rules))
	}
	if rules[0].domain != "example.com" || rules[2].address.String() != "192.168.1.10" {
		t.Fatalf("unexpected canonical rules: %+v", rules)
	}
	if rules[3].prefix.String() != "10.0.0.0/8" {
		t.Fatalf("unmasked CIDR was not canonicalized: %s", rules[3].prefix)
	}
	if rules[7].kind != directAddressExact || rules[7].address.String() != "192.0.2.9" {
		t.Fatalf("IPv4-mapped literal was not unmapped: %+v", rules[7])
	}
}

func TestDirectRulesMatchOnlyConfiguredTargets(t *testing.T) {
	rules, err := compileDirectTargetRules([]string{
		"example.com:443",
		"*.sub.example.com:8443",
		"192.168.1.10:80",
		"10.0.0.0/8:*",
		"[2001:db8::1]:8443",
		"2001:db8::/32:443",
		"*.example.org:*",
		"[::ffff:192.0.2.9]:8080",
	})
	if err != nil {
		t.Fatalf("compileDirectTargetRules: %v", err)
	}
	cases := []struct {
		target string
		want   bool
	}{
		{"example.com:443", true},
		{"EXAMPLE.COM.:443", true},
		{"example.com:444", false},
		{"www.example.com:443", false},
		{"a.sub.example.com:8443", true},
		{"deep.a.SUB.example.com.:8443", true},
		{"sub.example.com:8443", false},
		{"a.sub.example.com:443", false},
		{"notsub.example.com:8443", false},
		{"example.com.evil:8443", false},
		{"192.168.1.10:80", true},
		{"192.168.1.10:81", false},
		{"192.168.1.11:80", false},
		{"10.0.0.0:1", true},
		{"10.255.255.255:65535", true},
		{"11.0.0.0:80", false},
		{"10.example.com:80", false},
		{"192.168.1.10.nip.io:80", false},
		{"[2001:db8::1]:8443", true},
		{"[2001:DB8::1]:8443", true},
		{"[2001:db8::1]:443", false},
		{"[2001:db8:ffff::1]:443", true},
		{"[2001:db9::1]:443", false},
		{"x.y.example.org:1", true},
		{"example.org:80", false},
		{"192.0.2.9:8080", true},
		{"[::ffff:192.0.2.9]:8080", true},
		{"example.com:0", false},
		{"example.com", false},
		{"[fe80::1%eth0]:8443", false},
	}
	for _, tc := range cases {
		if got := directRulesMatch(rules, tc.target); got != tc.want {
			t.Errorf("directRulesMatch(%q) = %v, want %v", tc.target, got, tc.want)
		}
	}
	if directRulesMatch(nil, "example.com:443") {
		t.Fatal("empty rules must not select direct")
	}
}

func TestCompileDirectTargetRulesRejectsInvalidEntries(t *testing.T) {
	cases := []string{
		"",
		" ",
		" example.com:443",
		"exa mple.com:443",
		"example.com",
		":443",
		"example.com:",
		"example.com:0",
		"example.com:65536",
		"example.com:+443",
		"example.com:44a",
		"*:443",
		"*.example..com:443",
		"*.bad-.example:443",
		"-bad.example:443",
		"exämple.com:443",
		"10.0.0.0/33:443",
		"10.0.0.0/8:+443",
		"2001:db8::1:443",
		"[fe80::1%eth0]:443",
		"[192.0.2.1]:443",
		"[2001:db8::1/32]:443",
		"::ffff:192.0.2.9:8080",
		"::ffff:192.0.2.0/120:443",
		"[" + strings.Repeat("a", maxDirectTargetRuleSize) + "]:443",
	}
	for _, entry := range cases {
		if _, err := compileDirectTargetRules([]string{entry}); err == nil {
			t.Errorf("invalid direct rule %q was accepted", entry)
		}
	}
	tooMany := make([]string, maxDirectTargetRules+1)
	for i := range tooMany {
		tooMany[i] = "example.com:443"
	}
	if _, err := compileDirectTargetRules(tooMany); err == nil {
		t.Fatal("oversized direct rule list was accepted")
	}
}

func TestClientConfigDirectTargetsJSONAndValidation(t *testing.T) {
	raw, err := json.Marshal(ClientConfig{DirectTargets: []string{"example.com:443"}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(raw, []byte(`"lc_direct_targets":["example.com:443"]`)) {
		t.Fatalf("unexpected config JSON: %s", raw)
	}
	var decoded ClientConfig
	if err := decodeStrict(raw, &decoded); err != nil {
		t.Fatalf("decode direct rules: %v", err)
	}
	if len(decoded.DirectTargets) != 1 || decoded.DirectTargets[0] != "example.com:443" {
		t.Fatalf("decoded direct rules = %#v", decoded.DirectTargets)
	}
	// The new field stays opt-in for legacy configuration files that omit it.
	var legacy ClientConfig
	if err := decodeStrict([]byte(`{"listen":"127.0.0.1:1080"}`), &legacy); err != nil {
		t.Fatalf("legacy-shaped config: %v", err)
	}
	if len(legacy.DirectTargets) != 0 {
		t.Fatal("omitted direct rules must be empty")
	}
}

func startDirectRuleClient(t *testing.T, rules []string) (*Client, string) {
	t.Helper()
	dir := t.TempDir()
	if _, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0"); err != nil {
		t.Fatalf("InitState: %v", err)
	}
	cfg, err := LoadClientConfig(filepath.Join(dir, "client.json"))
	if err != nil {
		t.Fatalf("LoadClientConfig: %v", err)
	}
	cfg.DirectTargets = rules
	client, err := NewClient(cfg)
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
	return client, proxyListener.Addr().String()
}

func TestNewClientRejectsInvalidDirectRules(t *testing.T) {
	dir := t.TempDir()
	if _, err := InitState(dir, "example.com", "", "127.0.0.1:0", "127.0.0.1:0"); err != nil {
		t.Fatalf("InitState: %v", err)
	}
	cfg, err := LoadClientConfig(filepath.Join(dir, "client.json"))
	if err != nil {
		t.Fatalf("LoadClientConfig: %v", err)
	}
	cfg.DirectTargets = []string{"example.com:not-a-port"}
	if client, err := NewClient(cfg); err == nil {
		_ = client.Close()
		t.Fatal("invalid direct rules were accepted by NewClient")
	}
}

func TestSOCKS5DirectTargetBypassesRelay(t *testing.T) {
	echoAddr := startTCPEcho(t)
	client, proxyAddr := startDirectRuleClient(t, []string{echoAddr})
	conn, err := dialSOCKSConnect(proxyAddr, echoAddr, 5*time.Second)
	if err != nil {
		t.Fatalf("direct SOCKS CONNECT: %v", err)
	}
	defer conn.Close()
	payload := []byte("lc-direct-rule-loopback\x00with binary bytes\xff")
	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write direct payload: %v", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatalf("read direct echo: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("direct echo mismatch: %q", got)
	}
	if sess, ok := client.currentSession(); ok || sess != nil {
		t.Fatal("matched direct traffic unexpectedly acquired a relay session")
	}
}

func TestDirectCONNECTClosesWhenClientCloses(t *testing.T) {
	echoAddr := startTCPEcho(t)
	client, proxyAddr := startDirectRuleClient(t, []string{echoAddr})
	conn, err := dialSOCKSConnect(proxyAddr, echoAddr, 5*time.Second)
	if err != nil {
		t.Fatalf("direct SOCKS CONNECT: %v", err)
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("x")); err != nil {
		t.Fatalf("write before close: %v", err)
	}
	one := make([]byte, 1)
	if _, err := io.ReadFull(conn, one); err != nil {
		t.Fatalf("echo before close: %v", err)
	}
	if err := client.Close(); err != nil {
		t.Fatalf("close client: %v", err)
	}
	if err := conn.SetReadDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	_, err = conn.Read(one)
	if err == nil {
		t.Fatal("direct connection remained open after client close")
	}
	if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		t.Fatal("direct connection was not closed promptly by client close")
	}
}
