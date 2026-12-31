//go:build linux || android

package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"sync"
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

// rootlessPort rejects privileged ports before the daemon tries to bind.
// A rootless deployment gets no capabilities and never relies on a relaxed
// net.ipv4.ip_unprivileged_port_start setting.
func rootlessPort(label, address string) error {
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("%s: invalid listen address %q: %w", label, address, err)
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("%s: invalid port %q", label, port)
	}
	if n < 1024 {
		return fmt.Errorf("%s: port %d is privileged; the rootless profile only binds ports 1024..65535", label, n)
	}
	return nil
}

func main() {
	profile := envOr("LC_PROFILE", "root")
	if profile != "root" && profile != "rootless" {
		log.Fatalf("lcd: LC_PROFILE/-profile must be root or rootless, got %q", profile)
	}
	dataDir := flag.String("data-dir", envOr("LC_DATA_DIR", "/var/lib/lc"), "persistent state directory")
	host := flag.String("host", envOr("LC_HOST", ""), "public server hostname or IP (first boot only)")
	relayListen := flag.String("relay-listen", envOr("LC_RELAY_LISTEN", ":443"), "public TLS relay listen address (first boot only)")
	panelListen := flag.String("panel-listen", envOr("LC_PANEL_LISTEN", "127.0.0.1:2095"), "admin HTTP listen address; keep on loopback and use an SSH tunnel")
	certFile := flag.String("tls-cert", envOr("LC_TLS_CERT", ""), "optional PEM certificate path; default self-signed in data-dir")
	keyFile := flag.String("tls-key", envOr("LC_TLS_KEY", ""), "optional PEM private key path; default self-signed in data-dir")
	panelTLSListen := flag.String("panel-tls-listen", envOr("LC_PANEL_TLS_LISTEN", ""), "optional HTTPS dashboard listen address; empty disables the HTTPS listener")
	panelTLSCertFile := flag.String("panel-tls-cert", envOr("LC_PANEL_TLS_CERT", ""), "optional PEM certificate for HTTPS dashboard; empty reuses -tls-cert")
	panelTLSKeyFile := flag.String("panel-tls-key", envOr("LC_PANEL_TLS_KEY", ""), "optional PEM private key for HTTPS dashboard; empty reuses -tls-key")
	panelTLSClientCAFile := flag.String("panel-tls-client-ca", envOr("LC_PANEL_TLS_CLIENT_CA", ""), "optional PEM CA bundle; require a trusted client certificate on the HTTPS dashboard")
	panelTLSReload := flag.String("panel-tls-reload-seconds", envOr("LC_PANEL_TLS_RELOAD_SECONDS", "0"), "optional dashboard TLS reload interval in seconds (1..86400; 0 disables); reloads only explicit dashboard cert/key and/or client CA")
	loginThrottleFailuresFlag := flag.String("login-throttle-failures", envOr("LC_LOGIN_THROTTLE_FAILURES", "0"), "optional consecutive failed dashboard sign-ins per account before a temporary lockout (0 disables; 1..100)")
	loginThrottleSecondsFlag := flag.String("login-throttle-seconds", envOr("LC_LOGIN_THROTTLE_SECONDS", "300"), "optional dashboard sign-in lockout window in seconds (1..86400; used only when failures is enabled)")
	profileFlag := flag.String("profile", profile, "deployment profile: root or rootless (never uses elevation)")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Printf("lcd %s (commit %s, built %s)\n", version, commit, buildDate)
		return
	}
	profile = *profileFlag
	if profile != "root" && profile != "rootless" {
		log.Fatalf("lcd: -profile must be root or rootless, got %q", profile)
	}
	if profile == "rootless" {
		if os.Geteuid() == 0 {
			log.Fatal("lcd: rootless profile refuses to run as uid 0; run it as an ordinary user without sudo")
		}
		if err := rootlessPort("relay", *relayListen); err != nil {
			log.Fatalf("lcd: %v", err)
		}
		if err := rootlessPort("dashboard", *panelListen); err != nil {
			log.Fatalf("lcd: %v", err)
		}
		if *panelTLSListen != "" {
			if err := rootlessPort("dashboard TLS", *panelTLSListen); err != nil {
				log.Fatalf("lcd: %v", err)
			}
		}
	}
	panelTLSReloadSeconds, err := strconv.Atoi(*panelTLSReload)
	if err != nil {
		log.Fatalf("lcd: -panel-tls-reload-seconds must be an integer: %v", err)
	}
	loginThrottleFailures, err := strconv.Atoi(*loginThrottleFailuresFlag)
	if err != nil {
		log.Fatalf("lcd: -login-throttle-failures must be an integer: %v", err)
	}
	loginThrottleSeconds, err := strconv.Atoi(*loginThrottleSecondsFlag)
	if err != nil {
		log.Fatalf("lcd: -login-throttle-seconds must be an integer: %v", err)
	}
	app, err := panel.NewApp(panel.Options{
		DataDir: *dataDir, Host: *host, RelayListen: *relayListen,
		CertFile: *certFile, KeyFile: *keyFile,
		PanelTLSListen: *panelTLSListen, PanelTLSCertFile: *panelTLSCertFile, PanelTLSKeyFile: *panelTLSKeyFile,
		PanelTLSClientCAFile:  *panelTLSClientCAFile,
		PanelTLSReloadSeconds: panelTLSReloadSeconds,
		LoginThrottleFailures: loginThrottleFailures,
		LoginThrottleSeconds:  loginThrottleSeconds,
		Profile:               profile,
		Version:               version, Commit: commit, BuildDate: buildDate,
	})
	if err != nil {
		log.Fatalf("lcd: startup failed: %v", err)
	}
	defer app.Close()
	if profile == "rootless" {
		// The persisted listen address wins after first boot. Reject a state
		// directory bootstrapped with a privileged port even if the flags now
		// look safe.
		if err := rootlessPort("relay", app.RelayListen()); err != nil {
			log.Fatalf("lcd: %v", err)
		}
	}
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
	var panelTLSServer *http.Server
	if tlsConfig := app.PanelTLSConfig(); tlsConfig != nil {
		panelTLSServer = &http.Server{
			Addr:              *panelTLSListen,
			Handler:           app.PanelHandler(),
			TLSConfig:         tlsConfig,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
			ErrorLog:          log.New(os.Stderr, "lcd panel TLS: ", log.LstdFlags),
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	quicServer, err := app.ListenQUIC()
	if err != nil {
		log.Fatalf("lcd: relay QUIC startup failed: %v", err)
	}
	errCh := make(chan error, 4)
	var servers sync.WaitGroup
	serverCount := 3
	if panelTLSServer != nil {
		serverCount++
	}
	servers.Add(serverCount)
	go func() {
		defer servers.Done()
		// Certificates are already installed in TLSConfig.
		serveErr := relayServer.ListenAndServeTLS("", "")
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		errCh <- serveErr
	}()
	go func() {
		defer servers.Done()
		serveErr := panelServer.ListenAndServe()
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		errCh <- serveErr
	}()
	if panelTLSServer != nil {
		go func() {
			defer servers.Done()
			// The TLSConfig already contains the selected certificate.
			serveErr := panelTLSServer.ListenAndServeTLS("", "")
			if errors.Is(serveErr, http.ErrServerClosed) {
				serveErr = nil
			}
			errCh <- serveErr
		}()
	}
	go func() {
		defer servers.Done()
		errCh <- quicServer.Serve(ctx)
	}()
	log.Printf("lc relay %s profile=%s listening on %s (TLS TCP and UDP/QUIC %s); dashboard http://%s", version, profile, app.RelayListen(), lc.QUICALPN, *panelListen)
	if panelTLSServer != nil {
		if tlsMode := app.PanelTLSConfig(); tlsMode != nil && tlsMode.ClientAuth == tls.RequireAndVerifyClientCert {
			log.Printf("lc dashboard HTTPS listening on %s (TLS 1.3+, client certificate required; plaintext listener unchanged)", panelTLSServer.Addr)
		} else {
			log.Printf("lc dashboard HTTPS listening on %s (TLS 1.3+)", panelTLSServer.Addr)
		}
	}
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
	if panelTLSServer != nil {
		_ = panelTLSServer.Shutdown(shutdownCtx)
	}
	_ = quicServer.Close()
	// If the select above received a server error, it already consumed one
	// channel send. Wait for every listener goroutine and range over the closed
	// channel instead of assuming a fixed number of sends remain buffered;
	// otherwise a fatal first error deadlocks shutdown and the service looks
	// alive while its panel is already gone.
	servers.Wait()
	close(errCh)
	for serveErr := range errCh {
		if runErr == nil && serveErr != nil {
			runErr = serveErr
		}
	}
	if runErr != nil {
		log.Fatalf("lcd: server stopped: %v", runErr)
	}
}
