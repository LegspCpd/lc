package panel

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
)

func TestPayloadRateBucketBounds(t *testing.T) {
	tests := []struct {
		name              string
		rate              uint64
		wantBurst         float64
		wantQuantum       uint64
		wantInitialTokens float64
	}{
		{"unlimited", 0, 0, 0, 0},
		{"one byte per second", 1, 16 << 10, 64, 64},
		{"below burst floor", 128, 16 << 10, 64, 128},
		{"one KiB per second", 1024, 16 << 10, 64, 1024},
		{"one MiB per second", 1 << 20, 1 << 20, 32 << 10, 1 << 20},
		{"burst ceiling", 1 << 30, 8 << 20, 32 << 10, 8 << 20},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			b := newPayloadRateBucket(tc.rate)
			if b.rate != tc.rate || b.burst != tc.wantBurst || b.quantum != tc.wantQuantum || b.tokens != tc.wantInitialTokens {
				t.Fatalf("bucket(rate=%d) = rate %d burst %v quantum %d tokens %v", tc.rate, b.rate, b.burst, b.quantum, b.tokens)
			}
		})
	}
}

func TestPayloadRateBucketStreamGrantsAndWaits(t *testing.T) {
	b := newPayloadRateBucket(128) // 64-byte quantum, 128-byte initial burst
	cancel := make(chan struct{})
	for i := 0; i < 2; i++ {
		got, err := b.pace(4096, false, cancel)
		if err != nil || got != 64 {
			t.Fatalf("immediate stream grant %d: %d, %v", i, got, err)
		}
	}
	type reply struct {
		got uint64
		err error
	}
	waiting := make(chan reply, 1)
	go func() {
		got, err := b.pace(4096, false, cancel)
		waiting <- reply{got, err}
	}()
	select {
	case got := <-waiting:
		t.Fatalf("paced writer finished without refill: %+v", got)
	case <-time.After(30 * time.Millisecond):
	}
	select {
	case got := <-waiting:
		if got.err != nil || got.got != 64 {
			t.Fatalf("paced stream grant: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("paced writer did not resume after its refill interval")
	}
}

func TestPayloadRateBucketWholeDatagramsWaitAndCancellationPreservesCredit(t *testing.T) {
	fixed := time.Now()
	b := newPayloadRateBucketAt(1, func() time.Time { return fixed }) // 64-byte initial allowance
	cancel := make(chan struct{})
	if got, err := b.pace(64, false, cancel); err != nil || got != 64 {
		t.Fatalf("initial stream grant: %d, %v", got, err)
	}
	closed := make(chan struct{})
	close(closed)
	if got, err := b.pace(64, false, closed); !errors.Is(err, lc.ErrPayloadPacing) || got != 0 {
		t.Fatalf("cancelled stream request = %d, %v", got, err)
	}
	b.mu.Lock()
	tokens := b.tokens
	b.mu.Unlock()
	if tokens != 0 {
		t.Fatalf("cancelled stream request changed the balance: tokens=%v", tokens)
	}

	wholeCancel := make(chan struct{})
	type reply struct {
		got uint64
		err error
	}
	waiting := make(chan reply, 1)
	go func() {
		got, err := b.pace(1024, true, wholeCancel)
		waiting <- reply{got, err}
	}()
	deadline := time.Now().Add(time.Second)
	for {
		b.mu.Lock()
		uncharged := b.tokens == 0
		b.mu.Unlock()
		if uncharged {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("waiting datagram unexpectedly changed the bucket balance")
		}
		time.Sleep(time.Millisecond)
	}
	time.Sleep(10 * time.Millisecond)
	select {
	case got := <-waiting:
		t.Fatalf("whole datagram completed before its credit requirement was met: %+v", got)
	default:
	}
	close(wholeCancel)
	select {
	case got := <-waiting:
		if !errors.Is(got.err, lc.ErrPayloadPacing) || got.got != 0 {
			t.Fatalf("cancelled datagram = %d, %v", got.got, got.err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled datagram reservation stayed blocked")
	}
	b.mu.Lock()
	tokens = b.tokens
	b.mu.Unlock()
	if tokens != 0 {
		t.Fatalf("cancelled datagram write changed the balance: tokens=%v", tokens)
	}
}

func TestPayloadRateBucketSetRateWakesWaiterAndUnlimitedBypasses(t *testing.T) {
	b := newPayloadRateBucket(1)
	cancel := make(chan struct{})
	if got, err := b.pace(64, false, cancel); err != nil || got != 64 {
		t.Fatalf("initial grant: %d, %v", got, err)
	}
	type reply struct {
		got uint64
		err error
	}
	waiting := make(chan reply, 1)
	go func() {
		got, err := b.pace(4096, false, cancel)
		waiting <- reply{got, err}
	}()
	// The waiting writer does not debit the empty bucket. Give it time to
	// enter its timer, then prove that reconfiguration wakes it at the new rate.
	time.Sleep(20 * time.Millisecond)
	b.setRate(2048) // quantum 128; the old waiter must recompute at the new rate
	select {
	case got := <-waiting:
		if got.err != nil || got.got != 128 {
			t.Fatalf("waiter after rate change = %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("rate change did not wake the waiting writer")
	}
	b.mu.Lock()
	rate, generation, tokens := b.rate, b.generation, b.tokens
	b.mu.Unlock()
	if rate != 2048 || generation != 1 || tokens <= 1900 || tokens > 2048 {
		t.Fatalf("changed bucket = rate %d generation %d tokens %v", rate, generation, tokens)
	}
	b.setRate(2048)
	b.mu.Lock()
	unchanged := b.generation == generation && b.tokens == tokens
	b.mu.Unlock()
	if !unchanged {
		t.Fatal("reapplying the same rate reset unused allowance")
	}
	if got, err := b.pace(1024, true, cancel); err != nil || got != 1024 {
		t.Fatalf("whole datagram grant below available tokens: %d, %v", got, err)
	}
	b.setRate(0)
	if got, err := b.pace(1<<20, true, cancel); err != nil || got != 1<<20 {
		t.Fatalf("unlimited pace = %d, %v", got, err)
	}
}

func TestPayloadRateBucketOversizedDatagramCarriesOnlyItsOwnDebt(t *testing.T) {
	const rate uint64 = 1 << 20
	fixed := time.Now()
	b := newPayloadRateBucketAt(rate, func() time.Time { return fixed })
	// A full bucket is the waiting threshold for a datagram larger than the
	// bucket itself. The atomic write may then borrow only its own excess.
	oversized := uint64(b.burst) + 64<<10
	got, err := b.pace(oversized, true, nil)
	if err != nil || got != oversized {
		t.Fatalf("full-bucket oversized datagram = %d, %v; want %d", got, err, oversized)
	}
	b.mu.Lock()
	balance := b.tokens
	b.mu.Unlock()
	if balance != -float64(64<<10) {
		t.Fatalf("oversized datagram balance = %v; want one bounded debt", balance)
	}
	closed := make(chan struct{})
	close(closed)
	if got, err := b.pace(64, false, closed); got != 0 || !errors.Is(err, lc.ErrPayloadPacing) {
		t.Fatalf("stream request during debt repayment = %d, %v", got, err)
	}
	b.mu.Lock()
	afterCancel := b.tokens
	b.mu.Unlock()
	if afterCancel != balance {
		t.Fatalf("cancelling behind atomic datagram changed debt: got %v want %v", afterCancel, balance)
	}
}

func TestTrafficTrackerSharesPayloadRateAcrossSessionsAndUpdatesLive(t *testing.T) {
	tracker := newTrafficTracker()
	fixed := time.Now()
	tracker.now = func() time.Time { return fixed }
	limits := map[string]clientAccessLimits{
		"shaped": {Enabled: true, TrafficRateBytesPerSec: 128},
	}
	tracker.setAccessPolicy(func(id string) (clientAccessLimits, bool) {
		value, ok := limits[id]
		return value, ok
	})
	first, ok := tracker.AcquireSession("shaped")
	if !ok {
		t.Fatal("first shaped session rejected")
	}
	if got, err := tracker.PacePayload("shaped", 4096, false, nil); err != nil || got != 64 {
		t.Fatalf("first stream grant = %d, %v", got, err)
	}
	second, ok := tracker.AcquireSession("shaped")
	if !ok {
		t.Fatal("second shaped session rejected")
	}
	// Admission of a second session must not refill or duplicate the bucket.
	if got, err := tracker.PacePayload("shaped", 4096, false, nil); err != nil || got != 64 {
		t.Fatalf("aggregate second stream grant = %d, %v", got, err)
	}
	if bucket := tracker.rates["shaped"]; bucket == nil {
		t.Fatal("shaped identity has no bucket")
	} else {
		bucket.mu.Lock()
		balance := bucket.tokens
		bucket.mu.Unlock()
		if balance > 0 {
			t.Fatalf("granted stream bytes remained as extra bucket credit: %v", balance)
		}
	}
	closed := make(chan struct{})
	close(closed)
	if got, err := tracker.PacePayload("shaped", 64, false, closed); !errors.Is(err, lc.ErrPayloadPacing) || got != 0 {
		t.Fatalf("cancelled shaped request = %d, %v", got, err)
	}
	if got, err := tracker.PacePayload("unshaped", 4096, true, nil); err != nil || got != 4096 {
		t.Fatalf("unknown/unshaped identity = %d, %v", got, err)
	}
	if got, err := tracker.PacePayload("shaped", 0, true, closed); err != nil || got != 0 {
		t.Fatalf("zero-byte request = %d, %v", got, err)
	}
	bucket := tracker.rates["shaped"]
	if bucket == nil {
		t.Fatal("shaped identity has no bucket")
	}
	updated := limits["shaped"]
	updated.TrafficRateBytesPerSec = 0
	limits["shaped"] = updated
	tracker.ApplyClientLimits("shaped", updated)
	if tracker.rates["shaped"] != nil {
		t.Fatal("unlimited update retained the retired bucket")
	}
	bucket.mu.Lock()
	retiredRate, retiredGeneration := bucket.rate, bucket.generation
	bucket.mu.Unlock()
	if retiredRate != 0 || retiredGeneration != 1 {
		t.Fatalf("retired bucket = rate %d generation %d; want unlimited wakeup", retiredRate, retiredGeneration)
	}
	if got, err := tracker.PacePayload("shaped", 4096, true, nil); err != nil || got != 4096 {
		t.Fatalf("live unlimited update = %d, %v", got, err)
	}
	updated.TrafficRateBytesPerSec = 4096
	tracker.ApplyClientLimits("shaped", updated)
	if got, err := tracker.PacePayload("shaped", 4096, false, nil); err != nil || got != 256 {
		t.Fatalf("live rate update grant = %d, %v; want 256-byte quantum", got, err)
	}
	replacement := tracker.rates["shaped"]
	if replacement == nil || replacement == bucket {
		t.Fatal("re-enabling a rate did not install a fresh bucket")
	}
	tracker.ReleaseSession(first)
	tracker.ReleaseSession(second)
}

func TestTrafficRateAPIPersistsValidatesAndAppliesLive(t *testing.T) {
	api, dir := setupAccessAPI(t)
	created := createAccessClient(t, api, "Shaped")
	id := created.Client.ID
	if created.Client.TrafficRateBytesPerSec != 0 {
		t.Fatalf("new client unexpectedly shaped: %+v", created.Client)
	}
	status, body := updateAccessClient(t, api, id, map[string]any{"traffic_rate_bytes_per_sec": uint64(1 << 20)})
	if status != http.StatusOK {
		t.Fatalf("set rate: %d %s", status, body)
	}
	dto := decodeBody[updatedClientResponse](t, body).Client
	if dto.TrafficRateBytesPerSec != 1<<20 || dto.TrafficQuotaBytes != 0 || dto.TrafficUsedBytes != 0 {
		t.Fatalf("set rate response: %+v", dto)
	}
	stored, err := newStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rec := stored.snapshot().Clients[id]; rec.TrafficRateBytesPerSec != 1<<20 {
		t.Fatalf("rate was not persisted: %+v", rec)
	}
	invalid := []struct {
		name    string
		payload map[string]any
	}{
		{"negative rate", map[string]any{"traffic_rate_bytes_per_sec": -1}},
		{"string rate", map[string]any{"traffic_rate_bytes_per_sec": "1024"}},
		{"fractional rate", map[string]any{"traffic_rate_bytes_per_sec": 1.5}},
		{"over one TiB per second", map[string]any{"traffic_rate_bytes_per_sec": uint64(maxClientTrafficRateBytesPerSec + 1)}},
		{"null alone", map[string]any{"traffic_rate_bytes_per_sec": nil}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			status, body := updateAccessClient(t, api, id, tc.payload)
			if status != http.StatusBadRequest {
				t.Fatalf("invalid rate: %d %s", status, body)
			}
			if rec := api.app.store.snapshot().Clients[id]; rec.TrafficRateBytesPerSec != 1<<20 {
				t.Fatalf("rejected patch changed rate: %+v", rec)
			}
		})
	}
	permit, ok := api.app.traffic.AcquireSession(id)
	if !ok {
		t.Fatal("shaped client was not admitted")
	}
	if got, err := api.app.traffic.PacePayload(id, 1<<20, false, nil); err != nil || got != 32<<10 {
		t.Fatalf("API-configured stream quantum = %d, %v; want %d", got, err, 32<<10)
	}
	status, body = updateAccessClient(t, api, id, map[string]any{"traffic_rate_bytes_per_sec": uint64(0)})
	if status != http.StatusOK || decodeBody[updatedClientResponse](t, body).Client.TrafficRateBytesPerSec != 0 {
		t.Fatalf("clear rate: %d %s", status, body)
	}
	if got, err := api.app.traffic.PacePayload(id, 1<<20, true, nil); err != nil || got != 1<<20 {
		t.Fatalf("cleared live rate = %d, %v", got, err)
	}
	api.app.traffic.ReleaseSession(permit)
	stored, err = newStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rec := stored.snapshot().Clients[id]; rec.TrafficRateBytesPerSec != 0 {
		t.Fatalf("cleared rate remained on disk: %+v", rec)
	}
}
