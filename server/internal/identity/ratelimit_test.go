package identity

import (
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/config"
)

func TestWindowLimiterBoundsAndExpiry(t *testing.T) {
	now := time.Now()
	l := newWindowLimiter(time.Minute, 1)
	l.record("hot", now)
	for i := range maxWindowCounters * 3 {
		key := strconv.Itoa(i)
		if i%2 == 0 {
			l.record(key, now)
		} else if allowed, _ := l.allow(key, now); !allowed {
			t.Fatal("fresh key denied")
		}
		if limited, _ := l.isLimited("hot", now); !limited {
			t.Fatal("frequently accessed limit was lost during churn")
		}
	}
	if len(l.counters) != maxWindowCounters || l.recent.Len() != maxWindowCounters {
		t.Fatalf("counter size = %d, queue size = %d", len(l.counters), l.recent.Len())
	}
	if limited, _ := l.isLimited("0", now); limited {
		t.Fatal("oldest key not evicted")
	}
	if allowed, retry := l.allow("hot", now.Add(500*time.Millisecond)); allowed || retry != 60 {
		t.Fatalf("expected a rounded-up retry delay, got %v, %d", allowed, retry)
	}
	if allowed, _ := l.allow("hot", now.Add(time.Minute)); !allowed {
		t.Fatal("limit did not expire at the fixed window boundary")
	}
	l.reset("hot")
	if len(l.counters) != maxWindowCounters-1 || l.recent.Len() != len(l.counters) {
		t.Fatal("reset must remove both the counter and its eviction entry")
	}
	prefix := strings.Repeat("a", 1<<18)
	l.record(prefix+"1", now)
	if limited, _ := l.isLimited(prefix+"2", now); limited {
		t.Fatal("long keys must not be truncated to a common prefix")
	}
}

func TestWindowLimiterAtomicAllowance(t *testing.T) {
	l := newWindowLimiter(time.Minute, 3)
	now := time.Now()
	var wg sync.WaitGroup
	var count atomic.Int32
	for range 100 {
		wg.Go(func() {
			if allowed, _ := l.allow("same", now); allowed {
				count.Add(1)
			}
		})
	}
	wg.Wait()
	if count.Load() != 3 {
		t.Fatalf("allowed %d requests", count.Load())
	}
}

func TestPasswordResetLimitsBeforeLookup(t *testing.T) {
	cfg := config.Default()
	s := New(nil, cfg.Auth, cfg.I18N.Locales, cfg.I18N.DefaultLocale)
	now := time.Now()
	s.now = func() time.Time { return now }
	s.resetEmailLimiter.record("owner@example.dev", now)
	for range 10 {
		s.resetIPLimiter.record("192.0.2.1", now)
	}
	for _, tc := range []struct{ ip, email string }{
		{"192.0.2.2", " Owner@EXAMPLE.dev "},
		{"192.0.2.1", "other@example.dev"},
	} {
		token, user, found, err := s.CreatePasswordReset(t.Context(), tc.email, RequestMeta{ClientIP: tc.ip})
		if err != nil || found || token != "" || user.ID != "" {
			t.Fatalf("throttled reset leaked account state: found=%v err=%v", found, err)
		}
	}
	if limited, _ := s.resetEmailLimiter.isLimited("other@example.dev", now); limited {
		t.Fatal("IP-denied request consumed another address's budget")
	}
}

func BenchmarkWindowLimiterChurn(b *testing.B) {
	l := newWindowLimiter(time.Minute, 10)
	keys := make([]string, 2*maxWindowCounters)
	for i := range keys {
		keys[i] = strconv.Itoa(i) + "@example.dev"
	}
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		l.record(keys[i%len(keys)], now)
	}
}
