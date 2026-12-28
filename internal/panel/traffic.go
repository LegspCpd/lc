package panel

import (
	"sync"
	"time"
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
	mu      sync.Mutex
	clients map[string]*clientTraffic
	online  int
	rxBytes uint64
	txBytes uint64
}

func newTrafficTracker() *trafficTracker {
	return &trafficTracker{clients: make(map[string]*clientTraffic)}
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
	Online   int        `json:"online"`
	RxBytes  uint64     `json:"rx_bytes"`
	TxBytes  uint64     `json:"tx_bytes"`
	LastSeen *time.Time `json:"last_seen,omitempty"`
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
