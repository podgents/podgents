package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// supportsStreaming walks the Unwrap chain to determine whether the underlying
// ResponseWriter supports per-frame flushing.
func supportsStreaming(w http.ResponseWriter) bool {
	for {
		if _, ok := w.(http.Flusher); ok {
			return true
		}
		unwrapper, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return false
		}
		next := unwrapper.Unwrap()
		if next == nil || next == w {
			return false
		}
		w = next
	}
}

// parseCursor parses the after_sequence query parameter or the SSE Last-Event-ID, defaulting to 0.
func parseCursor(r *http.Request) (int64, bool) {
	raw := r.URL.Query().Get("after_sequence")
	if raw == "" {
		raw = r.Header.Get("Last-Event-ID")
	}
	if raw == "" {
		return 0, true
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return 0, false
	}
	return value, true
}

func parseLimit(r *http.Request, max int) (int, bool) {
	raw := r.URL.Query().Get("limit")
	if raw == "" {
		return 50, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 || value > max {
		return 0, false
	}
	return value, true
}

func (s *Server) topicVisibility() TopicVisibility {
	if s.TopicVisibility != nil {
		return s.TopicVisibility
	}
	if s.Topics != nil {
		return s.Topics
	}
	return nil
}

// eventAppID extracts the app identifier associated with an event envelope.
func eventAppID(envelope v1.EventEnvelope) string {
	if envelope.Subject.AppID != "" {
		return envelope.Subject.AppID
	}
	if envelope.Type == v1.EventReleaseCreated && len(envelope.Payload) > 0 {
		var payload struct {
			AppID string `json:"app_id"`
		}
		if json.Unmarshal(envelope.Payload, &payload) == nil {
			return payload.AppID
		}
	}
	return ""
}

// isAppScopedEvent reports whether an event type belongs to an app or release resource.
func isAppScopedEvent(eventType v1.EventType) bool {
	name := string(eventType)
	return strings.HasPrefix(name, "app.") || strings.HasPrefix(name, "release.")
}

const maxStreamVisibilityCacheEntries = 2048

// streamVisibilityCache memoizes topic visibility per live burst (or optional short TTL)
// and immutable run->topic lookups to avoid repeated DB queries on high-frequency streams.
type streamVisibilityCache struct {
	topics    map[string]topicVisEntry
	runTopics map[string]string
	ttl       time.Duration
}

type topicVisEntry struct {
	visible   bool
	expiresAt time.Time
}

func newStreamVisibilityCache(ttl time.Duration) *streamVisibilityCache {
	return &streamVisibilityCache{
		topics:    make(map[string]topicVisEntry, 32),
		runTopics: make(map[string]string, 32),
		ttl:       ttl,
	}
}

func (c *streamVisibilityCache) resetBurst() {
	if c == nil {
		return
	}
	if c.ttl <= 0 || len(c.topics) >= maxStreamVisibilityCacheEntries {
		clear(c.topics)
	}
	if len(c.runTopics) >= maxStreamVisibilityCacheEntries {
		clear(c.runTopics)
	}
}

func (c *streamVisibilityCache) topicVisible(topicID string, now time.Time) (bool, bool) {
	if c == nil {
		return false, false
	}
	entry, ok := c.topics[topicID]
	if !ok {
		return false, false
	}
	if c.ttl > 0 && !now.Before(entry.expiresAt) {
		delete(c.topics, topicID)
		return false, false
	}
	return entry.visible, true
}

func (c *streamVisibilityCache) setTopicVisible(topicID string, visible bool, now time.Time) {
	if c == nil {
		return
	}
	if len(c.topics) >= maxStreamVisibilityCacheEntries {
		clear(c.topics)
	}
	var exp time.Time
	if c.ttl > 0 {
		exp = now.Add(c.ttl)
	}
	c.topics[topicID] = topicVisEntry{visible: visible, expiresAt: exp}
}

// canViewEvent checks whether the caller is authorized to receive an event based on
// app permissions and private topic membership.
func (s *Server) canViewEvent(ctx context.Context, r *http.Request, workspaceID, viewerID string,
	envelope v1.EventEnvelope, cache *streamVisibilityCache) bool {
	if appID := eventAppID(envelope); appID != "" {
		if !s.can(r, v1.PermAppRead, appID) {
			return false
		}
	} else if isAppScopedEvent(envelope.Type) {
		return false
	}

	vis := s.topicVisibility()
	if vis == nil {
		return true
	}
	topicID := envelope.Subject.TopicID
	if topicID == "" && envelope.Subject.RunID != "" && s.Runs != nil {
		if cache != nil {
			if cached, ok := cache.runTopics[envelope.Subject.RunID]; ok {
				topicID = cached
			}
		}
		if topicID == "" {
			resolved, ok, err := s.Runs.TopicForRun(ctx, workspaceID, envelope.Subject.RunID)
			if err != nil || !ok {
				return false
			}
			topicID = resolved
			if cache != nil {
				if len(cache.runTopics) >= maxStreamVisibilityCacheEntries {
					clear(cache.runTopics)
				}
				cache.runTopics[envelope.Subject.RunID] = resolved
			}
		}
	}
	if topicID == "" {
		return true
	}
	now := s.now()
	if visible, ok := cache.topicVisible(topicID, now); ok {
		return visible
	}
	visible, err := vis.CanViewTopic(ctx, workspaceID, topicID, viewerID)
	if err != nil {
		// Never negatively cache transient lookup failures.
		return false
	}
	cache.setTopicVisible(topicID, visible, now)
	return visible
}
