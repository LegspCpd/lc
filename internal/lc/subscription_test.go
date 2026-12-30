package lc

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func subscriptionFixture(t *testing.T, name string) (string, ClientConfig) {
	t.Helper()
	state := filepath.Join(t.TempDir(), name)
	res, err := InitState(state, "edge.example", "", "127.0.0.1:0", "127.0.0.1:2090")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadClientConfig(res.ClientConfig)
	if err != nil {
		t.Fatal(err)
	}
	return state, cfg
}

func TestFleetSubscriptionRoundTrip(t *testing.T) {
	root := t.TempDir()
	var sources [2]ClientConfig
	for i, leaf := range []string{"a", "b"} {
		dir := filepath.Join(root, leaf)
		res, err := InitState(dir, "edge.example", "", "127.0.0.1:0", "127.0.0.1:2090")
		if err != nil {
			t.Fatal(err)
		}
		sources[i], err = LoadClientConfig(res.ClientConfig)
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			// The private CA must survive the fleet export as embedded PEM.
			ca := linkTestCert(t)
			sources[i].CAFile = filepath.Join(dir, "private-ca.pem")
			if err = os.WriteFile(sources[i].CAFile, ca, 0o600); err != nil {
				t.Fatal(err)
			}
			raw, err := json.MarshalIndent(sources[i], "", "  ")
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(res.ClientConfig, append(raw, '\n'), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	fleet := FleetConfig{
		Listen: "127.0.0.1:2080", Strategy: "round-robin",
		Nodes: []FleetNodeConfig{
			{Name: "first", ConfigFile: "a/client.json"},
			{Name: "东京-第二", ConfigFile: "b/client.json"},
			{Name: "disabled", ConfigFile: "absent/client.json", Disabled: true},
		},
	}
	rawFleet, err := json.MarshalIndent(fleet, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	fleetPath := filepath.Join(root, "fleet.json")
	if err = os.WriteFile(fleetPath, append(rawFleet, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, format := range []string{SubscriptionFormatBase64, SubscriptionFormatPlain} {
		pack, err := ExportFleetSubscription(fleetPath, format)
		if err != nil {
			t.Fatalf("export %s: %v", format, err)
		}
		if !bytes.HasSuffix(pack, []byte("\n")) {
			t.Fatalf("%s pack lacks trailing newline", format)
		}
		if format == SubscriptionFormatBase64 && bytes.Contains(pack, []byte("lc://")) {
			t.Fatal("base64 export unexpectedly contains plaintext links")
		}
		if format == SubscriptionFormatPlain && strings.Count(string(pack), "\n") != 2 {
			t.Fatalf("plain pack should contain only two enabled links")
		}
		imported, err := ParseSubscription(pack)
		if err != nil {
			t.Fatalf("parse %s: %v", format, err)
		}
		if len(imported) != 2 || imported[0].Name != "first" || imported[1].Name != "东京-第二" {
			t.Fatalf("unexpected exported nodes: %+v", imported)
		}
		for i, got := range imported {
			want := sources[i]
			if got.Config.ClientID != want.ClientID || got.Config.ServerPublicKey != want.ServerPublicKey ||
				got.Config.ServerURL != want.ServerURL || got.Config.Listen != want.Listen {
				t.Fatalf("%s node %d identity or endpoint changed", format, i+1)
			}
			if len(got.PrivateSeed) == 0 || got.Link.ClientPrivateKey == "" {
				t.Fatalf("%s node %d lost private material", format, i+1)
			}
		}
		if string(imported[1].CA) == "" || imported[1].Config.CAFile != "ca.pem" {
			t.Fatal("private CA missing from exported subscription")
		}
	}
}

func TestImportFleetSubscriptionIsPrivateAndNonDestructive(t *testing.T) {
	_, a := subscriptionFixture(t, "a")
	_, b := subscriptionFixture(t, "b")
	linkA, err := CreateShareLink(a, "香港-A")
	if err != nil {
		t.Fatal(err)
	}
	linkB, err := CreateShareLink(b, "")
	if err != nil {
		t.Fatal(err)
	}
	pack, err := EncodeSubscription([]string{linkA, linkB}, SubscriptionFormatPlain)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dest := filepath.Join(root, "imported")
	cfg, err := ImportFleetSubscription(pack, dest, "127.0.0.1:7080")
	if err != nil {
		t.Fatalf("ImportFleetSubscription: %v", err)
	}
	if cfg.Listen != "127.0.0.1:7080" || cfg.Strategy != "priority" || cfg.CooldownSeconds != 30 ||
		len(cfg.Nodes) != 2 || cfg.Nodes[0].Name != "香港-A" || cfg.Nodes[1].Name != "node-02" {
		t.Fatalf("unexpected imported fleet: %+v", cfg)
	}
	for _, path := range []string{dest, filepath.Join(dest, "node-01"), filepath.Join(dest, "node-02")} {
		info, err := os.Stat(path)
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Fatalf("private directory %s: info=%v err=%v", path, info, err)
		}
	}
	for _, path := range []string{
		filepath.Join(dest, "fleet.json"),
		filepath.Join(dest, "node-01", "client.json"), filepath.Join(dest, "node-01", "client.key"),
		filepath.Join(dest, "node-02", "client.json"), filepath.Join(dest, "node-02", "client.key"),
	} {
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			t.Fatalf("private file %s: info=%v err=%v", path, info, err)
		}
	}
	loaded, err := LoadFleetConfig(filepath.Join(dest, "fleet.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.Nodes) != 2 || !filepath.IsAbs(loaded.Nodes[0].ConfigFile) || !filepath.IsAbs(loaded.Nodes[1].ConfigFile) {
		t.Fatalf("imported fleet did not resolve relative node paths: %+v", loaded.Nodes)
	}
	for i, want := range []ClientConfig{a, b} {
		child, err := LoadClientConfig(loaded.Nodes[i].ConfigFile)
		if err != nil {
			t.Fatal(err)
		}
		if child.ClientID != want.ClientID || child.ServerPublicKey != want.ServerPublicKey {
			t.Fatalf("node %d identity changed on import", i+1)
		}
		if _, err = NewClient(child); err != nil {
			t.Fatalf("NewClient node %d: %v", i+1, err)
		}
	}
	before, err := os.ReadFile(filepath.Join(dest, "fleet.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ImportFleetSubscription(pack, dest, "127.0.0.1:7081"); err == nil {
		t.Fatal("import replaced an existing destination")
	}
	after, err := os.ReadFile(filepath.Join(dest, "fleet.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("failed import modified existing fleet")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != "imported" {
		t.Fatalf("unexpected leftovers after duplicate import: %v %v", entries, err)
	}
}

func TestImportFleetSubscriptionRollsBack(t *testing.T) {
	_, a := subscriptionFixture(t, "a")
	_, b := subscriptionFixture(t, "b")
	first, err := CreateShareLink(a, "same-name")
	if err != nil {
		t.Fatal(err)
	}
	second, err := CreateShareLink(b, "same-name")
	if err != nil {
		t.Fatal(err)
	}
	// Encoding accepts individually valid links; materializing a fleet rejects
	// duplicate node names and must remove the already-written first node.
	pack, err := EncodeSubscription([]string{first, second}, SubscriptionFormatBase64)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	dest := filepath.Join(root, "not-created")
	if _, err = ImportFleetSubscription(pack, dest, "127.0.0.1:7080"); err == nil || !strings.Contains(err.Error(), "duplicate node name") {
		t.Fatalf("duplicate names: got %v", err)
	}
	if _, err = os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatalf("failed import left destination: %v", err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("failed import left staging files: %v %v", entries, err)
	}
	// Invalid destination metadata is diagnosed after decoding but before any
	// filesystem change. An empty listen address is rejected by fleet rules.
	if _, err = ImportFleetSubscription(pack[:1], dest, ""); err == nil {
		t.Fatal("empty invalid pack accepted")
	}
	other, err := EncodeSubscription([]string{first}, SubscriptionFormatPlain)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = ImportFleetSubscription(other, dest, ""); err == nil {
		t.Fatal("empty listen accepted")
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("invalid fleet left files behind: %v %v", entries, err)
	}
}

func TestSubscriptionValidation(t *testing.T) {
	_, a := subscriptionFixture(t, "a")
	link, err := CreateShareLink(a, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = EncodeSubscription(nil, SubscriptionFormatPlain); err == nil {
		t.Fatal("empty link list accepted")
	}
	if _, err = EncodeSubscription([]string{link}, "json"); err == nil {
		t.Fatal("unknown format accepted")
	}
	if _, err = EncodeSubscription([]string{"lc://not-a-link"}, SubscriptionFormatPlain); err == nil {
		t.Fatal("invalid link accepted")
	}
	if _, err = EncodeSubscription([]string{link + "\n" + link}, SubscriptionFormatPlain); err == nil {
		t.Fatal("multi-line entry accepted")
	}
	encoded, err := EncodeSubscription([]string{link}, SubscriptionFormatBase64)
	if err != nil {
		t.Fatal(err)
	}
	// Standard base64 is accepted without padding and with whitespace folding.
	unpadded := strings.NewReplacer("=", "", "\r", "", "\n", "").Replace(string(encoded))
	for _, input := range []string{unpadded, " \n" + unpadded[:20] + "\r\n" + unpadded[20:] + " \n"} {
		parsed, err := ParseSubscription([]byte(input))
		if err != nil || len(parsed) != 1 || parsed[0].Name != "a" {
			t.Fatalf("unpadded or folded pack rejected: %v", err)
		}
	}
	for name, input := range map[string][]byte{
		"empty":        nil,
		"whitespace":   []byte(" \n\t"),
		"short":        encoded[:1],
		"bad-base64":   []byte("%%%%"),
		"decoded-junk": []byte("aGVsbG8="),
		"bad-entry":    []byte(link + "\nnot-a-link\n"),
		"too-many":     []byte(strings.Repeat(link+"\n", maxFleetNodes+1)),
	} {
		if _, err = ParseSubscription(input); err == nil {
			t.Fatalf("%s pack accepted", name)
		}
	}
	if _, err = ParseSubscription(make([]byte, maxSubscriptionInputBytes+1)); err == nil {
		t.Fatal("oversized pack accepted")
	}
	root := t.TempDir()
	out := filepath.Join(root, "pack.txt")
	if err = WriteSubscriptionFile(out, []byte(link+"\n")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(out)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("pack permissions: info=%v err=%v", info, err)
	}
	if err = WriteSubscriptionFile(out, []byte(link+"\n")); err == nil {
		t.Fatal("subscription file overwritten")
	}
	if _, err = LoadSubscriptionFile(filepath.Join(root, "missing")); err == nil {
		t.Fatal("missing pack loaded")
	}
}
