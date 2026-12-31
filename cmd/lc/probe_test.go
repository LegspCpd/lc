//go:build linux || android

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProbeLatencyMillisecondsRoundUp(t *testing.T) {
	cases := []struct {
		elapsed time.Duration
		want    int64
	}{
		{-time.Second, 1},
		{0, 1},
		{time.Nanosecond, 1},
		{time.Millisecond, 1},
		{time.Millisecond + time.Nanosecond, 2},
		{1500 * time.Millisecond, 1500},
	}
	for _, tc := range cases {
		if got := probeLatencyMS(tc.elapsed); got != tc.want {
			t.Errorf("probeLatencyMS(%s) = %d, want %d", tc.elapsed, got, tc.want)
		}
	}
}

func TestProbeReportsHaveStableShape(t *testing.T) {
	report := probeReport{
		Format:    probeReportFormat,
		TimeoutMS: 5000,
		Results: []probeNodeResult{
			{Node: "alpha", Transport: "quic", OK: true, LatencyMS: 12},
			{Node: "beta", Transport: "grpc", Error: "timeout"},
		},
	}
	var human bytes.Buffer
	if err := writeProbeReport(&human, report, false); err != nil {
		t.Fatal(err)
	}
	wantHuman := "node \"alpha\" transport=quic ok latency_ms=12\n" +
		"node \"beta\" transport=grpc failed error=\"timeout\"\n"
	if human.String() != wantHuman {
		t.Fatalf("human report = %q, want %q", human.String(), wantHuman)
	}
	var machine bytes.Buffer
	if err := writeProbeReport(&machine, report, true); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Format    string           `json:"format"`
		TimeoutMS int64            `json:"timeout_ms"`
		Results   []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(machine.Bytes(), &decoded); err != nil {
		t.Fatalf("JSON report: %v", err)
	}
	if decoded.Format != "lc.probe.v1" || decoded.TimeoutMS != 5000 || len(decoded.Results) != 2 {
		t.Fatalf("decoded report = %+v", decoded)
	}
	if decoded.Results[0]["ok"] != true || decoded.Results[0]["latency_ms"] != float64(12) {
		t.Fatalf("successful JSON result = %#v", decoded.Results[0])
	}
	if _, present := decoded.Results[0]["error"]; present {
		t.Fatalf("successful result exposed an error field: %#v", decoded.Results[0])
	}
	if decoded.Results[1]["ok"] != false || decoded.Results[1]["error"] != "timeout" {
		t.Fatalf("failed JSON result = %#v", decoded.Results[1])
	}
	if _, present := decoded.Results[1]["latency_ms"]; present {
		t.Fatalf("failed result exposed a latency field: %#v", decoded.Results[1])
	}
	if !strings.Contains(machine.String(), `"format":"lc.probe.v1"`) {
		t.Fatalf("JSON format is not stable: %s", machine.String())
	}
}

func TestAttachProbeRTTRoundsSamplesBeforeStatistics(t *testing.T) {
	result := probeNodeResult{OK: true}
	attachProbeRTT(&result, []time.Duration{
		1500 * time.Microsecond,
		4 * time.Millisecond,
		time.Millisecond,
		2501 * time.Microsecond,
	})
	want := []int64{2, 4, 1, 3}
	if len(result.RTTMS) != len(want) {
		t.Fatalf("RTTMS = %v, want %v", result.RTTMS, want)
	}
	for i := range want {
		if result.RTTMS[i] != want[i] {
			t.Fatalf("RTTMS = %v, want %v", result.RTTMS, want)
		}
	}
	if result.RTTMinMS != 1 || result.RTTMedianMS != 2.5 || result.RTTMaxMS != 4 {
		t.Fatalf("RTT statistics = min %d, median %g, max %d", result.RTTMinMS, result.RTTMedianMS, result.RTTMaxMS)
	}

	odd := probeNodeResult{OK: true}
	attachProbeRTT(&odd, []time.Duration{3 * time.Millisecond, time.Millisecond, 2 * time.Millisecond})
	if odd.RTTMinMS != 1 || odd.RTTMedianMS != 2 || odd.RTTMaxMS != 3 {
		t.Fatalf("odd RTT statistics = min %d, median %g, max %d", odd.RTTMinMS, odd.RTTMedianMS, odd.RTTMaxMS)
	}

	single := probeNodeResult{OK: true}
	attachProbeRTT(&single, []time.Duration{time.Millisecond})
	if single.RTTMS != nil || single.RTTMinMS != 0 || single.RTTMedianMS != 0 || single.RTTMaxMS != 0 {
		t.Fatalf("single sample changed default report shape: %+v", single)
	}
}

func TestProbeReportsMultiSampleShape(t *testing.T) {
	report := probeReport{
		Format:    probeReportFormat,
		TimeoutMS: 5000,
		Samples:   4,
		Results: []probeNodeResult{
			{Node: "alpha", Transport: "quic", OK: true, LatencyMS: 42, RTTMS: []int64{3, 5, 4, 6}, RTTMinMS: 3, RTTMedianMS: 4.5, RTTMaxMS: 6},
			{Node: "beta", Transport: "grpc", Error: "timeout"},
		},
	}
	var human bytes.Buffer
	if err := writeProbeReport(&human, report, false); err != nil {
		t.Fatal(err)
	}
	wantHuman := "node \"alpha\" transport=quic ok latency_ms=42 samples=4 rtt_ms=3,5,4,6 rtt_min_ms=3 rtt_median_ms=4.5 rtt_max_ms=6\n" +
		"node \"beta\" transport=grpc failed error=\"timeout\"\n"
	if human.String() != wantHuman {
		t.Fatalf("human report = %q, want %q", human.String(), wantHuman)
	}
	var machine bytes.Buffer
	if err := writeProbeReport(&machine, report, true); err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Format    string           `json:"format"`
		TimeoutMS int64            `json:"timeout_ms"`
		Samples   int              `json:"samples"`
		Results   []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(machine.Bytes(), &decoded); err != nil {
		t.Fatalf("JSON report: %v", err)
	}
	if decoded.Format != "lc.probe.v1" || decoded.TimeoutMS != 5000 || decoded.Samples != 4 || len(decoded.Results) != 2 {
		t.Fatalf("decoded report = %+v", decoded)
	}
	first := decoded.Results[0]
	if first["ok"] != true || first["latency_ms"] != float64(42) || first["rtt_min_ms"] != float64(3) ||
		first["rtt_median_ms"] != 4.5 || first["rtt_max_ms"] != float64(6) {
		t.Fatalf("multi-sample JSON result = %#v", first)
	}
	rtts, ok := first["rtt_ms"].([]any)
	if !ok || len(rtts) != 4 || rtts[0] != float64(3) || rtts[1] != float64(5) || rtts[2] != float64(4) || rtts[3] != float64(6) {
		t.Fatalf("multi-sample rtt_ms = %#v", first["rtt_ms"])
	}
	if _, present := decoded.Results[1]["rtt_ms"]; present {
		t.Fatalf("failed result exposed RTT samples: %#v", decoded.Results[1])
	}
}

func TestProbeRejectsOutOfRangeTimeoutBeforeLoadingFleet(t *testing.T) {
	for _, value := range []string{"99ms", "31s", "0s", "-1s"} {
		err := runProbe([]string{"-config", "does-not-exist.json", "-timeout", value})
		if err == nil || !strings.Contains(err.Error(), "outside 100ms..30s") {
			t.Errorf("timeout %s error = %v", value, err)
		}
	}
}

func TestProbeRejectsOutOfRangeSamplesBeforeLoadingFleet(t *testing.T) {
	for _, value := range []string{"-1", "0", "11", "100"} {
		err := runProbe([]string{"-config", "does-not-exist.json", "-samples", value})
		if err == nil || !strings.Contains(err.Error(), "outside 1..10") {
			t.Errorf("samples %s error = %v", value, err)
		}
	}
}

func probeResultNames(results []probeNodeResult) []string {
	names := make([]string, len(results))
	for i := range results {
		names[i] = results[i].Node
	}
	return names
}

func TestRankProbeResultsByFirstReplyIsStableAndPlacesFailuresLast(t *testing.T) {
	report := probeReport{
		Samples: 1,
		Results: []probeNodeResult{
			{Node: "failed-first", Error: "timeout"},
			{Node: "tie-a", OK: true, LatencyMS: 20},
			{Node: "slow", OK: true, LatencyMS: 80},
			{Node: "failed-second", Error: "refused"},
			{Node: "fast", OK: true, LatencyMS: 5},
			{Node: "tie-b", OK: true, LatencyMS: 20},
		},
	}
	rankProbeResults(&report)
	if report.RankedBy != probeRankLatency {
		t.Fatalf("ranked_by = %q, want %q", report.RankedBy, probeRankLatency)
	}
	want := []string{"fast", "tie-a", "tie-b", "slow", "failed-first", "failed-second"}
	got := probeResultNames(report.Results)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ranked order = %v, want %v", got, want)
	}
	// Ranking is display ordering only; it must not rewrite measurements or errors.
	if report.Results[3].LatencyMS != 80 || report.Results[4].Error != "timeout" || report.Results[5].Error != "refused" {
		t.Fatalf("ranking changed result data: %+v", report.Results)
	}
}

func TestRankProbeResultsByMedianRTTPreservesTies(t *testing.T) {
	report := probeReport{
		Samples: 3,
		Results: []probeNodeResult{
			{Node: "median-8", OK: true, LatencyMS: 5, RTTMedianMS: 8},
			{Node: "median-2-first", OK: true, LatencyMS: 90, RTTMedianMS: 2},
			{Node: "failed", Error: "timeout"},
			{Node: "median-2-second", OK: true, LatencyMS: 3, RTTMedianMS: 2},
			{Node: "median-4.5", OK: true, LatencyMS: 100, RTTMedianMS: 4.5},
		},
	}
	rankProbeResults(&report)
	if report.RankedBy != probeRankMedianRTT {
		t.Fatalf("ranked_by = %q, want %q", report.RankedBy, probeRankMedianRTT)
	}
	want := []string{"median-2-first", "median-2-second", "median-4.5", "median-8", "failed"}
	got := probeResultNames(report.Results)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("ranked order = %v, want %v", got, want)
	}
	// Setup latency is not a tie-breaker: equal median RTT keeps config order.
	if report.Results[0].LatencyMS != 90 || report.Results[1].LatencyMS != 3 {
		t.Fatalf("tie order or latency changed: %+v", report.Results)
	}
}

func TestRankedProbeReportAdvertisesBasisOnlyWhenRequested(t *testing.T) {
	report := probeReport{
		Format:    probeReportFormat,
		TimeoutMS: 5000,
		Samples:   3,
		Results: []probeNodeResult{
			{Node: "slow-setup", Transport: "https", OK: true, LatencyMS: 90, RTTMS: []int64{2, 2, 3}, RTTMinMS: 2, RTTMedianMS: 2, RTTMaxMS: 3},
			{Node: "fast-setup", Transport: "quic", OK: true, LatencyMS: 10, RTTMS: []int64{9, 10, 10}, RTTMinMS: 9, RTTMedianMS: 10, RTTMaxMS: 10},
		},
	}
	render := func(r probeReport) (string, map[string]any) {
		var out bytes.Buffer
		if err := writeProbeReport(&out, r, true); err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(out.Bytes(), &decoded); err != nil {
			t.Fatal(err)
		}
		return out.String(), decoded
	}
	before, plain := render(report)
	if _, present := plain["ranked_by"]; present {
		t.Fatalf("default report unexpectedly contains ranked_by: %s", before)
	}
	rankProbeResults(&report)
	_, ranked := render(report)
	if ranked["ranked_by"] != probeRankMedianRTT {
		t.Fatalf("ranked_by = %#v, want %q", ranked["ranked_by"], probeRankMedianRTT)
	}
	results, ok := ranked["results"].([]any)
	if !ok || len(results) != 2 {
		t.Fatalf("ranked results = %#v", ranked["results"])
	}
	first, ok := results[0].(map[string]any)
	if !ok || first["node"] != "slow-setup" || first["rtt_median_ms"] != float64(2) || first["latency_ms"] != float64(90) {
		t.Fatalf("first ranked result = %#v", results[0])
	}
	var human bytes.Buffer
	if err := writeProbeReport(&human, report, false); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(human.String(), "node \"slow-setup\"") {
		t.Fatalf("human output was not reordered: %s", human.String())
	}
}

func TestProbeSaveRankedRejectsInvalidCombinationsBeforeLoadingFleet(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "does-not-exist.json")
	output := filepath.Join(dir, "candidate.json")
	cases := []struct {
		name string
		args []string
		want string
	}{
		{
			name: "requires rank",
			args: []string{"-config", missing, "-save-ranked", output},
			want: "probe -save-ranked requires -rank",
		},
		{
			name: "blank destination",
			args: []string{"-config", missing, "-rank", "-save-ranked", "   "},
			want: "path must not be blank",
		},
		{
			name: "rejects partial node selection",
			args: []string{"-config", missing, "-rank", "-node", "alpha", "-save-ranked", output},
			want: "requires probing all enabled nodes",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := runProbe(tc.args)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("runProbe error = %v, want substring %q", err, tc.want)
			}
			if strings.Contains(err.Error(), "does-not-exist") {
				t.Fatalf("flag validation occurred after loading the fleet: %v", err)
			}
			if _, statErr := os.Stat(output); !os.IsNotExist(statErr) {
				t.Fatalf("rejected flags created output: %v", statErr)
			}
		})
	}
}

func decodeProbeSnapshotNodeNames(t *testing.T, raw []byte) []string {
	t.Helper()
	var snapshot struct {
		Nodes []struct {
			Name string `json:"name"`
		} `json:"nodes"`
	}
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatalf("decode candidate fleet: %v", err)
	}
	names := make([]string, len(snapshot.Nodes))
	for i := range snapshot.Nodes {
		names[i] = snapshot.Nodes[i].Name
	}
	return names
}

func TestSaveRankedProbeFleetWritesOnlyCompleteSuccessfulRanking(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "fleet.json")
	sourceRaw := []byte(`{"listen":"127.0.0.1:1080","strategy":"round-robin","nodes":[
		{"name":"alpha","config_file":"alpha.json"},
		{"name":"off","config_file":"off.json","disabled":true},
		{"name":"beta","config_file":"beta.json"}
	]}`)
	if err := os.WriteFile(source, sourceRaw, 0o600); err != nil {
		t.Fatal(err)
	}
	results := []probeNodeResult{
		{Node: "beta", Transport: "quic", OK: true, LatencyMS: 8},
		{Node: "alpha", Transport: "https", OK: true, LatencyMS: 15},
	}
	output := filepath.Join(dir, "candidate.json")
	if err := saveRankedProbeFleet(source, output, results); err != nil {
		t.Fatalf("saveRankedProbeFleet: %v", err)
	}
	written, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := strings.Join(decodeProbeSnapshotNodeNames(t, written), ","), "beta,alpha,off"; got != want {
		t.Fatalf("candidate order = %q, want %q", got, want)
	}
	if after, err := os.ReadFile(source); err != nil || !bytes.Equal(after, sourceRaw) {
		t.Fatalf("source fleet changed: %q, %v", after, err)
	}

	// A second export must not overwrite the first reviewed candidate.
	if err := saveRankedProbeFleet(source, output, []probeNodeResult{results[1], results[0]}); err == nil {
		t.Fatal("existing candidate was overwritten")
	}
	if after, err := os.ReadFile(output); err != nil || !bytes.Equal(after, written) {
		t.Fatalf("existing candidate changed after rejected write: %q, %v", after, err)
	}

	failedOutput := filepath.Join(dir, "failed.json")
	failed := []probeNodeResult{results[0], {Node: "alpha", Transport: "https", Error: "timeout"}}
	if err := saveRankedProbeFleet(source, failedOutput, failed); err == nil || !strings.Contains(err.Error(), `probe failed for node "alpha"`) {
		t.Fatalf("failed probe error = %v", err)
	}
	if _, err := os.Stat(failedOutput); !os.IsNotExist(err) {
		t.Fatalf("failed probe left a candidate: %v", err)
	}

	incompleteOutput := filepath.Join(dir, "incomplete.json")
	if err := saveRankedProbeFleet(source, incompleteOutput, results[:1]); err == nil || !strings.Contains(err.Error(), "need exactly all 2 enabled nodes") {
		t.Fatalf("incomplete ranking error = %v", err)
	}
	if _, err := os.Stat(incompleteOutput); !os.IsNotExist(err) {
		t.Fatalf("incomplete ranking left a candidate: %v", err)
	}
}
