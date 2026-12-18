package identity

import (
	"crypto/sha256"
	"strings"
	"sync"
	"time"

	"github.com/podgents/podgents/server/internal/auth"
)

const (
	// defaultAuthCacheTTL bounds how long resolved principals are cached before re-verifying against PostgreSQL.
	defaultAuthCacheTTL = 10 * time.Second
	// defaultAuthCacheMaxEntries caps memory consumption for cached token resolutions.
	defaultAuthCacheMaxEntries = 4096
)

type authCacheEntry struct {
	principal    auth.Principal
	expiresAt    time.Time
	cachedUntil  time.Time
	credentialID string
}

// authCache is a bounded short-TTL in-memory cache of resolved principals indexed by token digest,
// user ID, workspace ID, and delegated credential ID for immediate synchronous write-path invalidation.
type authCache struct {
	mu           sync.RWMutex
	ttl          time.Duration
	maxEntries   int
	version      uint64
	entries      map[[32]byte]authCacheEntry
	byUser       map[string]map[[32]byte]struct{}
	byWorkspace  map[string]map[[32]byte]struct{}
	byCredential map[string][32]byte
}

func newAuthCache(ttl time.Duration, maxEntries int) *authCache {
	if maxEntries <= 0 {
		maxEntries = defaultAuthCacheMaxEntries
	}
	return &authCache{
		ttl:          ttl,
		maxEntries:   maxEntries,
		entries:      make(map[[32]byte]authCacheEntry),
		byUser:       make(map[string]map[[32]byte]struct{}),
		byWorkspace:  make(map[string]map[[32]byte]struct{}),
		byCredential: make(map[string][32]byte),
	}
}

func tokenDigestArray(token string) [32]byte {
	trimmed := strings.TrimSpace(token)
	if len(trimmed) <= 128 {
		var buf [128]byte
		n := copy(buf[:], trimmed)
		return sha256.Sum256(buf[:n])
	}
	return sha256.Sum256([]byte(trimmed))
}

func (c *authCache) setTTL(ttl time.Duration) {
	c.mu.Lock()
	c.version++
	c.ttl = ttl
	if ttl <= 0 {
		c.clearLocked()
	}
	c.mu.Unlock()
}

func (c *authCache) get(digest [32]byte, now time.Time) (auth.Principal, uint64, bool) {
	c.mu.RLock()
	gen := c.version
	if c.ttl <= 0 {
		c.mu.RUnlock()
		return auth.Principal{}, gen, false
	}
	entry, ok := c.entries[digest]
	c.mu.RUnlock()
	if !ok {
		return auth.Principal{}, gen, false
	}
	if !now.Before(entry.cachedUntil) || !now.Before(entry.expiresAt) {
		return auth.Principal{}, gen, false
	}
	return entry.principal, gen, true
}

func (c *authCache) set(digest [32]byte, principal auth.Principal, expiresAt, now time.Time, expectedVersion uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ttl <= 0 || !now.Before(expiresAt) || c.version != expectedVersion {
		return
	}
	cachedUntil := now.Add(c.ttl)
	if expiresAt.Before(cachedUntil) {
		cachedUntil = expiresAt
	}
	if _, exists := c.entries[digest]; exists {
		c.deleteLocked(digest)
	} else if len(c.entries) >= c.maxEntries {
		c.evictLocked(now)
	}

	credID := ""
	if principal.Credential != nil {
		credID = principal.Credential.ID
	}
	c.entries[digest] = authCacheEntry{
		principal:    principal,
		expiresAt:    expiresAt,
		cachedUntil:  cachedUntil,
		credentialID: credID,
	}
	if principal.UserID != "" {
		if c.byUser[principal.UserID] == nil {
			c.byUser[principal.UserID] = make(map[[32]byte]struct{})
		}
		c.byUser[principal.UserID][digest] = struct{}{}
	}
	for _, membership := range principal.Memberships {
		if membership.WorkspaceID == "" {
			continue
		}
		if c.byWorkspace[membership.WorkspaceID] == nil {
			c.byWorkspace[membership.WorkspaceID] = make(map[[32]byte]struct{})
		}
		c.byWorkspace[membership.WorkspaceID][digest] = struct{}{}
	}
	if credID != "" {
		c.byCredential[credID] = digest
	}
}

func (c *authCache) invalidateDigest(digest [32]byte) {
	c.mu.Lock()
	c.version++
	c.deleteLocked(digest)
	c.mu.Unlock()
}

func (c *authCache) invalidateUser(userID string) {
	if userID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.version++
	digests := c.byUser[userID]
	if len(digests) == 0 {
		return
	}
	toDelete := make([][32]byte, 0, len(digests))
	for digest := range digests {
		toDelete = append(toDelete, digest)
	}
	for _, digest := range toDelete {
		c.deleteLocked(digest)
	}
}

func (c *authCache) invalidateWorkspace(workspaceID string) {
	if workspaceID == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.version++
	digests := c.byWorkspace[workspaceID]
	if len(digests) == 0 {
		return
	}
	toDelete := make([][32]byte, 0, len(digests))
	for digest := range digests {
		toDelete = append(toDelete, digest)
	}
	for _, digest := range toDelete {
		c.deleteLocked(digest)
	}
}

func (c *authCache) invalidateCredential(credentialID string) {
	if credentialID == "" {
		return
	}
	c.mu.Lock()
	c.version++
	if digest, ok := c.byCredential[credentialID]; ok {
		c.deleteLocked(digest)
	}
	c.mu.Unlock()
}

func (c *authCache) invalidateAll() {
	c.mu.Lock()
	c.version++
	c.clearLocked()
	c.mu.Unlock()
}

func (c *authCache) clearLocked() {
	clear(c.entries)
	clear(c.byUser)
	clear(c.byWorkspace)
	clear(c.byCredential)
}

func (c *authCache) deleteLocked(digest [32]byte) {
	entry, ok := c.entries[digest]
	if !ok {
		return
	}
	delete(c.entries, digest)
	if entry.principal.UserID != "" {
		if set := c.byUser[entry.principal.UserID]; set != nil {
			delete(set, digest)
			if len(set) == 0 {
				delete(c.byUser, entry.principal.UserID)
			}
		}
	}
	for _, membership := range entry.principal.Memberships {
		if set := c.byWorkspace[membership.WorkspaceID]; set != nil {
			delete(set, digest)
			if len(set) == 0 {
				delete(c.byWorkspace, membership.WorkspaceID)
			}
		}
	}
	if entry.credentialID != "" {
		if stored, exists := c.byCredential[entry.credentialID]; exists && stored == digest {
			delete(c.byCredential, entry.credentialID)
		}
	}
}

func (c *authCache) evictLocked(now time.Time) {
	var expired [][32]byte
	for digest, entry := range c.entries {
		if !now.Before(entry.cachedUntil) || !now.Before(entry.expiresAt) {
			expired = append(expired, digest)
		}
	}
	for _, digest := range expired {
		c.deleteLocked(digest)
	}
	if len(c.entries) < c.maxEntries {
		return
	}
	// Evict a bounded batch so repeated inserts at capacity do not scan on every write.
	target := max(c.maxEntries/10, 1)
	removed := 0
	for digest := range c.entries {
		c.deleteLocked(digest)
		removed++
		if removed >= target {
			break
		}
	}
}
