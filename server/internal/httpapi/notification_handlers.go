package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/notification"
)

// handleListNotifications returns the caller's newest notifications and unread count.
func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	if s.Notifications == nil {
		s.fail(w, r, codeUnsupported, map[string]any{"reason": "notifications_unavailable"})
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	before := int64(0)
	if raw := strings.TrimSpace(r.URL.Query().Get("before")); raw != "" {
		value, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || value < 0 {
			s.fail(w, r, codeInvalidArgument, map[string]any{"field": "before"})
			return
		}
		before = value
	}
	unread := strings.EqualFold(r.URL.Query().Get("unread"), "true")
	limit, ok := parseLimit(r, 100)
	if !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "limit"})
		return
	}
	page, err := s.Notifications.List(r.Context(), pathParam(r, "workspace_id"), principal.UserID, notification.ListFilter{
		Unread: unread, Before: before, Limit: limit,
	})
	if err != nil {
		s.Logger.Error("list_notifications_failed", "request_id", requestID(r.Context()))
		s.fail(w, r, codeInternal, nil)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, page)
}

type markNotificationsReadBody struct {
	IDs []string `json:"ids"`
}

// handleMarkNotificationsRead marks selected notifications read; an empty list marks all unread.
func (s *Server) handleMarkNotificationsRead(w http.ResponseWriter, r *http.Request) {
	if s.Notifications == nil {
		s.fail(w, r, codeUnsupported, map[string]any{"reason": "notifications_unavailable"})
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	var body markNotificationsReadBody
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	unread, err := s.Notifications.MarkRead(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		notification.ReadFilter{IDs: body.IDs})
	if err != nil {
		if errors.Is(err, notification.ErrInvalidNotificationID) {
			s.fail(w, r, codeInvalidArgument, map[string]any{"field": "ids"})
			return
		}
		s.Logger.Error("mark_notifications_read_failed", "request_id", requestID(r.Context()), "error", err)
		s.fail(w, r, codeInternal, nil)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"unread": unread})
}

type markNotificationsReadByLinkBody struct {
	Link  string   `json:"link"`
	Types []string `json:"types"`
}

// handleMarkNotificationsReadByLink marks every unread notification pointing at one page read.
// It lets a page clear its own notifications when the page itself is read.
func (s *Server) handleMarkNotificationsReadByLink(w http.ResponseWriter, r *http.Request) {
	if s.Notifications == nil {
		s.fail(w, r, codeUnsupported, map[string]any{"reason": "notifications_unavailable"})
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	var body markNotificationsReadByLinkBody
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	link := strings.TrimSpace(body.Link)
	if link == "" {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "link"})
		return
	}
	unread, err := s.Notifications.MarkRead(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		notification.ReadFilter{Link: link, Types: body.Types})
	if err != nil {
		s.Logger.Error("mark_notifications_read_by_link_failed", "request_id", requestID(r.Context()), "error", err)
		s.fail(w, r, codeInternal, nil)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"unread": unread})
}

// handleGetNotificationPreferences returns the catalog with the caller's effective switches.
func (s *Server) handleGetNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	if s.Notifications == nil {
		s.fail(w, r, codeUnsupported, map[string]any{"reason": "notifications_unavailable"})
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	categories, err := s.Notifications.Preferences(r.Context(), pathParam(r, "workspace_id"), principal.UserID,
		r.URL.Query().Get("locale"))
	if err != nil {
		s.Logger.Error("notification_preferences_failed", "request_id", requestID(r.Context()))
		s.fail(w, r, codeInternal, nil)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"categories": categories})
}

type saveNotificationPreferencesBody struct {
	Items []notification.PreferenceUpdate `json:"items"`
}

// handleSaveNotificationPreferences writes only the caller's personal switches.
func (s *Server) handleSaveNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	if s.Notifications == nil {
		s.fail(w, r, codeUnsupported, map[string]any{"reason": "notifications_unavailable"})
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	var body saveNotificationPreferencesBody
	if err := decodeBody(r, &body); err != nil {
		s.failErr(w, r, err)
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	if err := s.Notifications.SavePreferences(r.Context(), workspaceID, principal.UserID, body.Items); err != nil {
		if errors.Is(err, notification.ErrUnknownNotificationType) {
			s.fail(w, r, codeInvalidArgument, map[string]any{"field": "items"})
			return
		}
		s.Logger.Error("save_notification_preferences_failed", "request_id", requestID(r.Context()), "error", err)
		s.fail(w, r, codeInternal, nil)
		return
	}
	categories, err := s.Notifications.Preferences(r.Context(), workspaceID, principal.UserID,
		r.URL.Query().Get("locale"))
	if err != nil {
		s.fail(w, r, codeInternal, nil)
		return
	}
	setCorrelationHeaders(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"categories": categories})
}

// parseNotificationCursor reads the after cursor or Last-Event-ID.
func parseNotificationCursor(r *http.Request) (int64, bool) {
	raw := r.URL.Query().Get("after")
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

// handleStreamNotifications serves one user's notification stream. Frames are `notification`
// (a created item), `read` (read state changed in another tab), `stream.reset` (resynchronize)
// and `heartbeat` (no business meaning).
func (s *Server) handleStreamNotifications(w http.ResponseWriter, r *http.Request) {
	if s.Notifications == nil {
		s.fail(w, r, codeUnsupported, map[string]any{"reason": "notifications_unavailable"})
		return
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return
	}
	after, ok := parseNotificationCursor(r)
	if !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "after"})
		return
	}
	if !supportsStreaming(w) {
		s.fail(w, r, codeUnsupported, map[string]any{"reason": "streaming_unsupported"})
		return
	}
	workspaceID := pathParam(r, "workspace_id")
	userID := principal.UserID
	controller := http.NewResponseController(w)

	// Subscribe first, then read the cursor and replay: frames arriving during replay are queued,
	// so there is no gap between the stored page and the live stream.
	subscription := s.Notifications.Subscribe(workspaceID, userID)
	defer s.Notifications.Unsubscribe(subscription)

	latest, err := s.Notifications.LatestSequence(r.Context(), workspaceID, userID)
	if err != nil {
		s.Logger.Error("notification_stream_latest_failed", "request_id", requestID(r.Context()))
		s.fail(w, r, codeInternal, nil)
		return
	}
	if after <= 0 || after > latest {
		// The client already loaded its list; start at the tip instead of replaying history.
		after = latest
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	setCorrelationHeaders(w, r)
	w.WriteHeader(http.StatusOK)

	writeFrame := func(frame, id string, payload any) error {
		data, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		var line string
		if id != "" {
			line = fmt.Sprintf("event: %s\nid: %s\ndata: %s\n\n", frame, id, data)
		} else {
			line = fmt.Sprintf("event: %s\ndata: %s\n\n", frame, data)
		}
		if _, err := fmt.Fprint(w, line); err != nil {
			return err
		}
		return controller.Flush()
	}
	reset := func(reason string) error {
		return writeFrame("stream.reset", "", map[string]any{
			"reason": reason, "latest_sequence": latest,
		})
	}

	lastSent := after
	replayed, err := s.Notifications.ListAfter(r.Context(), workspaceID, userID, after, 100)
	if err != nil {
		s.Logger.Error("notification_stream_replay_failed", "request_id", requestID(r.Context()))
		_ = reset("replay_failed")
		return
	}
	for index := range replayed {
		item := replayed[index]
		if item.Sequence <= lastSent {
			continue
		}
		if err := writeFrame("notification", strconv.FormatInt(item.Sequence, 10), item); err != nil {
			return
		}
		lastSent = item.Sequence
	}
	if len(replayed) == 100 && lastSent < latest {
		_ = reset("replay_limit")
		return
	}

	heartbeat := s.Config.EffectiveEventStreamHeartbeat()
	ticker := time.NewTicker(heartbeat)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case event, open := <-subscription.Events:
			if !open {
				return
			}
			if subscription.Overflowed() {
				_ = reset("subscriber_overflow")
				return
			}
			switch event.Kind {
			case notification.EventNotification:
				item := event.Notification
				if item == nil || item.Sequence <= lastSent {
					continue
				}
				if err := writeFrame("notification", strconv.FormatInt(item.Sequence, 10), item); err != nil {
					return
				}
				lastSent = item.Sequence
			case notification.EventRead:
				if event.Read == nil {
					continue
				}
				if err := writeFrame("read", "", event.Read); err != nil {
					return
				}
			}
		case <-ticker.C:
			// Catch up across replicas or after a dropped local broadcast.
			items, err := s.Notifications.ListAfter(r.Context(), workspaceID, userID, lastSent, 50)
			if err != nil {
				return
			}
			for index := range items {
				item := items[index]
				if item.Sequence <= lastSent {
					continue
				}
				if err := writeFrame("notification", strconv.FormatInt(item.Sequence, 10), item); err != nil {
					return
				}
				lastSent = item.Sequence
			}
			if len(items) == 0 {
				if err := writeFrame("heartbeat", "", map[string]any{"latest_sequence": lastSent}); err != nil {
					return
				}
			}
		}
	}
}
