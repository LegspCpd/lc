//go:build linux || android

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
)

const (
	defaultProbeTimeout = 5 * time.Second
	minProbeTimeout     = 100 * time.Millisecond
	maxProbeTimeout     = 30 * time.Second
	probeReportFormat   = "lc.probe.v1"
)

type probeReport struct {
	Format    string            `json:"format"`
	TimeoutMS int64             `json:"timeout_ms"`
	Results   []probeNodeResult `json:"results"`
}

type probeNodeResult struct {
	Node      string `json:"node"`
	Transport string `json:"transport"`
	OK        bool   `json:"ok"`
	LatencyMS int64  `json:"latency_ms,omitempty"`
	Error     string `json:"error,omitempty"`
}

var errProbeNodeFailed = errors.New("one or more selected fleet nodes failed the handshake probe")

func probeLatencyMS(elapsed time.Duration) int64 {
	if elapsed <= 0 {
		return 1
	}
	// Round up so a successful sub-millisecond handshake is not reported as
	// zero latency. This is the measured handshake duration, not an RTT sample.
	return int64((elapsed + time.Millisecond - 1) / time.Millisecond)
}

func writeProbeReport(w io.Writer, report probeReport, asJSON bool) error {
	if asJSON {
		encoder := json.NewEncoder(w)
		encoder.SetEscapeHTML(false)
		return encoder.Encode(report)
	}
	for _, result := range report.Results {
		if result.OK {
			if _, err := fmt.Fprintf(w, "node %q transport=%s ok latency_ms=%d\n", result.Node, result.Transport, result.LatencyMS); err != nil {
				return err
			}
			continue
		}
		if _, err := fmt.Fprintf(w, "node %q transport=%s failed error=%q\n", result.Node, result.Transport, result.Error); err != nil {
			return err
		}
	}
	return nil
}

func probeFleetNode(parent context.Context, timeout time.Duration, node lc.FleetNodeConfig) probeNodeResult {
	result := probeNodeResult{Node: node.Name, Transport: "unknown"}
	cfg, err := lc.LoadClientConfig(node.ConfigFile)
	if err != nil {
		result.Error = "load client config: " + err.Error()
		return result
	}
	client, err := lc.NewClient(cfg)
	if err != nil {
		result.Error = "initialize client: " + err.Error()
		return result
	}
	defer client.Close()
	transport, err := lc.NormalizeTransport(cfg.Transport, "")
	if err == nil {
		result.Transport = transport.Mode
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	elapsed, err := client.ProbeHandshake(ctx)
	timedOut := errors.Is(ctx.Err(), context.DeadlineExceeded)
	cancel()
	if err != nil {
		switch {
		case parent.Err() != nil:
			result.Error = "interrupted"
		case timedOut || errors.Is(err, context.DeadlineExceeded):
			result.Error = "timeout"
		default:
			result.Error = err.Error()
		}
		return result
	}
	result.OK = true
	result.LatencyMS = probeLatencyMS(elapsed)
	return result
}

func runProbe(args []string) error {
	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	configPath := fs.String("config", "fleet.json", "path to experimental fleet configuration")
	nodeName := fs.String("node", "", "probe only this enabled node (default: all enabled nodes in order)")
	timeout := fs.Duration("timeout", defaultProbeTimeout, "per-node handshake timeout (100ms..30s)")
	asJSON := fs.Bool("json", false, "write stable JSON report to stdout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: lc probe -config fleet.json [-node NAME] [-timeout 5s] [-json]")
	}
	if *timeout < minProbeTimeout || *timeout > maxProbeTimeout {
		return fmt.Errorf("probe timeout %s is outside %s..%s", *timeout, minProbeTimeout, maxProbeTimeout)
	}
	cfg, err := lc.LoadFleetConfig(*configPath)
	if err != nil {
		return err
	}
	nodes := make([]lc.FleetNodeConfig, 0, len(cfg.Nodes))
	for _, node := range cfg.Nodes {
		if node.Disabled || (*nodeName != "" && node.Name != *nodeName) {
			continue
		}
		nodes = append(nodes, node)
	}
	if *nodeName != "" && len(nodes) == 0 {
		return fmt.Errorf("node %q is not an enabled node in this fleet", *nodeName)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	report := probeReport{Format: probeReportFormat, TimeoutMS: timeout.Milliseconds(), Results: make([]probeNodeResult, 0, len(nodes))}
	failed := 0
	for _, node := range nodes {
		result := probeFleetNode(ctx, *timeout, node)
		if !result.OK {
			failed++
		}
		report.Results = append(report.Results, result)
	}
	if err := writeProbeReport(os.Stdout, report, *asJSON); err != nil {
		return err
	}
	if failed != 0 {
		return fmt.Errorf("%w (%d/%d failed)", errProbeNodeFailed, failed, len(nodes))
	}
	return nil
}
