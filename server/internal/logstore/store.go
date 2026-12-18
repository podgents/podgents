package logstore

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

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
	ids, err := sqlkit.QueryScalars[int64](ctx, s.pool, `SELECT nextval('log_entries_id_seq') FROM generate_series(1, $1)`, len(normalized))
	if err != nil {
		return fmt.Errorf("allocate log entry ids: %w", err)
	}
	for i := 0; i < len(ids) && i < len(normalized); i++ {
		normalized[i].ID = ids[i]
	}

	rows := make([][]any, len(normalized))
	for i, item := range normalized {
		rows[i] = []any{
			item.ID,
			item.WorkspaceID,
			item.TS,
			item.Source,
			item.ResourceID,
			sqlkit.NullString(item.EnvironmentID),
			sqlkit.MarshalJSONOr(item.Scope, []byte("{}")),
			item.Level,
			item.Message,
			sqlkit.MarshalJSONOr(item.Attrs, []byte("{}")),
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

func buildQueryWhere(q Query) *sqlkit.WhereBuilder {
	w := sqlkit.NewWhere()
	w.AndEq("workspace_id", q.WorkspaceID)
	if q.Source != "" {
		w.AndEq("source", q.Source)
	}
	if q.ResourceID != "" {
		w.AndEq("resource_id", q.ResourceID)
	}
	if q.EnvironmentID != "" {
		w.AndEq("environment_id", q.EnvironmentID)
	}
	if q.ClusterID != "" {
		w.AndEq("scope->>'cluster_id'", q.ClusterID)
	}
	if q.Instance != "" {
		w.AndEq("scope->>'pod'", q.Instance)
	}
	if q.Container != "" {
		w.AndEq("scope->>'container'", q.Container)
	}
	if level := NormalizeLevel(q.Level); level != "" {
		w.AndEq("level", level)
	}
	if keyword := strings.TrimSpace(q.Keyword); keyword != "" {
		w.And("message ILIKE ?", "%"+escapeLike(keyword)+"%")
	}
	if q.From != nil {
		w.And("ts >= ?", q.From.UTC())
	}
	if q.To != nil {
		w.And("ts <= ?", q.To.UTC())
	}
	return w
}

func scanLogEntry(s sqlkit.Scanner) (Entry, error) {
	var item Entry
	var scopeRaw, attrsRaw []byte
	if err := s.Scan(&item.ID, &item.WorkspaceID, &item.TS, &item.Source, &item.ResourceID,
		&item.EnvironmentID, &scopeRaw, &item.Level, &item.Message, &attrsRaw); err != nil {
		return Entry{}, fmt.Errorf("scan log entry: %w", err)
	}
	item.TS = item.TS.UTC()
	item.Scope = sqlkit.UnmarshalJSONOr(scopeRaw, map[string]any{})
	if item.Scope == nil {
		item.Scope = map[string]any{}
	}
	item.Attrs = sqlkit.UnmarshalJSONOr(attrsRaw, map[string]any{})
	if item.Attrs == nil {
		item.Attrs = map[string]any{}
	}
	return item, nil
}

// Query reads log history matching the filter using index scans and pg_trgm keyword matching.
func (s *PGStore) Query(ctx context.Context, q Query) (Page, error) {
	limit := sqlkit.ClampLimit(q.Limit, defaultPageLimit, maxPageLimit)
	retentionDays := s.WorkspaceRetentionDays(ctx, q.WorkspaceID)

	w := buildQueryWhere(q)
	if q.BeforeTS != nil && q.BeforeID != nil {
		tsParam := w.AddArg(q.BeforeTS.UTC())
		idParam := w.AddArg(*q.BeforeID)
		w.And(fmt.Sprintf("(ts < %s OR (ts = %s AND id < %s))", tsParam, tsParam, idParam))
	} else if q.BeforeTS != nil {
		w.And("ts < ?", q.BeforeTS.UTC())
	}

	limitParam := w.AddArg(limit + 1)
	sql := fmt.Sprintf(`
		SELECT id, workspace_id::text, ts, source, resource_id::text,
		       coalesce(environment_id::text, ''), scope, level, message, attrs
		FROM log_entries
		%s
		ORDER BY ts DESC, id DESC
		LIMIT %s`, w.Clause(), limitParam)

	items, err := sqlkit.QueryAllCap(ctx, s.pool, limit+1, sql, scanLogEntry, w.Args()...)
	if err != nil {
		return Page{}, fmt.Errorf("query log entries: %w", err)
	}

	items, hasMore := sqlkit.TrimPage(items, limit)
	// Reverse into chronological order (oldest -> newest) for natural log reading.
	slices.Reverse(items)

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
	limit := sqlkit.ClampLimit(q.Limit, defaultPageLimit, maxPageLimit)

	w := buildQueryWhere(q)
	tsParam := w.AddArg(afterTS.UTC().Truncate(time.Microsecond))
	idParam := w.AddArg(afterID)
	w.And("ts >= " + tsParam)
	w.And(fmt.Sprintf("(ts > %s OR (ts = %s AND id > %s))", tsParam, tsParam, idParam))

	limitParam := w.AddArg(limit)
	sql := fmt.Sprintf(`
		SELECT id, workspace_id::text, ts, source, resource_id::text,
		       coalesce(environment_id::text, ''), scope, level, message, attrs
		FROM log_entries
		%s
		ORDER BY ts ASC, id ASC
		LIMIT %s`, w.Clause(), limitParam)

	items, err := sqlkit.QueryAll(ctx, s.pool, sql, scanLogEntry, w.Args()...)
	if err != nil {
		return nil, fmt.Errorf("query log entries after cursor: %w", err)
	}
	return items, nil
}

// ListInstances returns distinct pod names seen in recent logs for a resource and environment.
func (s *PGStore) ListInstances(ctx context.Context, workspaceID, source, resourceID, environmentID string, since time.Time) ([]string, error) {
	out, err := sqlkit.QueryScalars[string](ctx, s.pool, `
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
	return out, nil
}
