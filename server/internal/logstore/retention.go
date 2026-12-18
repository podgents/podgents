package logstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

var partitionNamePattern = regexp.MustCompile(`^log_entries_(\d{8})$`)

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
	ddl := fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS %s PARTITION OF log_entries FOR VALUES FROM ('%s') TO ('%s')",
		pgx.Identifier{name}.Sanitize(),
		start.Format(time.RFC3339),
		end.Format(time.RFC3339),
	)
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		// Serialize partition DDL across multiple control-plane replicas.
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(781029384710294)"); err != nil {
			return fmt.Errorf("acquire partition lock %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, ddl); err != nil {
			return fmt.Errorf("create log partition %s: %w", name, err)
		}
		return nil
	})
	if err != nil {
		return err
	}

	s.partMu.Lock()
	s.knownParts[name] = true
	s.partMu.Unlock()
	return nil
}

// WorkspaceRetentionDays returns the effective log retention days for a workspace.
func (s *PGStore) WorkspaceRetentionDays(ctx context.Context, workspaceID string) int {
	if strings.TrimSpace(workspaceID) == "" {
		return DefaultRetentionDays
	}
	raw, err := sqlkit.QueryScalar[[]byte](ctx, s.pool, `SELECT settings FROM workspaces WHERE id = $1`, workspaceID)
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

// PurgeExpired drops daily partitions older than the maximum active workspace retention
// and removes expired rows for workspaces configured with a shorter retention window.
func (s *PGStore) PurgeExpired(ctx context.Context, now time.Time) error {
	workspaceRetention, err := sqlkit.QueryMap(ctx, s.pool,
		`SELECT id::text, settings FROM workspaces WHERE deleted_at IS NULL`,
		func(sc sqlkit.Scanner) (string, int, error) {
			var wsID string
			var settings []byte
			if err := sc.Scan(&wsID, &settings); err != nil {
				return "", 0, err
			}
			return wsID, parseRetentionDays(settings), nil
		})
	if err != nil {
		return fmt.Errorf("load workspace retention settings: %w", err)
	}

	maxDays := DefaultRetentionDays
	for _, days := range workspaceRetention {
		if days > maxDays {
			maxDays = days
		}
	}

	cutoffDay := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -maxDays)
	partNames, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT c.relname
		FROM pg_inherits i
		JOIN pg_class p ON p.oid = i.inhparent
		JOIN pg_class c ON c.oid = i.inhrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema() AND p.relname = 'log_entries'`)
	if err != nil {
		return fmt.Errorf("list log partitions: %w", err)
	}

	var toDrop []string
	for _, name := range partNames {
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

	// Batch-prune workspaces with shorter retention than the global maximum.
	var pruneWSIDs []string
	var pruneCutoffs []time.Time
	for wsID, days := range workspaceRetention {
		if days >= maxDays {
			continue
		}
		pruneWSIDs = append(pruneWSIDs, wsID)
		pruneCutoffs = append(pruneCutoffs, now.UTC().AddDate(0, 0, -days))
	}
	if len(pruneWSIDs) > 0 {
		if _, err := s.pool.Exec(ctx, `
			DELETE FROM log_entries e
			USING unnest($1::uuid[], $2::timestamptz[]) AS c(ws_id, cutoff)
			WHERE e.workspace_id = c.ws_id AND e.ts < c.cutoff`, pruneWSIDs, pruneCutoffs); err != nil {
			if !errors.Is(err, context.Canceled) {
				s.logger.Warn("logstore_workspace_prune_failed", "error", err)
			}
		}
		if _, err := s.pool.Exec(ctx, `
			DELETE FROM log_collector_cursors cur
			USING unnest($1::uuid[], $2::timestamptz[]) AS c(ws_id, cutoff)
			WHERE cur.workspace_id = c.ws_id AND cur.updated_at < c.cutoff`, pruneWSIDs, pruneCutoffs); err != nil {
			if !errors.Is(err, context.Canceled) {
				s.logger.Warn("logstore_workspace_cursor_prune_failed", "error", err)
			}
		}
	}
	return nil
}
