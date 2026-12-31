package lc

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/cloudflare/circl/sign/mldsa/mldsa65"
)

// WriteMLDSA65KeyFile creates a new independent ML-DSA-65 seed file. The seed
// format is the base64 encoding of exactly mldsa65.SeedSize bytes. Like the
// Ed25519 key files it is a secret, never an encrypted key container. The
// returned base64 value is the public verification key suitable for pinning.
func WriteMLDSA65KeyFile(path string) (string, error) {
	var seed [mldsa65.SeedSize]byte
	if _, err := io.ReadFull(rand.Reader, seed[:]); err != nil {
		return "", fmt.Errorf("lc: generate ML-DSA-65 seed: %w", err)
	}
	defer clear(seed[:])
	publicKey, _ := mldsa65.NewKeyFromSeed(&seed)
	encoded := base64.StdEncoding.EncodeToString(seed[:]) + "\n"
	if err := writeExclusive(path, []byte(encoded), 0o600); err != nil {
		return "", fmt.Errorf("lc: write ML-DSA-65 private seed: %w", err)
	}
	return base64.StdEncoding.EncodeToString(publicKey.Bytes()), nil
}

func decodeMLDSA65KeyFile(path string) (*mldsa65.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seedBytes, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("decode ML-DSA-65 private seed: %w", err)
	}
	if len(seedBytes) != mldsa65.SeedSize {
		clear(seedBytes)
		return nil, fmt.Errorf("ML-DSA-65 private seed is %d bytes, want %d", len(seedBytes), mldsa65.SeedSize)
	}
	var seed [mldsa65.SeedSize]byte
	copy(seed[:], seedBytes)
	clear(seedBytes)
	_, privateKey := mldsa65.NewKeyFromSeed(&seed)
	clear(seed[:])
	return privateKey, nil
}

func decodeMLDSA65PublicKey(text string) (*mldsa65.PublicKey, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, fmt.Errorf("decode ML-DSA-65 public key: %w", err)
	}
	if len(raw) != mldsa65.PublicKeySize {
		return nil, fmt.Errorf("ML-DSA-65 public key is %d bytes, want %d", len(raw), mldsa65.PublicKeySize)
	}
	publicKey := new(mldsa65.PublicKey)
	if err := publicKey.UnmarshalBinary(raw); err != nil {
		return nil, fmt.Errorf("invalid ML-DSA-65 public key: %w", err)
	}
	if !bytes.Equal(publicKey.Bytes(), raw) {
		return nil, errors.New("ML-DSA-65 public key is not in canonical form")
	}
	return publicKey, nil
}

// These immutable key bundles keep the handshake implementation separate from
// configuration loading. The ML-DSA identity is independent of Ed25519; this
// package never derives one secret from the other key's public value.
type innerMLDSAClientKeys struct {
	private      *mldsa65.PrivateKey
	serverPublic *mldsa65.PublicKey
}

type innerMLDSAServerKeys struct {
	private *mldsa65.PrivateKey
	// Keyed by the raw Ed25519 public key. ReloadClients must not change it.
	allowed map[string]*mldsa65.PublicKey
}

func loadClientInnerMLDSA(cfg ClientConfig, tc TransportConfig) (*innerMLDSAClientKeys, error) {
	privateFile := strings.TrimSpace(cfg.MLDSAPrivateKeyFile)
	publicText := strings.TrimSpace(cfg.ServerMLDSAPublicKey)
	if privateFile == "" && publicText == "" {
		return nil, nil
	}
	if !tc.InnerHybridPQ {
		return nil, errors.New("lc: ML-DSA-65 authentication requires lc_inner_hybrid_pq: true")
	}
	if privateFile == "" || publicText == "" {
		return nil, errors.New("lc: lc_mldsa_private_key_file and lc_server_mldsa_public_key must be configured together")
	}
	privateKey, err := decodeMLDSA65KeyFile(privateFile)
	if err != nil {
		return nil, fmt.Errorf("lc: client ML-DSA-65 private key: %w", err)
	}
	serverPublic, err := decodeMLDSA65PublicKey(publicText)
	if err != nil {
		return nil, fmt.Errorf("lc: server ML-DSA-65 public key: %w", err)
	}
	return &innerMLDSAClientKeys{private: privateKey, serverPublic: serverPublic}, nil
}

func loadServerInnerMLDSA(cfg ServerConfig, tc TransportConfig, allowed map[string]ed25519.PublicKey) (*innerMLDSAServerKeys, error) {
	privatePath := strings.TrimSpace(cfg.MLDSAIdentityFile)
	if privatePath == "" && len(cfg.MLDSAClients) == 0 {
		return nil, nil
	}
	if !tc.InnerHybridPQ {
		return nil, errors.New("lc: ML-DSA-65 authentication requires lc_inner_hybrid_pq: true")
	}
	if privatePath == "" || len(cfg.MLDSAClients) == 0 {
		return nil, errors.New("lc: lc_mldsa_identity_file and lc_mldsa_clients must be configured together")
	}
	for id := range cfg.MLDSAClients {
		if _, ok := allowed[id]; !ok {
			return nil, fmt.Errorf("lc: ML-DSA-65 key supplied for unknown client %s", id)
		}
	}
	privateKey, err := decodeMLDSA65KeyFile(privatePath)
	if err != nil {
		return nil, fmt.Errorf("lc: server ML-DSA-65 identity: %w", err)
	}
	allowedMLDSA := make(map[string]*mldsa65.PublicKey, len(allowed))
	for id, edPublic := range allowed {
		encoded, ok := cfg.MLDSAClients[id]
		if !ok {
			return nil, fmt.Errorf("lc: client %s is missing its pinned ML-DSA-65 public key", id)
		}
		publicKey, decodeErr := decodeMLDSA65PublicKey(encoded)
		if decodeErr != nil {
			return nil, fmt.Errorf("lc: client %s ML-DSA-65 public key: %w", id, decodeErr)
		}
		allowedMLDSA[string(edPublic)] = publicKey
	}
	return &innerMLDSAServerKeys{private: privateKey, allowed: allowedMLDSA}, nil
}
