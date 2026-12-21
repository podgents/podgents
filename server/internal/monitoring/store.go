package monitoring

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// PGStore persists time-series metrics in PostgreSQL daily range partitions.
type PGStore struct {
	pool   *pgxpool.Pool
	logger *slog.Logger
	now    func() time.Time

	partMu     sync.Mutex
	knownParts map[string]bool
}

// NewPGStore constructs a PostgreSQL time-series store.
func NewPGStore(pool *pgxpool.Pool, logger *slog.Logger) *PGStore {
	if logger == nil {
		logger = slog.Default()
	}
	return &PGStore{
		pool:       pool,
		logger:     logger,
		now:        func() time.Time { return time.Now().UTC() },
		knownParts: map[string]bool{},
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
	name := "metric_samples_" + start.Format("20060102")

	s.partMu.Lock()
	if s.knownParts[name] {
		s.partMu.Unlock()
		return nil
	}
	s.partMu.Unlock()

	end := start.AddDate(0, 0, 1)
	ddl := fmt.Sprintf(
		"CREATE TABLE IF NOT EXISTS %s PARTITION OF metric_samples FOR VALUES FROM ('%s') TO ('%s')",
		pgx.Identifier{name}.Sanitize(),
		start.Format(time.RFC3339),
		end.Format(time.RFC3339),
	)
	if err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", metricPartitionLockKey); err != nil {
			return fmt.Errorf("lock metric partition %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, ddl); err != nil {
			return fmt.Errorf("create metric partition %s: %w", name, err)
		}
		return nil
	}); err != nil {
		return err
	}

	s.partMu.Lock()
	s.knownParts[name] = true
	s.partMu.Unlock()
	return nil
}

// PurgeExpired drops daily sample partitions older than the maximum active workspace retention window
// and removes expired rows for workspaces with shorter retention windows.
func (s *PGStore) PurgeExpired(ctx context.Context, now time.Time) error {
	wsRetention, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT w.id::text, coalesce(ms.retention_days, $1)
		FROM workspaces w
		LEFT JOIN monitoring_settings ms ON ms.workspace_id = w.id
		WHERE w.deleted_at IS NULL`, func(r sqlkit.Scanner) (string, int, error) {
		var wsID string
		var days int
		if err := r.Scan(&wsID, &days); err != nil {
			return "", 0, err
		}
		return wsID, clampRetentionDays(days), nil
	}, DefaultRetentionDays)
	if err != nil {
		return fmt.Errorf("load workspace monitoring retention: %w", err)
	}

	maxRetention := 0
	for _, days := range wsRetention {
		if days > maxRetention {
			maxRetention = days
		}
	}
	if maxRetention < MinRetentionDays {
		maxRetention = DefaultRetentionDays
	}
	cutoffDay := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -maxRetention)

	partNames, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT c.relname
		FROM pg_inherits i
		JOIN pg_class parent ON parent.oid = i.inhparent
		JOIN pg_class c ON c.oid = i.inhrelid
		JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = current_schema()
		  AND parent.relnamespace = n.oid
		  AND parent.relname = 'metric_samples'`)
	if err != nil {
		return err
	}

	for _, name := range partNames {
		suffix := strings.TrimPrefix(name, "metric_samples_")
		if len(suffix) != 8 {
			continue
		}
		day, parseErr := time.Parse("20060102", suffix)
		if parseErr != nil || !day.Before(cutoffDay) {
			continue
		}
		if _, err := s.pool.Exec(ctx, "DROP TABLE IF EXISTS "+pgx.Identifier{name}.Sanitize()); err != nil {
			s.logger.Warn("monitoring_drop_partition_failed", "partition", name, "error", err)
			continue
		}
		s.partMu.Lock()
		delete(s.knownParts, name)
		s.partMu.Unlock()
	}
	_, _ = s.pool.Exec(ctx, `DELETE FROM metric_series WHERE last_seen_at < $1`, cutoffDay)

	// Batch per-workspace retention cleanup across all shorter-window workspaces in two queries.
	var shortWS []string
	var shortCutoffs []time.Time
	for wsID, days := range wsRetention {
		if days >= maxRetention {
			continue
		}
		shortWS = append(shortWS, wsID)
		shortCutoffs = append(shortCutoffs, now.UTC().Add(-time.Duration(days)*24*time.Hour))
	}
	if len(shortWS) > 0 {
		_, _ = s.pool.Exec(ctx, `
			DELETE FROM metric_samples ms
			USING unnest($1::text[]::uuid[], $2::timestamptz[]) AS u(ws_id, cutoff)
			WHERE ms.workspace_id = u.ws_id AND ms.ts < u.cutoff`, shortWS, shortCutoffs)
		_, _ = s.pool.Exec(ctx, `
			DELETE FROM metric_series ms
			USING unnest($1::text[]::uuid[], $2::timestamptz[]) AS u(ws_id, cutoff)
			WHERE ms.workspace_id = u.ws_id AND ms.last_seen_at < u.cutoff`, shortWS, shortCutoffs)
	}
	return nil
}

func clampRetentionDays(days int) int {
	if days < MinRetentionDays {
		return MinRetentionDays
	}
	if days > MaxRetentionDays {
		return MaxRetentionDays
	}
	return days
}

// workspaceRetentionDays returns the effective retention window for a workspace.
func (s *PGStore) workspaceRetentionDays(ctx context.Context, workspaceID string) int {
	days, err := sqlkit.QueryScalar[int](ctx, s.pool,
		`SELECT retention_days FROM monitoring_settings WHERE workspace_id = $1`, workspaceID)
	if err != nil {
		return DefaultRetentionDays
	}
	return clampRetentionDays(days)
}

// Ingest resolves series fingerprints, upserts series metadata, and inserts samples into partitioned storage.
func (s *PGStore) Ingest(ctx context.Context, workspaceID string, samples []IngestSample) (int, error) {
	if len(samples) == 0 {
		return 0, nil
	}
	if len(samples) > maxSamplesPerIngestRequest {
		samples = samples[:maxSamplesPerIngestRequest]
	}

	now := s.now()
	minAllowedTS := now.Add(-time.Duration(MaxRetentionDays) * 24 * time.Hour)
	maxAllowedTS := now.Add(maxFutureSkew)
	type seriesMeta struct {
		fingerprint string
		metricName  string
		targetKind  string
		targetID    string
		plugin      string
		labelsJSON  []byte
		firstTS     time.Time
		lastTS      time.Time
		lastVal     float64
	}
	type pendingPoint struct {
		fingerprint string
		ts          time.Time
		value       float64
	}

	seriesMap := make(map[string]*seriesMeta, len(samples))
	points := make([]pendingPoint, 0, len(samples))
	days := map[string]time.Time{}

	for _, sample := range samples {
		name := strings.TrimSpace(sample.MetricName)
		if name == "" || math.IsNaN(sample.Value) || math.IsInf(sample.Value, 0) {
			continue
		}
		ts := sample.Timestamp.UTC()
		if ts.IsZero() {
			ts = now
		}
		if ts.Before(minAllowedTS) || ts.After(maxAllowedTS) {
			continue
		}
		targetKind := normalizeTargetKind(sample.TargetKind, sample.Labels)
		targetID := strings.TrimSpace(sample.TargetID)
		if targetID == "" {
			targetID = firstLabel(sample.Labels, "podgents_target_id", "podgents_host_id", "app_id", "cluster_id", "machine_id")
		}
		plugin := strings.TrimSpace(sample.Plugin)
		if plugin == "" {
			plugin = strings.TrimPrefix(sample.Labels["podgents_collector"], "categraf.")
		}
		labels := sanitizeLabels(sample.Labels)
		fp := seriesFingerprint(name, targetKind, targetID, plugin, labels)
		meta, exists := seriesMap[fp]
		if !exists {
			rawLabels, _ := json.Marshal(labels)
			meta = &seriesMeta{
				fingerprint: fp,
				metricName:  name,
				targetKind:  targetKind,
				targetID:    targetID,
				plugin:      plugin,
				labelsJSON:  rawLabels,
				firstTS:     ts,
				lastTS:      ts,
				lastVal:     sample.Value,
			}
			seriesMap[fp] = meta
		} else {
			if ts.Before(meta.firstTS) {
				meta.firstTS = ts
			}
			if !ts.Before(meta.lastTS) {
				rawLabels, _ := json.Marshal(labels)
				meta.labelsJSON = rawLabels
				meta.lastTS = ts
				meta.lastVal = sample.Value
			}
		}
		points = append(points, pendingPoint{fingerprint: fp, ts: ts, value: sample.Value})
		dayKey := ts.Format("20060102")
		if _, ok := days[dayKey]; !ok {
			days[dayKey] = ts
		}
	}

	if len(points) == 0 {
		return 0, nil
	}

	for _, day := range days {
		if err := s.ensureDayPartition(ctx, day); err != nil {
			return 0, err
		}
	}

	fingerprints := make([]string, 0, len(seriesMap))
	metricNames := make([]string, 0, len(seriesMap))
	targetKinds := make([]string, 0, len(seriesMap))
	targetIDs := make([]string, 0, len(seriesMap))
	plugins := make([]string, 0, len(seriesMap))
	labelsArr := make([][]byte, 0, len(seriesMap))
	firstSeens := make([]time.Time, 0, len(seriesMap))
	lastSeens := make([]time.Time, 0, len(seriesMap))
	lastValues := make([]float64, 0, len(seriesMap))

	for _, meta := range seriesMap {
		fingerprints = append(fingerprints, meta.fingerprint)
		metricNames = append(metricNames, meta.metricName)
		targetKinds = append(targetKinds, meta.targetKind)
		targetIDs = append(targetIDs, meta.targetID)
		plugins = append(plugins, meta.plugin)
		labelsArr = append(labelsArr, meta.labelsJSON)
		firstSeens = append(firstSeens, meta.firstTS)
		lastSeens = append(lastSeens, meta.lastTS)
		lastValues = append(lastValues, meta.lastVal)
	}

	fpToID, err := sqlkit.QueryMap(ctx, s.pool, `
		INSERT INTO metric_series (workspace_id, fingerprint, metric_name, target_kind, target_id, plugin, labels, first_seen_at, last_seen_at, last_value)
		SELECT $1, u.fp, u.name, u.tk, u.tid, u.plg, u.lbl::jsonb, u.first_seen, u.last_seen, u.val
		FROM unnest($2::text[], $3::text[], $4::text[], $5::text[], $6::text[], $7::text[], $8::timestamptz[], $9::timestamptz[], $10::double precision[])
		     AS u(fp, name, tk, tid, plg, lbl, first_seen, last_seen, val)
		ON CONFLICT (workspace_id, fingerprint)
		DO UPDATE SET
			first_seen_at = LEAST(metric_series.first_seen_at, EXCLUDED.first_seen_at),
			last_seen_at  = GREATEST(metric_series.last_seen_at, EXCLUDED.last_seen_at),
			last_value    = CASE WHEN EXCLUDED.last_seen_at >= metric_series.last_seen_at THEN EXCLUDED.last_value ELSE metric_series.last_value END,
			labels        = CASE WHEN EXCLUDED.last_seen_at >= metric_series.last_seen_at THEN EXCLUDED.labels ELSE metric_series.labels END
		RETURNING fingerprint, id`, func(r sqlkit.Scanner) (string, int64, error) {
		var fp string
		var id int64
		err := r.Scan(&fp, &id)
		return fp, id, err
	}, workspaceID, fingerprints, metricNames, targetKinds, targetIDs, plugins, bytesToStrings(labelsArr), firstSeens, lastSeens, lastValues)
	if err != nil {
		return 0, fmt.Errorf("upsert metric series: %w", err)
	}

	// Deduplicate points on (series_id, ts) within the same batch before bulk insert.
	type pointKey struct {
		seriesID int64
		tsNano   int64
	}
	dedup := make(map[pointKey]pendingPoint, len(points))
	for _, pt := range points {
		id, ok := fpToID[pt.fingerprint]
		if !ok {
			continue
		}
		dedup[pointKey{seriesID: id, tsNano: pt.ts.UnixNano()}] = pt
	}

	tsArr := make([]time.Time, 0, len(dedup))
	seriesIDArr := make([]int64, 0, len(dedup))
	valArr := make([]float64, 0, len(dedup))
	for k, pt := range dedup {
		tsArr = append(tsArr, pt.ts)
		seriesIDArr = append(seriesIDArr, k.seriesID)
		valArr = append(valArr, pt.value)
	}

	if _, err := s.pool.Exec(ctx, `
		INSERT INTO metric_samples (ts, workspace_id, series_id, value)
		SELECT u.ts, $1, u.sid, u.val
		FROM unnest($2::timestamptz[], $3::bigint[], $4::double precision[]) AS u(ts, sid, val)
		ON CONFLICT (ts, series_id) DO UPDATE SET value = EXCLUDED.value`,
		workspaceID, tsArr, seriesIDArr, valArr); err != nil {
		return 0, fmt.Errorf("insert metric samples: %w", err)
	}
	return len(tsArr), nil
}
