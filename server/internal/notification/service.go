package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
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
	limit := filter.Limit
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	rows, err := s.pool.Query(ctx, `
		SELECT seq, id::text, category, type, severity, title, body, link, metadata, created_at, read_at
		FROM notifications
		WHERE workspace_id = $1 AND recipient_user_id = $2
		  AND ($3 = 0 OR seq < $3)
		  AND (NOT $4 OR read_at IS NULL)
		ORDER BY seq DESC
		LIMIT $5`, workspaceID, userID, filter.Before, filter.Unread, limit+1)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()

	items := make([]Item, 0, limit)
	for rows.Next() {
		item, err := scanItem(rows)
		if err != nil {
			return Page{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return Page{}, err
	}
	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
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
	rows, err := s.pool.Query(ctx, `
		SELECT seq, id::text, category, type, severity, title, body, link, metadata, created_at, read_at
		FROM notifications
		WHERE workspace_id = $1 AND recipient_user_id = $2 AND seq > $3
		ORDER BY seq
		LIMIT $4`, workspaceID, userID, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Item, 0)
	for rows.Next() {
		item, err := scanItem(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// LatestSequence returns the user's newest notification sequence, or zero when there is none.
func (s *Service) LatestSequence(ctx context.Context, workspaceID, userID string) (int64, error) {
	var latest int64
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(max(seq), 0) FROM notifications
		WHERE workspace_id = $1 AND recipient_user_id = $2`, workspaceID, userID).Scan(&latest)
	return latest, err
}

// UnreadCount returns the number of unread notifications for one user.
func (s *Service) UnreadCount(ctx context.Context, workspaceID, userID string) (int, error) {
	var count int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM notifications
		WHERE workspace_id = $1 AND recipient_user_id = $2 AND read_at IS NULL`,
		workspaceID, userID).Scan(&count)
	return count, err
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

// MarkRead marks matching notifications read and returns the remaining unread count. The affected
// IDs are published so other open clients can update in place; marking everything read publishes
// only the all flag so a large unread set stays a small frame.
func (s *Service) MarkRead(ctx context.Context, workspaceID, userID string, filter ReadFilter) (int, error) {
	clean := make([]string, 0, len(filter.IDs))
	seen := make(map[string]bool, len(filter.IDs))
	for _, id := range filter.IDs {
		id = strings.TrimSpace(id)
		if _, err := uuid.Parse(id); err != nil {
			return 0, fmt.Errorf("%w: %s", ErrInvalidNotificationID, id)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		clean = append(clean, id)
	}
	link := strings.TrimSpace(filter.Link)
	types := cleanNotificationTypes(filter.Types)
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

	var rows pgx.Rows
	var err error
	switch {
	case len(clean) > 0:
		rows, err = s.pool.Query(ctx, `
			UPDATE notifications SET read_at = $4
			WHERE workspace_id = $1 AND recipient_user_id = $2 AND read_at IS NULL
			  AND id::text = ANY($3)
			RETURNING id::text`,
			workspaceID, userID, clean, now)
	case len(types) > 0:
		rows, err = s.pool.Query(ctx, `
			UPDATE notifications SET read_at = $5
			WHERE workspace_id = $1 AND recipient_user_id = $2 AND read_at IS NULL
			  AND link = $3 AND type = ANY($4)
			RETURNING id::text`,
			workspaceID, userID, link, types, now)
	default:
		rows, err = s.pool.Query(ctx, `
			UPDATE notifications SET read_at = $4
			WHERE workspace_id = $1 AND recipient_user_id = $2 AND read_at IS NULL
			  AND link = $3
			RETURNING id::text`,
			workspaceID, userID, link, now)
	}
	if err != nil {
		return 0, err
	}
	ids := make([]string, 0, len(clean))
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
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

// cleanNotificationTypes trims and de-duplicates an optional type filter.
func cleanNotificationTypes(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

// Preferences returns the catalog grouped by category with the user's effective switches.
func (s *Service) Preferences(ctx context.Context, workspaceID, userID, locale string) ([]CategoryPreference, error) {
	if strings.TrimSpace(locale) == "" {
		if err := s.pool.QueryRow(ctx, `SELECT locale FROM users WHERE id = $1`, userID).Scan(&locale); err != nil {
			return nil, err
		}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT type, enabled FROM notification_preferences
		WHERE workspace_id = $1 AND user_id = $2`, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	effective := make(map[string]bool, len(Types))
	for rows.Next() {
		var typeKey string
		var enabled bool
		if err := rows.Scan(&typeKey, &enabled); err != nil {
			return nil, err
		}
		effective[typeKey] = enabled
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return buildPreferences(locale, effective), nil
}

// SavePreferences upserts explicit personal choices. Omitted types keep their catalog default.
func (s *Service) SavePreferences(ctx context.Context, workspaceID, userID string, updates []PreferenceUpdate) error {
	if len(updates) == 0 {
		return nil
	}
	typeKeys := make([]string, 0, len(updates))
	enabled := make([]bool, 0, len(updates))
	seen := make(map[string]bool, len(updates))
	for _, update := range updates {
		if _, ok := TypeByKey(update.Type); !ok {
			return fmt.Errorf("%w: %s", ErrUnknownNotificationType, update.Type)
		}
		if seen[update.Type] {
			continue
		}
		seen[update.Type] = true
		typeKeys = append(typeKeys, update.Type)
		enabled = append(enabled, update.Enabled)
	}
	if len(typeKeys) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO notification_preferences (workspace_id, user_id, type, enabled, updated_at)
		SELECT $1, $2, item.type, item.enabled, now()
		FROM unnest($3::text[], $4::boolean[]) AS item(type, enabled)
		ON CONFLICT (workspace_id, user_id, type)
		DO UPDATE SET enabled = EXCLUDED.enabled, updated_at = now()`,
		workspaceID, userID, typeKeys, enabled)
	return err
}

// Publish filters recipients by their personal preferences, persists one row per recipient and
// broadcasts each row to that user's live stream. Delivery failures for one recipient do not stop
// delivery to the others.
func (s *Service) Publish(ctx context.Context, in Input) error {
	if s == nil || s.pool == nil {
		return nil
	}
	in.WorkspaceID = strings.TrimSpace(in.WorkspaceID)
	in.Type = strings.TrimSpace(in.Type)
	if in.WorkspaceID == "" || in.Type == "" || len(in.Recipients) == 0 {
		return nil
	}
	spec, catalogued := TypeByKey(in.Type)
	category := strings.TrimSpace(in.Category)
	if category == "" {
		category = spec.Category
	}
	if category == "" {
		category = "system"
	}
	severity := strings.TrimSpace(in.Severity)
	if severity == "" {
		severity = spec.Severity
	}
	if severity == "" {
		severity = "info"
	}

	recipients := uniqueIDs(in.Recipients)
	if len(recipients) == 0 {
		return nil
	}
	members, err := s.activeRecipients(ctx, in.WorkspaceID, recipients)
	if err != nil {
		return err
	}
	if len(members) == 0 {
		return nil
	}
	prefs, err := s.effectivePreferences(ctx, in.WorkspaceID, in.Type, recipients)
	if err != nil {
		return err
	}
	metadata := in.Metadata
	if metadata == nil {
		metadata = map[string]any{}
	}
	metadataJSON, err := json.Marshal(metadata)
	if err != nil {
		return err
	}

	var firstErr error
	for _, member := range members {
		enabled, ok := prefs[member.UserID]
		if ok {
			if !enabled {
				continue
			}
		} else if catalogued && !spec.DefaultEnabled {
			continue
		}
		title := in.Title
		if title == "" {
			if catalogued {
				title = renderTitle(member.Locale, in.Type, metadata)
			} else {
				title = in.Type
			}
		}
		body := in.Body
		if body == "" && catalogued {
			body = renderBody(member.Locale, in.Type, metadata)
		}
		var item Item
		err := s.pool.QueryRow(ctx, `
			INSERT INTO notifications (
				workspace_id, recipient_user_id, category, type, severity,
				title, body, link, metadata, event_id, created_at
			) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NULLIF($10, '')::uuid, $11)
			ON CONFLICT (workspace_id, recipient_user_id, event_id) DO NOTHING
			RETURNING seq, id::text, created_at`,
			in.WorkspaceID, member.UserID, category, in.Type, severity,
			title, body, in.Link, metadataJSON, in.EventID, s.now()).Scan(
			&item.Sequence, &item.ID, &item.CreatedAt)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		item.Category = category
		item.Type = in.Type
		item.Severity = severity
		item.Title = title
		item.Body = body
		item.Link = in.Link
		item.Metadata = metadata
		s.hub.Publish(in.WorkspaceID, member.UserID, Event{Kind: EventNotification, Notification: &item})
		if s.pushHook != nil {
			hook := s.pushHook
			wsID := in.WorkspaceID
			uid := member.UserID
			delivered := item
			go func() {
				pushCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				defer cancel()
				hook(pushCtx, wsID, uid, delivered)
			}()
		}
	}
	return firstErr
}

// MachineConnected reports a successful enrollment to the person who created the connect instruction.
func (s *Service) MachineConnected(ctx context.Context, workspaceID, machineID, recipientID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var name, hostname, osName, arch, kind string
	err := s.pool.QueryRow(ctx, `
		SELECT name, coalesce(hostname, ''), os, arch, kind FROM machines
		WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`, workspaceID, machineID).Scan(
		&name, &hostname, &osName, &arch, &kind)
	if err != nil {
		return
	}
	platform := strings.Trim(strings.TrimSpace(osName)+"/"+strings.TrimSpace(arch), "/")
	_ = s.Publish(ctx, Input{
		WorkspaceID: workspaceID, Type: TypeMachineConnected, Recipients: []string{recipientID},
		Link: machineLink(kind, machineID), Metadata: map[string]any{
			"machine_id": machineID, "machine_name": name, "hostname": hostname, "platform": platform,
		},
	})
}

// MachineConnectFailed reports an expired or already consumed connect instruction to its creator.
func (s *Service) MachineConnectFailed(ctx context.Context, workspaceID, recipientID, machineName, reason string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_ = s.Publish(ctx, Input{
		WorkspaceID: workspaceID, Type: TypeMachineConnectFail, Recipients: []string{recipientID},
		Link: "infra/machines", Metadata: map[string]any{
			"machine_name": machineName, "reason": reason,
		},
	})
}

// MachineDisconnected reports a machine that stopped heartbeating. The owner of a desktop runtime
// is notified; shared machines notify the person who enrolled them, falling back to workspace admins.
func (s *Service) MachineDisconnected(ctx context.Context, workspaceID, machineID string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	var name, hostname, ownerID, creatorID, kind string
	err := s.pool.QueryRow(ctx, `
		SELECT m.name, coalesce(m.hostname, ''), coalesce(m.owner_user_id::text, ''),
		       coalesce((
		           SELECT t.created_by::text FROM machine_connect_tokens t
		           WHERE t.workspace_id = m.workspace_id AND t.machine_id = m.id
		           ORDER BY t.used_at DESC NULLS LAST, t.created_at DESC
		           LIMIT 1
		       ), ''), m.kind
		FROM machines m
		WHERE m.workspace_id = $1 AND m.id = $2 AND m.revoked_at IS NULL`, workspaceID, machineID).Scan(
		&name, &hostname, &ownerID, &creatorID, &kind)
	if err != nil {
		return
	}
	candidates := make([]string, 0, 2)
	if ownerID != "" {
		candidates = append(candidates, ownerID)
	} else if creatorID != "" {
		candidates = append(candidates, creatorID)
	}
	recipients := make([]string, 0, 2)
	if len(candidates) > 0 {
		active, activeErr := s.activeRecipients(ctx, workspaceID, candidates)
		if activeErr != nil {
			return
		}
		for _, member := range active {
			recipients = append(recipients, member.UserID)
		}
	}
	if len(recipients) == 0 {
		recipients, err = s.Admins(ctx, workspaceID)
		if err != nil {
			return
		}
	}
	_ = s.Publish(ctx, Input{
		WorkspaceID: workspaceID, Type: TypeMachineDisconnected, Recipients: recipients,
		Link: machineLink(kind, machineID), Metadata: map[string]any{
			"machine_id": machineID, "machine_name": name, "hostname": hostname,
		},
	})
}

// machineLink returns the infrastructure detail link for machines the workspace lists. The
// official runtime is internal and has no machine page.
func machineLink(kind, machineID string) string {
	if kind == "official" {
		return ""
	}
	return "infra/machines/" + machineID
}

// Admins returns active workspace admins and superadmins.
func (s *Service) Admins(ctx context.Context, workspaceID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT user_id::text FROM workspace_members
		WHERE workspace_id = $1 AND removed_at IS NULL AND role IN ('admin', 'superadmin')
		ORDER BY user_id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// Subscribe opens a per-user live stream.
func (s *Service) Subscribe(workspaceID, userID string) *Subscription {
	return s.hub.Subscribe(workspaceID, userID)
}

// Unsubscribe closes a per-user live stream.
func (s *Service) Unsubscribe(sub *Subscription) {
	s.hub.Unsubscribe(sub)
}

type memberLocale struct {
	UserID string
	Locale string
}

func (s *Service) activeRecipients(ctx context.Context, workspaceID string, ids []string) ([]memberLocale, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT wm.user_id::text, u.locale
		FROM workspace_members wm
		JOIN users u ON u.id = wm.user_id
		WHERE wm.workspace_id = $1 AND wm.removed_at IS NULL AND wm.user_id::text = ANY($2)`,
		workspaceID, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]memberLocale, 0, len(ids))
	for rows.Next() {
		var item memberLocale
		if err := rows.Scan(&item.UserID, &item.Locale); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Service) effectivePreferences(ctx context.Context, workspaceID, typeKey string, ids []string) (map[string]bool, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT user_id::text, enabled FROM notification_preferences
		WHERE workspace_id = $1 AND type = $2 AND user_id::text = ANY($3)`,
		workspaceID, typeKey, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]bool, len(ids))
	for rows.Next() {
		var id string
		var enabled bool
		if err := rows.Scan(&id, &enabled); err != nil {
			return nil, err
		}
		out[id] = enabled
	}
	return out, rows.Err()
}

func buildPreferences(locale string, effective map[string]bool) []CategoryPreference {
	out := make([]CategoryPreference, 0, len(Categories))
	for _, category := range Categories {
		label, description := localizedCategory(category, locale)
		items := make([]TypePreference, 0)
		for _, spec := range Types {
			if spec.Category != category.Key {
				continue
			}
			typeLabel, typeDescription := localizedType(spec, locale)
			enabled, ok := effective[spec.Key]
			if !ok {
				enabled = spec.DefaultEnabled
			}
			items = append(items, TypePreference{
				Type: spec.Key, Label: typeLabel, Description: typeDescription,
				Severity: spec.Severity, Enabled: enabled,
			})
		}
		out = append(out, CategoryPreference{
			Key: category.Key, Label: label, Description: description, Types: items,
		})
	}
	return out
}

func uniqueIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func scanItem(row pgx.Row) (Item, error) {
	var item Item
	var metadataJSON []byte
	if err := row.Scan(&item.Sequence, &item.ID, &item.Category, &item.Type, &item.Severity,
		&item.Title, &item.Body, &item.Link, &metadataJSON, &item.CreatedAt, &item.ReadAt); err != nil {
		return Item{}, err
	}
	if len(metadataJSON) > 0 {
		if err := json.Unmarshal(metadataJSON, &item.Metadata); err != nil {
			item.Metadata = map[string]any{}
		}
	}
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
