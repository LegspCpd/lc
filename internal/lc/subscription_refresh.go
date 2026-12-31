package lc

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	subscriptionRefreshStateFormat = "lc.subscription.refresh.v1"
	subscriptionRefreshStateFile   = ".lc-subscription-refresh.json"
	maxSubscriptionRefreshState    = 4 << 10
)

// subscriptionRefreshState is deliberately limited to non-credential
// metadata. In particular it never contains the source URL or bearer token.
type subscriptionRefreshState struct {
	Format     string `json:"format"`
	PackSHA256 string `json:"pack_sha256"`
	Listen     string `json:"listen"`
}

// SubscriptionRefreshResult describes one successful reconciliation of a
// managed subscription directory. Created implies Changed. An unchanged
// result performs no file writes and retains the existing directory.
type SubscriptionRefreshResult struct {
	Created bool
	Changed bool
	Nodes   int
}

// SubscriptionFollowOptions configures FollowSubscription. Fetch is called
// serially; it should honor ctx and must not return secret-bearing errors.
// Callbacks run synchronously in the follower goroutine and are optional.
type SubscriptionFollowOptions struct {
	Dir      string
	Listen   string
	Interval time.Duration
	Fetch    func(context.Context) ([]byte, error)
	OnResult func(SubscriptionRefreshResult)
	OnError  func(error)
}

// RefreshSubscription manages a private directory dedicated to downloaded
// subscription material. A new directory is populated from data. An existing
// directory is changed only when it carries our valid state marker and either
// the SHA-256 of the raw pack bytes or the requested fleet listen differs.
//
// Changed replacements are built completely in a sibling staging directory,
// then committed by renaming the previous directory aside and the candidate
// into place. This is not a single atomic directory exchange: a new process
// may briefly see no target directory between those two renames, and a crash
// in that interval requires manual recovery. Existing running fleets are not
// reloaded. Successful replacement removes the previous copy; if that removal
// fails, the new target is already active and a non-nil error is returned
// together with Changed=true. A rollback failure preserves both recovery
// directories and reports their paths.
//
// A manual import directory without the marker is never adopted or replaced.
// The caller supplies the listen value again on every run; it is stored in
// the marker, but no source URL, bearer token, or CA path is persisted here.
func RefreshSubscription(data []byte, dir, listen string) (SubscriptionRefreshResult, error) {
	var result SubscriptionRefreshResult
	if strings.TrimSpace(dir) == "" {
		return result, errors.New("lc subscription refresh: managed directory is required")
	}
	links, err := decodeSubscriptionLinks(data)
	if err != nil {
		return result, err
	}
	imported, err := parseSubscriptionLinks(links)
	if err != nil {
		return result, err
	}
	result.Nodes = len(imported)
	digest := sha256.Sum256(data)
	state := subscriptionRefreshState{
		Format:     subscriptionRefreshStateFormat,
		PackSHA256: hex.EncodeToString(digest[:]),
		Listen:     listen,
	}

	target := filepath.Clean(dir)
	info, err := os.Lstat(target)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, fmt.Errorf("lc subscription refresh: inspect managed directory: %w", err)
	}
	if exists {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return result, errors.New("lc subscription refresh: destination is not a real directory")
		}
		current, err := readSubscriptionRefreshState(target)
		if err != nil {
			return result, err
		}
		if current.PackSHA256 == state.PackSHA256 && current.Listen == state.Listen {
			return result, nil
		}
	}

	parent := filepath.Dir(target)
	if info, statErr := os.Stat(parent); statErr != nil || !info.IsDir() {
		if statErr != nil {
			return result, fmt.Errorf("lc subscription refresh: managed directory parent: %w", statErr)
		}
		return result, errors.New("lc subscription refresh: managed directory parent is not a directory")
	}
	staging, err := os.MkdirTemp(parent, ".lc-subscription-*")
	if err != nil {
		return result, fmt.Errorf("lc subscription refresh: create staging directory: %w", err)
	}
	keepStaging := false
	defer func() {
		if !keepStaging {
			_ = os.RemoveAll(staging)
		}
	}()
	if _, err = writeImportedFleetSubscription(staging, links, listen); err != nil {
		return result, err
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return result, fmt.Errorf("lc subscription refresh: encode managed state: %w", err)
	}
	if err = WriteSubscriptionFile(filepath.Join(staging, subscriptionRefreshStateFile), append(encoded, '\n')); err != nil {
		return result, fmt.Errorf("lc subscription refresh: record managed state: %w", err)
	}

	if !exists {
		if err = os.Rename(staging, target); err != nil {
			return result, fmt.Errorf("lc subscription refresh: commit managed directory: %w", err)
		}
		keepStaging = true
		result.Created = true
		result.Changed = true
		return result, nil
	}

	backup, err := subscriptionRefreshBackupPath(parent)
	if err != nil {
		return result, err
	}
	if err = os.Rename(target, backup); err != nil {
		return result, fmt.Errorf("lc subscription refresh: move previous managed directory aside: %w", err)
	}
	if err = os.Rename(staging, target); err != nil {
		if rollbackErr := os.Rename(backup, target); rollbackErr != nil {
			// Preserve the complete candidate if the old directory could not
			// be restored. Both paths are needed for operator recovery.
			keepStaging = true
			return result, fmt.Errorf("lc subscription refresh: install refreshed directory failed (%v); restoring previous directory also failed (%v); previous recovery directory: %s; refreshed recovery directory: %s", err, rollbackErr, backup, staging)
		}
		return result, fmt.Errorf("lc subscription refresh: install refreshed directory: %w", err)
	}
	keepStaging = true
	result.Changed = true
	if err = os.RemoveAll(backup); err != nil {
		return result, fmt.Errorf("lc subscription refresh: refreshed configuration is active, but removing previous copy at %s failed: %w", backup, err)
	}
	return result, nil
}

func subscriptionRefreshBackupPath(parent string) (string, error) {
	for attempt := 0; attempt < 8; attempt++ {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return "", fmt.Errorf("lc subscription refresh: generate previous-directory name: %w", err)
		}
		path := filepath.Join(parent, ".lc-subscription-previous-"+hex.EncodeToString(random[:]))
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return path, nil
		} else if err != nil {
			return "", fmt.Errorf("lc subscription refresh: inspect previous-directory name: %w", err)
		}
	}
	return "", errors.New("lc subscription refresh: could not allocate a previous-directory name")
}

func readSubscriptionRefreshState(dir string) (subscriptionRefreshState, error) {
	var state subscriptionRefreshState
	path := filepath.Join(dir, subscriptionRefreshStateFile)
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return state, errors.New("lc subscription refresh: destination exists without a managed-subscription marker; refusing to replace it")
		}
		return state, fmt.Errorf("lc subscription refresh: inspect managed state: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() > maxSubscriptionRefreshState {
		return state, errors.New("lc subscription refresh: managed-subscription marker is not a bounded regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return state, fmt.Errorf("lc subscription refresh: open managed state: %w", err)
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxSubscriptionRefreshState+1))
	if err != nil {
		return state, fmt.Errorf("lc subscription refresh: read managed state: %w", err)
	}
	if len(raw) > maxSubscriptionRefreshState {
		return state, errors.New("lc subscription refresh: managed state exceeds size limit")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&state); err != nil {
		return subscriptionRefreshState{}, errors.New("lc subscription refresh: managed state is invalid")
	}
	var trailing any
	if err = dec.Decode(&trailing); err != io.EOF {
		return subscriptionRefreshState{}, errors.New("lc subscription refresh: managed state has trailing data")
	}
	invalid := errors.New("lc subscription refresh: managed state is invalid")
	if state.Format != subscriptionRefreshStateFormat || strings.TrimSpace(state.Listen) == "" || len(state.PackSHA256) != 2*sha256.Size {
		return subscriptionRefreshState{}, invalid
	}
	digest, err := hex.DecodeString(state.PackSHA256)
	if err != nil || hex.EncodeToString(digest) != state.PackSHA256 {
		return subscriptionRefreshState{}, invalid
	}
	return state, nil
}

// FollowSubscription repeatedly fetches and reconciles a managed directory.
// The first attempt starts immediately. Each later attempt starts Interval
// after the preceding fetch and refresh have both returned, so attempts never
// overlap. Interval is measured after completion, not on a fixed wall-clock
// schedule; there is no jitter, conditional request, or exponential backoff.
//
// Fetch and refresh errors are reported through OnError and retried after the
// interval. A last good directory is left in place. Cancellation during Fetch
// is a clean exit and does not invoke OnError. Successful reconciliation
// invokes OnResult even when nothing changed. The fetch closure owns the
// network and credential inputs; this function stores none of them.
func FollowSubscription(ctx context.Context, opts SubscriptionFollowOptions) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(opts.Dir) == "" {
		return errors.New("lc subscription follow: managed directory is required")
	}
	if opts.Interval <= 0 {
		return errors.New("lc subscription follow: interval must be positive")
	}
	if opts.Fetch == nil {
		return errors.New("lc subscription follow: fetch function is required")
	}
	if ctx.Err() != nil {
		return nil
	}
	for {
		data, fetchErr := opts.Fetch(ctx)
		if fetchErr != nil {
			clear(data)
			if ctx.Err() != nil {
				return nil
			}
			if opts.OnError != nil {
				opts.OnError(fetchErr)
			}
		} else {
			result, refreshErr := RefreshSubscription(data, opts.Dir, opts.Listen)
			clear(data)
			if refreshErr == nil || result.Changed {
				if opts.OnResult != nil {
					opts.OnResult(result)
				}
			}
			if refreshErr != nil && opts.OnError != nil {
				opts.OnError(refreshErr)
			}
			if ctx.Err() != nil {
				return nil
			}
		}
		timer := time.NewTimer(opts.Interval)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return nil
		case <-timer.C:
		}
	}
}
