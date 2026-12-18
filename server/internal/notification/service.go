package notification

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Input is a notification to deliver to one or more users.
//
// Category, severity, title and body are optional for catalog types: the type definition supplies
// them and the locale-specific template renders the visible copy. A new integration that is not in
// the catalog can still deliver a generic notification by supplying category, severity, title and body.
type Input struct {
	WorkspaceID string
	Type        string
	Category    string
	Severity    string
	Title       string
	Body        string
	Link        string
	Metadata    map[string]any
	Recipients  []string
	EventID     string
}

// Item is one notification as returned to its recipient.
type Item struct {
	Sequence  int64          `json:"sequence"`
	ID        string         `json:"id"`
	Category  string         `json:"category"`
	Type      string         `json:"type"`
	Severity  string         `json:"severity"`
	Title     string         `json:"title"`
	Body      string         `json:"body"`
	Link      string         `json:"link"`
	Metadata  map[string]any `json:"metadata,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
	ReadAt    *time.Time     `json:"read_at,omitempty"`
}

// Page is the newest slice of a user's notifications.
type Page struct {
	Items   []Item `json:"items"`
	Unread  int    `json:"unread"`
	Cursor  int64  `json:"cursor"`
	HasMore bool   `json:"has_more"`
}

// ListFilter selects a user's notifications.
type ListFilter struct {
	Unread bool
	Before int64
	Limit  int
}

// TypePreference is one switch inside a category.
type TypePreference struct {
	Type        string `json:"type"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Severity    string `json:"severity"`
	Enabled     bool   `json:"enabled"`
}

// CategoryPreference groups switches for personal settings.
type CategoryPreference struct {
	Key         string           `json:"key"`
	Label       string           `json:"label"`
	Description string           `json:"description"`
	Types       []TypePreference `json:"types"`
}

// PreferenceUpdate changes one type switch.
type PreferenceUpdate struct {
	Type    string `json:"type"`
	Enabled bool   `json:"enabled"`
}

// ReadEvent synchronizes read state across a user's open tabs.
type ReadEvent struct {
	IDs    []string `json:"ids,omitempty"`
	All    bool     `json:"all"`
	Unread int      `json:"unread"`
}

// ReadFilter selects which of the recipient's notifications to mark read.
//
// IDs mark specific notifications. Link marks unread notifications that point at the same
// destination, optionally limited to Types. An empty filter marks every unread notification.
type ReadFilter struct {
	IDs   []string
	Link  string
	Types []string
}

// ErrInvalidNotificationID marks a malformed notification identifier.
var ErrInvalidNotificationID = errors.New("invalid notification id")

// ErrUnknownNotificationType marks a preference update for a type outside the catalog.
var ErrUnknownNotificationType = errors.New("unknown notification type")

// PushHook delivers a persisted notification item to external push channels asynchronously.
type PushHook func(ctx context.Context, workspaceID, userID string, item Item)

// Service owns notification persistence, personal preferences and the per-user live hub.
type Service struct {
	pool     *pgxpool.Pool
	logger   *slog.Logger
	now      func() time.Time
	hub      *Hub
	pushHook PushHook
}

// New constructs the notification service.
func New(pool *pgxpool.Pool, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		pool:   pool,
		logger: logger,
		now:    func() time.Time { return time.Now().UTC() },
		hub:    NewHub(),
	}
}

// SetClock fixes time for tests.
func (s *Service) SetClock(now func() time.Time) {
	s.now = now
}

// SetPushHook registers an external push notification hook (for example Feishu push delivery).
func (s *Service) SetPushHook(hook PushHook) {
	s.pushHook = hook
}

// List returns the newest notifications for one user.
func (s *Service) List(ctx context.Context, workspaceID, userID string, filter ListFilter) (Page, error) {
	limit := sqlkit.ClampLimit(filter.Limit, 30, 100)
	items, err := sqlkit.QueryAllCap(ctx, s.pool, limit, `
		SELECT seq, id::text, category, type, severity, title, body, link, metadata, created_at, read_at
		FROM notifications
		WHERE workspace_id = $1 AND recipient_user_id = $2
		  AND ($3 = 0 OR seq < $3)
		  AND (NOT $4 OR read_at IS NULL)
		ORDER BY seq DESC
		LIMIT $5`, scanItem, workspaceID, userID, filter.Before, filter.Unread, limit+1)
	if err != nil {
		return Page{}, err
	}
	items, hasMore := sqlkit.TrimPage(items, limit)
	cursor := filter.Before
	if len(items) > 0 {
		cursor = items[len(items)-1].Sequence
	}
	unread, err := s.UnreadCount(ctx, workspaceID, userID)
	if err != nil {
		return Page{}, err
	}
	return Page{Items: items, Unread: unread, Cursor: cursor, HasMore: hasMore}, nil
}

// ListAfter returns notifications newer than a sequence, oldest first. It is used by both replay
// and the live stream's catch-up ticker.
func (s *Service) ListAfter(ctx context.Context, workspaceID, userID string, after int64, limit int) ([]Item, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	return sqlkit.QueryAll(ctx, s.pool, `
		SELECT seq, id::text, category, type, severity, title, body, link, metadata, created_at, read_at
		FROM notifications
		WHERE workspace_id = $1 AND recipient_user_id = $2 AND seq > $3
		ORDER BY seq
		LIMIT $4`, scanItem, workspaceID, userID, after, limit)
}

// LatestSequence returns the user's newest notification sequence, or zero when there is none.
func (s *Service) LatestSequence(ctx context.Context, workspaceID, userID string) (int64, error) {
	return sqlkit.QueryScalar[int64](ctx, s.pool, `
		SELECT coalesce(max(seq), 0) FROM notifications
		WHERE workspace_id = $1 AND recipient_user_id = $2`, workspaceID, userID)
}

// UnreadCount returns the number of unread notifications for one user.
func (s *Service) UnreadCount(ctx context.Context, workspaceID, userID string) (int, error) {
	return sqlkit.QueryScalar[int](ctx, s.pool, `
		SELECT count(*) FROM notifications
		WHERE workspace_id = $1 AND recipient_user_id = $2 AND read_at IS NULL`,
		workspaceID, userID)
}

// MarkRead marks matching notifications read and returns the remaining unread count. The affected
// IDs are published so other open clients can update in place; marking everything read publishes
// only the all flag so a large unread set stays a small frame.
func (s *Service) MarkRead(ctx context.Context, workspaceID, userID string, filter ReadFilter) (int, error) {
	clean := make([]string, 0, len(filter.IDs))
	seen := make(map[string]struct{}, len(filter.IDs))
	for _, id := range filter.IDs {
		id = strings.TrimSpace(id)
		if _, err := uuid.Parse(id); err != nil {
			return 0, fmt.Errorf("%w: %s", ErrInvalidNotificationID, id)
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		clean = append(clean, id)
	}
	link := strings.TrimSpace(filter.Link)
	types := sqlkit.UniqueNonEmpty(filter.Types)
	now := s.now()

	if len(clean) == 0 && link == "" {
		if _, err := s.pool.Exec(ctx, `
			UPDATE notifications SET read_at = $3
			WHERE workspace_id = $1 AND recipient_user_id = $2 AND read_at IS NULL`,
			workspaceID, userID, now); err != nil {
			return 0, err
		}
		unread, err := s.UnreadCount(ctx, workspaceID, userID)
		if err != nil {
			return 0, err
		}
		event := ReadEvent{All: true, Unread: unread}
		s.hub.Publish(workspaceID, userID, Event{Kind: EventRead, Read: &event})
		return unread, nil
	}

	var (
		ids []string
		err error
	)
	switch {
	case len(clean) > 0:
		ids, err = sqlkit.QueryScalars[string](ctx, s.pool, `
			UPDATE notifications SET read_at = $4
			WHERE workspace_id = $1 AND recipient_user_id = $2 AND read_at IS NULL
			  AND id::text = ANY($3)
			RETURNING id::text`,
			workspaceID, userID, clean, now)
	case len(types) > 0:
		ids, err = sqlkit.QueryScalars[string](ctx, s.pool, `
			UPDATE notifications SET read_at = $5
			WHERE workspace_id = $1 AND recipient_user_id = $2 AND read_at IS NULL
			  AND link = $3 AND type = ANY($4)
			RETURNING id::text`,
			workspaceID, userID, link, types, now)
	default:
		ids, err = sqlkit.QueryScalars[string](ctx, s.pool, `
			UPDATE notifications SET read_at = $4
			WHERE workspace_id = $1 AND recipient_user_id = $2 AND read_at IS NULL
			  AND link = $3
			RETURNING id::text`,
			workspaceID, userID, link, now)
	}
	if err != nil {
		return 0, err
	}
	unread, err := s.UnreadCount(ctx, workspaceID, userID)
	if err != nil {
		return 0, err
	}
	event := ReadEvent{IDs: ids, Unread: unread}
	s.hub.Publish(workspaceID, userID, Event{Kind: EventRead, Read: &event})
	return unread, nil
}

// Subscribe opens a per-user live stream.
func (s *Service) Subscribe(workspaceID, userID string) *Subscription {
	return s.hub.Subscribe(workspaceID, userID)
}

// Unsubscribe closes a per-user live stream.
func (s *Service) Unsubscribe(sub *Subscription) {
	s.hub.Unsubscribe(sub)
}

func scanItem(s sqlkit.Scanner) (Item, error) {
	var item Item
	var metadataJSON []byte
	if err := s.Scan(&item.Sequence, &item.ID, &item.Category, &item.Type, &item.Severity,
		&item.Title, &item.Body, &item.Link, &metadataJSON, &item.CreatedAt, &item.ReadAt); err != nil {
		return Item{}, err
	}
	item.Metadata = sqlkit.UnmarshalJSONOr(metadataJSON, map[string]any{})
	if item.Metadata == nil {
		item.Metadata = map[string]any{}
	}
	item.CreatedAt = item.CreatedAt.UTC()
	if item.ReadAt != nil {
		utc := item.ReadAt.UTC()
		item.ReadAt = &utc
	}
	return item, nil
}
