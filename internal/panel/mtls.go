package panel

import (
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

// loadPanelClientCAPool loads an explicit trust bundle for dashboard mTLS.
// It deliberately does not merge system or public roots: the operator's CA
// bundle is the complete set of issuers accepted on the HTTPS management port.
func loadPanelClientCAPool(path string) (*x509.CertPool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("panel: read dashboard client CA: %w", err)
	}
	pool := x509.NewCertPool()
	now := time.Now()
	count := 0
	rest := raw
	for {
		block, remainder := pem.Decode(rest)
		if block == nil {
			if strings.TrimSpace(string(rest)) != "" {
				return nil, errors.New("panel: parse dashboard client CA: invalid or trailing non-PEM data")
			}
			break
		}
		if block.Type != "CERTIFICATE" {
			return nil, fmt.Errorf("panel: dashboard client CA contains non-certificate PEM block %q", block.Type)
		}
		cert, parseErr := x509.ParseCertificate(block.Bytes)
		if parseErr != nil {
			return nil, fmt.Errorf("panel: parse dashboard client CA certificate: %w", parseErr)
		}
		if !cert.IsCA || cert.KeyUsage&x509.KeyUsageCertSign == 0 {
			return nil, fmt.Errorf("panel: dashboard client trust certificate %q is not a CA with keyCertSign", cert.Subject.String())
		}
		if now.Before(cert.NotBefore) {
			return nil, fmt.Errorf("panel: dashboard client CA certificate %q is not valid yet", cert.Subject.String())
		}
		if now.After(cert.NotAfter) {
			return nil, fmt.Errorf("panel: dashboard client CA certificate %q has expired", cert.Subject.String())
		}
		pool.AddCert(cert)
		count++
		rest = remainder
	}
	if count == 0 {
		return nil, errors.New("panel: dashboard client CA file contains no certificates")
	}
	return pool, nil
}
