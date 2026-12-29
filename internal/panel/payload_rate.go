package panel

import (
	"math"
	"sync"
	"time"

	"github.com/LegspCpd/lc/internal/lc"
)

const (
	minPayloadRateBurst   uint64 = 16 << 10
	maxPayloadRateBurst   uint64 = 8 << 20
	minPayloadRateQuantum uint64 = 64
	maxPayloadRateQuantum uint64 = 32 << 10
)

// payloadRateBucket is one identity's aggregate token bucket for application
// payload in both directions and across all transports. It is deliberately
// separate from the quota tracker lock: paced writers may sleep, while quota
// accounting and admission must remain responsive.
//
// A byte is one token. The bucket may hold one rate-second initially (bounded
// between 16 KiB and 8 MiB). Stream writes wait for at most a small quantum so
// low-rate writers do not wait for an entire 32 KiB copy buffer and bytes are
// deducted only when granted. An indivisible UDP datagram also deducts only
// when granted. If it is larger than the bucket, it waits for a full bucket and
// may then push the balance below zero; subsequent writers wait for that debt
// to be repaid. This bounds the excess to one atomic datagram rather than
// allowing many reservations to accumulate into a convoy. Cancelling a waiter
// deducts nothing. Administrative rate changes reset the balance and wake
// waiters to recalculate.
type payloadRateBucket struct {
	mu         sync.Mutex
	rate       uint64 // bytes per second; zero is unlimited
	burst      float64
	quantum    uint64
	tokens     float64
	last       time.Time
	generation uint64
	changed    chan struct{}
	now        func() time.Time
}

func newPayloadRateBucket(rate uint64) *payloadRateBucket {
	return newPayloadRateBucketAt(rate, time.Now)
}

// newPayloadRateBucketAt lets admission reuse the tracker's clock. Apart from
// making refill behavior deterministic alongside the other access-policy
// timers, this keeps the bucket on the same time source as session expiry.
func newPayloadRateBucketAt(rate uint64, now func() time.Time) *payloadRateBucket {
	if now == nil {
		now = time.Now
	}
	b := &payloadRateBucket{now: now, changed: make(chan struct{})}
	b.mu.Lock()
	b.configureLocked(rate)
	b.mu.Unlock()
	return b
}

func payloadRateBounds(rate uint64) (burst float64, quantum uint64) {
	burstBytes := rate
	if burstBytes < minPayloadRateBurst {
		burstBytes = minPayloadRateBurst
	}
	if burstBytes > maxPayloadRateBurst {
		burstBytes = maxPayloadRateBurst
	}
	quantum = rate / 16
	if quantum < minPayloadRateQuantum {
		quantum = minPayloadRateQuantum
	}
	if quantum > maxPayloadRateQuantum {
		quantum = maxPayloadRateQuantum
	}
	return float64(burstBytes), quantum
}

func (b *payloadRateBucket) configureLocked(rate uint64) {
	b.last = b.now()
	b.rate = rate
	if rate == 0 {
		b.burst, b.quantum, b.tokens = 0, 0, 0
		return
	}
	b.burst, b.quantum = payloadRateBounds(rate)
	// Start with at most one second of credit, never a multi-second
	// windfall for a low configured rate. One stream quantum is always allowed
	// so very low-rate writers can make prompt, bounded progress.
	initial := float64(rate)
	if initial > b.burst {
		initial = b.burst
	}
	if initial < float64(b.quantum) {
		initial = float64(b.quantum)
	}
	b.tokens = initial
}

func (b *payloadRateBucket) setRate(rate uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.rate == rate {
		return
	}
	b.configureLocked(rate)
	b.generation++
	close(b.changed)
	b.changed = make(chan struct{})
}

func (b *payloadRateBucket) refillLocked(now time.Time) {
	elapsed := now.Sub(b.last)
	if elapsed <= 0 || b.rate == 0 {
		return
	}
	b.last = now
	b.tokens += elapsed.Seconds() * float64(b.rate)
	if b.tokens > b.burst {
		b.tokens = b.burst
	}
}

func payloadRateWait(debt float64, rate uint64) time.Duration {
	nanoseconds := debt * float64(time.Second) / float64(rate)
	wait := time.Duration(math.Ceil(nanoseconds))
	if wait < time.Nanosecond {
		return time.Nanosecond
	}
	return wait
}

func (b *payloadRateBucket) pace(want uint64, whole bool, cancel <-chan struct{}) (uint64, error) {
	if want == 0 {
		return 0, nil
	}
	for {
		b.mu.Lock()
		if b.rate == 0 {
			b.mu.Unlock()
			return want, nil
		}
		b.refillLocked(b.now())
		grant := want
		if !whole && grant > b.quantum {
			grant = b.quantum
		}
		// An oversized datagram cannot be split into smaller grants. Let it
		// spend a full bucket and carry only its own excess as temporary debt.
		required := float64(grant)
		if required > b.burst {
			required = b.burst
		}
		if b.tokens >= required {
			b.tokens -= float64(grant)
			b.mu.Unlock()
			return grant, nil
		}
		debt, rate, changed := required-b.tokens, b.rate, b.changed
		b.mu.Unlock()

		timer := time.NewTimer(payloadRateWait(debt, rate))
		select {
		case <-timer.C:
		case <-changed:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-cancel:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return 0, lc.ErrPayloadPacing
		}
	}
}

// PacePayload implements lc.PayloadPacer. Unknown/unshaped identities are not
// throttled; only admitted sessions reach it in the relay. A rate change on
// the same bucket wakes waiting writers and resets their allowance.
func (t *trafficTracker) PacePayload(clientID string, payloadBytes uint64, whole bool, cancel <-chan struct{}) (uint64, error) {
	if payloadBytes == 0 {
		return 0, nil
	}
	t.mu.Lock()
	bucket := t.rates[clientID]
	t.mu.Unlock()
	if bucket == nil {
		return payloadBytes, nil
	}
	return bucket.pace(payloadBytes, whole, cancel)
}

func (t *trafficTracker) syncRateLocked(clientID string, rate uint64) {
	if rate == 0 {
		if bucket := t.rates[clientID]; bucket != nil {
			// Wake waiters on the old bucket and let them bypass pacing. Drop
			// the tracker's reference so unlimited identities retain no state.
			bucket.setRate(0)
			delete(t.rates, clientID)
		}
		return
	}
	bucket := t.rates[clientID]
	if bucket == nil {
		t.rates[clientID] = newPayloadRateBucketAt(rate, t.now)
		return
	}
	bucket.setRate(rate)
}
