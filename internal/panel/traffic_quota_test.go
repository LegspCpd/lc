package panel

import (
	"errors"
	"net/http"
	"net/url"
	"testing"

	"github.com/LegspCpd/lc/internal/lc"
)

type usageWrite struct {
	id   string
	used uint64
}

type usageRecorder struct {
	writes []usageWrite
	fail   bool
}

func (r *usageRecorder) persist(id string, used uint64) error {
	if r.fail {
		return errors.New("simulated storage failure")
	}
	r.writes = append(r.writes, usageWrite{id: id, used: used})
	return nil
}

func (r *usageRecorder) last() (usageWrite, bool) {
	if len(r.writes) == 0 {
		return usageWrite{}, false
	}
	return r.writes[len(r.writes)-1], true
}

func TestTrafficUsageCheckpointsAndReleaseFlush(t *testing.T) {
	tracker := newTrafficTracker()
	recorder := &usageRecorder{}
	tracker.setUsagePersister(recorder.persist)
	limits := map[string]clientAccessLimits{
		"metered": {
			Enabled: true, TrafficQuotaBytes: 1 << 20, TrafficUsedBytes: 100,
		},
	}
	tracker.setAccessPolicy(func(id string) (clientAccessLimits, bool) {
		value, ok := limits[id]
		return value, ok
	})

	permit, ok := tracker.AcquireSession("metered")
	if !ok {
		t.Fatal("session within durable quota was rejected")
	}
	if used := tracker.UsageForClient("metered", 100); used != 100 {
		t.Fatalf("initial usage = %d, want durable 100", used)
	}
	if !tracker.PayloadTransferred("metered", 1) || len(recorder.writes) != 0 {
		t.Fatalf("small charge triggered an unexpected checkpoint: %+v", recorder.writes)
	}
	if !tracker.PayloadTransferred("metered", trafficCheckpointBytes-1) {
		t.Fatal("charge below quota was refused")
	}
	// The checkpoint compares the live absolute count with what this tracker
	// process has flushed. The durable baseline is therefore included in the
	// first write: 100 already delivered + 1 + (checkpoint size - 1).
	if got, ok := recorder.last(); !ok || got.id != "metered" || got.used != trafficCheckpointBytes+100 || len(recorder.writes) != 1 {
		t.Fatalf("checkpoint = %+v, want one write of %d", recorder.writes, trafficCheckpointBytes+100)
	}
	if tracker.UsageForClient("other", 77) != 77 {
		t.Fatal("durable fallback for a never-admitted identity was not used")
	}
	if !tracker.PayloadTransferred("metered", 1024) || len(recorder.writes) != 1 {
		t.Fatal("sub-checkpoint charge was not retained in memory")
	}
	tracker.ReleaseSession(permit)
	if got, _ := recorder.last(); got.used != trafficCheckpointBytes+1124 {
		t.Fatalf("release flush = %+v, want exact %d", recorder.writes, trafficCheckpointBytes+1124)
	}
	if tracker.UsageForClient("metered", 0) != trafficCheckpointBytes+1124 {
		t.Fatal("live usage did not survive session release")
	}
}

func TestTrafficUsageCheckpointFailureRetriesAndKeepsTrafficAdmitted(t *testing.T) {
	tracker := newTrafficTracker()
	recorder := &usageRecorder{fail: true}
	tracker.setUsagePersister(recorder.persist)
	limits := map[string]clientAccessLimits{
		"metered": {Enabled: true, TrafficQuotaBytes: 1 << 30},
	}
	tracker.setAccessPolicy(func(id string) (clientAccessLimits, bool) {
		value, ok := limits[id]
		return value, ok
	})
	permit, ok := tracker.AcquireSession("metered")
	if !ok {
		t.Fatal("initial admission failed")
	}
	if !tracker.PayloadTransferred("metered", trafficCheckpointBytes) {
		t.Fatal("a checkpoint I/O failure must not reject the payload within quota")
	}
	if len(recorder.writes) != 0 || tracker.UsageForClient("metered", 0) != trafficCheckpointBytes {
		t.Fatal("failed checkpoint did not retain the live counter")
	}
	recorder.fail = false
	if !tracker.PayloadTransferred("metered", 1000) {
		t.Fatal("charge after storage recovery was refused")
	}
	if got, ok := recorder.last(); !ok || got.used != trafficCheckpointBytes+1000 {
		t.Fatalf("checkpoint retry = %+v, want %d", recorder.writes, trafficCheckpointBytes+1000)
	}
	tracker.ReleaseSession(permit)
	if got, _ := recorder.last(); got.used != trafficCheckpointBytes+1000 {
		t.Fatalf("final flush = %+v", recorder.writes)
	}
}

func TestTrafficQuotaRevokesDrainsAndHonorsLiveLimitChanges(t *testing.T) {
	tracker := newTrafficTracker()
	recorder := &usageRecorder{}
	tracker.setUsagePersister(recorder.persist)
	limits := map[string]clientAccessLimits{
		"metered": {Enabled: true, TrafficQuotaBytes: 1000},
	}
	tracker.setAccessPolicy(func(id string) (clientAccessLimits, bool) {
		value, ok := limits[id]
		return value, ok
	})
	first, ok := tracker.AcquireSession("metered")
	if !ok {
		t.Fatal("first admission failed")
	}
	second, ok := tracker.AcquireSession("metered")
	if !ok {
		t.Fatal("second admission failed")
	}
	if !tracker.PayloadTransferred("metered", 400) {
		t.Fatal("charge below quota was refused")
	}
	select {
	case <-first.Revoked():
		t.Fatal("session revoked below quota")
	default:
	}
	if tracker.PayloadTransferred("metered", 600) {
		t.Fatal("write reaching exact quota was admitted")
	}
	for _, permit := range []lc.SessionPermit{first, second} {
		waitPermitClosed(t, permit)
	}
	if _, ok = tracker.AcquireSession("metered"); ok {
		t.Fatal("new session admitted at exact quota")
	}
	if got := tracker.UsageForClient("metered", 0); got != 1000 {
		t.Fatalf("usage = %d, want 1000", got)
	}

	// Raising the limit allows new sessions but cannot un-revoke old permits.
	raised := limits["metered"]
	raised.TrafficQuotaBytes = 2000
	limits["metered"] = raised
	tracker.ApplyClientLimits("metered", raised)
	third, ok := tracker.AcquireSession("metered")
	if !ok {
		t.Fatal("new session was not admitted after raising quota")
	}
	select {
	case <-third.Revoked():
		t.Fatal("fresh session revoked immediately after raising quota")
	default:
	}
	tracker.ReleaseSession(first)
	// Releasing the same already-drained permit again must not decrement the
	// admitted count belonging to a newer session.
	tracker.ReleaseSession(first)
	if used := tracker.UsageForClient("metered", 0); used != 1000 {
		t.Fatalf("raised quota lost usage: %d", used)
	}
	if !tracker.PayloadTransferred("metered", 300) {
		t.Fatal("charge below raised quota was refused")
	}
	lowered := raised
	lowered.TrafficQuotaBytes = 1200
	limits["metered"] = lowered
	tracker.ApplyClientLimits("metered", lowered)
	waitPermitClosed(t, third)
	if _, ok = tracker.AcquireSession("metered"); ok {
		t.Fatal("new admission passed an exhausted lowered quota")
	}
	if err := tracker.ResetUsage("metered"); !errors.Is(err, errTrafficResetOnline) {
		t.Fatalf("reset while revoked permits drain = %v, want errTrafficResetOnline", err)
	}
	if tracker.UsageForClient("metered", 0) != 1300 {
		t.Fatal("online reset refusal changed live usage")
	}
	tracker.ReleaseSession(second)
	tracker.ReleaseSession(third)
	if err := tracker.ResetUsage("metered"); err != nil {
		t.Fatalf("offline reset: %v", err)
	}
	if used := tracker.UsageForClient("metered", 99); used != 0 {
		t.Fatalf("usage after reset = %d", used)
	}
	if got, ok := recorder.last(); !ok || got.used != 0 || got.id != "metered" {
		t.Fatalf("reset persistence = %+v", recorder.writes)
	}
	if _, ok = tracker.AcquireSession("metered"); !ok {
		t.Fatal("reset quota did not admit a fresh session")
	}
}

func TestTrafficQuotaResetPersistFailureAndUnknownCharge(t *testing.T) {
	tracker := newTrafficTracker()
	recorder := &usageRecorder{}
	tracker.setUsagePersister(recorder.persist)
	if tracker.PayloadTransferred("never-admitted", 1) {
		t.Fatal("unmetered identity was granted payload")
	}
	limits := map[string]clientAccessLimits{
		"metered": {Enabled: true, TrafficQuotaBytes: 100},
	}
	tracker.setAccessPolicy(func(id string) (clientAccessLimits, bool) {
		value, ok := limits[id]
		return value, ok
	})
	permit, ok := tracker.AcquireSession("metered")
	if !ok {
		t.Fatal("initial admission failed")
	}
	if !tracker.PayloadTransferred("metered", 40) {
		t.Fatal("charge below quota was refused")
	}
	tracker.ReleaseSession(permit)
	recorder.fail = true
	if err := tracker.ResetUsage("metered"); !errors.Is(err, errTrafficResetPersist) {
		t.Fatalf("reset persistence failure = %v, want errTrafficResetPersist", err)
	}
	if tracker.UsageForClient("metered", 0) != 40 {
		t.Fatal("failed reset discarded live usage")
	}
	recorder.fail = false
	if err := tracker.ResetUsage("metered"); err != nil {
		t.Fatalf("reset retry: %v", err)
	}
	if tracker.UsageForClient("metered", 0) != 0 {
		t.Fatal("successful reset did not zero live usage")
	}
}

func TestTrafficQuotaAPIPersistsAndResetsOffline(t *testing.T) {
	api, dir := setupAccessAPI(t)
	created := createAccessClient(t, api, "Metered")
	id := created.Client.ID
	if created.Client.TrafficQuotaBytes != 0 || created.Client.TrafficUsedBytes != 0 || created.Client.TrafficQuotaExhausted {
		t.Fatalf("new client has unexpected quota state: %+v", created.Client)
	}
	path := "/api/clients/" + url.PathEscape(id)
	status, body := updateAccessClient(t, api, id, map[string]any{"traffic_quota_bytes": uint64(5 << 30), "max_devices": 2})
	if status != http.StatusOK {
		t.Fatalf("set quota: %d %s", status, body)
	}
	dto := decodeBody[updatedClientResponse](t, body).Client
	if dto.TrafficQuotaBytes != 5<<30 || dto.TrafficUsedBytes != 0 || dto.TrafficQuotaExhausted || dto.MaxDevices != 2 {
		t.Fatalf("set quota response: %+v", dto)
	}
	stored, err := newStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rec := stored.snapshot().Clients[id]; rec.TrafficQuotaBytes != 5<<30 || rec.MaxDevices != 2 {
		t.Fatalf("quota not persisted: %+v", rec)
	}
	invalid := []struct {
		name    string
		payload map[string]any
	}{
		{"negative quota", map[string]any{"traffic_quota_bytes": -1}},
		{"string quota", map[string]any{"traffic_quota_bytes": "1"}},
		{"fractional quota", map[string]any{"traffic_quota_bytes": 1.5}},
		{"over one PiB", map[string]any{"traffic_quota_bytes": uint64(maxClientTrafficQuotaBytes + 1)}},
		{"null alone", map[string]any{"traffic_quota_bytes": nil}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			status, body := updateAccessClient(t, api, id, tc.payload)
			if status != http.StatusBadRequest {
				t.Fatalf("invalid quota: %d %s", status, body)
			}
			rec := api.app.store.snapshot().Clients[id]
			if rec.TrafficQuotaBytes != 5<<30 || rec.MaxDevices != 2 {
				t.Fatalf("rejected patch changed state: %+v", rec)
			}
		})
	}

	status, body = updateAccessClient(t, api, id, map[string]any{"traffic_quota_bytes": uint64(1000)})
	if status != http.StatusOK || decodeBody[updatedClientResponse](t, body).Client.TrafficQuotaBytes != 1000 {
		t.Fatalf("lower quota: %d %s", status, body)
	}
	permit, ok := api.app.traffic.AcquireSession(id)
	if !ok {
		t.Fatal("enabled client was not admitted")
	}
	if !api.app.traffic.PayloadTransferred(id, 600) {
		t.Fatal("payload below quota refused")
	}
	status, _, body = api.request(http.MethodPost, path+"/reset-traffic", map[string]any{})
	if status != http.StatusConflict {
		t.Fatalf("online reset = %d %s, want 409", status, body)
	}
	api.app.traffic.ReleaseSession(permit)
	status, _, body = api.request(http.MethodGet, "/api/clients", nil)
	if status != http.StatusOK {
		t.Fatalf("list clients after checkpoint: %d %s", status, body)
	}
	listed := decodeBody[struct {
		Clients []clientDTO `json:"clients"`
	}](t, body)
	found := false
	for _, c := range listed.Clients {
		if c.ID == id {
			found = true
			if c.TrafficUsedBytes != 600 || c.TrafficQuotaExhausted || c.TrafficQuotaBytes != 1000 {
				t.Fatalf("reported live usage: %+v", c)
			}
		}
	}
	if !found {
		t.Fatal("metered client missing from list")
	}
	status, _, body = api.request(http.MethodPost, path+"/reset-traffic", map[string]any{})
	if status != http.StatusOK {
		t.Fatalf("offline reset: %d %s", status, body)
	}
	reset := decodeBody[updatedClientResponse](t, body).Client
	if reset.TrafficUsedBytes != 0 || reset.TrafficQuotaExhausted || reset.TrafficQuotaBytes != 1000 {
		t.Fatalf("reset response: %+v", reset)
	}
	reloaded, err := newStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if rec := reloaded.snapshot().Clients[id]; rec.TrafficUsedBytes != 0 || rec.TrafficQuotaBytes != 1000 {
		t.Fatalf("reset not durable: %+v", rec)
	}
	if status, _, _ = api.request(http.MethodPost, "/api/clients/missing/reset-traffic", map[string]any{}); status != http.StatusNotFound {
		t.Fatalf("missing client reset = %d, want 404", status)
	}
}
