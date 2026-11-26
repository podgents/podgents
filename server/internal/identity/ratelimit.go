package identity

import (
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
	counters map[string]windowCounter
}

type windowCounter struct {
	count   int
	resetAt time.Time
}

func newWindowLimiter(window time.Duration, limit int) *windowLimiter {
	return &windowLimiter{window: window, limit: limit, counters: map[string]windowCounter{}}
}

// allow reports whether the request is allowed; if denied, returns the
// suggested retry delay in seconds.
func (l *windowLimiter) allow(key string, now time.Time) (bool, int) {
	if l == nil || l.limit <= 0 {
		return true, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	counter, ok := l.counters[key]
	if !ok || !now.Before(counter.resetAt) {
		counter = windowCounter{resetAt: now.Add(l.window)}
	}
	if counter.count >= l.limit {
		seconds := int(counter.resetAt.Sub(now).Seconds())
		if seconds < 1 {
			seconds = 1
		}
		l.counters[key] = counter
		return false, seconds
	}
	counter.count++
	l.counters[key] = counter
	l.evictExpiredLocked(now)
	return true, 0
}

// isLimited reports whether key has already reached the window limit without incrementing.
func (l *windowLimiter) isLimited(key string, now time.Time) (bool, int) {
	if l == nil || l.limit <= 0 || key == "" {
		return false, 0
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	counter, ok := l.counters[key]
	if !ok || !now.Before(counter.resetAt) {
		return false, 0
	}
	if counter.count >= l.limit {
		seconds := int(counter.resetAt.Sub(now).Seconds())
		if seconds < 1 {
			seconds = 1
		}
		return true, seconds
	}
	return false, 0
}

// record increments the counter for key within the active window.
func (l *windowLimiter) record(key string, now time.Time) {
	if l == nil || l.limit <= 0 || key == "" {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	counter, ok := l.counters[key]
	if !ok || !now.Before(counter.resetAt) {
		counter = windowCounter{resetAt: now.Add(l.window)}
	}
	counter.count++
	l.counters[key] = counter
	l.evictExpiredLocked(now)
}

// reset removes the counter for key (for example, after a successful login).
func (l *windowLimiter) reset(key string) {
	if l == nil || key == "" {
		return
	}
	l.mu.Lock()
	delete(l.counters, key)
	l.mu.Unlock()
}

func (l *windowLimiter) evictExpiredLocked(now time.Time) {
	// Evict expired windows to bound memory in long-running processes.
	if len(l.counters) > 1024 {
		for candidate, item := range l.counters {
			if !now.Before(item.resetAt) {
				delete(l.counters, candidate)
			}
		}
	}
}

func rateLimited(retryAfter int) error {
	return v1.NewAPIError(v1.ErrRateLimited, map[string]any{"retry_after_seconds": retryAfter})
}
