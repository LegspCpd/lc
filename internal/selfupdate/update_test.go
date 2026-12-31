package selfupdate

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type releaseFixture struct {
	server       *httptest.Server
	tag          string
	archive      []byte
	checksum     string
	asset        string
	gets         atomic.Int32
	metadataAuth atomic.Value
	downloadAuth atomic.Value
}

func (f *releaseFixture) handler(w http.ResponseWriter, r *http.Request) {
	rel := release{TagName: f.tag, Assets: []asset{
		{Name: f.asset, URL: f.server.URL + "/download/" + f.asset},
		{Name: f.asset + ".sha256", URL: f.server.URL + "/download/" + f.asset + ".sha256"},
	}}
	switch r.URL.Path {
	case "/releases/latest", "/releases/tags/" + f.tag:
		f.metadataAuth.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rel)
	case "/download/" + f.asset:
		f.downloadAuth.Store(r.Header.Get("Authorization"))
		f.gets.Add(1)
		_, _ = w.Write(f.archive)
	case "/download/" + f.asset + ".sha256":
		f.downloadAuth.Store(r.Header.Get("Authorization"))
		f.gets.Add(1)
		_, _ = w.Write([]byte(f.checksum + "  " + f.asset + "\n"))
	default:
		http.NotFound(w, r)
	}
}

func newReleaseFixture(t *testing.T, tag string) *releaseFixture {
	t.Helper()
	asset := fmt.Sprintf("lc-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	f := &releaseFixture{tag: tag, asset: asset, archive: releaseArchive(t, tag, "new-lc", "new-lcd")}
	sum := sha256.Sum256(f.archive)
	f.checksum = hex.EncodeToString(sum[:])
	f.server = httptest.NewServer(http.HandlerFunc(f.handler))
	t.Cleanup(f.server.Close)
	return f
}

func releaseArchive(t *testing.T, tag, lcBody, lcdBody string) []byte {
	t.Helper()
	return releaseArchiveWithExtraMembers(t, tag, lcBody, lcdBody, 0)
}

// releaseArchiveWithExtraMembers adds benign documentation members after the
// four baseline entries (root directory, lc, lcd and README.md).
func releaseArchiveWithExtraMembers(t *testing.T, tag, lcBody, lcdBody string, extraMembers int) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	root := fmt.Sprintf("lc-%s-%s", runtime.GOOS, runtime.GOARCH)
	type archiveEntry struct {
		name string
		body string
	}
	entries := []archiveEntry{
		{root + "/", ""},
		{root + "/lc", lcBody + " " + tag},
		{root + "/lcd", lcdBody + " " + tag},
		{root + "/README.md", "release documentation"},
	}
	for i := 0; i < extraMembers; i++ {
		entries = append(entries, archiveEntry{
			name: fmt.Sprintf("%s/docs/runbook-%03d.md", root, i),
			body: "operator documentation",
		})
	}
	for _, entry := range entries {
		kind := byte(tar.TypeReg)
		if strings.HasSuffix(entry.name, "/") {
			kind = tar.TypeDir
		}
		hdr := &tar.Header{Name: entry.name, Mode: 0o755, Size: int64(len(entry.body)), Typeflag: kind, ModTime: time.Unix(0, 0)}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if kind == tar.TypeReg {
			if _, err := tw.Write([]byte(entry.body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtractBinariesArchiveEntryCeiling(t *testing.T) {
	const tag = "v3.1.0"
	for _, tc := range []struct {
		name    string
		total   int
		tooMany bool
	}{
		{name: "at ceiling", total: maxArchiveEntries},
		{name: "one over ceiling", total: maxArchiveEntries + 1, tooMany: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			archive := releaseArchiveWithExtraMembers(t, tag, "new-lc", "new-lcd", tc.total-4)
			archivePath := filepath.Join(t.TempDir(), "release.tar.gz")
			if err := os.WriteFile(archivePath, archive, 0o600); err != nil {
				t.Fatal(err)
			}
			stage := t.TempDir()
			found, err := extractBinaries(archivePath, stage, tag)
			if tc.tooMany {
				if err == nil || !strings.Contains(err.Error(), "too many entries") {
					t.Fatalf("extractBinaries error = %v, want too many entries", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("extractBinaries: %v", err)
			}
			for name, want := range map[string]string{"lc": "new-lc " + tag, "lcd": "new-lcd " + tag} {
				if found[name] == "" {
					t.Fatalf("%s was not extracted", name)
				}
				got, readErr := os.ReadFile(found[name])
				if readErr != nil {
					t.Fatal(readErr)
				}
				if string(got) != want {
					t.Fatalf("%s content = %q, want %q", name, got, want)
				}
			}
		})
	}
}

func writeInstalled(t *testing.T, dir, lcBody, lcdBody string, lcMode, lcdMode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "lc"), []byte(lcBody), lcMode); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lcd"), []byte(lcdBody), lcdMode); err != nil {
		t.Fatal(err)
	}
}

func readInstalled(t *testing.T, dir, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func testOptions(f *releaseFixture, dir, current string, verify func(context.Context, string, string, string) error) Options {
	return Options{
		CurrentVersion: current, APIBase: f.server.URL, Client: f.server.Client(),
		BinDir: dir, Verify: verify,
	}
}

func noVerify(context.Context, string, string, string) error { return nil }

func assertNoStageLeftovers(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".lc-") {
			t.Fatalf("staging or rollback leftover: %s", entry.Name())
		}
	}
}

func TestCheckOnlyDoesNotDownloadOrModify(t *testing.T) {
	f := newReleaseFixture(t, "v3.1.0")
	dir := t.TempDir()
	writeInstalled(t, dir, "old-lc", "old-lcd", 0o750, 0o700)
	opts := testOptions(f, dir, "v2.6.0", noVerify)
	opts.CheckOnly = true
	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Available || result.Updated || result.TargetVersion != "v3.1.0" {
		t.Fatalf("unexpected check result: %+v", result)
	}
	if f.gets.Load() != 0 {
		t.Fatalf("check downloaded %d artifacts", f.gets.Load())
	}
	if got := readInstalled(t, dir, "lc"); got != "old-lc" {
		t.Fatalf("lc modified by check: %q", got)
	}
	if got := readInstalled(t, dir, "lcd"); got != "old-lcd" {
		t.Fatalf("lcd modified by check: %q", got)
	}
	if got := f.metadataAuth.Load(); got != "" {
		t.Fatalf("anonymous metadata request sent Authorization: %v", got)
	}
}

func TestUpdateAuthenticatesOnlyMetadataRequest(t *testing.T) {
	f := newReleaseFixture(t, "v3.1.0")
	dir := t.TempDir()
	writeInstalled(t, dir, "old-lc", "old-lcd", 0o750, 0o700)
	const secret = "test-update-token-not-for-logs"
	opts := testOptions(f, dir, "v2.6.0", noVerify)
	opts.Token = "  " + secret + "\n"
	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("authenticated update failed: %v", err)
	}
	if !result.Updated {
		t.Fatalf("authenticated update did not replace binaries: %+v", result)
	}
	if got := f.metadataAuth.Load(); got != "Bearer "+secret {
		t.Fatalf("metadata Authorization = %q", got)
	}
	if got := f.downloadAuth.Load(); got != "" {
		t.Fatalf("artifact download received Authorization: %v", got)
	}
	if f.gets.Load() != 2 {
		t.Fatalf("downloaded %d artifacts, want archive + checksum", f.gets.Load())
	}
}

func TestMetadataRateLimitGuidanceDoesNotExposeToken(t *testing.T) {
	const secret = "test-rate-limit-token-do-not-print"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+secret {
			t.Errorf("metadata Authorization = %q", got)
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	t.Cleanup(server.Close)
	opts := Options{
		CurrentVersion: "v2.13.0", Repo: "LegspCpd/lc", APIBase: server.URL,
		Client: server.Client(), Token: secret, CheckOnly: true,
		Verify: noVerify,
	}
	_, err := Run(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "HTTP 403") || !strings.Contains(err.Error(), "rate limit") {
		t.Fatalf("403 error = %v", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal("403 error exposed the metadata token")
	}
}

func TestUpdateVerifiesAndReplacesBothBinaries(t *testing.T) {
	f := newReleaseFixture(t, "v3.1.0")
	dir := t.TempDir()
	writeInstalled(t, dir, "old-lc", "old-lcd", 0o750, 0o700)
	var verified []string
	opts := testOptions(f, dir, "v2.6.0", func(_ context.Context, binary, name, want string) error {
		verified = append(verified, name+"="+want)
		raw, err := os.ReadFile(binary)
		if err != nil {
			return err
		}
		if !strings.Contains(string(raw), want) {
			return errors.New("candidate lacks requested version")
		}
		return nil
	})
	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatalf("update failed: %v", err)
	}
	if !result.Available || !result.Updated || result.RolledBack {
		t.Fatalf("unexpected update result: %+v", result)
	}
	if strings.Join(verified, ",") != "lc=v3.1.0,lcd=v3.1.0" {
		t.Fatalf("candidates verified = %v", verified)
	}
	if got := readInstalled(t, dir, "lc"); got != "new-lc v3.1.0" {
		t.Fatalf("installed lc = %q", got)
	}
	if got := readInstalled(t, dir, "lcd"); got != "new-lcd v3.1.0" {
		t.Fatalf("installed lcd = %q", got)
	}
	for name, want := range map[string]os.FileMode{"lc": 0o750, "lcd": 0o700} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("%s mode = %o, want %o", name, info.Mode().Perm(), want)
		}
	}
	if f.gets.Load() != 2 {
		t.Fatalf("downloaded %d artifacts, want archive + checksum", f.gets.Load())
	}
	assertNoStageLeftovers(t, dir)
}

func TestUpdateRejectsChecksumMismatchBeforeReplacing(t *testing.T) {
	f := newReleaseFixture(t, "v3.1.0")
	f.checksum = strings.Repeat("00", sha256.Size)
	dir := t.TempDir()
	writeInstalled(t, dir, "old-lc", "old-lcd", 0o755, 0o755)
	result, err := Run(context.Background(), testOptions(f, dir, "v2.6.0", noVerify))
	if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("expected checksum rejection, got result=%+v err=%v", result, err)
	}
	if result.Updated || result.RolledBack {
		t.Fatalf("unexpected result after checksum failure: %+v", result)
	}
	if readInstalled(t, dir, "lc") != "old-lc" || readInstalled(t, dir, "lcd") != "old-lcd" {
		t.Fatal("binaries changed after checksum failure")
	}
	assertNoStageLeftovers(t, dir)
}

func TestUpdateRollsBackWhenSecondReplacementFails(t *testing.T) {
	f := newReleaseFixture(t, "v3.1.0")
	dir := t.TempDir()
	writeInstalled(t, dir, "old-lc", "old-lcd", 0o750, 0o711)
	opts := testOptions(f, dir, "v2.6.0", noVerify)
	var injected bool
	opts.replace = func(oldPath, newPath string) error {
		if !injected && filepath.Base(oldPath) == "lcd" && filepath.Base(newPath) == "lcd" {
			injected = true
			return errors.New("injected second rename failure")
		}
		return os.Rename(oldPath, newPath)
	}
	result, err := Run(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "injected second rename failure") {
		t.Fatalf("expected injected replacement error, got result=%+v err=%v", result, err)
	}
	if !result.RolledBack || result.Updated {
		t.Fatalf("expected successful rollback result, got %+v", result)
	}
	if got := readInstalled(t, dir, "lc"); got != "old-lc" {
		t.Fatalf("lc was not rolled back: %q", got)
	}
	if got := readInstalled(t, dir, "lcd"); got != "old-lcd" {
		t.Fatalf("lcd was not rolled back: %q", got)
	}
	for name, want := range map[string]os.FileMode{"lc": 0o750, "lcd": 0o711} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != want {
			t.Fatalf("restored %s mode = %o, want %o", name, info.Mode().Perm(), want)
		}
	}
	assertNoStageLeftovers(t, dir)
}

func TestSameVersionSkipsUnlessForced(t *testing.T) {
	f := newReleaseFixture(t, "v2.6.0")
	dir := t.TempDir()
	writeInstalled(t, dir, "old-lc", "old-lcd", 0o755, 0o755)
	opts := testOptions(f, dir, "v2.6.0", noVerify)
	result, err := Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if result.Available || result.Updated || f.gets.Load() != 0 {
		t.Fatalf("same version was not skipped: result=%+v gets=%d", result, f.gets.Load())
	}
	opts.Force = true
	result, err = Run(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Updated || readInstalled(t, dir, "lc") != "new-lc v2.6.0" {
		t.Fatalf("forced reinstall failed: %+v", result)
	}
}

func TestCandidateFailureLeavesInstallationUntouched(t *testing.T) {
	f := newReleaseFixture(t, "v3.1.0")
	dir := t.TempDir()
	writeInstalled(t, dir, "old-lc", "old-lcd", 0o755, 0o755)
	opts := testOptions(f, dir, "v2.6.0", func(_ context.Context, binary, name, want string) error {
		if name == "lcd" {
			return errors.New("cannot execute candidate")
		}
		return nil
	})
	result, err := Run(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "cannot execute candidate") {
		t.Fatalf("expected candidate verification error, got %+v, %v", result, err)
	}
	if readInstalled(t, dir, "lc") != "old-lc" || readInstalled(t, dir, "lcd") != "old-lcd" {
		t.Fatal("installation changed before candidate verification passed")
	}
	assertNoStageLeftovers(t, dir)
}

func TestCompareVersions(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"v2.6.0", "v2.6.0", 0},
		{"2.7.0", "v2.6.9", 1},
		{"v2.6.0", "v2.6.1", -1},
		{"v3.0.0", "v2.99.99", 1},
		{"v2.6.0-rc.1", "v2.6.0", -1},
		{"v2.6.0-rc.2", "v2.6.0-rc.1", 1},
		{"v2.6.0-rc.10", "v2.6.0-rc.2", 1},
		{"v2.6.0-alpha", "v2.6.0-beta", -1},
	}
	for _, tc := range cases {
		got, err := compareVersions(tc.a, tc.b)
		if err != nil || got != tc.want {
			t.Fatalf("compareVersions(%q, %q) = %d, %v; want %d", tc.a, tc.b, got, err, tc.want)
		}
	}
}

func TestParseChecksumRejectsWrongNameAndMalformedDigest(t *testing.T) {
	digest := strings.Repeat("ab", sha256.Size)
	if parsed, err := parseChecksum([]byte(digest+"  archive.tar.gz\n"), "archive.tar.gz"); err != nil || len(parsed) != sha256.Size {
		t.Fatalf("valid checksum rejected: %v", err)
	}
	for _, raw := range []string{"", "xyz  archive.tar.gz", digest + "  other.tar.gz", digest + "  archive.tar.gz extra"} {
		if _, err := parseChecksum([]byte(raw), "archive.tar.gz"); err == nil {
			t.Fatalf("malformed checksum accepted: %q", raw)
		}
	}
}
