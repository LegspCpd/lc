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
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
)

const (
	defaultProbeTimeout = 5 * time.Second
	minProbeTimeout     = 100 * time.Millisecond
	maxProbeTimeout     = 30 * time.Second
	defaultProbeSamples = 1
	maxProbeSamples     = lc.MaxProbeSamples
	probeReportFormat   = "lc.probe.v1"
	probeRankLatency    = "latency_ms"
	probeRankMedianRTT  = "rtt_median_ms"
)

type probeReport struct {
	Format    string            `json:"format"`
	TimeoutMS int64             `json:"timeout_ms"`
	Samples   int               `json:"samples,omitempty"`
	RankedBy  string            `json:"ranked_by,omitempty"`
	Results   []probeNodeResult `json:"results"`
}

type probeNodeResult struct {
	Node        string  `json:"node"`
	Transport   string  `json:"transport"`
	OK          bool    `json:"ok"`
	LatencyMS   int64   `json:"latency_ms,omitempty"`
	RTTMS       []int64 `json:"rtt_ms,omitempty"`
	RTTMinMS    int64   `json:"rtt_min_ms,omitempty"`
	RTTMedianMS float64 `json:"rtt_median_ms,omitempty"`
	RTTMaxMS    int64   `json:"rtt_max_ms,omitempty"`
	Error       string  `json:"error,omitempty"`
}

var errProbeNodeFailed = errors.New("one or more selected fleet nodes failed the handshake probe")

func probeLatencyMS(elapsed time.Duration) int64 {
	if elapsed <= 0 {
		return 1
	}
	// Round up so a successful sub-millisecond measurement is not reported as
	// zero. The same convention applies to setup duration and each RTT sample.
	return int64((elapsed + time.Millisecond - 1) / time.Millisecond)
}

// attachProbeRTT records the optional multi-sample view. The default
// single-sample report deliberately retains its original shape. Samples are
// rounded to integer milliseconds before the median is computed, so an even
// count can have a .5 median.
func attachProbeRTT(result *probeNodeResult, samples []time.Duration) {
	if len(samples) <= 1 {
		return
	}
	values := make([]int64, len(samples))
	for i, sample := range samples {
		values[i] = probeLatencyMS(sample)
	}
	result.RTTMS = values
	sorted := append([]int64(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	result.RTTMinMS = sorted[0]
	result.RTTMaxMS = sorted[len(sorted)-1]
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		result.RTTMedianMS = float64(sorted[middle])
	} else {
		result.RTTMedianMS = float64(sorted[middle-1]+sorted[middle]) / 2
	}
}

func writeProbeReport(w io.Writer, report probeReport, asJSON bool) error {
	if asJSON {
		encoder := json.NewEncoder(w)
		encoder.SetEscapeHTML(false)
		return encoder.Encode(report)
	}
	for _, result := range report.Results {
		if result.OK {
			if _, err := fmt.Fprintf(w, "node %q transport=%s ok latency_ms=%d", result.Node, result.Transport, result.LatencyMS); err != nil {
				return err
			}
			if len(result.RTTMS) > 0 {
				if _, err := fmt.Fprintf(w, " samples=%d rtt_ms=", len(result.RTTMS)); err != nil {
					return err
				}
				for i, value := range result.RTTMS {
					if i > 0 {
						if _, err := fmt.Fprint(w, ","); err != nil {
							return err
						}
					}
					if _, err := fmt.Fprint(w, value); err != nil {
						return err
					}
				}
				if _, err := fmt.Fprintf(w, " rtt_min_ms=%d rtt_median_ms=%g rtt_max_ms=%d", result.RTTMinMS, result.RTTMedianMS, result.RTTMaxMS); err != nil {
					return err
				}
			}
			if _, err := fmt.Fprintln(w); err != nil {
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

// rankProbeResults is an optional, manual ordering aid, not a routing policy.
// With multiple samples it compares only the rounded median control RTT;
// otherwise it compares the first-reply setup latency. Stable sorting keeps
// configuration order for equal scores, and failed nodes always follow all
// successful ones in their original relative order.
func rankProbeResults(report *probeReport) {
	report.RankedBy = probeRankLatency
	if report.Samples > 1 {
		report.RankedBy = probeRankMedianRTT
	}
	sort.SliceStable(report.Results, func(i, j int) bool {
		left, right := report.Results[i], report.Results[j]
		if left.OK != right.OK {
			return left.OK
		}
		if !left.OK {
			return false
		}
		if report.RankedBy == probeRankMedianRTT {
			return left.RTTMedianMS < right.RTTMedianMS
		}
		return left.LatencyMS < right.LatencyMS
	})
}

func probeFleetNode(parent context.Context, timeout time.Duration, samples int, node lc.FleetNodeConfig) probeNodeResult {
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
	measurement, err := client.ProbeControl(ctx, samples)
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
	result.LatencyMS = probeLatencyMS(measurement.FirstReply)
	attachProbeRTT(&result, measurement.RTT)
	return result
}

// saveRankedProbeFleet writes a new, manually reviewed candidate fleet only
// after every selected node has passed this probe. It never edits the source
// fleet and does not hot-reload or otherwise affect a running lc fleet.
func saveRankedProbeFleet(configPath, outputPath string, results []probeNodeResult) error {
	names := make([]string, len(results))
	for i, result := range results {
		if !result.OK {
			return fmt.Errorf("ranked fleet snapshot not written: probe failed for node %q", result.Node)
		}
		names[i] = result.Node
	}
	data, err := lc.EncodeRankedFleet(configPath, outputPath, names)
	if err != nil {
		return fmt.Errorf("ranked fleet snapshot not written: %w", err)
	}
	if err = lc.WriteRankedFleetFile(outputPath, data); err != nil {
		return fmt.Errorf("ranked fleet snapshot not written: %w", err)
	}
	return nil
}

func runProbe(args []string) error {
	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	configPath := fs.String("config", "fleet.json", "path to experimental fleet configuration")
	nodeName := fs.String("node", "", "probe only this enabled node (default: all enabled nodes in order)")
	timeout := fs.Duration("timeout", defaultProbeTimeout, "per-node handshake timeout (100ms..30s)")
	samples := fs.Int("samples", defaultProbeSamples, "sequential authenticated control round trips per node (1..10)")
	rank := fs.Bool("rank", false, "sort successful nodes fastest first, failed nodes last (manual ordering aid only)")
	saveRanked := fs.String("save-ranked", "", "with -rank and no -node, write a new candidate fleet file in ranked order; never changes the source or running fleet")
	asJSON := fs.Bool("json", false, "write stable JSON report to stdout")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New("usage: lc probe -config fleet.json [-node NAME] [-timeout 5s] [-samples N] [-rank] [-save-ranked NEW_FILE] [-json]")
	}
	if *saveRanked != "" && !*rank {
		return errors.New("probe -save-ranked requires -rank")
	}
	if *saveRanked != "" && strings.TrimSpace(*saveRanked) == "" {
		return errors.New("probe -save-ranked path must not be blank")
	}
	if *saveRanked != "" && *nodeName != "" {
		return errors.New("probe -save-ranked requires probing all enabled nodes; do not combine it with -node")
	}
	if *timeout < minProbeTimeout || *timeout > maxProbeTimeout {
		return fmt.Errorf("probe timeout %s is outside %s..%s", *timeout, minProbeTimeout, maxProbeTimeout)
	}
	if *samples < 1 || *samples > maxProbeSamples {
		return fmt.Errorf("probe samples %d is outside 1..%d", *samples, maxProbeSamples)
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
	if *samples > 1 {
		report.Samples = *samples
	}
	failed := 0
	for _, node := range nodes {
		result := probeFleetNode(ctx, *timeout, *samples, node)
		if !result.OK {
			failed++
		}
		report.Results = append(report.Results, result)
	}
	if *rank {
		rankProbeResults(&report)
	}
	if err := writeProbeReport(os.Stdout, report, *asJSON); err != nil {
		return err
	}
	if failed != 0 {
		if *saveRanked != "" {
			return fmt.Errorf("%w (%d/%d failed); ranked snapshot was not written", errProbeNodeFailed, failed, len(nodes))
		}
		return fmt.Errorf("%w (%d/%d failed)", errProbeNodeFailed, failed, len(nodes))
	}
	if *saveRanked != "" {
		if err := saveRankedProbeFleet(*configPath, *saveRanked, report.Results); err != nil {
			return err
		}
	}
	return nil
}
