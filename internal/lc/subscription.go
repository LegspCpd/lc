package lc

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	// SubscriptionFormatPlain is one canonical-or-alias share link per line.
	SubscriptionFormatPlain = "plain"
	// SubscriptionFormatBase64 is padded standard base64 of those ASCII lines.
	SubscriptionFormatBase64 = "base64"

	maxSubscriptionBytes      = 8 << 20
	maxSubscriptionInputBytes = 12 << 20
)

func validSubscriptionFormat(format string) bool {
	return format == SubscriptionFormatPlain || format == SubscriptionFormatBase64
}

// EncodeSubscription validates a bounded list of lc:// (or lc1://) links and
// encodes the line-oriented pack. The result contains private client keys:
// treat both plain and base64 forms as secrets, never as encryption. This is
// an offline lc pack, not a Clash or sing-box subscription.
func EncodeSubscription(links []string, format string) ([]byte, error) {
	if !validSubscriptionFormat(format) {
		return nil, errors.New("lc subscription: format must be plain or base64")
	}
	if len(links) == 0 || len(links) > maxFleetNodes {
		return nil, fmt.Errorf("lc subscription: requires between 1 and %d links", maxFleetNodes)
	}
	var plain strings.Builder
	for i, link := range links {
		if strings.TrimSpace(link) != link || strings.ContainsAny(link, "\r\n\x00") {
			return nil, fmt.Errorf("lc subscription: entry %d must be a single link without surrounding whitespace", i+1)
		}
		if _, err := ParseShareLink(link); err != nil {
			return nil, fmt.Errorf("lc subscription: entry %d: %w", i+1, err)
		}
		plain.WriteString(link)
		plain.WriteByte('\n')
		if plain.Len() > maxSubscriptionBytes {
			return nil, errors.New("lc subscription: pack exceeds size limit")
		}
	}
	body := []byte(strings.TrimSuffix(plain.String(), "\n"))
	body = append(body, '\n')
	if format == SubscriptionFormatPlain {
		return body, nil
	}
	encoded := base64.StdEncoding.EncodeToString(body)
	return append([]byte(encoded), '\n'), nil
}

// decodeSubscriptionLinks auto-detects plain links or a standard-base64
// wrapper. Base64 without padding and whitespace-wrapped input are accepted.
// Errors identify only the entry position, never key material.
func decodeSubscriptionLinks(data []byte) ([]string, error) {
	if len(data) == 0 || len(data) > maxSubscriptionInputBytes {
		return nil, errors.New("lc subscription: input is empty or exceeds size limit")
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("lc subscription: input is empty")
	}
	var plain []byte
	if bytes.HasPrefix(trimmed, []byte(LinkScheme)) || bytes.HasPrefix(trimmed, []byte(LinkSchemeV1)) {
		plain = trimmed
	} else {
		compact := make([]byte, 0, len(trimmed))
		for _, c := range trimmed {
			switch c {
			case ' ', '\t', '\r', '\n':
				continue
			}
			compact = append(compact, c)
		}
		if len(compact) > base64.StdEncoding.EncodedLen(maxSubscriptionBytes) {
			return nil, errors.New("lc subscription: encoded input exceeds size limit")
		}
		var err error
		if len(compact)%4 == 0 {
			plain, err = base64.StdEncoding.DecodeString(string(compact))
		} else {
			plain, err = base64.RawStdEncoding.DecodeString(string(compact))
		}
		if err != nil {
			return nil, fmt.Errorf("lc subscription: invalid base64: %w", err)
		}
		plain = bytes.TrimSpace(plain)
	}
	if len(plain) == 0 {
		return nil, errors.New("lc subscription: pack is empty")
	}
	if len(plain) > maxSubscriptionBytes {
		return nil, errors.New("lc subscription: decoded pack exceeds size limit")
	}
	links := make([]string, 0, maxFleetNodes)
	for _, rawLine := range bytes.Split(plain, []byte{'\n'}) {
		line := strings.TrimSpace(string(rawLine))
		if line == "" {
			continue
		}
		if len(links) >= maxFleetNodes {
			return nil, fmt.Errorf("lc subscription: pack exceeds %d links", maxFleetNodes)
		}
		if _, err := ParseShareLink(line); err != nil {
			return nil, fmt.Errorf("lc subscription: entry %d: %w", len(links)+1, err)
		}
		links = append(links, line)
	}
	if len(links) == 0 {
		return nil, errors.New("lc subscription: pack contains no links")
	}
	return links, nil
}

// ParseSubscription validates an offline pack without performing network or
// file I/O. Returned values contain decoded private seed material in memory.
func ParseSubscription(data []byte) ([]ImportedClient, error) {
	links, err := decodeSubscriptionLinks(data)
	if err != nil {
		return nil, err
	}
	return parseSubscriptionLinks(links)
}

func parseSubscriptionLinks(links []string) ([]ImportedClient, error) {
	clients := make([]ImportedClient, 0, len(links))
	for i, link := range links {
		imported, err := ParseShareLink(link)
		if err != nil {
			return nil, fmt.Errorf("lc subscription: entry %d: %w", i+1, err)
		}
		clients = append(clients, imported)
	}
	return clients, nil
}

// ExportFleetSubscription loads only the enabled nodes of a fleet, in fleet
// order, and packages their complete lc:// links. Disabled entries are
// omitted without loading their keys. Embedded private CAs and transport
// settings travel with the link exactly as for lc link.
func ExportFleetSubscription(configPath, format string) ([]byte, error) {
	if !validSubscriptionFormat(format) {
		return nil, errors.New("lc subscription: format must be plain or base64")
	}
	cfg, err := LoadFleetConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("lc subscription: load fleet: %w", err)
	}
	links := make([]string, 0, len(cfg.Nodes))
	for _, node := range cfg.Nodes {
		if node.Disabled {
			continue
		}
		child, err := LoadClientConfig(node.ConfigFile)
		if err != nil {
			return nil, fmt.Errorf("lc subscription: load node %q: %w", node.Name, err)
		}
		link, err := CreateShareLink(child, node.Name)
		if err != nil {
			return nil, fmt.Errorf("lc subscription: export node %q: %w", node.Name, err)
		}
		links = append(links, link)
	}
	return EncodeSubscription(links, format)
}

// WriteSubscriptionFile exclusively creates a new private file (mode 0600)
// and removes it if a write, sync, or close fails. Existing paths, including
// symlinks, are never replaced. The caller remains responsible for choosing
// a trusted destination directory; both plain and base64 packs are secrets.
func WriteSubscriptionFile(path string, data []byte) error {
	if len(data) == 0 || len(data) > maxSubscriptionInputBytes {
		return errors.New("lc subscription: refusing to write empty or oversized pack")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("lc subscription: create %s: %w", path, err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(path)
		}
	}()
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("lc subscription: write %s: %w", path, err)
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("lc subscription: sync %s: %w", path, err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("lc subscription: close %s: %w", path, err)
	}
	committed = true
	return nil
}

// LoadSubscriptionFile reads at most maxSubscriptionInputBytes from path.
func LoadSubscriptionFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("lc subscription: open %s: %w", path, err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxSubscriptionInputBytes+1))
	if err != nil {
		return nil, fmt.Errorf("lc subscription: read %s: %w", path, err)
	}
	if len(data) > maxSubscriptionInputBytes {
		return nil, errors.New("lc subscription: input exceeds size limit")
	}
	return data, nil
}

// ImportFleetSubscription validates and materializes every link into a new
// directory without replacing anything that already exists. On any failure,
// the staging directory is removed and the requested destination is absent.
// node-01, node-02, ... hold client configs and keys; fleet.json uses those
// relative paths with priority strategy and a 30-second cooldown. A link's
// fragment supplies the fleet node name; an unnamed link uses its node-NN
// directory name. Duplicate or fleet-invalid explicit names are rejected.
func ImportFleetSubscription(data []byte, dir, listen string) (FleetConfig, error) {
	var empty FleetConfig
	links, err := decodeSubscriptionLinks(data)
	if err != nil {
		return empty, err
	}
	if strings.TrimSpace(dir) == "" {
		return empty, errors.New("lc subscription: destination directory is required")
	}
	target := filepath.Clean(dir)
	if _, err = os.Lstat(target); err == nil {
		return empty, fmt.Errorf("lc subscription: destination %s already exists", target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return empty, fmt.Errorf("lc subscription: inspect destination: %w", err)
	}
	parent := filepath.Dir(target)
	if info, statErr := os.Stat(parent); statErr != nil || !info.IsDir() {
		if statErr != nil {
			return empty, fmt.Errorf("lc subscription: destination parent: %w", statErr)
		}
		return empty, errors.New("lc subscription: destination parent is not a directory")
	}
	staging, err := os.MkdirTemp(parent, ".lc-subscription-*")
	if err != nil {
		return empty, fmt.Errorf("lc subscription: create staging directory: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(staging)
		}
	}()
	normalized, err := writeImportedFleetSubscription(staging, links, listen)
	if err != nil {
		return empty, err
	}
	if err = os.Rename(staging, target); err != nil {
		return empty, fmt.Errorf("lc subscription: commit imported directory: %w", err)
	}
	committed = true
	return normalized, nil
}

// writeImportedFleetSubscription fills an existing, empty private staging
// directory. The caller owns committing or deleting that directory.
func writeImportedFleetSubscription(staging string, links []string, listen string) (FleetConfig, error) {
	var empty FleetConfig
	cfg := FleetConfig{Listen: listen, Strategy: fleetStrategyPriority, Nodes: make([]FleetNodeConfig, 0, len(links))}
	for i, link := range links {
		leaf := fmt.Sprintf("node-%02d", i+1)
		imported, err := ImportShareLink(link, filepath.Join(staging, leaf), "")
		if err != nil {
			return empty, fmt.Errorf("lc subscription: import entry %d: %w", i+1, err)
		}
		name := imported.Name
		if name == "" {
			name = leaf
		}
		cfg.Nodes = append(cfg.Nodes, FleetNodeConfig{Name: name, ConfigFile: filepath.ToSlash(filepath.Join(leaf, "client.json"))})
	}
	normalized, err := normalizeFleetConfig(cfg)
	if err != nil {
		return empty, fmt.Errorf("lc subscription: imported fleet: %w", err)
	}
	fleetJSON, err := json.MarshalIndent(normalized, "", "  ")
	if err != nil {
		return empty, fmt.Errorf("lc subscription: encode fleet: %w", err)
	}
	if err = writeExclusive(filepath.Join(staging, "fleet.json"), append(fleetJSON, '\n'), 0o600); err != nil {
		return empty, fmt.Errorf("lc subscription: create fleet.json: %w", err)
	}
	return normalized, nil
}
