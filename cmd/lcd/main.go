//go:build linux || android

package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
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
	quicServer, err := app.ListenQUIC()
	if err != nil {
		log.Fatalf("lcd: relay QUIC startup failed: %v", err)
	}
	errCh := make(chan error, 3)
	go func() {
		// Certificates are already installed in TLSConfig.
		errCh <- relayServer.ListenAndServeTLS("", "")
	}()
	go func() { errCh <- panelServer.ListenAndServe() }()
	go func() { errCh <- quicServer.Serve(ctx) }()
	log.Printf("lc relay %s listening on %s (TLS TCP and UDP/QUIC %s); dashboard http://%s", version, app.RelayListen(), lc.QUICALPN, *panelListen)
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
	_ = quicServer.Close()
	// relayServer and panelServer each send once; the first error may already
	// have been received by the select above. Drain all serving goroutines so
	// listener and session cleanup completes before the process exits.
	for i := 0; i < 3; i++ {
		if serveErr := <-errCh; runErr == nil && serveErr != nil {
			runErr = serveErr
		}
	}
	if runErr != nil {
		log.Fatalf("lcd: server stopped: %v", runErr)
	}
}
