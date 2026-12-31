package lc

import (
	"crypto/tls"
	"errors"
)

// RequireHybridPQOuterTLS applies an opt-in outer transport policy to cfg:
// TLS 1.3 with X25519MLKEM768 as the only key-exchange group, and no session
// tickets that could resume without a full handshake. It does not replace the
// certificate, authenticate a post-quantum identity, or change the inner LC-1
// handshake. Callers sharing cfg must pass a private clone.
func RequireHybridPQOuterTLS(cfg *tls.Config) error {
	if cfg == nil {
		return errors.New("lc: hybrid post-quantum outer TLS requires a configuration")
	}
	cfg.MinVersion = tls.VersionTLS13
	cfg.CurvePreferences = []tls.CurveID{tls.X25519MLKEM768}
	cfg.SessionTicketsDisabled = true
	return nil
}
