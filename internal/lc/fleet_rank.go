package lc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const maxRankedFleetSnapshotBytes = 1 << 20

// EncodeRankedFleet prepares a separate fleet snapshot whose enabled nodes
// follow rankedNames. It is an offline ordering aid, not a routing policy or a
// rewrite of the source file. Omitted defaults and all other source fields are
// preserved; disabled nodes follow the enabled nodes in their original order.
// When the snapshot is written in another directory, relative child config
// paths are made absolute against the source directory so the snapshot keeps
// referring to the same child files from its new location. No files are written
// and no child config or network endpoint is opened by this function.
func EncodeRankedFleet(configPath, outputPath string, rankedNames []string) ([]byte, error) {
	if configPath == "" {
		return nil, errors.New("lc fleet ranking: source config path is required")
	}
	if outputPath == "" {
		return nil, errors.New("lc fleet ranking: output path is required")
	}
	sourceAbs, err := filepath.Abs(configPath)
	if err != nil {
		return nil, fmt.Errorf("lc fleet ranking: resolve source config: %w", err)
	}
	outputAbs, err := filepath.Abs(outputPath)
	if err != nil {
		return nil, fmt.Errorf("lc fleet ranking: resolve output path: %w", err)
	}
	if filepath.Clean(sourceAbs) == filepath.Clean(outputAbs) {
		return nil, errors.New("lc fleet ranking: output must be a new file, not the source config")
	}

	raw, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}
	var cfg FleetConfig
	if err = decodeStrict(raw, &cfg); err != nil {
		return nil, fmt.Errorf("decode fleet config: %w", err)
	}
	if _, err = normalizeFleetConfig(cfg); err != nil {
		return nil, err
	}

	enabled := make(map[string]FleetNodeConfig, len(cfg.Nodes))
	for _, node := range cfg.Nodes {
		if !node.Disabled {
			enabled[node.Name] = node
		}
	}
	if len(rankedNames) != len(enabled) {
		return nil, fmt.Errorf("lc fleet ranking: got %d ranked nodes, need exactly all %d enabled nodes", len(rankedNames), len(enabled))
	}
	ordered := make([]FleetNodeConfig, 0, len(cfg.Nodes))
	seen := make(map[string]struct{}, len(rankedNames))
	for _, name := range rankedNames {
		node, ok := enabled[name]
		if !ok {
			return nil, fmt.Errorf("lc fleet ranking: %q is not an enabled node", name)
		}
		if _, duplicate := seen[name]; duplicate {
			return nil, fmt.Errorf("lc fleet ranking: duplicate ranked node %q", name)
		}
		seen[name] = struct{}{}
		ordered = append(ordered, node)
	}
	for _, node := range cfg.Nodes {
		if node.Disabled {
			ordered = append(ordered, node)
		}
	}

	sourceDir := filepath.Dir(sourceAbs)
	if filepath.Clean(sourceDir) != filepath.Clean(filepath.Dir(outputAbs)) {
		for i := range ordered {
			if !filepath.IsAbs(ordered[i].ConfigFile) {
				ordered[i].ConfigFile = filepath.Clean(filepath.Join(sourceDir, ordered[i].ConfigFile))
			}
		}
	}
	cfg.Nodes = ordered
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(cfg); err != nil {
		return nil, fmt.Errorf("encode ranked fleet: %w", err)
	}
	return out.Bytes(), nil
}

// WriteRankedFleetFile writes an already encoded snapshot to a new file. It
// never replaces an existing file or follows an existing symlink, and uses
// mode 0600 like the other generated lc files. On a write, sync or close error
// it attempts to remove the incomplete new file. It does not fsync the parent
// directory and is not a transactional update of an existing fleet config.
func WriteRankedFleetFile(path string, data []byte) error {
	if path == "" {
		return errors.New("lc fleet ranking: output path is required")
	}
	if len(data) == 0 || len(data) > maxRankedFleetSnapshotBytes {
		return fmt.Errorf("lc fleet ranking: snapshot must be 1..%d bytes", maxRankedFleetSnapshotBytes)
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(path)
		}
	}()
	if _, err = file.Write(data); err != nil {
		_ = file.Close()
		return fmt.Errorf("write ranked fleet snapshot: %w", err)
	}
	if err = file.Sync(); err != nil {
		_ = file.Close()
		return fmt.Errorf("sync ranked fleet snapshot: %w", err)
	}
	if err = file.Close(); err != nil {
		return fmt.Errorf("close ranked fleet snapshot: %w", err)
	}
	committed = true
	return nil
}
