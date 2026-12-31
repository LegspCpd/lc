//go:build linux || android

// Command lc is the client, server, and configuration tool for the LC-1
// encrypted relay protocol.
package main

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
	"github.com/LegspCpd/lc/internal/selfupdate"
)

var (
	version   = "dev"
	commit    = "unknown"
	buildDate = "unknown"
)

const (
	defaultSubscriptionFollowInterval = 5 * time.Minute
	minSubscriptionFollowInterval     = 30 * time.Second
	maxSubscriptionFollowInterval     = 24 * time.Hour
)

func main() {
	log.SetFlags(log.Ldate | log.Ltime | log.LUTC | log.Lmsgprefix)
	log.SetPrefix("lc: ")
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "init":
		err = runInit(os.Args[2:])
	case "server":
		err = runServer(os.Args[2:])
	case "client":
		err = runClient(os.Args[2:])
	case "fleet":
		err = runFleet(os.Args[2:])
	case "probe":
		err = runProbe(os.Args[2:])
	case "link":
		err = runLink(os.Args[2:])
	case "traffic-report":
		err = runTrafficReport(os.Args[2:])
	case "traffic-compare":
		err = runTrafficCompare(os.Args[2:])
	case "mldsa-keygen":
		err = runMLDSAKeygen(os.Args[2:])
	case "subscription":
		err = runSubscription(os.Args[2:])
	case "import-link":
		err = runImportLink(os.Args[2:])
	case "update":
		err = runUpdate(os.Args[2:])
	case "version", "--version", "-version":
		fmt.Printf("lc %s (%s, built %s, %s)\n", version, commit, buildDate, runtime.Version())
	case "help", "--help", "-h":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", os.Args[1])
		usage()
		os.Exit(2)
	}
	if err != nil {
		log.Printf("error: %v", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `lc — encrypted HTTP/2 relay with a local SOCKS5 front end

Usage:
  lc init    -dir DIR -host HOST [-url HTTPS_URL] [-listen :443] [-local 127.0.0.1:1080]
  lc server  -config server.json
  lc client  -config client.json
  lc fleet   -config fleet.json                     (experimental local failover)
  lc probe   -config fleet.json [-node NAME] [-timeout 5s] [-samples N] [-rank] [-save-ranked NEW_FILE] [-json]
                                                    (fresh authenticated control probe; no payload)
  lc traffic-report -pcap FILE [-json] [-max-packets N] [-max-flows N]
  lc traffic-compare -baseline FILE -candidate FILE [-json] [-max-packets N] [-max-flows N]
  lc mldsa-keygen -out FILE                       (new independent ML-DSA-65 seed; prints public key)
  lc subscription export -config fleet.json -out FILE [-format base64|plain]
  lc subscription import -file FILE -dir NEW_DIR [-listen 127.0.0.1:1080]
  lc subscription fetch  -url HTTPS_URL -dir NEW_DIR [-listen 127.0.0.1:1080]
                          [-ca FILE] [-bearer-file FILE] [-timeout 30s]
  lc subscription follow -url HTTPS_URL -dir MANAGED_DIR [-listen 127.0.0.1:1080]
                          [-ca FILE] [-bearer-file FILE] [-timeout 30s]
                          [-interval 5m]
  lc link    -config client.json [-name NAME]       (prints a secret lc:// link)
  lc import-link -link lc://... -dir DIR [-name NAME] (writes client.json + client.key)
  lc update  [-check] [-version vX.Y.Z] [-bin-dir DIR] [-force]
  lc version

The client exposes SOCKS5 with no authentication on the configured loopback
address. Keep that listener private. Configuration files are strict JSON.
The experimental fleet command selects independent client configs for each
new SOCKS5 connection; it does not migrate established connections.
probe attempts one fresh, authenticated LC-1 handshake per selected enabled
fleet node and closes it immediately. Its latency covers only relay control-
plane setup. It sends no SOCKS request or payload and does not measure a
website, DNS, throughput, packet loss, or censorship resistance. Timeouts are
100ms..30s per node; enabled nodes are attempted sequentially.
traffic-report reads a classic pcap or pcapng file offline and prints TCP/UDP
packet length and timing distributions. It never transmits captured data and
does not establish that traffic is indistinguishable from another application.
traffic-compare reads two classic pcap or pcapng files and reports descriptive
total-variation distances for quantized wire length, payload length and
per-flow inter-packet gaps. It applies no similarity threshold and proves
nothing about detectability, censorship resistance or a particular observer.
Both captures are untrusted offline input and are never transmitted or executed.

mldsa-keygen creates a new experimental ML-DSA-65 seed file with exclusive
0600 permissions and prints only its base64 public key. It does not alter an
existing file or configure a relay or client. Rollout is manual: configure
separate pins at both ends, enable transport.lc_inner_hybrid_pq, and restart.

subscription is a pack of private lc:// links for enabled fleet nodes. Both
plain and base64 forms contain private keys, not encryption. Exports create a
new 0600 file; imports must target a new directory. Packs are not compatible
with Clash or sing-box. fetch is an explicit one-shot HTTPS GET into a new
directory, not a scheduled updater: it rejects redirects and ambient proxies,
optionally trusts only -ca and sends -bearer-file as a Bearer token. The URL
may itself contain secrets; keep command lines and shell history private.
No response body, token, or URL is printed. follow is an experimental
foreground refresher for a directory it manages itself: it fetches immediately,
then after each completed fetch/update waits -interval (30s..24h, default 5m).
It retries failures, keeps the last good directory, and replaces a managed
directory only after staging a complete validated pack; it does not reload a
running fleet. A brief target-absent window and crash recovery are documented
in docs/SUBSCRIPTIONS.md. Certificate revocation checking and pinning are not
performed.

update checks the latest stable GitHub release, verifies the SHA-256 of the
archive for this Linux/Android architecture, validates both new binaries, and
atomically replaces lc and lcd beside the running lc executable. A failed
replacement restores the previous binaries. Restart a running lcd service
after an update; configuration, identities and the web panel are not touched.
`)
}

func runLink(args []string) error {
	fs := flag.NewFlagSet("link", flag.ContinueOnError)
	configPath := fs.String("config", "", "client configuration to export")
	name := fs.String("name", "", "optional node name (at most 64 characters)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *configPath == "" || fs.NArg() != 0 {
		return errors.New("usage: lc link -config client.json [-name NAME]")
	}
	cfg, err := lc.LoadClientConfig(*configPath)
	if err != nil {
		return err
	}
	if *name == "" {
		*name = cfg.Name
	}
	link, err := lc.CreateShareLink(cfg, *name)
	if err != nil {
		return err
	}
	fmt.Println(link)
	return nil
}

func runImportLink(args []string) error {
	fs := flag.NewFlagSet("import-link", flag.ContinueOnError)
	link := fs.String("link", "", "lc:// or lc1:// link (contains a private client key)")
	dir := fs.String("dir", "", "new directory for client.json, client.key and optional ca.pem")
	name := fs.String("name", "", "override the optional node name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *link == "" || *dir == "" || fs.NArg() != 0 {
		return errors.New("usage: lc import-link -link lc://... -dir DIR [-name NAME]")
	}
	imported, err := lc.ImportShareLink(*link, *dir, *name)
	if err != nil {
		return err
	}
	fmt.Printf("imported %s into %s\n", imported.Name, filepath.Join(*dir, "client.json"))
	return nil
}

func runSubscription(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: lc subscription export -config fleet.json -out FILE [-format base64|plain] | lc subscription import -file FILE -dir NEW_DIR [-listen 127.0.0.1:1080] | lc subscription fetch -url HTTPS_URL -dir NEW_DIR [-listen 127.0.0.1:1080] [-ca FILE] [-bearer-file FILE] [-timeout 30s] | lc subscription follow -url HTTPS_URL -dir MANAGED_DIR [-listen 127.0.0.1:1080] [-ca FILE] [-bearer-file FILE] [-timeout 30s] [-interval 5m]")
	}
	switch args[0] {
	case "export":
		return runSubscriptionExport(args[1:])
	case "import":
		return runSubscriptionImport(args[1:])
	case "fetch":
		return runSubscriptionFetch(args[1:])
	case "follow":
		return runSubscriptionFollow(args[1:])
	default:
		return fmt.Errorf("lc subscription: unknown action %q; use export, import, fetch or follow", args[0])
	}
}

func runSubscriptionExport(args []string) error {
	fs := flag.NewFlagSet("subscription export", flag.ContinueOnError)
	configPath := fs.String("config", "", "fleet configuration to export")
	out := fs.String("out", "", "new private file to create (mode 0600; never overwritten)")
	format := fs.String("format", lc.SubscriptionFormatBase64, "pack format: base64 or plain")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *configPath == "" || *out == "" || fs.NArg() != 0 {
		return errors.New("usage: lc subscription export -config fleet.json -out FILE [-format base64|plain]")
	}
	data, err := lc.ExportFleetSubscription(*configPath, *format)
	if err != nil {
		return err
	}
	if err = lc.WriteSubscriptionFile(*out, data); err != nil {
		return err
	}
	fmt.Printf("exported enabled fleet subscription to %s (secret; new file mode 0600)\n", *out)
	return nil
}

func runSubscriptionImport(args []string) error {
	fs := flag.NewFlagSet("subscription import", flag.ContinueOnError)
	input := fs.String("file", "", "existing plain or base64 lc subscription pack")
	dir := fs.String("dir", "", "new directory for fleet.json and imported node configs")
	listen := fs.String("listen", "127.0.0.1:1080", "local SOCKS5 listen address for the imported fleet")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *input == "" || *dir == "" || fs.NArg() != 0 {
		return errors.New("usage: lc subscription import -file FILE -dir NEW_DIR [-listen 127.0.0.1:1080]")
	}
	data, err := lc.LoadSubscriptionFile(*input)
	if err != nil {
		return err
	}
	cfg, err := lc.ImportFleetSubscription(data, *dir, *listen)
	if err != nil {
		return err
	}
	fmt.Printf("imported %d nodes; fleet configuration: %s\n", len(cfg.Nodes), filepath.Join(*dir, "fleet.json"))
	return nil
}

func runSubscriptionFetch(args []string) error {
	fs := flag.NewFlagSet("subscription fetch", flag.ContinueOnError)
	rawURL := fs.String("url", "", "HTTPS URL of a plain or base64 lc pack (may contain secrets)")
	dir := fs.String("dir", "", "new directory for fleet.json and imported node configs")
	listen := fs.String("listen", "127.0.0.1:1080", "local SOCKS5 listen address for the imported fleet")
	caFile := fs.String("ca", "", "optional PEM CA bundle replacing the system trust roots for this request")
	bearerFile := fs.String("bearer-file", "", "optional file containing an ASCII Bearer token (never printed)")
	timeout := fs.Duration("timeout", 30*time.Second, "total request timeout (1s..5m)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *rawURL == "" || *dir == "" || fs.NArg() != 0 {
		return errors.New("usage: lc subscription fetch -url HTTPS_URL -dir NEW_DIR [-listen 127.0.0.1:1080] [-ca FILE] [-bearer-file FILE] [-timeout 30s]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	data, err := lc.FetchSubscription(ctx, *rawURL, *caFile, *bearerFile, *timeout)
	if err != nil {
		return err
	}
	cfg, err := lc.ImportFleetSubscription(data, *dir, *listen)
	if err != nil {
		return err
	}
	fmt.Printf("fetched and imported %d nodes; fleet configuration: %s\n", len(cfg.Nodes), filepath.Join(*dir, "fleet.json"))
	return nil
}

func validateSubscriptionFollowFlags(interval, timeout time.Duration) error {
	if interval < minSubscriptionFollowInterval || interval > maxSubscriptionFollowInterval {
		return errors.New("lc subscription follow: interval must be between 30s and 24h")
	}
	if timeout < time.Second || timeout > 5*time.Minute {
		return errors.New("lc subscription follow: timeout must be between 1s and 5m")
	}
	return nil
}

func runSubscriptionFollow(args []string) error {
	fs := flag.NewFlagSet("subscription follow", flag.ContinueOnError)
	rawURL := fs.String("url", "", "HTTPS URL of a plain or base64 lc pack (may contain secrets)")
	dir := fs.String("dir", "", "new or follower-managed directory for fleet.json and imported nodes")
	listen := fs.String("listen", "127.0.0.1:1080", "local SOCKS5 listen address written when the directory is created or replaced")
	caFile := fs.String("ca", "", "optional PEM CA bundle replacing the system trust roots for each request")
	bearerFile := fs.String("bearer-file", "", "optional file containing an ASCII Bearer token (read per attempt, never printed)")
	timeout := fs.Duration("timeout", 30*time.Second, "total request timeout per attempt (1s..5m)")
	interval := fs.Duration("interval", defaultSubscriptionFollowInterval, "wait after each completed attempt before the next (30s..24h)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *rawURL == "" || *dir == "" || fs.NArg() != 0 {
		return errors.New("usage: lc subscription follow -url HTTPS_URL -dir MANAGED_DIR [-listen 127.0.0.1:1080] [-ca FILE] [-bearer-file FILE] [-timeout 30s] [-interval 5m]")
	}
	if err := validateSubscriptionFollowFlags(*interval, *timeout); err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cleanDir := filepath.Clean(*dir)
	fmt.Printf("following HTTPS subscription into managed directory %s every %s after each completed attempt (Ctrl-C to stop)\n", cleanDir, *interval)
	return lc.FollowSubscription(ctx, lc.SubscriptionFollowOptions{
		Dir:      *dir,
		Listen:   *listen,
		Interval: *interval,
		Fetch: func(ctx context.Context) ([]byte, error) {
			return lc.FetchSubscription(ctx, *rawURL, *caFile, *bearerFile, *timeout)
		},
		OnResult: func(result lc.SubscriptionRefreshResult) {
			state := "unchanged"
			if result.Created {
				state = "created"
			} else if result.Changed {
				state = "updated"
			}
			fmt.Printf("subscription %s: %d nodes; managed fleet configuration: %s\n", state, result.Nodes, filepath.Join(cleanDir, "fleet.json"))
		},
		OnError: func(err error) {
			fmt.Fprintf(os.Stderr, "lc subscription follow: attempt error: %v\n", err)
		},
	})
}

func runUpdate(args []string) error {
	fs := flag.NewFlagSet("update", flag.ContinueOnError)
	check := fs.Bool("check", false, "report whether a newer stable release exists without changing files")
	requested := fs.String("version", "", "install this release tag instead of the latest stable (for example v2.6.0)")
	repo := fs.String("repo", selfupdate.DefaultRepo, "GitHub owner/repository providing the release")
	binDir := fs.String("bin-dir", "", "directory containing lc and lcd (default: directory of this executable)")
	force := fs.Bool("force", false, "reinstall or downgrade to the requested release")
	apiBase := fs.String("api-base", "", "release API base URL override for staging and tests")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("update takes no positional arguments")
	}
	dir := *binDir
	if dir == "" {
		executable, err := os.Executable()
		if err != nil {
			return fmt.Errorf("locate running lc executable: %w", err)
		}
		if resolved, err := filepath.EvalSymlinks(executable); err == nil {
			executable = resolved
		}
		dir = filepath.Dir(executable)
	}
	result, err := selfupdate.Run(context.Background(), selfupdate.Options{
		CurrentVersion: version, RequestedVersion: *requested, Repo: *repo,
		BinDir: dir, APIBase: *apiBase, Token: updateToken(*apiBase), CheckOnly: *check, Force: *force,
	})
	if result.RolledBack {
		fmt.Fprintln(os.Stderr, "lc update: replacement failed; previous binaries were restored")
	}
	if err != nil {
		return err
	}
	switch {
	case *check && result.Available:
		fmt.Printf("update available: %s -> %s\n", result.CurrentVersion, result.TargetVersion)
	case *check:
		fmt.Printf("lc is up to date (%s; checked %s)\n", result.CurrentVersion, result.TargetVersion)
	case result.Updated:
		fmt.Printf("updated lc and lcd to %s; restart any running lcd service to use the new binaries\n", result.TargetVersion)
	default:
		fmt.Printf("lc is up to date (%s)\n", result.TargetVersion)
	}
	return nil
}

// updateToken returns an optional credential for the official GitHub API.
// An explicit API base is used by staging/tests, so ambient credentials must
// never be forwarded there. The self-updater only sends the result on its
// metadata request, never on public archive or checksum downloads.
func updateToken(apiBase string) string {
	if apiBase != "" {
		return ""
	}
	for _, name := range []string{"LC_UPDATE_TOKEN", "GITHUB_TOKEN", "GH_TOKEN"} {
		if token := strings.TrimSpace(os.Getenv(name)); token != "" {
			return token
		}
	}
	return ""
}

func runInit(args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	dir := fs.String("dir", ".", "state directory to create or populate")
	host := fs.String("host", "", "certificate DNS name (also the TLS SNI and pinned server name)")
	rawURL := fs.String("url", "", "outer HTTPS URL (default https://HOST/lc/v1/stream)")
	listen := fs.String("listen", ":443", "server listen address")
	local := fs.String("local", "127.0.0.1:1080", "client loopback SOCKS5 address")
	if err := fs.Parse(args); err != nil {
		return err
	}
	res, err := lc.InitState(*dir, *host, *rawURL, *listen, *local)
	if err != nil {
		return err
	}
	fmt.Printf("Created LC-1 identities and templates:\n  server config: %s\n  client config: %s\n  server key:    %s (mode 0600)\n  client key:    %s (mode 0600)\n  client id:     %s\n\nNext: place fullchain.pem and privkey.pem beside server.json.\nBoth machines need a working, reasonably accurate clock for outer tickets.\n", res.ServerConfig, res.ClientConfig, res.ServerKey, res.ClientKey, res.ClientID)
	return nil
}

func runServer(args []string) error {
	fs := flag.NewFlagSet("server", flag.ContinueOnError)
	configPath := fs.String("config", "server.json", "path to server configuration")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := lc.LoadServerConfig(*configPath)
	if err != nil {
		return err
	}
	relay, err := lc.NewServer(cfg)
	if err != nil {
		return err
	}
	cert, err := tls.LoadX509KeyPair(cfg.TLSCertFile, cfg.TLSKeyFile)
	if err != nil {
		return fmt.Errorf("load TLS certificate/key: %w", err)
	}
	tlsConfig := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"h2", "http/1.1"},
	}
	if cfg.Transport.TLSHybridPQ {
		if err = lc.RequireHybridPQOuterTLS(tlsConfig); err != nil {
			return err
		}
	}
	addr := cfg.Listen
	if addr == "" {
		addr = ":443"
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           relay.Handler(),
		TLSConfig:         tlsConfig,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    16 << 10,
		// No ReadTimeout/WriteTimeout: relay DATA streams are deliberately long-lived.
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	quicServer, err := relay.ListenQUIC(addr, tlsConfig)
	if err != nil {
		return fmt.Errorf("start relay QUIC listener: %w", err)
	}
	errCh := make(chan error, 2)
	var servers sync.WaitGroup
	servers.Add(2)
	go func() {
		defer servers.Done()
		serveErr := srv.ListenAndServeTLS("", "")
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
		errCh <- serveErr
	}()
	go func() {
		defer servers.Done()
		errCh <- quicServer.Serve(ctx)
	}()
	log.Printf("relay listening on %s (TLS 1.3 TCP and UDP/QUIC %s, stream path %s)", addr, lc.QUICALPN, lc.StreamPath)
	var runErr error
	select {
	case <-ctx.Done():
	case runErr = <-errCh:
		// A fatal TCP or UDP listener failure tears down the other listener.
		stop()
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	_ = srv.Shutdown(shutdownCtx)
	_ = srv.Close()
	cancel()
	_ = quicServer.Close()
	// A fatal error read by the select is no longer buffered. Wait for both
	// goroutines to finish and consume whatever remains on the closed channel.
	servers.Wait()
	close(errCh)
	for serveErr := range errCh {
		if runErr == nil && serveErr != nil {
			runErr = serveErr
		}
	}
	if runErr != nil {
		return fmt.Errorf("relay server: %w", runErr)
	}
	return nil
}

func runClient(args []string) error {
	fs := flag.NewFlagSet("client", flag.ContinueOnError)
	configPath := fs.String("config", "client.json", "path to client configuration")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := lc.LoadClientConfig(*configPath)
	if err != nil {
		return err
	}
	client, err := lc.NewClient(cfg)
	if err != nil {
		return err
	}
	defer client.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	log.Printf("SOCKS5 proxy listening on %s -> %s", cfg.Listen, cfg.ServerURL)
	return client.ListenAndServe(ctx, cfg.Listen)
}

func runTrafficReport(args []string) error {
	fs := flag.NewFlagSet("traffic-report", flag.ContinueOnError)
	capturePath := fs.String("pcap", "", "classic pcap or pcapng capture (optionally gzip-compressed) to inspect offline")
	asJSON := fs.Bool("json", false, "write the stable metadata report as JSON")
	packetLimit := fs.Int("max-packets", lc.DefaultTrafficPacketLimit, "reject captures with more records than this")
	flowLimit := fs.Int("max-flows", lc.DefaultTrafficFlowLimit, "reject captures with more distinct unidirectional flows than this")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *capturePath == "" {
		return errors.New("usage: lc traffic-report -pcap FILE [-json] [-max-packets N] [-max-flows N]")
	}
	report, err := lc.AnalyzePCAPFile(*capturePath, lc.TrafficReportOptions{PacketLimit: *packetLimit, FlowLimit: *flowLimit})
	if err != nil {
		return err
	}
	if *asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetEscapeHTML(false)
		return encoder.Encode(report)
	}
	return lc.WriteTrafficReport(os.Stdout, report)
}

func runTrafficCompare(args []string) error {
	fs := flag.NewFlagSet("traffic-compare", flag.ContinueOnError)
	baselinePath := fs.String("baseline", "", "classic pcap or pcapng capture (optionally gzip-compressed) used as the descriptive baseline")
	candidatePath := fs.String("candidate", "", "classic pcap or pcapng capture (optionally gzip-compressed) to compare against the baseline")
	asJSON := fs.Bool("json", false, "write the stable comparison as JSON")
	packetLimit := fs.Int("max-packets", lc.DefaultTrafficPacketLimit, "reject either capture with more records than this")
	flowLimit := fs.Int("max-flows", lc.DefaultTrafficFlowLimit, "reject either capture with more distinct unidirectional flows than this")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || *baselinePath == "" || *candidatePath == "" {
		return errors.New("usage: lc traffic-compare -baseline FILE -candidate FILE [-json] [-max-packets N] [-max-flows N]")
	}
	comparison, err := lc.CompareTrafficFiles(*baselinePath, *candidatePath, lc.TrafficReportOptions{PacketLimit: *packetLimit, FlowLimit: *flowLimit})
	if err != nil {
		return err
	}
	if *asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetEscapeHTML(false)
		return encoder.Encode(comparison)
	}
	return lc.WriteTrafficComparison(os.Stdout, comparison)
}

func runMLDSAKeygen(args []string) error {
	fs := flag.NewFlagSet("mldsa-keygen", flag.ContinueOnError)
	outputPath := fs.String("out", "", "new private seed file (must not exist)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 || strings.TrimSpace(*outputPath) == "" {
		return errors.New("usage: lc mldsa-keygen -out NEW_FILE")
	}
	publicKey, err := lc.WriteMLDSA65KeyFile(*outputPath)
	if err != nil {
		return err
	}
	fmt.Println(publicKey)
	return nil
}

func runFleet(args []string) error {
	fs := flag.NewFlagSet("fleet", flag.ContinueOnError)
	configPath := fs.String("config", "fleet.json", "path to experimental fleet configuration")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: lc fleet -config fleet.json")
	}
	cfg, err := lc.LoadFleetConfig(*configPath)
	if err != nil {
		return err
	}
	proxy, err := lc.NewFleet(cfg)
	if err != nil {
		return err
	}
	defer proxy.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	enabled := 0
	for _, node := range cfg.Nodes {
		if !node.Disabled {
			enabled++
		}
	}
	log.Printf("experimental fleet listening on %s with %d enabled nodes (strategy=%s, cooldown=%ds, recovery_probe=%ds; 0=off)", cfg.Listen, enabled, cfg.Strategy, cfg.CooldownSeconds, cfg.RecoveryProbeSeconds)
	return proxy.ListenAndServe(ctx, cfg.Listen)
}
