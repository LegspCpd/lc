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

func TestProbeRejectsOutOfRangeTimeoutBeforeLoadingFleet(t *testing.T) {
	for _, value := range []string{"99ms", "31s", "0s", "-1s"} {
		err := runProbe([]string{"-config", "does-not-exist.json", "-timeout", value})
		if err == nil || !strings.Contains(err.Error(), "outside 100ms..30s") {
			t.Errorf("timeout %s error = %v", value, err)
		}
	}
}
