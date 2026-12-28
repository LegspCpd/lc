package lc

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
)

// ClientCredentials is a newly generated client identity. PrivateKeySeed is
// returned exactly once by the provisioning API to the authenticated admin;
// ordinary listings never contain it.
type ClientCredentials struct {
	ID             string
	PublicKey      string
	PrivateKeySeed string
}

// NewClientCredentials creates an Ed25519 identity in the same encoding used
// by the lc client key file and server configuration.
func NewClientCredentials() (ClientCredentials, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return ClientCredentials{}, fmt.Errorf("generate client key: %w", err)
	}
	return ClientCredentials{
		ID:             ClientID(pub),
		PublicKey:      base64.StdEncoding.EncodeToString(pub),
		PrivateKeySeed: base64.StdEncoding.EncodeToString(priv.Seed()),
	}, nil
}

// PublicKeyFromPrivateSeed returns the canonical public key string.
func PublicKeyFromPrivateSeed(seed string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(seed))
	if err != nil || len(raw) != ed25519.SeedSize {
		return "", errors.New("invalid private seed")
	}
	priv := ed25519.NewKeyFromSeed(raw)
	return base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)), nil
}

// PublicKeyFromKeyFile derives the public identity from a base64 seed file.
func PublicKeyFromKeyFile(path string) (string, error) {
	priv, err := decodeKeyFile(path, nil)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(priv.Public().(ed25519.PublicKey)), nil
}
