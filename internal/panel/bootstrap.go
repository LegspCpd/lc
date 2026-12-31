package panel

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
)

// Options configure the management daemon. Empty fields receive safe defaults.
type Options struct {
	DataDir     string
	Host        string
	RelayListen string
	CertFile    string
	KeyFile     string
	// PanelTLSListen enables a separate HTTPS dashboard listener. Empty keeps
	// the long-standing loopback HTTP-only administration plane. The optional
	// dedicated certificate/key fall back to the relay's certificate/key.
	PanelTLSListen   string
	PanelTLSCertFile string
	PanelTLSKeyFile  string
	// PanelTLSClientCAFile enables client-certificate authentication on the
	// HTTPS dashboard only. The PEM bundle is the complete trust store; the
	// plaintext loopback listener and relay are unaffected.
	PanelTLSClientCAFile string
	// PanelTLSReloadSeconds enables periodic last-known-good reloading of the
	// explicit dashboard certificate/key and/or explicit client CA bundle.
	// Zero disables reloading. It never reloads the relay certificate, enables
	// HTTPS, or reloads credentials that were not explicitly configured.
	PanelTLSReloadSeconds int
	// LoginThrottleFailures enables an optional in-memory per-account lockout
	// after this many consecutive failed dashboard sign-ins. Zero disables it
	// and keeps the long-standing unlimited-401 behavior. When nonzero,
	// LoginThrottleSeconds (1..86400) sets the fixed lockout window.
	LoginThrottleFailures int
	LoginThrottleSeconds  int
	Version               string
	Commit                string
	BuildDate             string
	Profile               string
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".lc-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err = tmp.Chmod(mode); err == nil {
		_, err = tmp.Write(data)
	}
	if err == nil {
		err = tmp.Sync()
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(name, path)
}

func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// ensureSelfSigned creates a self-signed CA-capable server certificate. The
// certificate is also the trust anchor bundled for lc clients. Operators may
// instead pass certificates from a publicly trusted CA.
func ensureSelfSigned(certPath, keyPath, host string) error {
	if fileExists(certPath) && fileExists(keyPath) {
		return nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: host, Organization: []string{"lc self-signed"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}
	if ip := net.ParseIP(host); ip != nil {
		tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
	} else {
		tmpl.DNSNames = append(tmpl.DNSNames, host)
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	if err = writeFileAtomic(certPath, certPEM, 0o644); err != nil {
		return err
	}
	return writeFileAtomic(keyPath, keyPEM, 0o600)
}

func ensureIdentity(path string) (string, error) {
	if fileExists(path) {
		return lc.PublicKeyFromKeyFile(path)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	seed := []byte(base64.StdEncoding.EncodeToString(priv.Seed()) + "\n")
	if err = writeFileAtomic(path, seed, 0o600); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(pub), nil
}

func ensureRelayConfig(dataDir, host, listen, streamPath, certPath, keyPath string, transport lc.TransportConfig) (lc.ServerConfig, error) {
	cfgPath := filepath.Join(dataDir, "server.json")
	identityPath := filepath.Join(dataDir, "server.key")
	pub, err := ensureIdentity(identityPath)
	if err != nil {
		return lc.ServerConfig{}, fmt.Errorf("panel: create relay identity: %w", err)
	}
	_ = pub
	if fileExists(cfgPath) {
		cfg, loadErr := lc.LoadServerConfig(cfgPath)
		if loadErr != nil {
			return lc.ServerConfig{}, fmt.Errorf("panel: load relay config: %w", loadErr)
		}
		if cfg.Clients == nil {
			cfg.Clients = map[string]string{}
		}
		if cfg.StreamPath != streamPath || cfg.Transport != transport {
			cfg.StreamPath = streamPath
			cfg.Transport = transport
			raw, marshalErr := json.MarshalIndent(cfg, "", "  ")
			if marshalErr != nil {
				return lc.ServerConfig{}, marshalErr
			}
			raw = append(raw, '\n')
			if writeErr := writeFileAtomic(cfgPath, raw, 0o600); writeErr != nil {
				return lc.ServerConfig{}, fmt.Errorf("panel: sync relay config: %w", writeErr)
			}
		}
		cfg.Transport = transport
		return cfg, nil
	}
	cfg := lc.ServerConfig{
		Listen:       listen,
		ServerName:   host,
		StreamPath:   streamPath,
		Transport:    transport,
		TLSCertFile:  certPath,
		TLSKeyFile:   keyPath,
		IdentityFile: identityPath,
		Clients:      map[string]string{},
	}
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return cfg, err
	}
	raw = append(raw, '\n')
	if err = writeFileAtomic(cfgPath, raw, 0o600); err != nil {
		return cfg, fmt.Errorf("panel: write relay config: %w", err)
	}
	return cfg, nil
}

// NewApp bootstraps identities, relay configuration, admin state and routes.
// It does not listen on any socket, which keeps it directly testable.
func NewApp(opts Options) (*App, error) {
	if opts.LoginThrottleFailures < 0 || opts.LoginThrottleFailures > maxLoginThrottleFailures {
		return nil, errors.New("panel: login throttle failure threshold must be 0 (disabled) or between 1 and 100")
	}
	if opts.LoginThrottleSeconds < 0 || opts.LoginThrottleSeconds > maxLoginThrottleSeconds {
		return nil, errors.New("panel: login throttle lockout seconds must be between 0 (disabled) and 86400")
	}
	if opts.LoginThrottleFailures > 0 && opts.LoginThrottleSeconds == 0 {
		return nil, errors.New("panel: login throttle failure threshold requires a lockout of 1..86400 seconds")
	}
	switch opts.Profile {
	case "":
		opts.Profile = "root"
	case "root", "rootless":
	default:
		return nil, errors.New("panel: profile must be root or rootless")
	}
	dataDir := firstNonEmpty(opts.DataDir, "data")
	store, err := newStore(dataDir)
	if err != nil {
		return nil, err
	}
	st := store.snapshot()
	if st.Version == 0 {
		host := firstNonEmpty(opts.Host, "localhost")
		if strings.ContainsAny(host, "/ \t\r\n") {
			return nil, errors.New("panel: invalid host")
		}
		streamPath, pathErr := newStreamPath()
		if pathErr != nil {
			return nil, pathErr
		}
		listen := firstNonEmpty(opts.RelayListen, ":443")
		if _, _, splitErr := net.SplitHostPort(listen); splitErr != nil {
			return nil, fmt.Errorf("panel: invalid relay listen address: %w", splitErr)
		}
		st = State{
			Version:            stateVersion,
			Host:               host,
			Listen:             listen,
			StreamPath:         streamPath,
			Transport:          lc.TransportConfig{Mode: lc.TransportHTTPS, Path: streamPath, Fingerprint: lc.FingerprintGo},
			CertificatePath:    filepath.Join(dataDir, "fullchain.pem"),
			CertificateKeyPath: filepath.Join(dataDir, "privkey.pem"),
			IdentityPath:       filepath.Join(dataDir, "server.key"),
			Clients:            map[string]*ClientRecord{},
			CreatedAt:          time.Now().UTC(),
		}
		store.mu.Lock()
		store.state = st
		err = store.saveLocked()
		store.mu.Unlock()
		if err != nil {
			return nil, fmt.Errorf("panel: initialize state: %w", err)
		}
	} else if opts.Host != "" && opts.Host != st.Host {
		return nil, errors.New("panel: host is fixed after first boot; edit panel.json only when rotating certificates")
	}
	certPath := firstNonEmpty(opts.CertFile, st.CertificatePath)
	keyPath := firstNonEmpty(opts.KeyFile, st.CertificateKeyPath)
	if err = ensureSelfSigned(certPath, keyPath, st.Host); err != nil {
		return nil, fmt.Errorf("panel: prepare TLS certificate: %w", err)
	}
	tlsCert, err := tls.LoadX509KeyPair(certPath, keyPath)
	if err != nil {
		return nil, fmt.Errorf("panel: load TLS keypair: %w", err)
	}
	cfg, err := ensureRelayConfig(dataDir, st.Host, st.Listen, st.StreamPath, certPath, keyPath, st.Transport)
	if err != nil {
		return nil, err
	}
	relay, err := lc.NewServer(cfg)
	if err != nil {
		return nil, err
	}
	app := newApp(store, relay, opts)
	app.certPath, app.keyPath = certPath, keyPath
	app.tlsConfig = &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{tlsCert},
		NextProtos:   []string{"h2", "http/1.1"},
	}
	app.tlsConfig.GetConfigForClient = app.relayTLSConfigForClient(app.tlsConfig)
	if opts.PanelTLSListen != "" {
		if opts.PanelTLSReloadSeconds < 0 || opts.PanelTLSReloadSeconds > 86400 {
			return nil, errors.New("panel: dashboard TLS reload interval must be between 1 and 86400 seconds (0 disables it)")
		}
		if _, _, splitErr := net.SplitHostPort(opts.PanelTLSListen); splitErr != nil {
			return nil, fmt.Errorf("panel: invalid dashboard TLS listen address: %w", splitErr)
		}
		panelCertPath := firstNonEmpty(opts.PanelTLSCertFile)
		panelKeyPath := firstNonEmpty(opts.PanelTLSKeyFile)
		dedicatedPanelCert := panelCertPath != ""
		if (panelCertPath == "") != (panelKeyPath == "") {
			return nil, errors.New("panel: dashboard TLS certificate and key must be configured together")
		}
		if panelCertPath == "" {
			// A public relay certificate normally also names the dashboard
			// hostname. Operators serving it from another name can opt into an
			// independent keypair rather than weakening either listener.
			panelCertPath, panelKeyPath = certPath, keyPath
		}
		panelCert, loadErr := tls.LoadX509KeyPair(panelCertPath, panelKeyPath)
		if loadErr != nil {
			return nil, fmt.Errorf("panel: load dashboard TLS keypair: %w", loadErr)
		}
		panelTLSConfig := &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{panelCert},
			NextProtos:   []string{"h2", "http/1.1"},
		}
		if strings.TrimSpace(opts.PanelTLSClientCAFile) != "" {
			clientCAs, caErr := loadPanelClientCAPool(strings.TrimSpace(opts.PanelTLSClientCAFile))
			if caErr != nil {
				return nil, caErr
			}
			panelTLSConfig.ClientCAs = clientCAs
			panelTLSConfig.ClientAuth = tls.RequireAndVerifyClientCert
		}
		app.panelTLSConfig = panelTLSConfig
		if opts.PanelTLSReloadSeconds > 0 {
			reloadCA := strings.TrimSpace(opts.PanelTLSClientCAFile) != ""
			if !dedicatedPanelCert && !reloadCA {
				return nil, errors.New("panel: dashboard TLS reload requires an explicit dashboard certificate/key or client CA; the relay certificate is not reloaded")
			}
			reloader := &panelTLSReloader{
				interval:   time.Duration(opts.PanelTLSReloadSeconds) * time.Second,
				base:       panelTLSConfig,
				reloadCert: dedicatedPanelCert,
				certPath:   panelCertPath,
				keyPath:    panelKeyPath,
				reloadCA:   reloadCA,
				caPath:     strings.TrimSpace(opts.PanelTLSClientCAFile),
				stop:       make(chan struct{}),
				now:        time.Now,
			}
			reloader.current.Store(panelTLSConfig)
			app.panelTLSReload = reloader
			app.panelTLSConfig = reloader.serverConfig()
		}
	} else if strings.TrimSpace(opts.PanelTLSCertFile) != "" || strings.TrimSpace(opts.PanelTLSKeyFile) != "" || strings.TrimSpace(opts.PanelTLSClientCAFile) != "" {
		return nil, errors.New("panel: dashboard TLS certificate or client CA requires the dashboard TLS listener")
	} else if opts.PanelTLSReloadSeconds != 0 {
		return nil, errors.New("panel: dashboard TLS reload requires the dashboard TLS listener")
	}
	relay.SetObserver(app.traffic)
	if err = relay.ReloadClients(store.enabledKeys()); err != nil {
		return nil, err
	}
	if app.panelTLSReload != nil {
		app.panelTLSReload.start()
	}
	return app, nil
}

func (a *App) serverPublicKey() (string, error) {
	return lc.PublicKeyFromKeyFile(a.store.snapshot().IdentityPath)
}

func certificateFingerprint(certPEM []byte) string {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return ""
	}
	sum := sha256.Sum256(block.Bytes)
	return fmt.Sprintf("%x", sum[:])
}
