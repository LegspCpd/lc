package panel

import (
	"sync"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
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
}

type clientAccessLimits struct {
	Enabled    bool
	ExpiresAt  *time.Time
	MaxDevices int
}

// clientAccessPolicy reads the durable policy on demand, so an administrative
// change takes effect for the next admission without restarting the relay.
type clientAccessPolicy func(clientID string) (clientAccessLimits, bool)

func newTrafficTracker() *trafficTracker {
	return &trafficTracker{
		clients:  make(map[string]*clientTraffic),
		sessions: make(map[string][]*sessionPermit),
		now:      time.Now,
	}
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
	permit := &sessionPermit{tracker: t, clientID: clientID, done: make(chan struct{})}
	t.sessions[clientID] = append(active, permit)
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
	defer t.mu.Unlock()
	t.removePermitLocked(permit)
	terminatePermitLocked(permit)
}

// ApplyClientLimits reconciles already-admitted sessions after an API update.
// A cleared deadline removes the timer. A shorter deadline reschedules it; one
// already reached revokes immediately. A lower concurrent limit keeps the
// oldest sessions and terminates the newest excess. Disabling an identity does
// not call this path: like rotation and deletion, it only gates new sessions.
func (t *trafficTracker) ApplyClientLimits(clientID string, limits clientAccessLimits) {
	t.mu.Lock()
	defer t.mu.Unlock()
	active := t.sessions[clientID]
	if len(active) == 0 {
		return
	}
	now := t.now()
	kept := make([]*sessionPermit, 0, len(active))
	for _, permit := range active {
		expired := limits.ExpiresAt != nil && !now.Before(*limits.ExpiresAt)
		overLimit := limits.MaxDevices > 0 && len(kept) >= limits.MaxDevices
		if expired || overLimit {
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
