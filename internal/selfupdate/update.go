// Package selfupdate implements checksum-verified replacement of the installed
// lc and lcd binaries. It deliberately has no privileged service management:
// callers restart the service themselves after a successful replacement.
package selfupdate

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultRepo      = "LegspCpd/lc"
	maxMetadataBytes = 4 << 20
	maxChecksumBytes = 64 << 10
	maxArchiveBytes  = 160 << 20
	maxBinaryBytes   = 96 << 20
	maxUnpackedBytes = 256 << 20
	// Release archives also carry operator documentation. Keep generous
	// headroom over the current packaging ceiling so adding a runbook does not
	// strand installed clients, while still bounding untrusted tar headers.
	// scripts/package-release.sh independently keeps published archives at or
	// below 64 entries so v2.50.0 clients can upgrade to them.
	maxArchiveEntries     = 512
	verifyTimeout         = 15 * time.Second
	defaultRequestTimeout = 2 * time.Minute
)

// Options controls a check or an update. Zero values select production
// defaults except CurrentVersion, which the CLI supplies.
type Options struct {
	CurrentVersion   string
	RequestedVersion string
	Repo             string
	BinDir           string
	APIBase          string
	// Token is an optional GitHub credential sent only on the release metadata
	// request. It is never attached to archive or checksum downloads.
	Token     string
	CheckOnly bool
	Force     bool
	Client    *http.Client
	Verify    func(ctx context.Context, binary, name, wantVersion string) error
	replace   func(oldPath, newPath string) error
}

// Result describes what Run discovered or changed.
type Result struct {
	CurrentVersion string `json:"current_version"`
	TargetVersion  string `json:"target_version"`
	Available      bool   `json:"available"`
	Updated        bool   `json:"updated"`
	RolledBack     bool   `json:"rolled_back,omitempty"`
}

type release struct {
	TagName    string  `json:"tag_name"`
	Draft      bool    `json:"draft"`
	Prerelease bool    `json:"prerelease"`
	Assets     []asset `json:"assets"`
}

type asset struct {
	Name string `json:"name"`
	URL  string `json:"browser_download_url"`
}

// Run resolves the requested release, compares versions, and (unless CheckOnly)
// downloads, verifies, stages, and replaces both binaries. A failed replacement
// restores every already-replaced binary from its private backup.
func Run(ctx context.Context, opts Options) (result Result, err error) {
	result.CurrentVersion = opts.CurrentVersion
	if opts.Client == nil {
		opts.Client = &http.Client{Timeout: defaultRequestTimeout}
	}
	if opts.Verify == nil {
		opts.Verify = verifyInstalledVersion
	}
	if opts.replace == nil {
		opts.replace = os.Rename
	}
	if opts.Repo == "" {
		opts.Repo = DefaultRepo
	}
	rel, err := fetchRelease(ctx, opts)
	if err != nil {
		return result, err
	}
	result.TargetVersion = rel.TagName
	requested := normalizeVersion(opts.RequestedVersion)
	if requested != "" && requested != "latest" && requested != rel.TagName {
		return result, fmt.Errorf("release API returned %q for requested %q", rel.TagName, requested)
	}
	if opts.RequestedVersion == "" || opts.RequestedVersion == "latest" {
		if rel.Prerelease {
			return result, errors.New("latest release is unexpectedly a prerelease")
		}
	}
	cmp, cmpErr := compareVersions(rel.TagName, opts.CurrentVersion)
	if opts.CurrentVersion == "dev" || opts.CurrentVersion == "" || cmpErr != nil {
		result.Available = rel.TagName != opts.CurrentVersion
	} else {
		result.Available = cmp > 0
	}
	if opts.CheckOnly || (!result.Available && !opts.Force) {
		return result, nil
	}
	if opts.BinDir == "" {
		return result, errors.New("installation directory is empty")
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "android" {
		return result, fmt.Errorf("self-update is unsupported on %s", runtime.GOOS)
	}

	archiveName := fmt.Sprintf("lc-%s-%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	archiveURL, ok := assetURL(rel, archiveName)
	if !ok {
		return result, fmt.Errorf("release %s has no asset %q", rel.TagName, archiveName)
	}
	checksumURL, ok := assetURL(rel, archiveName+".sha256")
	if !ok {
		return result, fmt.Errorf("release %s has no checksum %q", rel.TagName, archiveName+".sha256")
	}
	if err := validateDownloadURL(archiveURL); err != nil {
		return result, fmt.Errorf("archive URL: %w", err)
	}
	if err := validateDownloadURL(checksumURL); err != nil {
		return result, fmt.Errorf("checksum URL: %w", err)
	}
	stage, err := os.MkdirTemp(opts.BinDir, ".lc-update-*")
	if err != nil {
		return result, fmt.Errorf("create staging directory in %s: %w", opts.BinDir, err)
	}
	defer os.RemoveAll(stage)
	archivePath := filepath.Join(stage, "candidate.tar.gz")
	checksumPath := filepath.Join(stage, "candidate.sha256")
	if err := downloadFile(ctx, opts.Client, archiveURL, archivePath, maxArchiveBytes); err != nil {
		return result, fmt.Errorf("download archive: %w", err)
	}
	if err := downloadFile(ctx, opts.Client, checksumURL, checksumPath, maxChecksumBytes); err != nil {
		return result, fmt.Errorf("download checksum: %w", err)
	}
	checksumRaw, err := os.ReadFile(checksumPath)
	if err != nil {
		return result, fmt.Errorf("read checksum: %w", err)
	}
	expected, err := parseChecksum(checksumRaw, archiveName)
	if err != nil {
		return result, err
	}
	if err := verifyFileSHA256(archivePath, expected); err != nil {
		return result, err
	}
	candidates, err := extractBinaries(archivePath, stage, rel.TagName)
	if err != nil {
		return result, err
	}
	for _, name := range []string{"lc", "lcd"} {
		if err := opts.Verify(ctx, candidates[name], name, rel.TagName); err != nil {
			return result, fmt.Errorf("verify candidate %s: %w", name, err)
		}
	}
	backups, modes, err := backupBinaries(opts.BinDir, stage)
	if err != nil {
		return result, err
	}
	rolledBack, err := installBinaries(opts.BinDir, candidates, backups, modes, opts.replace)
	result.RolledBack = rolledBack
	if err != nil {
		return result, err
	}
	result.Updated = true
	return result, nil
}

func fetchRelease(ctx context.Context, opts Options) (release, error) {
	base := strings.TrimRight(opts.APIBase, "/")
	if base == "" {
		base = "https://api.github.com/repos/" + opts.Repo
	}
	requested := normalizeVersion(opts.RequestedVersion)
	endpoint := base + "/releases/latest"
	if requested != "" && requested != "latest" {
		endpoint = base + "/releases/tags/" + url.PathEscape(requested)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return release{}, fmt.Errorf("build release request: %w", err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "lc-selfupdate")
	if token := strings.TrimSpace(opts.Token); token != "" {
		if strings.ContainsAny(token, "\r\n") {
			return release{}, errors.New("release metadata token contains invalid control characters")
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := opts.Client.Do(req)
	if err != nil {
		return release{}, fmt.Errorf("query release metadata: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
			return release{}, fmt.Errorf("query release metadata: HTTP %d (GitHub API rate limit or access denied; an optional update token may help, or retry later)", resp.StatusCode)
		}
		return release{}, fmt.Errorf("query release metadata: HTTP %d", resp.StatusCode)
	}
	raw, err := readLimited(resp.Body, maxMetadataBytes)
	if err != nil {
		return release{}, fmt.Errorf("read release metadata: %w", err)
	}
	var rel release
	if err := json.Unmarshal(raw, &rel); err != nil {
		return release{}, fmt.Errorf("decode release metadata: %w", err)
	}
	if rel.Draft || rel.TagName == "" {
		return release{}, errors.New("release metadata is draft or lacks tag_name")
	}
	if normalizeVersion(rel.TagName) != rel.TagName || !validVersion(rel.TagName) {
		return release{}, fmt.Errorf("release has invalid tag %q", rel.TagName)
	}
	return rel, nil
}

func readLimited(r io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, fmt.Errorf("response exceeds %d bytes", limit)
	}
	return raw, nil
}

func assetURL(rel release, name string) (string, bool) {
	for _, a := range rel.Assets {
		if a.Name == name && a.URL != "" {
			return a.URL, true
		}
	}
	return "", false
}

func validateDownloadURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("invalid download URL")
	}
	if u.Scheme == "https" {
		return nil
	}
	if u.Scheme == "http" {
		host := u.Hostname()
		if host == "localhost" {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
	}
	return errors.New("download URL must use HTTPS (plain HTTP is allowed only for loopback tests)")
}

func downloadFile(ctx context.Context, client *http.Client, source, destination string, limit int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, source, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "lc-selfupdate")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, limit+1))
	if copyErr == nil && n > limit {
		copyErr = fmt.Errorf("download exceeds %d bytes", limit)
	}
	if syncErr := f.Sync(); copyErr == nil {
		copyErr = syncErr
	}
	if closeErr := f.Close(); copyErr == nil {
		copyErr = closeErr
	}
	return copyErr
}

func parseChecksum(raw []byte, filename string) ([]byte, error) {
	fields := strings.Fields(string(raw))
	if len(fields) < 1 || len(fields) > 2 {
		return nil, errors.New("invalid SHA-256 checksum file")
	}
	if len(fields) == 2 {
		listed := strings.TrimPrefix(fields[1], "*")
		if path.Base(listed) != filename {
			return nil, fmt.Errorf("checksum names %q, expected %q", listed, filename)
		}
	}
	decoded, err := hex.DecodeString(fields[0])
	if err != nil || len(decoded) != sha256.Size {
		return nil, errors.New("invalid SHA-256 digest")
	}
	return decoded, nil
}

func verifyFileSHA256(filename string, expected []byte) error {
	f, err := os.Open(filename)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return err
	}
	actual := h.Sum(nil)
	if len(expected) != sha256.Size || subtle.ConstantTimeCompare(actual, expected) != 1 {
		return errors.New("archive SHA-256 mismatch; refusing to install")
	}
	return nil
}

func extractBinaries(archivePath, stage, version string) (map[string]string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, fmt.Errorf("open release archive: %w", err)
	}
	defer gz.Close()
	limited := &io.LimitedReader{R: gz, N: maxUnpackedBytes + 1}
	tr := tar.NewReader(limited)
	prefix := fmt.Sprintf("lc-%s-%s", runtime.GOOS, runtime.GOARCH)
	wanted := map[string]bool{"lc": true, "lcd": true}
	found := make(map[string]string, 2)
	entries := 0
	for {
		hdr, nextErr := tr.Next()
		if errors.Is(nextErr, io.EOF) {
			break
		}
		if nextErr != nil {
			return nil, fmt.Errorf("read release archive: %w", nextErr)
		}
		entries++
		if entries > maxArchiveEntries {
			return nil, errors.New("release archive has too many entries")
		}
		clean := path.Clean(strings.TrimPrefix(hdr.Name, "./"))
		if strings.HasPrefix(clean, "/") || clean == ".." || strings.HasPrefix(clean, "../") {
			return nil, fmt.Errorf("unsafe archive path %q", hdr.Name)
		}
		parts := strings.Split(clean, "/")
		if len(parts) != 2 || parts[0] != prefix || !wanted[parts[1]] {
			continue
		}
		name := parts[1]
		if _, duplicate := found[name]; duplicate {
			return nil, fmt.Errorf("duplicate archive member %q", hdr.Name)
		}
		if hdr.Typeflag != tar.TypeReg || hdr.Size < 0 || hdr.Size > maxBinaryBytes {
			return nil, fmt.Errorf("invalid archive member %q", hdr.Name)
		}
		destination := filepath.Join(stage, name)
		out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755)
		if err != nil {
			return nil, err
		}
		n, copyErr := io.Copy(out, io.LimitReader(tr, maxBinaryBytes+1))
		if copyErr == nil && n > maxBinaryBytes {
			copyErr = errors.New("binary exceeds size limit")
		}
		if copyErr == nil && n != hdr.Size {
			copyErr = io.ErrUnexpectedEOF
		}
		if err := out.Close(); copyErr == nil {
			copyErr = err
		}
		if copyErr != nil {
			return nil, fmt.Errorf("extract %s: %w", name, copyErr)
		}
		found[name] = destination
	}
	if limited.N <= 0 {
		return nil, errors.New("release archive exceeds expanded size limit")
	}
	for name := range wanted {
		if found[name] == "" {
			return nil, fmt.Errorf("release archive is missing %s/%s (wanted %s)", prefix, name, version)
		}
	}
	return found, nil
}

func verifyInstalledVersion(ctx context.Context, binary, name, wantVersion string) error {
	checkCtx, cancel := context.WithTimeout(ctx, verifyTimeout)
	defer cancel()
	args := []string{"version"}
	if name == "lcd" {
		args = []string{"-version"}
	}
	out, err := exec.CommandContext(checkCtx, binary, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s %v failed: %w", name, args, err)
	}
	text := strings.TrimSpace(string(out))
	if len(text) > 512 {
		text = text[:512]
	}
	if !strings.Contains(text, wantVersion) {
		return fmt.Errorf("%s reported %q, expected version %s", name, text, wantVersion)
	}
	return nil
}

func backupBinaries(binDir, stage string) (backups map[string]string, modes map[string]os.FileMode, err error) {
	backups = make(map[string]string, 2)
	modes = make(map[string]os.FileMode, 2)
	for _, name := range []string{"lc", "lcd"} {
		target := filepath.Join(binDir, name)
		info, err := os.Lstat(target)
		if err != nil {
			return nil, nil, fmt.Errorf("inspect installed %s: %w", name, err)
		}
		if !info.Mode().IsRegular() {
			return nil, nil, fmt.Errorf("installed %s is not a regular file", name)
		}
		src, err := os.Open(target)
		if err != nil {
			return nil, nil, fmt.Errorf("read installed %s for rollback: %w", name, err)
		}
		backup := filepath.Join(stage, "backup-"+name)
		dst, err := os.OpenFile(backup, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			src.Close()
			return nil, nil, fmt.Errorf("create rollback copy of %s: %w", name, err)
		}
		_, copyErr := io.Copy(dst, src)
		if copyErr == nil {
			copyErr = dst.Sync()
		}
		if closeErr := dst.Close(); copyErr == nil {
			copyErr = closeErr
		}
		if closeErr := src.Close(); copyErr == nil {
			copyErr = closeErr
		}
		if copyErr != nil {
			return nil, nil, fmt.Errorf("backup installed %s: %w", name, copyErr)
		}
		backups[name] = backup
		modes[name] = info.Mode().Perm()
	}
	return backups, modes, nil
}

func installBinaries(binDir string, candidates, backups map[string]string, modes map[string]os.FileMode, replace func(oldPath, newPath string) error) (rolledBack bool, err error) {
	names := []string{"lc", "lcd"}
	for _, name := range names {
		if mode := modes[name]; mode&0o111 == 0 {
			mode |= 0o700
			modes[name] = mode
		}
		if err := os.Chmod(candidates[name], modes[name]); err != nil {
			// No installed binary has been renamed yet; stage cleanup removes
			// the candidates and installed files remain untouched.
			return false, fmt.Errorf("prepare %s permissions: %w", name, err)
		}
	}
	for i, name := range names {
		target := filepath.Join(binDir, name)
		if replaceErr := replace(candidates[name], target); replaceErr != nil {
			original := fmt.Errorf("replace %s: %w", target, replaceErr)
			rbErr := rollback(names[:i+1], binDir, backups, modes, replace)
			return rbErr == nil, errors.Join(original, rbErr)
		}
	}
	return false, nil
}

// rollback returns the first non-nil error. A nil error means every binary in
// names was restored from a private copy made before any replacement.
func rollback(names []string, binDir string, backups map[string]string, modes map[string]os.FileMode, replace func(oldPath, newPath string) error) error {
	var failures []error
	for i := len(names) - 1; i >= 0; i-- {
		name := names[i]
		restore := filepath.Join(binDir, ".lc-rollback-"+name)
		if err := copyFile(backups[name], restore, modes[name]); err != nil {
			failures = append(failures, fmt.Errorf("prepare rollback %s: %w", name, err))
			continue
		}
		if err := replace(restore, filepath.Join(binDir, name)); err != nil {
			_ = os.Remove(restore)
			failures = append(failures, fmt.Errorf("restore %s: %w", name, err))
		}
	}
	return errors.Join(failures...)
}

func copyFile(source, destination string, mode os.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	_ = os.Remove(destination)
	out, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	if copyErr == nil {
		copyErr = out.Sync()
	}
	if closeErr := out.Close(); copyErr == nil {
		copyErr = closeErr
	}
	if copyErr != nil {
		_ = os.Remove(destination)
	}
	return copyErr
}

func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" || v == "latest" || v == "dev" {
		return v
	}
	if !strings.HasPrefix(v, "v") {
		return "v" + v
	}
	return v
}

type semver struct {
	core [3]int
	pre  []string
}

func parseSemver(raw string) (semver, error) {
	s := normalizeVersion(raw)
	if !validVersion(s) {
		return semver{}, fmt.Errorf("invalid semantic version %q", raw)
	}
	s = strings.TrimPrefix(s, "v")
	var out semver
	coreAndPre := strings.SplitN(s, "-", 2)
	parts := strings.Split(coreAndPre[0], ".")
	if len(parts) != 3 {
		return semver{}, fmt.Errorf("invalid semantic version %q", raw)
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return semver{}, fmt.Errorf("invalid semantic version %q", raw)
		}
		out.core[i] = n
	}
	if len(coreAndPre) == 2 {
		out.pre = strings.Split(coreAndPre[1], ".")
	}
	return out, nil
}

func validVersion(v string) bool {
	if !strings.HasPrefix(v, "v") {
		v = "v" + v
	}
	body := strings.TrimPrefix(v, "v")
	if body == "" {
		return false
	}
	suffix := ""
	if idx := strings.IndexByte(body, '-'); idx >= 0 {
		suffix = body[idx+1:]
		body = body[:idx]
		if suffix == "" {
			return false
		}
		for _, r := range suffix {
			if !(r >= '0' && r <= '9' || r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r == '.' || r == '-') {
				return false
			}
		}
	}
	parts := strings.Split(body, ".")
	if len(parts) != 3 {
		return false
	}
	for _, p := range parts {
		if p == "" || len(p) > 9 {
			return false
		}
		for _, r := range p {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

// compareVersions compares release-style semantic versions. A prerelease sorts
// before its corresponding stable version.
func compareVersions(a, b string) (int, error) {
	left, err := parseSemver(a)
	if err != nil {
		return 0, err
	}
	right, err := parseSemver(b)
	if err != nil {
		return 0, err
	}
	for i := range left.core {
		if left.core[i] < right.core[i] {
			return -1, nil
		}
		if left.core[i] > right.core[i] {
			return 1, nil
		}
	}
	if len(left.pre) == 0 && len(right.pre) == 0 {
		return 0, nil
	}
	if len(left.pre) == 0 {
		return 1, nil
	}
	if len(right.pre) == 0 {
		return -1, nil
	}
	for i := 0; i < len(left.pre) && i < len(right.pre); i++ {
		li, lerr := strconv.Atoi(left.pre[i])
		ri, rerr := strconv.Atoi(right.pre[i])
		switch {
		case lerr == nil && rerr == nil:
			if li < ri {
				return -1, nil
			}
			if li > ri {
				return 1, nil
			}
		case lerr == nil:
			return -1, nil
		case rerr == nil:
			return 1, nil
		default:
			if left.pre[i] < right.pre[i] {
				return -1, nil
			}
			if left.pre[i] > right.pre[i] {
				return 1, nil
			}
		}
	}
	if len(left.pre) < len(right.pre) {
		return -1, nil
	}
	if len(left.pre) > len(right.pre) {
		return 1, nil
	}
	return 0, nil
}
