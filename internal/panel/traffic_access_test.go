package panel

import (
	"testing"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
)

var _ lc.SessionAccess = (*trafficTracker)(nil)

func waitPermitClosed(t *testing.T, permit lc.SessionPermit) {
	t.Helper()
	select {
	case <-permit.Revoked():
	case <-time.After(5 * time.Second):
		t.Fatal("session permit was not revoked")
	}
}

func TestTrafficTrackerAdmissionAndRelease(t *testing.T) {
	tracker := newTrafficTracker()
	if _, ok := tracker.AcquireSession("client-a"); ok {
		t.Fatal("a tracker without a policy must fail closed")
	}

	now := time.Date(2035, 1, 2, 3, 4, 5, 0, time.UTC)
	tracker.now = func() time.Time { return now }
	limits := map[string]clientAccessLimits{
		"client-a": {Enabled: true, MaxDevices: 2},
	}
	tracker.setAccessPolicy(func(id string) (clientAccessLimits, bool) {
		value, ok := limits[id]
		return value, ok
	})

	first, ok := tracker.AcquireSession("client-a")
	if !ok {
		t.Fatal("first session was rejected")
	}
	second, ok := tracker.AcquireSession("client-a")
	if !ok {
		t.Fatal("second session was rejected")
	}
	if _, ok = tracker.AcquireSession("client-a"); ok {
		t.Fatal("concurrent admission exceeded the limit")
	}
	if _, ok = tracker.AcquireSession("unknown"); ok {
		t.Fatal("an unknown identity was admitted")
	}
	select {
	case <-first.Revoked():
		t.Fatal("lowering admission capacity must not revoke an admitted session")
	default:
	}

	tracker.ReleaseSession(first)
	tracker.ReleaseSession(first) // network teardown can race an explicit close
	third, ok := tracker.AcquireSession("client-a")
	if !ok {
		t.Fatal("released capacity was not reusable")
	}

	limits["client-a"] = clientAccessLimits{Enabled: false, MaxDevices: 1}
	if _, ok = tracker.AcquireSession("client-a"); ok {
		t.Fatal("a disabled identity was admitted")
	}
	for _, permit := range []lc.SessionPermit{second, third} {
		select {
		case <-permit.Revoked():
			t.Fatal("disabling an identity must not revoke an existing session")
		default:
		}
	}
	tracker.ReleaseSession(second)
	tracker.ReleaseSession(third)
	tracker.ReleaseSession(nil)
	tracker.ReleaseSession((*sessionPermit)(nil))
}

func TestTrafficTrackerExpiryAdmissionBoundary(t *testing.T) {
	tracker := newTrafficTracker()
	expires := time.Date(2035, 1, 2, 3, 4, 5, 0, time.UTC)
	now := expires.Add(-time.Nanosecond)
	tracker.now = func() time.Time { return now }
	tracker.setAccessPolicy(func(string) (clientAccessLimits, bool) {
		return clientAccessLimits{Enabled: true, ExpiresAt: &expires}, true
	})

	permit, ok := tracker.AcquireSession("client-a")
	if !ok {
		t.Fatal("session before the deadline was rejected")
	}
	tracker.ReleaseSession(permit)
	now = expires
	if _, ok = tracker.AcquireSession("client-a"); ok {
		t.Fatal("session at the exact deadline was admitted")
	}
	now = expires.Add(time.Nanosecond)
	if _, ok = tracker.AcquireSession("client-a"); ok {
		t.Fatal("session after the deadline was admitted")
	}
}

func TestTrafficTrackerReconcilesActiveSessions(t *testing.T) {
	tracker := newTrafficTracker()
	now := time.Date(2035, 1, 2, 3, 4, 5, 0, time.UTC)
	tracker.now = func() time.Time { return now }
	configured := clientAccessLimits{Enabled: true}
	tracker.setAccessPolicy(func(string) (clientAccessLimits, bool) {
		return configured, true
	})
	apply := func(limits clientAccessLimits) {
		// The production store persists the update before reconciling active
		// permits. Keep this scripted policy in step with that same ordering.
		configured = limits
		tracker.ApplyClientLimits("client-a", limits)
	}

	var permits []lc.SessionPermit
	for i := 0; i < 3; i++ {
		permit, ok := tracker.AcquireSession("client-a")
		if !ok {
			t.Fatalf("initial session %d was rejected", i)
		}
		permits = append(permits, permit)
	}
	firstExpiry := now.Add(time.Hour)
	apply(clientAccessLimits{Enabled: true, ExpiresAt: &firstExpiry})
	firstConcrete := permits[0].(*sessionPermit)
	tracker.mu.Lock()
	staleGeneration := firstConcrete.generation
	tracker.mu.Unlock()
	extended := now.Add(2 * time.Hour)
	apply(clientAccessLimits{Enabled: true, ExpiresAt: &extended})
	// A timer callback queued before the extension must not revoke the permit.
	tracker.revokeAtDeadline(firstConcrete, staleGeneration)
	select {
	case <-firstConcrete.Revoked():
		t.Fatal("a stale expiry callback revoked an extended session")
	default:
	}

	apply(clientAccessLimits{Enabled: true, ExpiresAt: &extended, MaxDevices: 2})
	for i, permit := range permits {
		select {
		case <-permit.Revoked():
			if i < 2 {
				t.Fatalf("oldest session %d was revoked instead of a newer excess", i)
			}
		default:
			if i >= 2 {
				t.Fatalf("newest excess session %d survived the lower limit", i)
			}
		}
	}
	if _, ok := tracker.AcquireSession("client-a"); ok {
		t.Fatal("a new session was admitted while still at the lowered limit")
	}
	apply(clientAccessLimits{Enabled: true, ExpiresAt: &extended})
	fourth, ok := tracker.AcquireSession("client-a")
	if !ok {
		t.Fatal("raising the limit did not admit a new session")
	}

	// Pausing, clearing a deadline and rotating/deleting policy paths never
	// revoke already-admitted sessions; only explicit expiry/limit changes do.
	apply(clientAccessLimits{Enabled: false})
	for _, permit := range []lc.SessionPermit{permits[0], permits[1], fourth} {
		select {
		case <-permit.Revoked():
			t.Fatal("clearing policy or disabling unexpectedly revoked an active session")
		default:
		}
	}
	apply(clientAccessLimits{Enabled: true, MaxDevices: 0, ExpiresAt: &now})
	for _, permit := range []lc.SessionPermit{permits[0], permits[1], fourth} {
		waitPermitClosed(t, permit)
	}
	tracker.ReleaseSession(permits[0])
	tracker.ReleaseSession(permits[1])
	tracker.ReleaseSession(fourth)
	if got := len(tracker.sessions); got != 0 {
		t.Fatalf("revoked/released sessions leaked %d active entries", got)
	}
}

func TestTrafficTrackerExpiryTimerRevokes(t *testing.T) {
	tracker := newTrafficTracker()
	deadline := time.Now().Add(120 * time.Millisecond)
	tracker.setAccessPolicy(func(string) (clientAccessLimits, bool) {
		return clientAccessLimits{Enabled: true, ExpiresAt: &deadline}, true
	})
	permit, ok := tracker.AcquireSession("client-a")
	if !ok {
		t.Fatal("session before deadline was rejected")
	}
	waitPermitClosed(t, permit)
	if _, ok = tracker.AcquireSession("client-a"); ok {
		t.Fatal("expired session slot was still admissible")
	}
	tracker.ReleaseSession(permit) // timer already removed it; cleanup stays idempotent
	if got := len(tracker.sessions); got != 0 {
		t.Fatalf("expired timer left %d active entries", got)
	}
}
