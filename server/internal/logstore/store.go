// Package logstore provides unified, business-agnostic log storage backed by
// PostgreSQL daily range partitions and pg_trgm trigram search.
package logstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// DefaultRetentionDays is the default workspace log retention window.
	DefaultRetentionDays = 7
	// MinRetentionDays is the minimum allowed retention window.
	MinRetentionDays = 1
	// MaxRetentionDays is the maximum allowed retention window.
	MaxRetentionDays = 90
	defaultPageLimit = 200
	maxPageLimit     = 1000
	maxMessageLength = 16384
)

// Entry represents a single structured log line in unified storage.
type Entry struct {
	ID            int64          `json:"id"`
	WorkspaceID   string         `json:"workspace_id"`
	TS            time.Time      `json:"ts"`
	Source        string         `json:"source"`
	ResourceID    string         `json:"resource_id"`
	EnvironmentID string         `json:"environment_id,omitempty"`
	Scope         map[string]any `json:"scope,omitempty"`
	Level         string         `json:"level"`
	Message       string         `json:"message"`
	Attrs         map[string]any `json:"attrs,omitempty"`
}

// Query specifies filter and cursor parameters for reading log history.
type Query struct {
	WorkspaceID   string
	Source        string
	ResourceID    string
	EnvironmentID string
	ClusterID     string
	Instance      string
	Container     string
	Level         string
	Keyword       string
	From          *time.Time
	To            *time.Time
	BeforeTS      *time.Time
	BeforeID      *int64
	Limit         int
}

// Page is a single page of log entries ordered chronologically (oldest first).
type Page struct {
	Items         []Entry    `json:"items"`
	HasMore       bool       `json:"has_more"`
	NextBeforeTS  *time.Time `json:"next_before_ts,omitempty"`
	NextBeforeID  *int64     `json:"next_before_id,omitempty"`
	RetentionDays int        `json:"retention_days"`
}

// StreamFilter selects live log entries delivered to an SSE subscriber.
type StreamFilter struct {
	WorkspaceID   string
	Source        string
	ResourceID    string
	EnvironmentID string
	ClusterID     string
	Instance      string
	Container     string
	Level         string
	Keyword       string
}

// Matches reports whether an entry satisfies all non-empty stream filter fields.
func (f StreamFilter) Matches(e Entry) bool {
	if f.WorkspaceID != "" && e.WorkspaceID != f.WorkspaceID {
		return false
	}
	if f.Source != "" && e.Source != f.Source {
		return false
	}
	if f.ResourceID != "" && e.ResourceID != f.ResourceID {
		return false
	}
	if f.EnvironmentID != "" && e.EnvironmentID != f.EnvironmentID {
		return false
	}
	if f.ClusterID != "" {
		cid, _ := e.Scope["cluster_id"].(string)
		if cid != f.ClusterID {
			return false
		}
	}
	if f.Instance != "" {
		pod, _ := e.Scope["pod"].(string)
		if pod != f.Instance {
			return false
		}
	}
	if f.Container != "" {
		container, _ := e.Scope["container"].(string)
		if container != f.Container {
			return false
		}
	}
	if f.Level != "" && !strings.EqualFold(e.Level, f.Level) {
		return false
	}
	if f.Keyword != "" && !strings.Contains(strings.ToLower(e.Message), strings.ToLower(f.Keyword)) {
		return false
	}
	return true
}

// Store defines the pluggable unified log storage backend contract.
type Store interface {
	WriteBatch(ctx context.Context, entries []Entry) error
	Query(ctx context.Context, q Query) (Page, error)
	QueryAfter(ctx context.Context, q Query, afterTS time.Time, afterID int64) ([]Entry, error)
	ListInstances(ctx context.Context, workspaceID, source, resourceID, environmentID string, since time.Time) ([]string, error)
	Subscribe(filter StreamFilter) (<-chan Entry, func())
	EnsurePartitions(ctx context.Context, now time.Time) error
	PurgeExpired(ctx context.Context, now time.Time) error
	WorkspaceRetentionDays(ctx context.Context, workspaceID string) int
}

type subscriber struct {
	filter StreamFilter
	ch     chan Entry
}

// PGStore implements Store on PostgreSQL native daily range partitions + pg_trgm.
type PGStore struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
	now    func() time.Time

	partMu     sync.Mutex
	knownParts map[string]bool

	subMu       sync.RWMutex
	subscribers map[uint64]*subscriber
	nextSubID   uint64
}

// NewPGStore constructs a PostgreSQL-backed unified log store.
func NewPGStore(pool *pgxpool.Pool, logger *slog.Logger) *PGStore {
	if logger == nil {
		logger = slog.Default()
	}
	return &PGStore{
		pool:        pool,
		logger:      logger,
		now:         func() time.Time { return time.Now().UTC() },
		knownParts:  map[string]bool{},
		subscribers: map[uint64]*subscriber{},
	}
}

// EnsurePartitions creates daily partitions covering [now - 1 day, now + 3 days].
func (s *PGStore) EnsurePartitions(ctx context.Context, now time.Time) error {
	base := now.UTC().Truncate(24 * time.Hour)
	for offset := -1; offset <= 3; offset++ {
		if err := s.ensureDayPartition(ctx, base.AddDate(0, 0, offset)); err != nil {
			return err
		}
	}
	return nil
}

func (s *PGStore) ensureDayPartition(ctx context.Context, day time.Time) error {
	start := day.UTC().Truncate(24 * time.Hour)
	name := "log_entries_" + start.Format("20060102")

	s.partMu.Lock()
	if s.knownParts[name] {
		s.partMu.Unlock()
		return nil
	}
	s.partMu.Unlock()

	end := start.AddDate(0, 0, 1)
	sql := fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS %s PARTITION OF log_entries FOR VALUES FROM ('%s') TO ('%s')",
		pgx.Identifier{name}.Sanitize(),
		start.Format(time.RFC3339),
		end.Format(time.RFC3339),
	)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin partition tx %s: %w", name, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Serialize partition DDL across multiple control-plane replicas.
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(781029384710294)"); err != nil {
		return fmt.Errorf("acquire partition lock %s: %w", name, err)
	}
	if _, err := tx.Exec(ctx, sql); err != nil {
		return fmt.Errorf("create log partition %s: %w", name, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit log partition %s: %w", name, err)
	}

	s.partMu.Lock()
	s.knownParts[name] = true
	s.partMu.Unlock()
	return nil
}

// WriteBatch inserts a batch of log entries using PostgreSQL COPY and broadcasts to live subscribers.
func (s *PGStore) WriteBatch(ctx context.Context, entries []Entry) error {
	if len(entries) == 0 {
		return nil
	}
	days := map[string]time.Time{}
	normalized := make([]Entry, len(entries))
	for i, item := range entries {
		if item.TS.IsZero() {
			item.TS = s.now()
		}
		item.TS = item.TS.UTC().Truncate(time.Microsecond)
		item.Level = NormalizeLevel(item.Level)
		if item.Level == "" {
			item.Level = ParseLevel(item.Message)
		}
		item.Message = truncateUTF8Bytes(item.Message, maxMessageLength)
		if item.Scope == nil {
			item.Scope = map[string]any{}
		}
		if item.Attrs == nil {
			item.Attrs = map[string]any{}
		}
		normalized[i] = item
		dayKey := item.TS.Format("20060102")
		if _, ok := days[dayKey]; !ok {
			days[dayKey] = item.TS
		}
	}
	for _, day := range days {
		if err := s.ensureDayPartition(ctx, day); err != nil {
			return err
		}
	}

	// Pre-allocate positive sequence IDs so COPY persists the exact IDs delivered to live subscribers.
	idRows, err := s.pool.Query(ctx, `SELECT nextval('log_entries_id_seq') FROM generate_series(1, $1)`, len(normalized))
	if err != nil {
		return fmt.Errorf("allocate log entry ids: %w", err)
	}
	for i := 0; idRows.Next(); i++ {
		if i >= len(normalized) {
			break
		}
		var id int64
		if scanErr := idRows.Scan(&id); scanErr != nil {
			idRows.Close()
			return fmt.Errorf("scan log entry id: %w", scanErr)
		}
		normalized[i].ID = id
	}
	if err := idRows.Err(); err != nil {
		idRows.Close()
		return fmt.Errorf("iterate log entry ids: %w", err)
	}
	idRows.Close()

	rows := make([][]any, len(normalized))
	for i, item := range normalized {
		var envID any
		if strings.TrimSpace(item.EnvironmentID) != "" {
			envID = item.EnvironmentID
		}
		scopeRaw, _ := json.Marshal(item.Scope)
		attrsRaw, _ := json.Marshal(item.Attrs)
		rows[i] = []any{
			item.ID,
			item.WorkspaceID,
			item.TS,
			item.Source,
			item.ResourceID,
			envID,
			scopeRaw,
			item.Level,
			item.Message,
			attrsRaw,
		}
	}

	columns := []string{"id", "workspace_id", "ts", "source", "resource_id", "environment_id", "scope", "level", "message", "attrs"}
	if _, err := s.pool.CopyFrom(ctx, pgx.Identifier{"log_entries"}, columns, pgx.CopyFromRows(rows)); err != nil {
		return fmt.Errorf("copy log entries: %w", err)
	}

	s.broadcast(normalized)
	return nil
}

func (s *PGStore) broadcast(entries []Entry) {
	s.subMu.RLock()
	defer s.subMu.RUnlock()
	if len(s.subscribers) == 0 {
		return
	}
	for _, entry := range entries {
		for _, sub := range s.subscribers {
			if !sub.filter.Matches(entry) {
				continue
			}
			select {
			case sub.ch <- entry:
			default:
			}
		}
	}
}

// Subscribe registers a live stream listener and returns its channel and unsubscribe function.
func (s *PGStore) Subscribe(filter StreamFilter) (<-chan Entry, func()) {
	ch := make(chan Entry, 128)
	s.subMu.Lock()
	s.nextSubID++
	id := s.nextSubID
	s.subscribers[id] = &subscriber{filter: filter, ch: ch}
	s.subMu.Unlock()

	cancel := func() {
		s.subMu.Lock()
		if sub, ok := s.subscribers[id]; ok {
			delete(s.subscribers, id)
			close(sub.ch)
		}
		s.subMu.Unlock()
	}
	return ch, cancel
}

// Query reads log history matching the filter using index scans and pg_trgm keyword matching.
func (s *PGStore) Query(ctx context.Context, q Query) (Page, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = defaultPageLimit
	}
	if limit > maxPageLimit {
		limit = maxPageLimit
	}

	retentionDays := s.WorkspaceRetentionDays(ctx, q.WorkspaceID)
	conditions := []string{"workspace_id = $1"}
	args := []any{q.WorkspaceID}
	arg := func(value any) string {
		args = append(args, value)
		return "$" + strconv.Itoa(len(args))
	}

	if q.Source != "" {
		conditions = append(conditions, "source = "+arg(q.Source))
	}
	if q.ResourceID != "" {
		conditions = append(conditions, "resource_id = "+arg(q.ResourceID))
	}
	if q.EnvironmentID != "" {
		conditions = append(conditions, "environment_id = "+arg(q.EnvironmentID))
	}
	if q.ClusterID != "" {
		conditions = append(conditions, "scope->>'cluster_id' = "+arg(q.ClusterID))
	}
	if q.Instance != "" {
		conditions = append(conditions, "scope->>'pod' = "+arg(q.Instance))
	}
	if q.Container != "" {
		conditions = append(conditions, "scope->>'container' = "+arg(q.Container))
	}
	if level := NormalizeLevel(q.Level); level != "" {
		conditions = append(conditions, "level = "+arg(level))
	}
	if keyword := strings.TrimSpace(q.Keyword); keyword != "" {
		conditions = append(conditions, "message ILIKE "+arg("%"+escapeLike(keyword)+"%"))
	}
	if q.From != nil {
		conditions = append(conditions, "ts >= "+arg(q.From.UTC()))
	}
	if q.To != nil {
		conditions = append(conditions, "ts <= "+arg(q.To.UTC()))
	}
	if q.BeforeTS != nil && q.BeforeID != nil {
		tsParam := arg(q.BeforeTS.UTC())
		idParam := arg(*q.BeforeID)
		conditions = append(conditions, fmt.Sprintf("(ts < %s OR (ts = %s AND id < %s))", tsParam, tsParam, idParam))
	} else if q.BeforeTS != nil {
		conditions = append(conditions, "ts < "+arg(q.BeforeTS.UTC()))
	}

	limitParam := arg(limit + 1)
	sql := fmt.Sprintf(`
		SELECT id, workspace_id::text, ts, source, resource_id::text,
		       coalesce(environment_id::text, ''), scope, level, message, attrs
		FROM log_entries
		WHERE %s
		ORDER BY ts DESC, id DESC
		LIMIT %s`, strings.Join(conditions, " AND "), limitParam)

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return Page{}, fmt.Errorf("query log entries: %w", err)
	}
	defer rows.Close()

	items := make([]Entry, 0, limit+1)
	for rows.Next() {
		var item Entry
		var scopeRaw, attrsRaw []byte
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &item.TS, &item.Source, &item.ResourceID,
			&item.EnvironmentID, &scopeRaw, &item.Level, &item.Message, &attrsRaw); err != nil {
			return Page{}, fmt.Errorf("scan log entry: %w", err)
		}
		item.TS = item.TS.UTC()
		item.Scope = map[string]any{}
		if len(scopeRaw) > 0 {
			_ = json.Unmarshal(scopeRaw, &item.Scope)
		}
		item.Attrs = map[string]any{}
		if len(attrsRaw) > 0 {
			_ = json.Unmarshal(attrsRaw, &item.Attrs)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return Page{}, fmt.Errorf("iterate log entries: %w", err)
	}

	hasMore := false
	if len(items) > limit {
		hasMore = true
		items = items[:limit]
	}

	// Reverse into chronological order (oldest -> newest) for natural log reading.
	for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
		items[i], items[j] = items[j], items[i]
	}

	page := Page{
		Items:         items,
		HasMore:       hasMore,
		RetentionDays: retentionDays,
	}
	if hasMore && len(items) > 0 {
		ts := items[0].TS
		id := items[0].ID
		page.NextBeforeTS = &ts
		page.NextBeforeID = &id
	}
	return page, nil
}

// QueryAfter returns log entries strictly newer than (afterTS, afterID) in chronological order,
// supporting cross-replica live SSE tailing and resumption without relying on in-process broadcasts.
func (s *PGStore) QueryAfter(ctx context.Context, q Query, afterTS time.Time, afterID int64) ([]Entry, error) {
	limit := q.Limit
	if limit <= 0 {
		limit = defaultPageLimit
	}
	if limit > maxPageLimit {
		limit = maxPageLimit
	}

	conditions := []string{"workspace_id = $1"}
	args := []any{q.WorkspaceID}
	arg := func(value any) string {
		args = append(args, value)
		return "$" + strconv.Itoa(len(args))
	}

	if q.Source != "" {
		conditions = append(conditions, "source = "+arg(q.Source))
	}
	if q.ResourceID != "" {
		conditions = append(conditions, "resource_id = "+arg(q.ResourceID))
	}
	if q.EnvironmentID != "" {
		conditions = append(conditions, "environment_id = "+arg(q.EnvironmentID))
	}
	if q.ClusterID != "" {
		conditions = append(conditions, "scope->>'cluster_id' = "+arg(q.ClusterID))
	}
	if q.Instance != "" {
		conditions = append(conditions, "scope->>'pod' = "+arg(q.Instance))
	}
	if q.Container != "" {
		conditions = append(conditions, "scope->>'container' = "+arg(q.Container))
	}
	if level := NormalizeLevel(q.Level); level != "" {
		conditions = append(conditions, "level = "+arg(level))
	}
	if keyword := strings.TrimSpace(q.Keyword); keyword != "" {
		conditions = append(conditions, "message ILIKE "+arg("%"+escapeLike(keyword)+"%"))
	}
	if q.From != nil {
		conditions = append(conditions, "ts >= "+arg(q.From.UTC()))
	}
	if q.To != nil {
		conditions = append(conditions, "ts <= "+arg(q.To.UTC()))
	}
	tsParam := arg(afterTS.UTC().Truncate(time.Microsecond))
	idParam := arg(afterID)
	conditions = append(conditions, "ts >= "+tsParam)
	conditions = append(conditions, fmt.Sprintf("(ts > %s OR (ts = %s AND id > %s))", tsParam, tsParam, idParam))

	limitParam := arg(limit)
	sql := fmt.Sprintf(`
		SELECT id, workspace_id::text, ts, source, resource_id::text,
		       coalesce(environment_id::text, ''), scope, level, message, attrs
		FROM log_entries
		WHERE %s
		ORDER BY ts ASC, id ASC
		LIMIT %s`, strings.Join(conditions, " AND "), limitParam)

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, fmt.Errorf("query log entries after cursor: %w", err)
	}
	defer rows.Close()

	items := make([]Entry, 0)
	for rows.Next() {
		var item Entry
		var scopeRaw, attrsRaw []byte
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &item.TS, &item.Source, &item.ResourceID,
			&item.EnvironmentID, &scopeRaw, &item.Level, &item.Message, &attrsRaw); err != nil {
			return nil, fmt.Errorf("scan log entry: %w", err)
		}
		item.TS = item.TS.UTC()
		item.Scope = map[string]any{}
		if len(scopeRaw) > 0 {
			_ = json.Unmarshal(scopeRaw, &item.Scope)
		}
		item.Attrs = map[string]any{}
		if len(attrsRaw) > 0 {
			_ = json.Unmarshal(attrsRaw, &item.Attrs)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate log entries: %w", err)
	}
	return items, nil
}

// ListInstances returns distinct pod names seen in recent logs for a resource and environment.
func (s *PGStore) ListInstances(ctx context.Context, workspaceID, source, resourceID, environmentID string, since time.Time) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT scope->>'pod' AS pod
		FROM log_entries
		WHERE workspace_id = $1
		  AND source = $2
		  AND resource_id = $3
		  AND ($4 = '' OR environment_id = NULLIF($4, '')::uuid)
		  AND ts >= $5
		  AND coalesce(scope->>'pod', '') <> ''
		ORDER BY pod
		LIMIT 200`,
		workspaceID, source, resourceID, environmentID, since.UTC())
	if err != nil {
		return nil, fmt.Errorf("list log instances: %w", err)
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var pod string
		if err := rows.Scan(&pod); err != nil {
			return nil, err
		}
		out = append(out, pod)
	}
	return out, rows.Err()
}

// WorkspaceRetentionDays returns the effective log retention days for a workspace.
func (s *PGStore) WorkspaceRetentionDays(ctx context.Context, workspaceID string) int {
	if strings.TrimSpace(workspaceID) == "" {
		return DefaultRetentionDays
	}
	var raw []byte
	err := s.pool.QueryRow(ctx, `SELECT settings FROM workspaces WHERE id = $1`, workspaceID).Scan(&raw)
	if err != nil {
		return DefaultRetentionDays
	}
	return parseRetentionDays(raw)
}

func parseRetentionDays(settingsJSON []byte) int {
	if len(settingsJSON) == 0 {
		return DefaultRetentionDays
	}
	settings := map[string]any{}
	if err := json.Unmarshal(settingsJSON, &settings); err != nil {
		return DefaultRetentionDays
	}
	value, ok := settings["log_retention_days"]
	if !ok {
		return DefaultRetentionDays
	}
	var days int
	switch v := value.(type) {
	case float64:
		days = int(v)
	case int:
		days = v
	case string:
		parsed, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return DefaultRetentionDays
		}
		days = parsed
	default:
		return DefaultRetentionDays
	}
	if days < MinRetentionDays {
		return MinRetentionDays
	}
	if days > MaxRetentionDays {
		return MaxRetentionDays
	}
	return days
}

var partitionNamePattern = regexp.MustCompile(`^log_entries_(\d{8})$`)

// PurgeExpired drops daily partitions older than the maximum active workspace retention
// and removes expired rows for workspaces configured with a shorter retention window.
func (s *PGStore) PurgeExpired(ctx context.Context, now time.Time) error {
	rows, err := s.pool.Query(ctx, `SELECT id::text, settings FROM workspaces WHERE deleted_at IS NULL`)
	if err != nil {
		return fmt.Errorf("load workspace retention settings: %w", err)
	}
	defer rows.Close()

	workspaceRetention := map[string]int{}
	maxDays := DefaultRetentionDays
	for rows.Next() {
		var wsID string
		var settings []byte
		if err := rows.Scan(&wsID, &settings); err != nil {
			return err
		}
		days := parseRetentionDays(settings)
		workspaceRetention[wsID] = days
		if days > maxDays {
			maxDays = days
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	cutoffDay := now.UTC().Truncate(24 * time.Hour).AddDate(0, 0, -maxDays)
	partRows, err := s.pool.Query(ctx, `
		SELECT c.relname
		FROM pg_inherits i
		JOIN pg_class p ON p.oid = i.inhparent
		JOIN pg_class c ON c.oid = i.inhrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND p.relname = 'log_entries'`)
	if err != nil {
		return fmt.Errorf("list log partitions: %w", err)
	}
	defer partRows.Close()

	var toDrop []string
	for partRows.Next() {
		var name string
		if err := partRows.Scan(&name); err != nil {
			return err
		}
		match := partitionNamePattern.FindStringSubmatch(name)
		if len(match) != 2 {
			continue
		}
		partDay, err := time.Parse("20060102", match[1])
		if err != nil {
			continue
		}
		if partDay.Before(cutoffDay) {
			toDrop = append(toDrop, name)
		}
	}
	if err := partRows.Err(); err != nil {
		return err
	}

	sort.Strings(toDrop)
	for _, name := range toDrop {
		if _, err := s.pool.Exec(ctx, "DROP TABLE IF EXISTS "+pgx.Identifier{name}.Sanitize()); err != nil {
			return fmt.Errorf("drop expired partition %s: %w", name, err)
		}
		s.partMu.Lock()
		delete(s.knownParts, name)
		s.partMu.Unlock()
	}

	// Prune stale collector cursors globally and for deleted workspaces.
	if _, err := s.pool.Exec(ctx, `
		DELETE FROM log_collector_cursors
		WHERE updated_at < $1
		   OR workspace_id IN (SELECT id FROM workspaces WHERE deleted_at IS NOT NULL)`, cutoffDay); err != nil {
		if !errors.Is(err, context.Canceled) {
			s.logger.Warn("logstore_cursor_prune_failed", "error", err)
		}
	}

	// Workspaces with shorter retention than the global max prune their older rows and cursors.
	for wsID, days := range workspaceRetention {
		if days >= maxDays {
			continue
		}
		cutoff := now.UTC().AddDate(0, 0, -days)
		if _, err := s.pool.Exec(ctx, `
			DELETE FROM log_entries WHERE workspace_id = $1 AND ts < $2`, wsID, cutoff); err != nil {
			if !errors.Is(err, context.Canceled) {
				s.logger.Warn("logstore_workspace_prune_failed", "workspace_id", wsID, "error", err)
			}
		}
		if _, err := s.pool.Exec(ctx, `
			DELETE FROM log_collector_cursors WHERE workspace_id = $1 AND updated_at < $2`, wsID, cutoff); err != nil {
			if !errors.Is(err, context.Canceled) {
				s.logger.Warn("logstore_workspace_cursor_prune_failed", "workspace_id", wsID, "error", err)
			}
		}
	}
	return nil
}

// NormalizeLevel canonicalizes a log level string, returning empty for unknown values.
func NormalizeLevel(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug", "trace":
		return "debug"
	case "info":
		return "info"
	case "warn", "warning":
		return "warn"
	case "error", "err", "fatal", "panic", "critical":
		return "error"
	default:
		return ""
	}
}

// ParseLevel infers a log level from JSON or plain-text log lines, defaulting to info.
func ParseLevel(line string) string {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "{") && strings.HasSuffix(trimmed, "}") {
		var obj map[string]any
		if err := json.Unmarshal([]byte(trimmed), &obj); err == nil {
			for _, key := range []string{"level", "lvl", "severity"} {
				if raw, ok := obj[key].(string); ok {
					if lvl := NormalizeLevel(raw); lvl != "" {
						return lvl
					}
				}
			}
		}
	}
	upper := truncateRunes(strings.ToUpper(trimmed), 120)
	switch {
	case strings.Contains(upper, "FATAL") || strings.Contains(upper, "PANIC") ||
		strings.Contains(upper, "ERROR") || strings.Contains(upper, "[ERR]") || strings.Contains(upper, " ERR "):
		return "error"
	case strings.Contains(upper, "WARN"):
		return "warn"
	case strings.Contains(upper, "DEBUG") || strings.Contains(upper, "TRACE"):
		return "debug"
	default:
		return "info"
	}
}

func escapeLike(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(value)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	end := maxBytes
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}
