//go:build linux || android

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/LegspCpd/lc/internal/panel"
)

// These values are injected by GoReleaser or the release workflow.
var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	dataDir := flag.String("data-dir", envOr("LC_DATA_DIR", "/var/lib/lc"), "persistent state directory")
	host := flag.String("host", envOr("LC_HOST", ""), "public server hostname or IP (first boot only)")
	relayListen := flag.String("relay-listen", envOr("LC_RELAY_LISTEN", ":443"), "public TLS relay listen address (first boot only)")
	panelListen := flag.String("panel-listen", envOr("LC_PANEL_LISTEN", "127.0.0.1:2095"), "admin HTTP listen address; keep on loopback and use an SSH tunnel")
	certFile := flag.String("tls-cert", envOr("LC_TLS_CERT", ""), "optional PEM certificate path; default self-signed in data-dir")
	keyFile := flag.String("tls-key", envOr("LC_TLS_KEY", ""), "optional PEM private key path; default self-signed in data-dir")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Printf("lcd %s (commit %s, built %s)\n", version, commit, buildDate)
		return
	}
	app, err := panel.NewApp(panel.Options{
		DataDir: *dataDir, Host: *host, RelayListen: *relayListen,
		CertFile: *certFile, KeyFile: *keyFile,
		Version: version, Commit: commit, BuildDate: buildDate,
	})
	if err != nil {
		log.Fatalf("lcd: startup failed: %v", err)
	}
	defer app.Close()
	relayServer := &http.Server{
		Addr:              app.RelayListen(),
		Handler:           app.RelayHandler(),
		TLSConfig:         app.TLSConfig(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       90 * time.Second,
		ErrorLog:          log.New(os.Stderr, "lcd relay: ", log.LstdFlags),
	}
	panelServer := &http.Server{
		Addr:              *panelListen,
		Handler:           app.PanelHandler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          log.New(os.Stderr, "lcd panel: ", log.LstdFlags),
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errCh := make(chan error, 2)
	go func() {
		tlsCfg := relayServer.TLSConfig
		if tlsCfg == nil {
			tlsCfg = &tls.Config{MinVersion: tls.VersionTLS13}
		}
		// Certificates are already installed in TLSConfig.
		errCh <- relayServer.ListenAndServeTLS("", "")
	}()
	go func() { errCh <- panelServer.ListenAndServe() }()
	log.Printf("lc relay %s listening on %s (TLS); dashboard http://%s", version, app.RelayListen(), *panelListen)
	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-errCh:
		stop()
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = relayServer.Shutdown(shutdownCtx)
	_ = panelServer.Shutdown(shutdownCtx)
	if runErr != nil && !errors.Is(runErr, http.ErrServerClosed) {
		log.Fatalf("lcd: server stopped: %v", runErr)
	}
}
