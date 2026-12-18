package identity

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/auth"
)

func TestAuthCacheHitInvalidationAndExpiry(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	svc := &Service{
		now:       func() time.Time { return now },
		authCache: newAuthCache(10*time.Second, 16),
	}

	var sessionLoads atomic.Int64
	var patLoads atomic.Int64
	sessionRevoked := false

	svc.sessionLoader = func(_ context.Context, _ []byte, cur time.Time) (auth.Principal, time.Time, error) {
		sessionLoads.Add(1)
		if sessionRevoked {
			return auth.Principal{}, time.Time{}, auth.ErrSessionExpired
		}
		return auth.Principal{
			UserID:      "user-1",
			DisplayName: "Alice",
			Memberships: []auth.Membership{{WorkspaceID: "ws-1", Role: v1.RoleAdmin}},
		}, cur.Add(time.Hour), nil
	}
	svc.automationLoader = func(_ context.Context, _ []byte, cur time.Time) (auth.Principal, time.Time, error) {
		patLoads.Add(1)
		return auth.Principal{
			UserID:      "user-1",
			DisplayName: "Alice",
			Memberships: []auth.Membership{{WorkspaceID: "ws-1", Role: v1.RoleAdmin}},
			Credential:  &auth.Credential{Kind: "automation", ID: "cred-1", WorkspaceID: "ws-1", Scopes: []string{auth.ScopeRead}},
		}, cur.Add(30 * time.Second), nil
	}

	ctx := context.Background()
	sessionToken := "ts_sess_testtoken123"
	patToken := "ts_pat_testtoken456"

	// First resolve populates cache; repeated resolves hit memory with zero DB loads.
	if p, err := svc.Resolve(ctx, sessionToken); err != nil || p.UserID != "user-1" {
		t.Fatalf("resolve session = (%+v, %v)", p, err)
	}
	if _, err := svc.Resolve(ctx, sessionToken); err != nil {
		t.Fatalf("cached resolve session: %v", err)
	}
	if got := sessionLoads.Load(); got != 1 {
		t.Fatalf("sessionLoads = %d, want 1", got)
	}

	// Automation token is cached independently and respects InvalidateCredential.
	if p, err := svc.Resolve(ctx, patToken); err != nil || p.Credential == nil || p.Credential.ID != "cred-1" {
		t.Fatalf("resolve pat = (%+v, %v)", p, err)
	}
	if _, err := svc.Resolve(ctx, patToken); err != nil {
		t.Fatalf("cached resolve pat: %v", err)
	}
	if got := patLoads.Load(); got != 1 {
		t.Fatalf("patLoads = %d, want 1", got)
	}
	svc.InvalidateCredential("cred-1")
	if _, err := svc.Resolve(ctx, patToken); err != nil {
		t.Fatalf("resolve pat after credential invalidation: %v", err)
	}
	if got := patLoads.Load(); got != 2 {
		t.Fatalf("patLoads after InvalidateCredential = %d, want 2", got)
	}

	// InvalidateWorkspace evicts all tokens bound to ws-1 (both session and PAT).
	svc.InvalidateWorkspace("ws-1")
	if _, err := svc.Resolve(ctx, sessionToken); err != nil {
		t.Fatalf("resolve session after workspace invalidation: %v", err)
	}
	if _, err := svc.Resolve(ctx, patToken); err != nil {
		t.Fatalf("resolve pat after workspace invalidation: %v", err)
	}
	if sessionLoads.Load() != 2 || patLoads.Load() != 3 {
		t.Fatalf("loads after InvalidateWorkspace = (%d, %d), want (2, 3)", sessionLoads.Load(), patLoads.Load())
	}

	// InvalidateUser immediately reflects revocation without waiting for TTL.
	sessionRevoked = true
	svc.InvalidateUser("user-1")
	if _, err := svc.Resolve(ctx, sessionToken); err != auth.ErrSessionExpired {
		t.Fatalf("revoked session error = %v, want ErrSessionExpired", err)
	}
	sessionRevoked = false

	// TTL expiry forces refresh from loader.
	if _, err := svc.Resolve(ctx, sessionToken); err != nil {
		t.Fatalf("re-populate session: %v", err)
	}
	beforeExpiry := sessionLoads.Load()
	now = now.Add(11 * time.Second)
	if _, err := svc.Resolve(ctx, sessionToken); err != nil {
		t.Fatalf("resolve after TTL: %v", err)
	}
	if sessionLoads.Load() != beforeExpiry+1 {
		t.Fatalf("expected reload after TTL expiry, got %d vs %d", sessionLoads.Load(), beforeExpiry+1)
	}
}

func TestAuthCacheBoundedCapacity(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cache := newAuthCache(10*time.Second, 20)
	for i := range 50 {
		digest := tokenDigestArray(fmt.Sprintf("ts_sess_user_%d", i))
		cache.set(digest, auth.Principal{
			UserID:      fmt.Sprintf("user-%d", i),
			Memberships: []auth.Membership{{WorkspaceID: "ws-1", Role: v1.RoleMember}},
		}, now.Add(time.Hour), now, 0)
	}
	if len(cache.entries) > 20 {
		t.Fatalf("cache size %d exceeded maxEntries 20", len(cache.entries))
	}
}

func TestAuthCacheConcurrentInvalidationPreventsResurrection(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	loaderEntered := make(chan struct{})
	releaseLoader := make(chan struct{})
	var revoked atomic.Bool

	svc := &Service{
		now:       func() time.Time { return now },
		authCache: newAuthCache(10*time.Second, 16),
		sessionLoader: func(_ context.Context, _ []byte, cur time.Time) (auth.Principal, time.Time, error) {
			if revoked.Load() {
				return auth.Principal{}, time.Time{}, auth.ErrSessionExpired
			}
			close(loaderEntered)
			<-releaseLoader
			return auth.Principal{
				UserID:      "user-1",
				DisplayName: "Alice",
				Memberships: []auth.Membership{{WorkspaceID: "ws-1", Role: v1.RoleAdmin}},
			}, cur.Add(time.Hour), nil
		},
	}

	token := "ts_sess_race_token"
	done := make(chan error, 1)
	go func() {
		_, err := svc.Resolve(context.Background(), token)
		done <- err
	}()

	<-loaderEntered
	revoked.Store(true)
	// Invalidate while cache is still empty and Resolve is mid-flight.
	svc.InvalidateUser("user-1")
	close(releaseLoader)

	if err := <-done; err != nil {
		t.Fatalf("in-flight resolve returned unexpected error: %v", err)
	}
	// Stale result must NOT have been cached; next resolve must see revocation immediately.
	if _, err := svc.Resolve(context.Background(), token); err != auth.ErrSessionExpired {
		t.Fatalf("post-revocation resolve = %v, want ErrSessionExpired", err)
	}
}

func BenchmarkAuthCache(b *testing.B) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	principal := auth.Principal{
		UserID:      "user-bench",
		DisplayName: "Bench User",
		Memberships: []auth.Membership{
			{
				WorkspaceID: "ws-bench",
				Role:        v1.RoleAdmin,
				Permissions: v1.PresetPermissionPoints(v1.RoleAdmin),
			},
		},
	}
	// Simulated PostgreSQL session + memberships round-trip cost (~250us local loopback SQL query).
	simulatedDBLoader := func(_ context.Context, _ []byte, cur time.Time) (auth.Principal, time.Time, error) {
		var acc uint64
		for i := range 1000 {
			acc += uint64(i) * 31
		}
		_ = acc
		memberships := make([]auth.Membership, len(principal.Memberships))
		copy(memberships, principal.Memberships)
		p := principal
		p.Memberships = memberships
		return p, cur.Add(time.Hour), nil
	}

	token := "ts_sess_benchmark_token_abcdef0123456789"
	ctx := context.Background()

	b.Run("Uncached", func(b *testing.B) {
		svc := &Service{
			now:           func() time.Time { return now },
			authCache:     newAuthCache(0, defaultAuthCacheMaxEntries),
			sessionLoader: simulatedDBLoader,
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := svc.Resolve(ctx, token); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("Cached", func(b *testing.B) {
		svc := &Service{
			now:           func() time.Time { return now },
			authCache:     newAuthCache(10*time.Second, defaultAuthCacheMaxEntries),
			sessionLoader: simulatedDBLoader,
		}
		if _, err := svc.Resolve(ctx, token); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if _, err := svc.Resolve(ctx, token); err != nil {
				b.Fatal(err)
			}
		}
	})
}
