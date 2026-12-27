package identity

import (
	"container/list"
	"sync"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// windowLimiter is an in-process fixed-window rate limiter for low-QPS auth
// entry points such as "create pairing code" and "redeem pairing code".
//
// Boundaries:
//   - Counts live in process memory, so each replica counts separately; this is
//     not distributed rate limiting. It is enough for a single control plane;
//     multi-replica deployments need shared storage.
//   - It only slows guessing/enumeration and does not replace PKCE, single-use
//     codes, or expiry checks.
//   - Failures do not distinguish "code missing/used/expired", so rate-limit
//     behavior cannot be used for enumeration.
type windowLimiter struct {
	mu       sync.Mutex
	window   time.Duration
	limit    int
	counters map[[32]byte]*list.Element
	recent   list.List
}

const maxWindowCounters = 4096

type windowCounter struct {
	key     [32]byte
	count   int
	resetAt time.Time
}

func newWindowLimiter(window time.Duration, limit int) *windowLimiter {
	return &windowLimiter{window: window, limit: limit, counters: make(map[[32]byte]*list.Element)}
}

// allow atomically checks and charges a request, returning the retry delay on denial.
func (l *windowLimiter) allow(key string, now time.Time) (bool, int) {
	retry := l.check(key, now, true)
	return retry == 0, retry
}

// isLimited checks the failure budget without charging a successful login.
func (l *windowLimiter) isLimited(key string, now time.Time) (bool, int) {
	retry := l.check(key, now, false)
	return retry > 0, retry
}

func (l *windowLimiter) record(key string, now time.Time) {
	l.check(key, now, true)
}

func (l *windowLimiter) check(key string, now time.Time, charge bool) int {
	if l == nil || l.limit <= 0 || key == "" {
		return 0
	}
	// Hash outside the lock so even oversized login inputs cost fixed storage.
	digest := tokenDigestArray(key)
	l.mu.Lock()
	defer l.mu.Unlock()

	// Expire lazily. At capacity recycle one LRU slot rather than scanning the map.
	e := l.counters[digest]
	if e != nil && !now.Before(e.Value.(*windowCounter).resetAt) {
		l.recent.Remove(e)
		delete(l.counters, digest)
		e = nil
	}
	if e == nil {
		if !charge {
			return 0
		}
		if len(l.counters) == maxWindowCounters {
			e = l.recent.Back()
			delete(l.counters, e.Value.(*windowCounter).key)
		} else {
			e = l.recent.PushFront(&windowCounter{})
		}
		*e.Value.(*windowCounter) = windowCounter{key: digest, resetAt: now.Add(l.window)}
		l.counters[digest] = e
	}
	l.recent.MoveToFront(e)
	counter := e.Value.(*windowCounter)
	if counter.count >= l.limit {
		return int((counter.resetAt.Sub(now) + time.Second - 1) / time.Second)
	}
	if charge {
		counter.count++
	}
	return 0
}

// reset removes a failure counter after a successful login.
func (l *windowLimiter) reset(key string) {
	if l == nil || key == "" {
		return
	}
	digest := tokenDigestArray(key)
	l.mu.Lock()
	defer l.mu.Unlock()
	if e := l.counters[digest]; e != nil {
		l.recent.Remove(e)
		delete(l.counters, digest)
	}
}

func rateLimited(retryAfter int) error {
	return v1.NewAPIError(v1.ErrRateLimited, map[string]any{"retry_after_seconds": retryAfter})
}
