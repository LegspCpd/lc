package panel

import (
	"errors"
	"sync"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
)

const trafficCheckpointBytes uint64 = 256 << 10

var (
	errTrafficResetOnline  = errors.New("reset requires all sessions for this client to close first")
	errTrafficResetPersist = errors.New("could not persist reset traffic counter")
)

type clientTraffic struct {
	online   int
	rxBytes  uint64
	txBytes  uint64
	lastSeen time.Time
}

// trafficTracker implements lc.Observer. It stores only aggregate counters;
// payloads and destination addresses never reach the management plane.
type trafficTracker struct {
	mu       sync.Mutex
	clients  map[string]*clientTraffic
	online   int
	rxBytes  uint64
	txBytes  uint64
	policy   clientAccessPolicy
	now      func() time.Time
	sessions map[string][]*sessionPermit
	// admitted counts sessions from successful admission until the relay has
	// fully released them, including revoked sessions still draining. Reset
	// must wait for this count rather than only the revocable permit list.
	admitted map[string]int
	// usage is the live authoritative cumulative counter for identities
	// admitted or charged in this process. flushed is the last absolute value
	// successfully persisted. limits caches the quota last observed at
	// admission or reconciliation for lock-free-enough charge decisions.
	usage   map[string]uint64
	flushed map[string]uint64
	limits  map[string]clientAccessLimits
	// rates holds one shared payload token bucket per shaped identity. The
	// buckets own their locks; trafficTracker.mu only protects map access.
	rates map[string]*payloadRateBucket
	// persistMu serializes durable checkpoints and resets across identities.
	// It is acquired before mu; the persistence callback never calls back into
	// this tracker, and I/O happens without holding mu.
	persistMu    sync.Mutex
	persistUsage func(id string, used uint64) error
}

type clientAccessLimits struct {
	Enabled                bool
	ExpiresAt              *time.Time
	MaxDevices             int
	TrafficQuotaBytes      uint64
	TrafficUsedBytes       uint64
	TrafficRateBytesPerSec uint64
}

// clientAccessPolicy reads the durable policy on demand, so an administrative
// change takes effect for the next admission without restarting the relay.
type clientAccessPolicy func(clientID string) (clientAccessLimits, bool)

func newTrafficTracker() *trafficTracker {
	return &trafficTracker{
		clients:  make(map[string]*clientTraffic),
		sessions: make(map[string][]*sessionPermit),
		admitted: make(map[string]int),
		usage:    make(map[string]uint64),
		flushed:  make(map[string]uint64),
		limits:   make(map[string]clientAccessLimits),
		rates:    make(map[string]*payloadRateBucket),
		now:      time.Now,
	}
}

func (t *trafficTracker) setUsagePersister(persist func(string, uint64) error) {
	t.mu.Lock()
	t.persistUsage = persist
	t.mu.Unlock()
}

func (t *trafficTracker) ensureUsageLocked(clientID string, durable uint64) uint64 {
	used, ok := t.usage[clientID]
	if !ok {
		used = durable
		t.usage[clientID] = used
		t.flushed[clientID] = used
	}
	return used
}

func quotaExhausted(used uint64, limits clientAccessLimits) bool {
	return limits.TrafficQuotaBytes > 0 && used >= limits.TrafficQuotaBytes
}

func (t *trafficTracker) setAccessPolicy(policy clientAccessPolicy) {
	t.mu.Lock()
	t.policy = policy
	t.mu.Unlock()
}

// sessionPermit is mutable only while trafficTracker.mu is held. Its done
// channel is the lock-free signal consumed by lc.Server's session handler.
type sessionPermit struct {
	tracker    *trafficTracker
	clientID   string
	done       chan struct{}
	once       sync.Once
	released   bool
	timer      *time.Timer
	generation uint64
}

func (p *sessionPermit) Revoked() <-chan struct{} { return p.done }

func (t *trafficTracker) scheduleLocked(p *sessionPermit, expires *time.Time, now time.Time) {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	// Invalidate a callback that was already queued when the policy changed.
	p.generation++
	if expires == nil {
		return
	}
	delay := expires.Sub(now)
	if delay < 0 {
		delay = 0
	}
	generation := p.generation
	p.timer = time.AfterFunc(delay, func() { t.revokeAtDeadline(p, generation) })
}

func (t *trafficTracker) removePermitLocked(p *sessionPermit) {
	active := t.sessions[p.clientID]
	kept := make([]*sessionPermit, 0, len(active))
	for _, candidate := range active {
		if candidate != p {
			kept = append(kept, candidate)
		}
	}
	if len(kept) == 0 {
		delete(t.sessions, p.clientID)
	} else {
		t.sessions[p.clientID] = kept
	}
}

func terminatePermitLocked(p *sessionPermit) {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	p.generation++
	p.once.Do(func() { close(p.done) })
}

func (t *trafficTracker) revokeAtDeadline(p *sessionPermit, generation uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if p.generation != generation {
		return
	}
	t.removePermitLocked(p)
	terminatePermitLocked(p)
}

// AcquireSession implements lc.SessionAccess. Admission and slot reservation
// are one locked operation, so simultaneous reconnects cannot oversubscribe an
// identity. Time comparisons use the tracker's clock to make expiry testable.
func (t *trafficTracker) AcquireSession(clientID string) (lc.SessionPermit, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.policy == nil {
		return nil, false
	}
	limits, ok := t.policy(clientID)
	if !ok || !limits.Enabled {
		return nil, false
	}
	now := t.now()
	if limits.ExpiresAt != nil && !now.Before(*limits.ExpiresAt) {
		return nil, false
	}
	active := t.sessions[clientID]
	if limits.MaxDevices > 0 && len(active) >= limits.MaxDevices {
		return nil, false
	}
	used := t.ensureUsageLocked(clientID, limits.TrafficUsedBytes)
	t.limits[clientID] = limits
	t.syncRateLocked(clientID, limits.TrafficRateBytesPerSec)
	if quotaExhausted(used, limits) {
		return nil, false
	}
	permit := &sessionPermit{tracker: t, clientID: clientID, done: make(chan struct{})}
	t.sessions[clientID] = append(active, permit)
	t.admitted[clientID]++
	t.scheduleLocked(permit, limits.ExpiresAt, now)
	return permit, true
}

// ReleaseSession implements lc.SessionAccess. It is idempotent and frees the
// slot only after the relay has finished draining the admitted session.
func (t *trafficTracker) ReleaseSession(raw lc.SessionPermit) {
	permit, ok := raw.(*sessionPermit)
	if !ok || permit == nil || permit.tracker != t {
		return
	}
	t.mu.Lock()
	if permit.released {
		t.mu.Unlock()
		return
	}
	permit.released = true
	t.removePermitLocked(permit)
	terminatePermitLocked(permit)
	if t.admitted[permit.clientID] > 0 {
		t.admitted[permit.clientID]--
	}
	if t.admitted[permit.clientID] == 0 {
		delete(t.admitted, permit.clientID)
	}
	t.mu.Unlock()
	// Settle the exact closed-session counter. The session driver releases its
	// permit only after all relay goroutines have returned, so no further
	// charge for this session can arrive after this flush.
	t.flushUsage(permit.clientID, true)
}

// ApplyClientLimits reconciles already-admitted sessions after an API update.
// A cleared deadline removes the timer. A shorter deadline reschedules it; one
// already reached revokes immediately. A lower concurrent limit keeps the
// oldest sessions and terminates the newest excess. Disabling an identity does
// not call this path: like rotation and deletion, it only gates new sessions.
func (t *trafficTracker) ApplyClientLimits(clientID string, limits clientAccessLimits) {
	t.mu.Lock()
	defer t.mu.Unlock()
	used := t.ensureUsageLocked(clientID, limits.TrafficUsedBytes)
	t.limits[clientID] = limits
	t.syncRateLocked(clientID, limits.TrafficRateBytesPerSec)
	active := t.sessions[clientID]
	if len(active) == 0 {
		return
	}
	now := t.now()
	kept := make([]*sessionPermit, 0, len(active))
	for _, permit := range active {
		expired := limits.ExpiresAt != nil && !now.Before(*limits.ExpiresAt)
		overLimit := limits.MaxDevices > 0 && len(kept) >= limits.MaxDevices
		overQuota := quotaExhausted(used, limits)
		if expired || overLimit || overQuota {
			terminatePermitLocked(permit)
			continue
		}
		t.scheduleLocked(permit, limits.ExpiresAt, now)
		kept = append(kept, permit)
	}
	if len(kept) == 0 {
		delete(t.sessions, clientID)
	} else {
		t.sessions[clientID] = kept
	}
}

// PayloadTransferred implements lc.PayloadObserver. The tracker owns both
// live transport counters and the optional durable budget, so the relay keeps
// one admission source of truth. The tracker lock is released before a
// checkpoint write; a checkpoint can still wait for durable storage.
func (t *trafficTracker) PayloadTransferred(clientID string, payloadBytes uint64) bool {
	if payloadBytes == 0 {
		return true
	}
	t.mu.Lock()
	used, ok := t.usage[clientID]
	if !ok {
		// Only admitted sessions receive a callback. Missing state means there
		// is no budget to charge, so conservatively refuse rather than grant
		// unmetered traffic under a stale pointer.
		t.mu.Unlock()
		return false
	}
	if ^uint64(0)-used < payloadBytes {
		used = ^uint64(0)
	} else {
		used += payloadBytes
	}
	t.usage[clientID] = used
	limits := t.limits[clientID]
	exhausted := quotaExhausted(used, limits)
	if exhausted {
		for _, permit := range t.sessions[clientID] {
			terminatePermitLocked(permit)
		}
		delete(t.sessions, clientID)
	}
	flushed := t.flushed[clientID]
	checkpoint := exhausted || used-flushed >= trafficCheckpointBytes
	t.mu.Unlock()
	if checkpoint {
		t.flushUsage(clientID, false)
	}
	return !exhausted
}

// flushUsage persists an absolute counter snapshot. Normal calls only write a
// checkpoint-sized gap; force is used when a session releases. A failed save
// retains the gap (flushed is unchanged) so a later checkpoint retries it.
func (t *trafficTracker) flushUsage(clientID string, force bool) {
	t.persistMu.Lock()
	defer t.persistMu.Unlock()
	t.mu.Lock()
	persist := t.persistUsage
	used, ok := t.usage[clientID]
	flushed := t.flushed[clientID]
	if !ok || persist == nil || used <= flushed {
		t.mu.Unlock()
		return
	}
	limits, known := t.limits[clientID]
	exhausted := known && quotaExhausted(used, limits)
	if !force && used-flushed < trafficCheckpointBytes && !exhausted {
		t.mu.Unlock()
		return
	}
	t.mu.Unlock()
	if err := persist(clientID, used); err != nil {
		return
	}
	t.mu.Lock()
	// Do not move flushed ahead of a concurrent snapshot. Only this callback
	// writes flushed, and persistMu keeps those writes serialized.
	if used > t.flushed[clientID] {
		t.flushed[clientID] = used
	}
	t.mu.Unlock()
}

// UsageForClient returns the in-process authoritative count when available,
// falling back to the durable record for never-admitted identities.
func (t *trafficTracker) UsageForClient(clientID string, durable uint64) uint64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	if used, ok := t.usage[clientID]; ok {
		return used
	}
	return durable
}

// ResetUsage clears an identity's cumulative payload count. It deliberately
// refuses while any admitted session remains, avoiding a reset racing with a
// charge. The API maps the errors to conflict and persistence failure.
func (t *trafficTracker) ResetUsage(clientID string) error {
	t.persistMu.Lock()
	defer t.persistMu.Unlock()
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.admitted[clientID] != 0 {
		return errTrafficResetOnline
	}
	if t.persistUsage != nil {
		if err := t.persistUsage(clientID, 0); err != nil {
			return errTrafficResetPersist
		}
	}
	t.usage[clientID] = 0
	t.flushed[clientID] = 0
	if limits, ok := t.limits[clientID]; ok {
		limits.TrafficUsedBytes = 0
		t.limits[clientID] = limits
	}
	delete(t.clients, clientID)
	return nil
}

func (t *trafficTracker) entry(id string) *clientTraffic {
	e, ok := t.clients[id]
	if !ok {
		e = &clientTraffic{}
		t.clients[id] = e
	}
	return e
}

func (t *trafficTracker) SessionOpened(clientID string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.entry(clientID)
	e.online++
	e.lastSeen = time.Now().UTC()
	t.online++
}

func (t *trafficTracker) SessionClosed(clientID string, rxBytes, txBytes uint64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.entry(clientID)
	if e.online > 0 {
		e.online--
	}
	if t.online > 0 {
		t.online--
	}
	e.rxBytes += rxBytes
	e.txBytes += txBytes
	e.lastSeen = time.Now().UTC()
	t.rxBytes += rxBytes
	t.txBytes += txBytes
}

type trafficView struct {
	Online          int        `json:"online"`
	RxBytes         uint64     `json:"rx_bytes"`
	TxBytes         uint64     `json:"tx_bytes"`
	PayloadRxBytes  uint64     `json:"payload_rx_bytes"`
	PayloadTxBytes  uint64     `json:"payload_tx_bytes"`
	OverheadRxBytes uint64     `json:"overhead_rx_bytes"`
	OverheadTxBytes uint64     `json:"overhead_tx_bytes"`
	LastSeen        *time.Time `json:"last_seen,omitempty"`
}

func (t *trafficTracker) ForClient(id string) trafficView {
	t.mu.Lock()
	defer t.mu.Unlock()
	e := t.clients[id]
	if e == nil {
		return trafficView{}
	}
	v := trafficView{Online: e.online, RxBytes: e.rxBytes, TxBytes: e.txBytes}
	if !e.lastSeen.IsZero() {
		last := e.lastSeen
		v.LastSeen = &last
	}
	return v
}

func (t *trafficTracker) Totals() trafficView {
	t.mu.Lock()
	defer t.mu.Unlock()
	return trafficView{Online: t.online, RxBytes: t.rxBytes, TxBytes: t.txBytes}
}
