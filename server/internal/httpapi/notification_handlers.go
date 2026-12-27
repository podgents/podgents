package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/notification"
)

func (s *Server) requireNotifications(w http.ResponseWriter, r *http.Request) (auth.Principal, bool) {
	if s.Notifications == nil {
		s.fail(w, r, codeUnsupported, map[string]any{"reason": "notifications_unavailable"})
		return auth.Principal{}, false
	}
	principal, ok := principalFrom(r.Context())
	if !ok {
		s.fail(w, r, codeUnauthorized, nil)
		return auth.Principal{}, false
	}
	return principal, true
}

// handleListNotifications returns the caller's newest notifications and unread count.
func (s *Server) handleListNotifications(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.requireNotifications(w, r)
	if !ok {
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
	limit, ok := parseLimit(r, 100)
	if !ok {
		s.fail(w, r, codeInvalidArgument, map[string]any{"field": "limit"})
		return
	}
	page, err := s.Notifications.List(r.Context(), pathParam(r, "workspace_id"), principal.UserID, notification.ListFilter{
		Unread: strings.EqualFold(r.URL.Query().Get("unread"), "true"), Before: before, Limit: limit,
	})
	if err != nil {
		s.Logger.Error("list_notifications_failed", "request_id", requestID(r.Context()))
		s.fail(w, r, codeInternal, nil)
		return
	}
	s.respondJSON(w, r, http.StatusOK, page)
}

type markNotificationsReadBody struct {
	IDs []string `json:"ids"`
}

// handleMarkNotificationsRead marks selected notifications read; an empty list marks all unread.
func (s *Server) handleMarkNotificationsRead(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.requireNotifications(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[markNotificationsReadBody](s, w, r)
	if !ok {
		return
	}
	unread, err := s.Notifications.MarkRead(r.Context(), pathParam(r, "workspace_id"), principal.UserID, notification.ReadFilter{IDs: body.IDs})
	if err != nil {
		if errors.Is(err, notification.ErrInvalidNotificationID) {
			s.fail(w, r, codeInvalidArgument, map[string]any{"field": "ids"})
			return
		}
		s.Logger.Error("mark_notifications_read_failed", "request_id", requestID(r.Context()), "error", err)
		s.fail(w, r, codeInternal, nil)
		return
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{"unread": unread})
}

type markNotificationsReadByLinkBody struct {
	Link  string   `json:"link"`
	Types []string `json:"types"`
}

// handleMarkNotificationsReadByLink marks every unread notification pointing at one page read.
func (s *Server) handleMarkNotificationsReadByLink(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.requireNotifications(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[markNotificationsReadByLinkBody](s, w, r)
	if !ok {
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
	s.respondJSON(w, r, http.StatusOK, map[string]any{"unread": unread})
}

// handleGetNotificationPreferences returns the catalog with the caller's effective switches.
func (s *Server) handleGetNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.requireNotifications(w, r)
	if !ok {
		return
	}
	categories, err := s.Notifications.Preferences(r.Context(), pathParam(r, "workspace_id"), principal.UserID, r.URL.Query().Get("locale"))
	if err != nil {
		s.Logger.Error("notification_preferences_failed", "request_id", requestID(r.Context()))
		s.fail(w, r, codeInternal, nil)
		return
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{"categories": categories})
}

type saveNotificationPreferencesBody struct {
	Items []notification.PreferenceUpdate `json:"items"`
}

// handleSaveNotificationPreferences writes only the caller's personal switches.
func (s *Server) handleSaveNotificationPreferences(w http.ResponseWriter, r *http.Request) {
	principal, ok := s.requireNotifications(w, r)
	if !ok {
		return
	}
	body, ok := decodeJSON[saveNotificationPreferencesBody](s, w, r)
	if !ok {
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
	categories, err := s.Notifications.Preferences(r.Context(), workspaceID, principal.UserID, r.URL.Query().Get("locale"))
	if err != nil {
		s.fail(w, r, codeInternal, nil)
		return
	}
	s.respondJSON(w, r, http.StatusOK, map[string]any{"categories": categories})
}

func parseNotificationCursor(r *http.Request) (int64, bool) {
	raw := firstNonEmpty(r.URL.Query().Get("after"), r.Header.Get("Last-Event-ID"))
	if raw == "" {
		return 0, true
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		return 0, false
	}
	return value, true
}

// handleStreamNotifications serves one user's notification SSE stream.
func (s *Server) handleStreamNotifications(w http.ResponseWriter, r *http.Request) {
	r, finish := s.streamRequest(w, r)
	defer finish()

	principal, ok := s.requireNotifications(w, r)
	if !ok {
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
	workspaceID, userID := pathParam(r, "workspace_id"), principal.UserID
	controller := http.NewResponseController(w)

	subscription := s.Notifications.Subscribe(workspaceID, userID)
	defer s.Notifications.Unsubscribe(subscription)

	latest, err := s.Notifications.LatestSequence(r.Context(), workspaceID, userID)
	if err != nil {
		s.Logger.Error("notification_stream_latest_failed", "request_id", requestID(r.Context()))
		s.fail(w, r, codeInternal, nil)
		return
	}
	if after <= 0 || after > latest {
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
		if id != "" {
			if _, err := fmt.Fprintf(w, "event: %s\nid: %s\ndata: %s\n\n", frame, id, data); err != nil {
				return err
			}
		} else if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", frame, data); err != nil {
			return err
		}
		return controller.Flush()
	}
	reset := func(reason string) error {
		return writeFrame("stream.reset", "", map[string]any{"reason": reason, "latest_sequence": latest})
	}

	lastSent := after
	replayed, err := s.Notifications.ListAfter(r.Context(), workspaceID, userID, after, 100)
	if err != nil {
		s.Logger.Error("notification_stream_replay_failed", "request_id", requestID(r.Context()))
		_ = reset("replay_failed")
		return
	}
	for _, item := range replayed {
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

	ticker := time.NewTicker(s.Config.EffectiveEventStreamHeartbeat())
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
				if event.Read != nil {
					if err := writeFrame("read", "", event.Read); err != nil {
						return
					}
				}
			}
		case <-ticker.C:
			items, err := s.Notifications.ListAfter(r.Context(), workspaceID, userID, lastSent, 50)
			if err != nil {
				return
			}
			for _, item := range items {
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
