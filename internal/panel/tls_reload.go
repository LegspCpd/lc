package panel

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

// panelTLSReloader is deliberately a last-known-good loader, not a certificate
// manager. It never generates, signs or persists credentials. A failed read or
// validation leaves the complete previous snapshot active, including when only
// one of two configured inputs changed.
type panelTLSReloader struct {
	interval   time.Duration
	base       *tls.Config
	reloadCert bool
	certPath   string
	keyPath    string
	reloadCA   bool
	caPath     string
	current    atomic.Pointer[tls.Config]
	stop       chan struct{}
	done       chan struct{}
	closeOnce  sync.Once
	now        func() time.Time
}

// load reads all reloadable material before publishing any of it. In
// particular, a new server certificate is not installed if the simultaneously
// configured client trust bundle is invalid.
func (r *panelTLSReloader) load() (*tls.Config, error) {
	cfg := r.base.Clone()
	cfg.GetConfigForClient = nil
	if r.reloadCert {
		pair, err := tls.LoadX509KeyPair(r.certPath, r.keyPath)
		if err != nil {
			return nil, fmt.Errorf("lc dashboard TLS: load replacement keypair: %w", err)
		}
		leaf, err := x509.ParseCertificate(pair.Certificate[0])
		if err != nil {
			return nil, fmt.Errorf("lc dashboard TLS: parse replacement leaf certificate: %w", err)
		}
		now := r.now()
		if now.Before(leaf.NotBefore) {
			return nil, fmt.Errorf("lc dashboard TLS: replacement certificate is not valid before %s", leaf.NotBefore.UTC().Format(time.RFC3339))
		}
		if now.After(leaf.NotAfter) {
			return nil, fmt.Errorf("lc dashboard TLS: replacement certificate expired at %s", leaf.NotAfter.UTC().Format(time.RFC3339))
		}
		pair.Leaf = leaf
		cfg.Certificates = []tls.Certificate{pair}
	}
	if r.reloadCA {
		pool, err := loadPanelClientCAPool(r.caPath)
		if err != nil {
			return nil, fmt.Errorf("lc dashboard TLS: %w", err)
		}
		cfg.ClientCAs = pool
		cfg.ClientAuth = tls.RequireAndVerifyClientCert
	}
	return cfg, nil
}

// reloadNow publishes one complete validated snapshot. The active snapshot is
// immutable after publication, so handshakes already consulting it are not
// affected by a later rotation.
func (r *panelTLSReloader) reloadNow() error {
	next, err := r.load()
	if err != nil {
		return err
	}
	r.current.Store(next)
	return nil
}

// forClient is installed only on the outer configuration. A snapshot returned
// for a handshake has no callback, avoiding recursive configuration lookup.
func (r *panelTLSReloader) forClient(*tls.ClientHelloInfo) (*tls.Config, error) {
	active := r.current.Load()
	if active == nil {
		return nil, errors.New("lc dashboard TLS: no active configuration")
	}
	return active.Clone(), nil
}

func (r *panelTLSReloader) serverConfig() *tls.Config {
	active := r.current.Load()
	if active == nil {
		return nil
	}
	cfg := active.Clone()
	cfg.GetConfigForClient = r.forClient
	return cfg
}

func (r *panelTLSReloader) start() {
	r.done = make(chan struct{})
	go func() {
		defer close(r.done)
		ticker := time.NewTicker(r.interval)
		defer ticker.Stop()
		for {
			select {
			case <-r.stop:
				return
			case <-ticker.C:
				if err := r.reloadNow(); err != nil {
					log.Printf("%v; keeping the previous configuration", err)
				}
			}
		}
	}()
}

func (r *panelTLSReloader) Close() {
	r.closeOnce.Do(func() {
		close(r.stop)
		<-r.done
	})
}
