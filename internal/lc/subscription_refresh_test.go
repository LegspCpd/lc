package lc

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func subscriptionRefreshPack(t *testing.T, format string, names ...string) []byte {
	t.Helper()
	links := make([]string, 0, len(names))
	for i, name := range names {
		_, cfg := subscriptionFixture(t, fmt.Sprintf("refresh-source-%d", i))
		link, err := CreateShareLink(cfg, name)
		if err != nil {
			t.Fatal(err)
		}
		links = append(links, link)
	}
	pack, err := EncodeSubscription(links, format)
	if err != nil {
		t.Fatal(err)
	}
	return pack
}

func subscriptionRefreshDirNames(t *testing.T, root string) string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return strings.Join(names, ",")
}

func subscriptionRefreshDigest(data []byte) string {
	sum := sha256.Sum256(data)
	return fmt.Sprintf("%x", sum[:])
}

func TestRefreshSubscriptionCreatesPrivateManagedDirectoryAndIsIdempotent(t *testing.T) {
	pack := subscriptionRefreshPack(t, SubscriptionFormatBase64, "alpha", "beta")
	root := t.TempDir()
	dir := filepath.Join(root, "managed")
	listen := "127.0.0.1:7310"
	result, err := RefreshSubscription(pack, dir, listen)
	if err != nil {
		t.Fatalf("initial RefreshSubscription: %v", err)
	}
	if !result.Created || !result.Changed || result.Nodes != 2 {
		t.Fatalf("initial result = %+v, want created/changed with two nodes", result)
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("managed directory is not private 0700: info=%v err=%v", info, err)
	}
	cfg, err := LoadFleetConfig(filepath.Join(dir, "fleet.json"))
	if err != nil {
		t.Fatalf("LoadFleetConfig: %v", err)
	}
	if cfg.Listen != listen || cfg.Strategy != "priority" || len(cfg.Nodes) != 2 || cfg.Nodes[0].Name != "alpha" || cfg.Nodes[1].Name != "beta" {
		t.Fatalf("unexpected managed fleet: %+v", cfg)
	}
	for i, node := range cfg.Nodes {
		if _, err := LoadClientConfig(node.ConfigFile); err != nil {
			t.Fatalf("load imported node %d: %v", i+1, err)
		}
	}
	marker := filepath.Join(dir, subscriptionRefreshStateFile)
	if info, err := os.Lstat(marker); err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
		t.Fatalf("managed marker is not a private regular file: info=%v err=%v", info, err)
	}
	state, err := readSubscriptionRefreshState(dir)
	if err != nil {
		t.Fatalf("read managed state: %v", err)
	}
	if state.Format != subscriptionRefreshStateFormat || state.PackSHA256 != subscriptionRefreshDigest(pack) || state.Listen != listen {
		t.Fatalf("unexpected managed state: %+v", state)
	}
	if names := subscriptionRefreshDirNames(t, root); names != "managed" {
		t.Fatalf("parent entries after creation = %q, want only managed", names)
	}

	// If the reconciled bytes and listener match, the follower must not touch
	// the directory. Pin the marker's mtime so even a same-content rewrite is
	// observable without relying on filesystem timestamps with coarse ticks.
	pinned := time.Unix(1700000000, 0)
	if err := os.Chtimes(marker, pinned, pinned); err != nil {
		t.Fatal(err)
	}
	result, err = RefreshSubscription(pack, dir, listen)
	if err != nil {
		t.Fatalf("unchanged RefreshSubscription: %v", err)
	}
	if result.Created || result.Changed || result.Nodes != 2 {
		t.Fatalf("unchanged result = %+v, want neither created nor changed with two nodes", result)
	}
	if info, err := os.Lstat(marker); err != nil || !info.ModTime().Equal(pinned) {
		t.Fatalf("unchanged refresh rewrote the marker: info=%v err=%v", info, err)
	}
	if names := subscriptionRefreshDirNames(t, root); names != "managed" {
		t.Fatalf("parent entries after unchanged refresh = %q, want only managed", names)
	}
}

func TestRefreshSubscriptionReplacesChangedPackAndListen(t *testing.T) {
	first := subscriptionRefreshPack(t, SubscriptionFormatBase64, "alpha", "beta")
	second := subscriptionRefreshPack(t, SubscriptionFormatPlain, "gamma")
	root := t.TempDir()
	dir := filepath.Join(root, "managed")
	listen := "127.0.0.1:7320"
	if _, err := RefreshSubscription(first, dir, listen); err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(dir, "old-sentinel")
	if err := os.WriteFile(sentinel, []byte("from previous generation"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := RefreshSubscription(second, dir, listen)
	if err != nil {
		t.Fatalf("replace with changed pack: %v", err)
	}
	if result.Created || !result.Changed || result.Nodes != 1 {
		t.Fatalf("changed-pack result = %+v, want changed update with one node", result)
	}
	cfg, err := LoadFleetConfig(filepath.Join(dir, "fleet.json"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Listen != listen || len(cfg.Nodes) != 1 || cfg.Nodes[0].Name != "gamma" {
		t.Fatalf("updated fleet = %+v", cfg)
	}
	if _, err := os.Lstat(sentinel); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("previous generation content survived replacement: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, "node-02")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a node absent from the new pack survived replacement: %v", err)
	}
	state, err := readSubscriptionRefreshState(dir)
	if err != nil || state.PackSHA256 != subscriptionRefreshDigest(second) {
		t.Fatalf("updated marker = %+v err=%v", state, err)
	}
	if names := subscriptionRefreshDirNames(t, root); names != "managed" {
		t.Fatalf("parent entries after replacement = %q, want no leftover backup", names)
	}

	newListen := "127.0.0.1:7321"
	result, err = RefreshSubscription(second, dir, newListen)
	if err != nil {
		t.Fatalf("replace with changed listen: %v", err)
	}
	if result.Created || !result.Changed || result.Nodes != 1 {
		t.Fatalf("changed-listen result = %+v, want changed update with one node", result)
	}
	cfg, err = LoadFleetConfig(filepath.Join(dir, "fleet.json"))
	if err != nil || cfg.Listen != newListen || len(cfg.Nodes) != 1 || cfg.Nodes[0].Name != "gamma" {
		t.Fatalf("fleet after listener change = %+v err=%v", cfg, err)
	}
	state, err = readSubscriptionRefreshState(dir)
	if err != nil || state.Listen != newListen || state.PackSHA256 != subscriptionRefreshDigest(second) {
		t.Fatalf("marker after listener change = %+v err=%v", state, err)
	}
	if names := subscriptionRefreshDirNames(t, root); names != "managed" {
		t.Fatalf("parent entries after listener change = %q, want only managed", names)
	}
	result, err = RefreshSubscription(second, dir, newListen)
	if err != nil || result.Changed || result.Nodes != 1 {
		t.Fatalf("same pack and listener should be unchanged: result=%+v err=%v", result, err)
	}
}

func TestRefreshSubscriptionFailuresLeaveLastGoodDirectoryIntact(t *testing.T) {
	oldPack := subscriptionRefreshPack(t, SubscriptionFormatPlain, "alpha", "beta")
	newPack := subscriptionRefreshPack(t, SubscriptionFormatBase64, "gamma")
	root := t.TempDir()
	dir := filepath.Join(root, "managed")
	listen := "127.0.0.1:7330"
	if _, err := RefreshSubscription(oldPack, dir, listen); err != nil {
		t.Fatal(err)
	}
	fleetPath := filepath.Join(dir, "fleet.json")
	markerPath := filepath.Join(dir, subscriptionRefreshStateFile)
	beforeFleet, err := os.ReadFile(fleetPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeMarker, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, listen string
		data         []byte
		want         string
	}{
		{name: "empty-pack", data: nil, listen: listen, want: "input is empty"},
		{name: "not-a-pack", data: []byte("not an lc subscription\n"), listen: listen, want: "lc subscription"},
		{name: "invalid-listen-during-materialization", data: newPack, listen: " ", want: "listen is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			result, err := RefreshSubscription(tc.data, dir, tc.listen)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("RefreshSubscription error = %v, want text %q", err, tc.want)
			}
			if result.Changed || result.Created {
				t.Fatalf("failed refresh reported a change: %+v", result)
			}
			afterFleet, readErr := os.ReadFile(fleetPath)
			if readErr != nil || !bytes.Equal(afterFleet, beforeFleet) {
				t.Fatalf("failed refresh changed fleet.json: err=%v", readErr)
			}
			afterMarker, readErr := os.ReadFile(markerPath)
			if readErr != nil || !bytes.Equal(afterMarker, beforeMarker) {
				t.Fatalf("failed refresh changed the managed marker: err=%v", readErr)
			}
			if names := subscriptionRefreshDirNames(t, root); names != "managed" {
				t.Fatalf("failed refresh left staging entries: %q", names)
			}
		})
	}
}

func TestRefreshSubscriptionRefusesUnmanagedOrTamperedDirectories(t *testing.T) {
	pack := subscriptionRefreshPack(t, SubscriptionFormatPlain, "alpha")
	listen := "127.0.0.1:7340"

	t.Run("manual-one-shot-import", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, "manual")
		if _, err := ImportFleetSubscription(pack, dir, listen); err != nil {
			t.Fatal(err)
		}
		before, err := os.ReadFile(filepath.Join(dir, "fleet.json"))
		if err != nil {
			t.Fatal(err)
		}
		result, err := RefreshSubscription(pack, dir, listen)
		if err == nil || !strings.Contains(err.Error(), "without a managed-subscription marker") {
			t.Fatalf("manual import error = %v", err)
		}
		if result.Changed || result.Created {
			t.Fatalf("manual directory reported a change: %+v", result)
		}
		after, readErr := os.ReadFile(filepath.Join(dir, "fleet.json"))
		if readErr != nil || !bytes.Equal(before, after) {
			t.Fatalf("manual directory was modified: err=%v", readErr)
		}
		if names := subscriptionRefreshDirNames(t, root); names != "manual" {
			t.Fatalf("parent entries = %q", names)
		}
	})

	t.Run("unrelated-directory", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, "unrelated")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		sentinel := filepath.Join(dir, "keep.txt")
		if err := os.WriteFile(sentinel, []byte("operator files"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := RefreshSubscription(pack, dir, listen); err == nil || !strings.Contains(err.Error(), "without a managed-subscription marker") {
			t.Fatalf("unrelated directory error = %v", err)
		}
		if got, err := os.ReadFile(sentinel); err != nil || string(got) != "operator files" {
			t.Fatalf("unrelated directory was modified: data=%q err=%v", got, err)
		}
		if names := subscriptionRefreshDirNames(t, root); names != "unrelated" {
			t.Fatalf("parent entries = %q", names)
		}
	})

	t.Run("regular-file-target", func(t *testing.T) {
		root := t.TempDir()
		dir := filepath.Join(root, "not-a-directory")
		if err := os.WriteFile(dir, []byte("existing file"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := RefreshSubscription(pack, dir, listen); err == nil || !strings.Contains(err.Error(), "not a real directory") {
			t.Fatalf("file target error = %v", err)
		}
		if got, err := os.ReadFile(dir); err != nil || string(got) != "existing file" {
			t.Fatalf("file target was modified: data=%q err=%v", got, err)
		}
		if names := subscriptionRefreshDirNames(t, root); names != "not-a-directory" {
			t.Fatalf("parent entries = %q", names)
		}
	})

	t.Run("marker", func(t *testing.T) {
		digest := strings.Repeat("a", 64)
		valid := fmt.Sprintf(`{"format":%q,"pack_sha256":%q,"listen":%q}`, subscriptionRefreshStateFormat, digest, listen)
		cases := []struct {
			name string
			raw  []byte
		}{
			{"malformed", []byte("{")},
			{"trailing-json", []byte(valid + "{}")},
			{"unknown-field", []byte(fmt.Sprintf(`{"format":%q,"pack_sha256":%q,"listen":%q,"source_url":"must-not-be-stored"}`, subscriptionRefreshStateFormat, digest, listen))},
			{"wrong-format", []byte(fmt.Sprintf(`{"format":"lc.subscription.refresh.v0","pack_sha256":%q,"listen":%q}`, digest, listen))},
			{"uppercase-digest", []byte(fmt.Sprintf(`{"format":%q,"pack_sha256":%q,"listen":%q}`, subscriptionRefreshStateFormat, strings.ToUpper(digest), listen))},
			{"short-digest", []byte(fmt.Sprintf(`{"format":%q,"pack_sha256":"abcd","listen":%q}`, subscriptionRefreshStateFormat, listen))},
			{"empty-listen", []byte(fmt.Sprintf(`{"format":%q,"pack_sha256":%q,"listen":" "}`, subscriptionRefreshStateFormat, digest))},
			{"oversized", bytes.Repeat([]byte{'x'}, maxSubscriptionRefreshState+1)},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				root := t.TempDir()
				dir := filepath.Join(root, "managed")
				if _, err := RefreshSubscription(pack, dir, listen); err != nil {
					t.Fatal(err)
				}
				markerPath := filepath.Join(dir, subscriptionRefreshStateFile)
				if err := os.WriteFile(markerPath, tc.raw, 0o600); err != nil {
					t.Fatal(err)
				}
				fleetBefore, err := os.ReadFile(filepath.Join(dir, "fleet.json"))
				if err != nil {
					t.Fatal(err)
				}
				result, err := RefreshSubscription(pack, dir, listen)
				if err == nil || !strings.Contains(err.Error(), "managed") {
					t.Fatalf("tampered marker error = %v", err)
				}
				if result.Changed || result.Created {
					t.Fatalf("tampered marker reported a change: %+v", result)
				}
				fleetAfter, readErr := os.ReadFile(filepath.Join(dir, "fleet.json"))
				if readErr != nil || !bytes.Equal(fleetBefore, fleetAfter) {
					t.Fatalf("tampered marker caused a directory change: err=%v", readErr)
				}
				if names := subscriptionRefreshDirNames(t, root); names != "managed" {
					t.Fatalf("tampered marker left staging entries: %q", names)
				}
			})
		}
	})
}

func TestFollowSubscriptionRetriesAndReconcilesChanges(t *testing.T) {
	first := subscriptionRefreshPack(t, SubscriptionFormatBase64, "alpha", "beta")
	second := subscriptionRefreshPack(t, SubscriptionFormatPlain, "gamma")
	root := t.TempDir()
	dir := filepath.Join(root, "managed")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	calls := 0
	var results []SubscriptionRefreshResult
	var failures []string
	err := FollowSubscription(ctx, SubscriptionFollowOptions{
		Dir:      dir,
		Listen:   "127.0.0.1:7350",
		Interval: 2 * time.Millisecond,
		Fetch: func(ctx context.Context) ([]byte, error) {
			calls++
			switch calls {
			case 1:
				return nil, errors.New("initial fetch failure")
			case 2:
				return append([]byte(nil), first...), nil
			case 3:
				return nil, errors.New("transient fetch failure")
			case 4:
				return append([]byte(nil), second...), nil
			case 5:
				return append([]byte(nil), second...), nil
			default:
				return nil, errors.New("unexpected extra fetch")
			}
		},
		OnResult: func(result SubscriptionRefreshResult) {
			results = append(results, result)
			if len(results) == 3 {
				cancel()
			}
		},
		OnError: func(err error) {
			failures = append(failures, err.Error())
		},
	})
	if err != nil {
		t.Fatalf("FollowSubscription: %v", err)
	}
	if calls != 5 {
		t.Fatalf("fetch calls = %d, want 5 sequential attempts", calls)
	}
	wantResults := []SubscriptionRefreshResult{
		{Created: true, Changed: true, Nodes: 2},
		{Created: false, Changed: true, Nodes: 1},
		{Created: false, Changed: false, Nodes: 1},
	}
	if len(results) != len(wantResults) {
		t.Fatalf("results = %+v, want %+v", results, wantResults)
	}
	for i := range wantResults {
		if results[i] != wantResults[i] {
			t.Fatalf("result %d = %+v, want %+v", i, results[i], wantResults[i])
		}
	}
	wantFailures := []string{"initial fetch failure", "transient fetch failure"}
	if len(failures) != len(wantFailures) || failures[0] != wantFailures[0] || failures[1] != wantFailures[1] {
		t.Fatalf("reported failures = %q, want %q", failures, wantFailures)
	}
	cfg, err := LoadFleetConfig(filepath.Join(dir, "fleet.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Nodes) != 1 || cfg.Nodes[0].Name != "gamma" {
		t.Fatalf("final managed fleet = %+v, want only the last good update", cfg)
	}
	state, err := readSubscriptionRefreshState(dir)
	if err != nil || state.PackSHA256 != subscriptionRefreshDigest(second) {
		t.Fatalf("final marker = %+v err=%v", state, err)
	}
	if names := subscriptionRefreshDirNames(t, root); names != "managed" {
		t.Fatalf("parent entries after follow = %q, want only managed", names)
	}
}

func TestFollowSubscriptionCancellationDuringFetchIsQuiet(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	started := make(chan struct{})
	done := make(chan error, 1)
	onResultCalls, onErrorCalls := 0, 0
	dir := filepath.Join(t.TempDir(), "never-written")
	go func() {
		done <- FollowSubscription(ctx, SubscriptionFollowOptions{
			Dir:      dir,
			Listen:   "127.0.0.1:7360",
			Interval: time.Hour,
			Fetch: func(ctx context.Context) ([]byte, error) {
				close(started)
				<-ctx.Done()
				return nil, ctx.Err()
			},
			OnResult: func(SubscriptionRefreshResult) { onResultCalls++ },
			OnError:  func(error) { onErrorCalls++ },
		})
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("follower never called Fetch")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("canceled follower returned error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("follower did not stop after cancellation")
	}
	if onResultCalls != 0 || onErrorCalls != 0 {
		t.Fatalf("canceled fetch callbacks: results=%d errors=%d, want both zero", onResultCalls, onErrorCalls)
	}
}

func TestFollowSubscriptionRejectsInvalidOptions(t *testing.T) {
	fetch := func(context.Context) ([]byte, error) { return nil, nil }
	cases := []struct {
		name string
		opts SubscriptionFollowOptions
	}{
		{name: "empty-dir", opts: SubscriptionFollowOptions{Dir: " ", Interval: time.Second, Fetch: fetch}},
		{name: "zero-interval", opts: SubscriptionFollowOptions{Dir: "managed", Interval: 0, Fetch: fetch}},
		{name: "negative-interval", opts: SubscriptionFollowOptions{Dir: "managed", Interval: -time.Second, Fetch: fetch}},
		{name: "missing-fetch", opts: SubscriptionFollowOptions{Dir: "managed", Interval: time.Second}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := FollowSubscription(context.Background(), tc.opts); err == nil {
				t.Fatal("invalid follower options were accepted")
			}
		})
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	err := FollowSubscription(canceled, SubscriptionFollowOptions{
		Dir: "managed", Interval: time.Second,
		Fetch: func(context.Context) ([]byte, error) {
			called = true
			return nil, nil
		},
	})
	if err != nil || called {
		t.Fatalf("already-canceled follower: err=%v called=%v, want nil/false", err, called)
	}
}
