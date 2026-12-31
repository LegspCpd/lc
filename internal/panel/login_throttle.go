package panel

import (
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// maxLoginThrottleEntries bounds the in-memory failure table so a caller
	// cycling arbitrary names cannot grow it without limit.
	maxLoginThrottleEntries       = 1024
	maxLoginThrottleFailures      = 100
	maxLoginThrottleSeconds       = 86400
	loginThrottleBuiltinKey       = "builtin"
	loginThrottleInvalidKey       = "invalid"
	loginThrottleOperatorPrefix   = "operator:"
	loginThrottleError            = "too many failed sign-in attempts; try again later"
	loginThrottleRetryAfterHeader = "Retry-After"
)

// loginThrottle is an opt-in, in-process per-account counter for consecutive
// failed dashboard sign-ins. It is not a general rate limiter: once one key
// reaches the configured failure threshold, further attempts for that key are
// refused without running a password hash until the lockout elapses. Entries
// are forgotten after one lockout interval without a new failure, and on a
// fully completed successful sign-in. Nothing is persisted.
type loginThrottle struct {
	mu       sync.Mutex
	entries  map[string]*loginThrottleEntry
	failures int
	lockout  time.Duration
	capacity int
	now      func() time.Time
}

type loginThrottleEntry struct {
	failures    int
	lastFailure time.Time
}

func newLoginThrottle(failures int, lockout time.Duration) *loginThrottle {
	if failures <= 0 || lockout <= 0 {
		return nil
	}
	return &loginThrottle{
		entries:  make(map[string]*loginThrottleEntry),
		failures: failures,
		lockout:  lockout,
		capacity: maxLoginThrottleEntries,
		now:      time.Now,
	}
}

func (t *loginThrottle) currentTime() time.Time {
	if t.now != nil {
		return t.now()
	}
	return time.Now()
}

// entryLocked returns the live entry for key and prunes it once a full lockout
// interval has passed without a new failure. t.mu must be held.
func (t *loginThrottle) entryLocked(key string, now time.Time) *loginThrottleEntry {
	entry, ok := t.entries[key]
	if !ok {
		return nil
	}
	if now.Sub(entry.lastFailure) >= t.lockout {
		delete(t.entries, key)
		return nil
	}
	return entry
}

func loginThrottleRetryAfter(entry *loginThrottleEntry, lockout time.Duration, now time.Time) int {
	remaining := entry.lastFailure.Add(lockout).Sub(now)
	if remaining <= 0 {
		return 1
	}
	seconds := int((remaining + time.Second - 1) / time.Second)
	if seconds < 1 {
		return 1
	}
	return seconds
}

// retryAfter reports whether key is currently locked out and, if so, the
// whole seconds a caller should wait before trying again.
func (t *loginThrottle) retryAfter(key string) (int, bool) {
	if t == nil {
		return 0, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.currentTime()
	entry := t.entryLocked(key, now)
	if entry == nil || entry.failures < t.failures {
		return 0, false
	}
	return loginThrottleRetryAfter(entry, t.lockout, now), true
}

// recordFailure counts one rejected credential and reports whether the
// threshold is now reached. The triggering attempt also responds as throttled.
// Attempts that arrive during an active lockout keep the original deadline and
// do not extend it; callers normally check retryAfter first and never hash a
// password for them.
func (t *loginThrottle) recordFailure(key string) (int, bool) {
	if t == nil {
		return 0, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.currentTime()
	entry := t.entryLocked(key, now)
	if entry != nil && entry.failures >= t.failures {
		return loginThrottleRetryAfter(entry, t.lockout, now), true
	}
	if entry == nil {
		if len(t.entries) >= t.capacity {
			t.evictLocked(now)
		}
		entry = &loginThrottleEntry{}
		t.entries[key] = entry
	}
	entry.failures++
	entry.lastFailure = now
	if entry.failures < t.failures {
		return 0, false
	}
	return loginThrottleRetryAfter(entry, t.lockout, now), true
}

// evictLocked drops stale entries first and then, only if the table is still
// at capacity, the entry with the oldest failure. Capacity pressure can only
// forget throttling state, never grow the table. t.mu must be held.
func (t *loginThrottle) evictLocked(now time.Time) {
	for key, entry := range t.entries {
		if now.Sub(entry.lastFailure) >= t.lockout {
			delete(t.entries, key)
		}
	}
	if len(t.entries) < t.capacity {
		return
	}
	oldestKey := ""
	var oldest time.Time
	for key, entry := range t.entries {
		if oldestKey == "" || entry.lastFailure.Before(oldest) {
			oldestKey = key
			oldest = entry.lastFailure
		}
	}
	if oldestKey != "" {
		delete(t.entries, oldestKey)
	}
}

// reset forgets the consecutive failures for key after a fully completed
// successful sign-in. A success whose session or audit persistence failed must
// not call reset.
func (t *loginThrottle) reset(key string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	delete(t.entries, key)
	t.mu.Unlock()
}

func loginThrottleOperatorKey(name string) string {
	return loginThrottleOperatorPrefix + strings.ToLower(strings.TrimSpace(name))
}

// writeLoginThrottleError sends the uniform 429 response with a whole-second
// Retry-After header.
func writeLoginThrottleError(w http.ResponseWriter, retryAfter int) {
	if retryAfter < 1 {
		retryAfter = 1
	}
	w.Header().Set(loginThrottleRetryAfterHeader, strconv.Itoa(retryAfter))
	writeError(w, http.StatusTooManyRequests, loginThrottleError)
}
