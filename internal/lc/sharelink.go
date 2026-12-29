package lc

import (
	"bytes"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const (
	// ProtocolName is the canonical name of the original lc protocol. Its
	// established wire constants remain LC1* so deployed peers keep working.
	ProtocolName     = "lc1"
	LinkScheme       = "lc://"
	LinkSchemeV1     = "lc1://"
	linkVersion      = 1
	maxShareLinkSize = 512 * 1024
)

// ShareLink is the portable, versioned payload inside an lc:// link. Every
// field uses an lc_ prefix. The link grants the same access as client.key and
// must be handled as a secret; it is never sent to the panel or cover server.
type ShareLink struct {
	Version          int             `json:"lc_version"`
	Protocol         string          `json:"lc_protocol"`
	Name             string          `json:"lc_name,omitempty"`
	Listen           string          `json:"lc_listen,omitempty"`
	ServerURL        string          `json:"lc_server_url"`
	ServerName       string          `json:"lc_server_name"`
	ServerPublicKey  string          `json:"lc_server_public_key"`
	ClientID         string          `json:"lc_client_id"`
	ClientPrivateKey string          `json:"lc_client_private_key"`
	CA               string          `json:"lc_ca_pem,omitempty"`
	Transport        TransportConfig `json:"lc_transport"`
}

// ImportedClient is a validated, portable client configuration together with
// its decoded private material. It is only returned in memory; use
// ImportShareLink to persist it with private file permissions.
type ImportedClient struct {
	Name        string
	Config      ClientConfig
	PrivateSeed []byte
	CA          []byte
	Link        ShareLink
}

// CreateShareLink reads the client's private seed and optional private CA and
// packages them into a portable lc:// URL. Maximal transport shaping is
// normalized first, so the imported client uses the exact exported profile.
func CreateShareLink(cfg ClientConfig, name string) (string, error) {
	if strings.TrimSpace(name) != "" && len([]rune(name)) > 64 {
		return "", errors.New("lc: link name exceeds 64 characters")
	}
	if strings.ContainsAny(name, "\r\n\x00") {
		return "", errors.New("lc: link name contains a control character")
	}
	u, err := url.Parse(cfg.ServerURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", errors.New("lc: server_url must be an absolute https URL without user information")
	}
	tc, err := NormalizeTransport(cfg.Transport, u.Path)
	if err != nil {
		return "", err
	}
	u.Path, u.RawPath, u.RawQuery, u.ForceQuery, u.Fragment = tc.Path, "", "", false, ""
	if cfg.ServerName == "" {
		return "", errors.New("lc: server_name is required")
	}
	if _, err := decodePublicKey(cfg.ServerPublicKey); err != nil {
		return "", fmt.Errorf("lc: server public key: %w", err)
	}
	priv, err := decodeKeyFile(cfg.ClientPrivateKeyFile, nil)
	if err != nil {
		return "", fmt.Errorf("lc: client private key: %w", err)
	}
	derived := ClientID(priv.Public().(ed25519.PublicKey))
	if cfg.ClientID == "" || cfg.ClientID != derived {
		return "", errors.New("lc: client_id does not match the client private key")
	}
	link := ShareLink{
		Version: linkVersion, Protocol: ProtocolName, Name: name, Listen: cfg.Listen,
		ServerURL: u.String(), ServerName: cfg.ServerName, ServerPublicKey: cfg.ServerPublicKey,
		ClientID: cfg.ClientID, ClientPrivateKey: base64.RawURLEncoding.EncodeToString(priv.Seed()), Transport: tc,
	}
	if cfg.CAFile != "" {
		pem, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return "", fmt.Errorf("lc: read ca_file: %w", err)
		}
		if len(pem) > 256*1024 || !x509.NewCertPool().AppendCertsFromPEM(pem) {
			return "", errors.New("lc: ca_file is too large or contains no PEM certificates")
		}
		link.CA = string(pem)
	}
	raw, err := json.Marshal(link)
	if err != nil {
		return "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	if len(token)+len(LinkScheme)+len(name)*3+1 > maxShareLinkSize {
		return "", errors.New("lc: encoded share link exceeds size limit")
	}
	// The optional fragment is the human-readable name and is not part of the
	// signed/authenticated configuration. URL escaping keeps arbitrary Unicode.
	if name != "" {
		return LinkScheme + token + "#" + url.QueryEscape(name), nil
	}
	return LinkScheme + token, nil
}

// ParseShareLink accepts canonical lc:// links and the lc1:// spelling. It
// verifies consistency of all key material and normalization of transport
// settings without performing any network I/O.
func ParseShareLink(raw string) (ImportedClient, error) {
	var out ImportedClient
	raw = strings.TrimSpace(raw)
	var token, fragment string
	switch {
	case strings.HasPrefix(raw, LinkScheme):
		token, fragment, _ = strings.Cut(strings.TrimPrefix(raw, LinkScheme), "#")
	case strings.HasPrefix(raw, LinkSchemeV1):
		token, fragment, _ = strings.Cut(strings.TrimPrefix(raw, LinkSchemeV1), "#")
	default:
		return out, errors.New("lc: link must start with lc:// or lc1://")
	}
	if token == "" || len(token) > maxShareLinkSize {
		return out, errors.New("lc: invalid share link length")
	}
	if strings.ContainsAny(token, "/? \t\r\n") {
		return out, errors.New("lc: invalid share link token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil {
		return out, errors.New("lc: share link is not valid base64url")
	}
	var link ShareLink
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&link); err != nil {
		return out, fmt.Errorf("lc: decode share link: %w", err)
	}
	if dec.More() || len(bytes.TrimSpace(payload[dec.InputOffset():])) != 0 {
		return out, errors.New("lc: share link contains trailing data")
	}
	if link.Version != linkVersion || link.Protocol != ProtocolName {
		return out, fmt.Errorf("lc: unsupported share link version=%d protocol=%q", link.Version, link.Protocol)
	}
	name := link.Name
	if fragment != "" {
		decoded, decodeErr := url.QueryUnescape(fragment)
		if decodeErr != nil || len([]rune(decoded)) > 64 || strings.ContainsAny(decoded, "\r\n\x00") {
			return out, errors.New("lc: invalid share link name fragment")
		}
		name = decoded
	}
	if len([]rune(name)) > 64 || strings.ContainsAny(name, "\r\n\x00") {
		return out, errors.New("lc: invalid share link name")
	}
	u, err := url.Parse(link.ServerURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return out, errors.New("lc: share link server URL is not an absolute https URL without user information")
	}
	tc, err := NormalizeTransport(link.Transport, u.Path)
	if err != nil {
		return out, err
	}
	u.Path, u.RawPath, u.RawQuery, u.ForceQuery, u.Fragment = tc.Path, "", "", false, ""
	if link.ServerName == "" {
		return out, errors.New("lc: share link has no server name")
	}
	if _, err = decodePublicKey(link.ServerPublicKey); err != nil {
		return out, fmt.Errorf("lc: share link server public key: %w", err)
	}
	seed, err := base64.RawURLEncoding.DecodeString(link.ClientPrivateKey)
	if err != nil || len(seed) != ed25519.SeedSize {
		return out, errors.New("lc: share link has invalid client private key")
	}
	priv := ed25519.NewKeyFromSeed(seed)
	derived := ClientID(priv.Public().(ed25519.PublicKey))
	if link.ClientID == "" || link.ClientID != derived {
		return out, errors.New("lc: share link client_id does not match its private key")
	}
	if link.CA != "" {
		if len(link.CA) > 256*1024 || !x509.NewCertPool().AppendCertsFromPEM([]byte(link.CA)) {
			return out, errors.New("lc: share link contains an invalid certificate bundle")
		}
		out.CA = []byte(link.CA)
	}
	listen := link.Listen
	if listen == "" {
		listen = "127.0.0.1:1080"
	}
	out.Name = name
	out.Link = link
	out.PrivateSeed = append([]byte(nil), seed...)
	out.Config = ClientConfig{
		Listen: listen, ServerURL: u.String(), ServerName: link.ServerName,
		ServerPublicKey: link.ServerPublicKey, ClientID: link.ClientID,
		ClientPrivateKeyFile: "client.key", Transport: tc,
	}
	if len(out.CA) > 0 {
		out.Config.CAFile = "ca.pem"
	}
	return out, nil
}

// ImportShareLink parses a link and exclusively creates client.json, client.key
// and (when embedded) ca.pem in dir. It never overwrites or changes an existing
// client. The directory is created with 0700 and all files with 0600.
func ImportShareLink(raw, dir, nameOverride string) (ImportedClient, error) {
	imported, err := ParseShareLink(raw)
	if err != nil {
		return imported, err
	}
	if nameOverride != "" {
		if len([]rune(nameOverride)) > 64 || strings.ContainsAny(nameOverride, "\r\n\x00") {
			return imported, errors.New("lc: invalid imported client name")
		}
		imported.Name = nameOverride
	}
	if imported.Name != "" {
		imported.Config.Name = imported.Name
	}
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return imported, fmt.Errorf("lc: create import directory: %w", err)
	}
	keyPath := filepath.Join(dir, "client.key")
	configPath := filepath.Join(dir, "client.json")
	caPath := filepath.Join(dir, "ca.pem")
	paths := []string{keyPath, configPath}
	if len(imported.CA) > 0 {
		paths = append(paths, caPath)
	}
	for _, p := range paths {
		if _, statErr := os.Lstat(p); statErr == nil {
			return imported, fmt.Errorf("lc: refusing to overwrite %s", p)
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return imported, fmt.Errorf("lc: inspect %s: %w", p, statErr)
		}
	}
	body, err := json.MarshalIndent(imported.Config, "", "  ")
	if err != nil {
		return imported, err
	}
	files := []struct {
		path string
		data []byte
	}{
		{keyPath, []byte(base64.StdEncoding.EncodeToString(imported.PrivateSeed) + "\n")},
		{configPath, append(body, '\n')},
	}
	if len(imported.CA) > 0 {
		files = append(files, struct {
			path string
			data []byte
		}{caPath, imported.CA})
	}
	written := make([]string, 0, len(files))
	for _, f := range files {
		if err = writeExclusive(f.path, f.data, 0o600); err != nil {
			for _, p := range written {
				_ = os.Remove(p)
			}
			return imported, err
		}
		written = append(written, f.path)
	}
	return imported, nil
}
