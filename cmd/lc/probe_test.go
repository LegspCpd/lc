//go:build linux || android

package main

import (
	"bytes"
	"encoding/json"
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
