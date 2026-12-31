package lc

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func writeRankedFleetFixture(t *testing.T, path, raw string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(raw), mode); err != nil {
		t.Fatal(err)
	}
}

func decodeRankedFleetConfig(t *testing.T, raw []byte) FleetConfig {
	t.Helper()
	var cfg FleetConfig
	if err := decodeStrict(raw, &cfg); err != nil {
		t.Fatalf("decode ranked fleet: %v", err)
	}
	return cfg
}

func TestEncodeRankedFleetReordersEnabledOnlyAndPreservesSource(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "fleet.json")
	output := filepath.Join(dir, "candidate.json")
	raw := `{
  "listen": "127.0.0.1:1080",
  "lc_socks_username": "alice",
  "lc_socks_password": "local-secret",
  "strategy": "round-robin",
  "cooldown_seconds": 17,
  "recovery_probe_seconds": 9,
  "nodes": [
    {"name":"alpha","config_file":"nodes/alpha.json"},
    {"name":"off","config_file":"nodes/off.json","disabled":true},
    {"name":"beta","config_file":"/abs/beta.json"},
    {"name":"gamma","config_file":"./nodes/../nodes/gamma.json"}
  ]
}`
	writeRankedFleetFixture(t, source, raw, 0o640)
	before, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}

	encoded, err := EncodeRankedFleet(source, output, []string{"gamma", "alpha", "beta"})
	if err != nil {
		t.Fatalf("EncodeRankedFleet: %v", err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("EncodeRankedFleet wrote the destination: %v", err)
	}
	want := FleetConfig{
		Listen:               "127.0.0.1:1080",
		SocksUsername:        "alice",
		SocksPassword:        "local-secret",
		Strategy:             "round-robin",
		CooldownSeconds:      17,
		RecoveryProbeSeconds: 9,
		Nodes: []FleetNodeConfig{
			{Name: "gamma", ConfigFile: "./nodes/../nodes/gamma.json"},
			{Name: "alpha", ConfigFile: "nodes/alpha.json"},
			{Name: "beta", ConfigFile: "/abs/beta.json"},
			{Name: "off", ConfigFile: "nodes/off.json", Disabled: true},
		},
	}
	if got := decodeRankedFleetConfig(t, encoded); !reflect.DeepEqual(got, want) {
		t.Fatalf("encoded fleet = %+v, want %+v", got, want)
	}

	if err := WriteRankedFleetFile(output, encoded); err != nil {
		t.Fatalf("WriteRankedFleetFile: %v", err)
	}
	afterSource, err := os.ReadFile(source)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, afterSource) {
		t.Fatal("ranked snapshot changed the source fleet")
	}
	afterOutput, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(encoded, afterOutput) {
		t.Fatal("written snapshot differs from encoded bytes")
	}
	info, err := os.Stat(output)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("snapshot mode = %o, want 600", info.Mode().Perm())
	}
}

func TestEncodeRankedFleetDoesNotMaterializeOmittedDefaults(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "fleet.json")
	raw := `{"listen":"127.0.0.1:1080","nodes":[{"name":"a","config_file":"a.json"}]}`
	writeRankedFleetFixture(t, source, raw, 0o600)
	encoded, err := EncodeRankedFleet(source, filepath.Join(dir, "ranked.json"), []string{"a"})
	if err != nil {
		t.Fatalf("EncodeRankedFleet: %v", err)
	}
	text := string(encoded)
	for _, absent := range []string{"strategy", "cooldown_seconds", "recovery_probe_seconds", "disabled", "lc_socks"} {
		if strings.Contains(text, absent) {
			t.Errorf("snapshot materialized omitted field %q: %s", absent, text)
		}
	}
	got := decodeRankedFleetConfig(t, encoded)
	if got.Strategy != "" || got.CooldownSeconds != 0 || got.RecoveryProbeSeconds != 0 {
		t.Fatalf("omitted fields gained values: %+v", got)
	}
}

func TestEncodeRankedFleetRewritesRelativeChildrenForAnotherDirectory(t *testing.T) {
	dir := t.TempDir()
	sourceDir := filepath.Join(dir, "configs")
	outputDir := filepath.Join(dir, "review")
	if err := os.MkdirAll(sourceDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outputDir, 0o700); err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(sourceDir, "fleet.json")
	output := filepath.Join(outputDir, "candidate.json")
	raw := `{
  "listen":"127.0.0.1:1080",
  "nodes":[
    {"name":"alpha","config_file":"nodes/alpha.json"},
    {"name":"off","config_file":"off.json","disabled":true},
    {"name":"beta","config_file":"/somewhere/beta.json"},
    {"name":"gamma","config_file":"../shared/gamma.json"}
  ]
}`
	writeRankedFleetFixture(t, source, raw, 0o600)
	encoded, err := EncodeRankedFleet(source, output, []string{"gamma", "beta", "alpha"})
	if err != nil {
		t.Fatalf("EncodeRankedFleet: %v", err)
	}
	got := decodeRankedFleetConfig(t, encoded)
	wantNodes := []FleetNodeConfig{
		{Name: "gamma", ConfigFile: filepath.Clean(filepath.Join(sourceDir, "../shared/gamma.json"))},
		{Name: "beta", ConfigFile: "/somewhere/beta.json"},
		{Name: "alpha", ConfigFile: filepath.Join(sourceDir, "nodes", "alpha.json")},
		{Name: "off", ConfigFile: filepath.Join(sourceDir, "off.json"), Disabled: true},
	}
	if !reflect.DeepEqual(got.Nodes, wantNodes) {
		t.Fatalf("translated nodes = %+v, want %+v", got.Nodes, wantNodes)
	}
	if err := WriteRankedFleetFile(output, encoded); err != nil {
		t.Fatal(err)
	}
	// Loading from the new directory must resolve every child to the same
	// absolute path selected by EncodeRankedFleet.
	loaded, err := LoadFleetConfig(output)
	if err != nil {
		t.Fatalf("LoadFleetConfig(snapshot): %v", err)
	}
	if !reflect.DeepEqual(loaded.Nodes, wantNodes) {
		t.Fatalf("reloaded nodes = %+v, want %+v", loaded.Nodes, wantNodes)
	}
	if loaded.Strategy != fleetStrategyPriority || loaded.CooldownSeconds != defaultFleetCooldown {
		t.Fatalf("snapshot defaults after load = strategy %q, cooldown %d", loaded.Strategy, loaded.CooldownSeconds)
	}
}

func TestEncodeRankedFleetRejectsIncompleteOrAmbiguousRankings(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "fleet.json")
	raw := `{"listen":"127.0.0.1:1080","nodes":[
		{"name":"alpha","config_file":"a.json"},
		{"name":"off","config_file":"off.json","disabled":true},
		{"name":"beta","config_file":"b.json"},
		{"name":"gamma","config_file":"g.json"}
	]}`
	writeRankedFleetFixture(t, source, raw, 0o600)
	cases := []struct {
		name string
		rank []string
		want string
	}{
		{name: "nil", rank: nil, want: "got 0 ranked nodes, need exactly all 3 enabled nodes"},
		{name: "missing", rank: []string{"alpha", "beta"}, want: "got 2 ranked nodes"},
		{name: "unknown", rank: []string{"alpha", "beta", "delta"}, want: `"delta" is not an enabled node`},
		{name: "disabled", rank: []string{"alpha", "beta", "off"}, want: `"off" is not an enabled node`},
		{name: "duplicate", rank: []string{"alpha", "alpha", "beta"}, want: `duplicate ranked node "alpha"`},
		{name: "too many", rank: []string{"alpha", "beta", "gamma", "extra"}, want: "got 4 ranked nodes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			output := filepath.Join(dir, tc.name+".json")
			if _, err := EncodeRankedFleet(source, output, tc.rank); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("EncodeRankedFleet error = %v, want substring %q", err, tc.want)
			}
			if _, err := os.Stat(output); !os.IsNotExist(err) {
				t.Fatalf("rejected ranking created output: %v", err)
			}
		})
	}
}

func TestEncodeRankedFleetRejectsInvalidPathsAndSource(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "fleet.json")
	writeRankedFleetFixture(t, valid, `{"listen":"127.0.0.1:1080","nodes":[{"name":"a","config_file":"a.json"}]}`, 0o600)
	if _, err := EncodeRankedFleet("", filepath.Join(dir, "out.json"), []string{"a"}); err == nil || !strings.Contains(err.Error(), "source config path is required") {
		t.Fatalf("empty source error = %v", err)
	}
	if _, err := EncodeRankedFleet(valid, "", []string{"a"}); err == nil || !strings.Contains(err.Error(), "output path is required") {
		t.Fatalf("empty output error = %v", err)
	}
	for _, alias := range []string{valid, filepath.Join(dir, ".", "fleet.json")} {
		if _, err := EncodeRankedFleet(valid, alias, []string{"a"}); err == nil || !strings.Contains(err.Error(), "not the source config") {
			t.Fatalf("same-path output %q error = %v", alias, err)
		}
	}
	unknown := filepath.Join(dir, "unknown.json")
	writeRankedFleetFixture(t, unknown, `{"listen":"127.0.0.1:1080","unknown":true,"nodes":[{"name":"a","config_file":"a.json"}]}`, 0o600)
	if _, err := EncodeRankedFleet(unknown, filepath.Join(dir, "out.json"), []string{"a"}); err == nil || !strings.Contains(err.Error(), "decode fleet config") {
		t.Fatalf("unknown source field error = %v", err)
	}
	allOff := filepath.Join(dir, "off.json")
	writeRankedFleetFixture(t, allOff, `{"listen":"127.0.0.1:1080","nodes":[{"name":"a","config_file":"a.json","disabled":true}]}`, 0o600)
	if _, err := EncodeRankedFleet(allOff, filepath.Join(dir, "out.json"), nil); err == nil || !strings.Contains(err.Error(), "at least one node must be enabled") {
		t.Fatalf("all-disabled source error = %v", err)
	}
	if _, err := EncodeRankedFleet(filepath.Join(dir, "missing.json"), filepath.Join(dir, "out.json"), []string{"a"}); !os.IsNotExist(err) {
		t.Fatalf("missing source error = %v", err)
	}
}

func TestWriteRankedFleetFileIsExclusiveAndValidatesSize(t *testing.T) {
	dir := t.TempDir()
	if err := WriteRankedFleetFile("", []byte("{}")); err == nil || !strings.Contains(err.Error(), "output path is required") {
		t.Fatalf("empty path error = %v", err)
	}
	for _, size := range []int{0, maxRankedFleetSnapshotBytes + 1} {
		path := filepath.Join(dir, "size.json")
		if err := WriteRankedFleetFile(path, make([]byte, size)); err == nil || !strings.Contains(err.Error(), "snapshot must be") {
			t.Fatalf("size %d error = %v", size, err)
		}
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("size %d created output: %v", size, err)
		}
	}

	existing := filepath.Join(dir, "existing.json")
	original := []byte("original content\n")
	writeRankedFleetFixture(t, existing, string(original), 0o644)
	if err := WriteRankedFleetFile(existing, []byte("replacement")); err == nil || !os.IsExist(err) {
		t.Fatalf("existing destination error = %v", err)
	}
	if got, err := os.ReadFile(existing); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("existing destination changed: %q, %v", got, err)
	}

	target := filepath.Join(dir, "target.json")
	writeRankedFleetFixture(t, target, string(original), 0o644)
	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteRankedFleetFile(link, []byte("replacement")); err == nil || !os.IsExist(err) {
		t.Fatalf("symlink destination error = %v", err)
	}
	if got, err := os.ReadFile(target); err != nil || !bytes.Equal(got, original) {
		t.Fatalf("symlink target changed: %q, %v", got, err)
	}
	info, err := os.Lstat(link)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink destination was replaced: %v, %v", info, err)
	}

	missingParent := filepath.Join(dir, "missing", "snapshot.json")
	if err := WriteRankedFleetFile(missingParent, []byte("{}")); err == nil {
		t.Fatal("missing parent unexpectedly accepted")
	}
	if _, err := os.Stat(missingParent); !os.IsNotExist(err) {
		t.Fatalf("failed write left an output: %v", err)
	}
}

func TestRankedFleetEncodingKeepsJSONStringsLiteral(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "fleet.json")
	raw := `{"listen":"127.0.0.1:1080","lc_socks_username":"a<b>&c","lc_socks_password":"d>e&f","nodes":[{"name":"one","config_file":"a&b.json"}]}`
	// The fixture itself is valid strict JSON; preserve literal characters in
	// the generated snapshot instead of HTML-escaping them.
	writeRankedFleetFixture(t, source, raw, 0o600)
	encoded, err := EncodeRankedFleet(source, filepath.Join(dir, "ranked.json"), []string{"one"})
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(encoded, []byte(`\u003c`)) || bytes.Contains(encoded, []byte(`\u0026`)) {
		t.Fatalf("snapshot HTML-escaped a literal string: %s", encoded)
	}
	var decoded FleetConfig
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatalf("decode escaped snapshot: %v", err)
	}
	if decoded.SocksUsername != "a<b>&c" || decoded.Nodes[0].ConfigFile != "a&b.json" {
		t.Fatalf("literal strings changed: %+v", decoded)
	}
	if decoded.SocksPassword != "d>e&f" {
		t.Fatalf("literal password changed: %+v", decoded)
	}
}
