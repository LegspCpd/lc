package lc

import (
	"bytes"
	"net"
	"testing"
	"time"
)

func TestBrowserProfileDefaultsAndBounds(t *testing.T) {
	got, err := NormalizeTransport(TransportConfig{TrafficProfile: " BROWSER "}, "/ignored")
	if err != nil {
		t.Fatal(err)
	}
	if got.TrafficProfile != TrafficBrowser || got.PaddingBlocks != 12 || got.IdleCoverMS != 1800 ||
		got.JitterMS != 4 || got.ChaffBurst != 3 || got.OpeningPadCount != 3 {
		t.Fatalf("unexpected browser defaults: %+v", got)
	}
	legacy, err := NormalizeTransport(TransportConfig{PaddingBlocks: 4, IdleCoverMS: 350}, "/legacy")
	if err != nil {
		t.Fatal(err)
	}
	if legacy.TrafficProfile != "" || legacy.PaddingBlocks != 4 || legacy.IdleCoverMS != 350 ||
		legacy.JitterMS != 0 || legacy.ChaffBurst != 0 || legacy.OpeningPadCount != 0 {
		t.Fatalf("legacy shaping was changed: %+v", legacy)
	}
	explicitLegacy, err := NormalizeTransport(TransportConfig{TrafficProfile: TrafficLegacy}, "/legacy")
	if err != nil || explicitLegacy.TrafficProfile != "" {
		t.Fatalf("explicit legacy did not canonicalize to the historical empty value: %+v, %v", explicitLegacy, err)
	}
	for _, bad := range []TransportConfig{
		{TrafficProfile: "unknown"},
		{JitterMS: 1},
		{TrafficProfile: TrafficBrowser, JitterMS: MaxJitterMS + 1},
		{TrafficProfile: TrafficBrowser, ChaffBurst: -1},
		{TrafficProfile: TrafficBrowser, ChaffBurst: MaxChaffBurst + 1},
		{TrafficProfile: TrafficBrowser, OpeningPadCount: -1},
		{TrafficProfile: TrafficBrowser, OpeningPadCount: MaxOpeningPad + 1},
	} {
		if _, err := NormalizeTransport(bad, "/"); err == nil {
			t.Fatalf("invalid shaping accepted: %+v", bad)
		}
	}
}

func TestBrowserOpeningPaddingJitterAndBurst(t *testing.T) {
	tc, err := NormalizeTransport(TransportConfig{TrafficProfile: TrafficBrowser, JitterMS: 120, OpeningPadCount: 2, ChaffBurst: 3}, "/")
	if err != nil {
		t.Fatal(err)
	}
	wire := &bufferRWC{}
	writer := newConnWithShaping(wire, recordTestAEAD(t, 31), recordTestAEAD(t, 32), true, tc)
	const count = 12
	started := time.Now()
	for i := 0; i < count; i++ {
		payload := bytes.Repeat([]byte{byte(i)}, 20+i*17)
		if err := writer.WriteFrame(FrameData, uint64(i+1), payload); err != nil {
			t.Fatalf("WriteFrame %d: %v", i, err)
		}
	}
	elapsed := time.Since(started)
	// Twelve uniform [0,120ms) waits have mean 0.66s. A 20ms lower bound is
	// deliberately generous to avoid flakiness while still detecting a no-op.
	if elapsed < 20*time.Millisecond {
		t.Fatalf("browser writes completed in %v; jitter did not delay real records", elapsed)
	}
	if elapsed > 2*time.Second+500*time.Millisecond {
		t.Fatalf("browser writes took %v, outside bounded jitter envelope", elapsed)
	}
	input := &bufferRWC{}
	_, _ = input.Write(wire.Bytes())
	reader := newConn(input, recordTestAEAD(t, 32), recordTestAEAD(t, 31), false)
	for i := 0; i < tc.OpeningPadCount; i++ {
		f, err := reader.ReadFrame()
		if err != nil {
			t.Fatalf("opening ReadFrame %d: %v", i, err)
		}
		if f.Type != FrameChaff || f.StreamID != 0 || len(f.Payload) < 16 || len(f.Payload) > MaxCoverPayload {
			t.Fatalf("invalid opening CHAFF %d: type=%d len=%d", i, f.Type, len(f.Payload))
		}
	}
	for i := 0; i < count; i++ {
		f, err := reader.ReadFrame()
		if err != nil {
			t.Fatalf("data ReadFrame %d: %v", i, err)
		}
		if f.Type != FrameData || f.StreamID != uint64(i+1) || len(f.Payload) != 20+i*17 {
			t.Fatalf("bad shaped data frame %d: %+v", i, f)
		}
	}
}

func TestBrowserIdleBurstUsesVariableAuthenticatedPayloads(t *testing.T) {
	tc, err := NormalizeTransport(TransportConfig{TrafficProfile: TrafficBrowser, IdleCoverMS: MinIdleCoverMS, ChaffBurst: 4, JitterMS: MaxJitterMS}, "/")
	if err != nil {
		t.Fatal(err)
	}
	clientRaw, serverRaw := net.Pipe()
	client := newConnWithShaping(clientRaw, recordTestAEAD(t, 41), recordTestAEAD(t, 42), true, tc)
	server := newConn(serverRaw, recordTestAEAD(t, 42), recordTestAEAD(t, 41), false)
	defer client.Close()
	defer server.Close()
	_ = serverRaw.SetReadDeadline(time.Now().Add(4 * time.Second))
	for i := 0; i < 3; i++ {
		f, err := server.ReadFrame()
		if err != nil {
			t.Fatalf("idle burst frame %d: %v", i, err)
		}
		if f.Type != FrameChaff || len(f.Payload) < 16 || len(f.Payload) > MaxCoverPayload {
			t.Fatalf("invalid idle burst frame: %+v", f)
		}
	}
}
