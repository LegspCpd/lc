package lc

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	StreamPath = "/lc/v1/stream"
	UserAgent  = "lc/1"
	TicketSkew = 90
)

// ServerConfig is the on-disk configuration of an lc relay.
type ServerConfig struct {
	Listen       string            `json:"listen"`
	ServerName   string            `json:"server_name"`
	StreamPath   string            `json:"stream_path,omitempty"`
	Transport    TransportConfig   `json:"transport,omitempty"`
	TLSCertFile  string            `json:"tls_cert_file"`
	TLSKeyFile   string            `json:"tls_key_file"`
	IdentityFile string            `json:"identity_file"`
	Clients      map[string]string `json:"clients"`
	// MLDSAIdentityFile and MLDSAClients enable the experimental inner
	// ML-DSA-65 handshake, but only together with transport.lc_inner_hybrid_pq.
	// Empty fields leave the existing Ed25519-only handshake unchanged.
	MLDSAIdentityFile string            `json:"lc_mldsa_identity_file,omitempty"`
	MLDSAClients      map[string]string `json:"lc_mldsa_clients,omitempty"`
	CoverUpstream     string            `json:"cover_upstream,omitempty"`
	DialTimeoutSec    int               `json:"dial_timeout_seconds,omitempty"`
}

// ClientConfig is the on-disk configuration of an lc client.
type ClientConfig struct {
	Listen               string   `json:"listen"`
	Name                 string   `json:"lc_name,omitempty"`
	SocksUsername        string   `json:"lc_socks_username,omitempty"`
	SocksPassword        string   `json:"lc_socks_password,omitempty"`
	DirectTargets        []string `json:"lc_direct_targets,omitempty"`
	DirectUDPTargets     []string `json:"lc_direct_udp_targets,omitempty"`
	ServerURL            string   `json:"server_url"`
	ServerName           string   `json:"server_name"`
	ServerPublicKey      string   `json:"server_public_key"`
	ClientID             string   `json:"client_id"`
	ClientPrivateKeyFile string   `json:"client_private_key_file"`
	// MLDSAPrivateKeyFile and ServerMLDSAPublicKey are independent ML-DSA-65
	// authentication material, not derived from the Ed25519 identity.
	MLDSAPrivateKeyFile  string          `json:"lc_mldsa_private_key_file,omitempty"`
	ServerMLDSAPublicKey string          `json:"lc_server_mldsa_public_key,omitempty"`
	CAFile               string          `json:"ca_file,omitempty"`
	Transport            TransportConfig `json:"transport,omitempty"`
}

// InitResult lists the files created by InitState.
type InitResult struct {
	ServerConfig string
	ClientConfig string
	ServerKey    string
	ClientKey    string
	ClientID     string
}

// InitState creates a new server identity, a new client identity, and matching
// configuration templates. An existing config is never overwritten. The TLS
// certificate and key are deliberately not generated: use a real certificate
// for the cover hostname whose A/AAAA record resolves to this server.
func InitState(dir, host, rawURL, listen, local string) (InitResult, error) {
	var out InitResult
	if strings.TrimSpace(host) == "" {
		return out, errors.New("host is required")
	}
	if listen == "" {
		listen = ":443"
	}
	if local == "" {
		local = "127.0.0.1:1080"
	}
	if rawURL == "" {
		rawURL = "https://" + host + StreamPath
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return out, fmt.Errorf("create state directory: %w", err)
	}
	out.ServerConfig = filepath.Join(dir, "server.json")
	out.ClientConfig = filepath.Join(dir, "client.json")
	out.ServerKey = filepath.Join(dir, "server.key")
	out.ClientKey = filepath.Join(dir, "client.key")
	for _, p := range []string{out.ServerConfig, out.ClientConfig, out.ServerKey, out.ClientKey} {
		if _, err := os.Stat(p); err == nil {
			return InitResult{}, fmt.Errorf("refusing to overwrite %s", p)
		} else if !errors.Is(err, os.ErrNotExist) {
			return InitResult{}, fmt.Errorf("inspect %s: %w", p, err)
		}
	}
	serverPub, serverPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return out, fmt.Errorf("generate server identity: %w", err)
	}
	clientPub, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return out, fmt.Errorf("generate client identity: %w", err)
	}
	out.ClientID = ClientID(clientPub)

	seedText := func(k ed25519.PrivateKey) []byte {
		return []byte(base64.StdEncoding.EncodeToString(k.Seed()) + "\n")
	}
	pubText := base64.StdEncoding.EncodeToString(clientPub)
	serverCfg := ServerConfig{
		Listen:       listen,
		ServerName:   host,
		TLSCertFile:  "fullchain.pem",
		TLSKeyFile:   "privkey.pem",
		IdentityFile: "server.key",
		Clients:      map[string]string{out.ClientID: pubText},
		Transport:    TransportConfig{Mode: TransportHTTPS, Path: StreamPath, Fingerprint: FingerprintGo, TrafficProfile: TrafficBrowser},
	}
	clientCfg := ClientConfig{
		Listen:               local,
		ServerURL:            rawURL,
		ServerName:           host,
		ServerPublicKey:      base64.StdEncoding.EncodeToString(serverPub),
		ClientID:             out.ClientID,
		ClientPrivateKeyFile: "client.key",
		Transport:            TransportConfig{Mode: TransportHTTPS, Path: StreamPath, Fingerprint: FingerprintGo, TrafficProfile: TrafficBrowser},
	}
	serverJSON, err := json.MarshalIndent(serverCfg, "", "  ")
	if err != nil {
		return out, err
	}
	clientJSON, err := json.MarshalIndent(clientCfg, "", "  ")
	if err != nil {
		return out, err
	}
	files := []struct {
		path string
		data []byte
		mode os.FileMode
	}{
		{out.ServerKey, seedText(serverPriv), 0o600},
		{out.ClientKey, seedText(clientPriv), 0o600},
		{out.ServerConfig, append(serverJSON, '\n'), 0o600},
		{out.ClientConfig, append(clientJSON, '\n'), 0o600},
	}
	for _, f := range files {
		if err := writeExclusive(f.path, f.data, f.mode); err != nil {
			return InitResult{}, err
		}
	}
	return out, nil
}

func writeExclusive(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return fmt.Errorf("create %s: %w", path, err)
	}
	if _, err = f.Write(data); err != nil {
		_ = f.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", path, err)
	}
	return nil
}

func decodeStrict(data []byte, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	return nil
}

func resolvePath(base, p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(base, p)
}

// LoadServerConfig reads a server config and resolves key paths relative to it.
func LoadServerConfig(path string) (ServerConfig, error) {
	var cfg ServerConfig
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err = decodeStrict(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("decode server config: %w", err)
	}
	base := filepath.Dir(path)
	cfg.TLSCertFile = resolvePath(base, cfg.TLSCertFile)
	cfg.TLSKeyFile = resolvePath(base, cfg.TLSKeyFile)
	cfg.IdentityFile = resolvePath(base, cfg.IdentityFile)
	cfg.MLDSAIdentityFile = resolvePath(base, cfg.MLDSAIdentityFile)
	return cfg, nil
}

// LoadClientConfig reads a client config and resolves key paths relative to it.
func LoadClientConfig(path string) (ClientConfig, error) {
	var cfg ClientConfig
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg, err
	}
	if err = decodeStrict(raw, &cfg); err != nil {
		return cfg, fmt.Errorf("decode client config: %w", err)
	}
	base := filepath.Dir(path)
	cfg.ClientPrivateKeyFile = resolvePath(base, cfg.ClientPrivateKeyFile)
	cfg.MLDSAPrivateKeyFile = resolvePath(base, cfg.MLDSAPrivateKeyFile)
	cfg.CAFile = resolvePath(base, cfg.CAFile)
	return cfg, nil
}

func decodeKeyFile(path string, want ed25519.PublicKey) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("decode private key: %w", err)
	}
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("private key seed is %d bytes, want %d", len(seed), ed25519.SeedSize)
	}
	priv := ed25519.NewKeyFromSeed(seed)
	if want != nil && !bytes.Equal(priv.Public().(ed25519.PublicKey), want) {
		return nil, errors.New("private key does not match configured public key")
	}
	return priv, nil
}

func decodePublicKey(text string) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, fmt.Errorf("decode public key: %w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("public key is %d bytes, want %d", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// ClientID returns the stable, public 128-bit identifier of a client key.
func ClientID(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	return hex.EncodeToString(sum[:16])
}
