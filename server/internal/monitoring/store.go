package monitoring

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	DefaultRetentionDays       = 15
	MinRetentionDays           = 1
	MaxRetentionDays           = 90
	maxFutureSkew              = 10 * time.Minute
	metricPartitionLockKey     = int64(781029384710394)
	defaultQuerySeries         = 100
	maxQuerySeriesHard         = 5000
	defaultRawQuerySeries      = 2000
	maxSamplesPerIngestRequest = 20000
)

// IngestSample represents a single time-series point pushed by a daemon or control-plane collector.
type IngestSample struct {
	MetricName string            `json:"metric_name"`
	TargetKind string            `json:"target_kind,omitempty"`
	TargetID   string            `json:"target_id,omitempty"`
	Plugin     string            `json:"plugin,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
	Timestamp  time.Time         `json:"ts"`
	Value      float64           `json:"value"`
}

// MetricDescriptor summarizes an observed metric name in a workspace.
type MetricDescriptor struct {
	MetricName  string    `json:"metric_name"`
	TargetKind  string    `json:"target_kind"`
	Plugin      string    `json:"plugin"`
	SeriesCount int       `json:"series_count"`
	LastSeenAt  time.Time `json:"last_seen_at"`
	LastValue   float64   `json:"last_value"`
}

// LabelFacet summarizes observed values for a metric label key in a workspace.
type LabelFacet struct {
	Key    string   `json:"key"`
	Values []string `json:"values"`
}

// QueryRequest defines parameters for a range time-series query.
type QueryRequest struct {
	WorkspaceID string
	MetricName  string
	TargetKind  string
	TargetKinds []string
	TargetID    string
	TargetIDs   []string
	ClusterIDs  []string
	Plugin      string
	Labels      map[string]string
	LabelIn     map[string][]string
	From        time.Time
	To          time.Time
	StepSeconds int
	Aggregation string // avg, max, min, sum, last
	Limit       int
}

// QueryPoint is a single [unix_ms, value] sample point.
type QueryPoint struct {
	Timestamp int64   `json:"ts"`
	Value     float64 `json:"value"`
}

// QuerySeries is one labeled time series in a range query response.
type QuerySeries struct {
	SeriesID   int64             `json:"series_id"`
	MetricName string            `json:"metric_name"`
	TargetKind string            `json:"target_kind"`
	TargetID   string            `json:"target_id"`
	Plugin     string            `json:"plugin"`
	Labels     map[string]string `json:"labels"`
	Latest     float64           `json:"latest"`
	Points     []QueryPoint      `json:"points"`
}

// QueryResult is the response of a range query.
type QueryResult struct {
	MetricName  string        `json:"metric_name"`
	From        time.Time     `json:"from"`
	To          time.Time     `json:"to"`
	StepSeconds int           `json:"step_seconds"`
	Aggregation string        `json:"aggregation"`
	Series      []QuerySeries `json:"series"`
	Truncated   bool          `json:"truncated,omitempty"`
}

// TargetSnapshot summarizes live telemetry coverage for one machine, cluster, or app.
type TargetSnapshot struct {
	TargetKind    string     `json:"target_kind"`
	TargetID      string     `json:"target_id"`
	Name          string     `json:"name"`
	Status        string     `json:"status"`
	SeriesCount   int        `json:"series_count"`
	LastSeenAt    *time.Time `json:"last_seen_at,omitempty"`
	CPUPercent    *float64   `json:"cpu_percent,omitempty"`
	MemPercent    *float64   `json:"mem_percent,omitempty"`
	CPUMillicores *float64   `json:"cpu_millicores,omitempty"`
	MemoryBytes   *float64   `json:"memory_bytes,omitempty"`
	ConfigCount   int        `json:"config_count"`
}

// OverviewResult summarizes workspace monitoring coverage and default collector health.
type OverviewResult struct {
	ActiveMachines int              `json:"active_machines"`
	ActiveClusters int              `json:"active_clusters"`
	ActiveApps     int              `json:"active_apps"`
	TotalConfigs   int              `json:"total_configs"`
	EnabledConfigs int              `json:"enabled_configs"`
	TotalSeries    int              `json:"total_series"`
	ActiveSeries   int              `json:"active_series"`
	Defaults       Settings         `json:"defaults"`
	Targets        []TargetSnapshot `json:"targets"`
}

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
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin metric partition tx %s: %w", name, err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", metricPartitionLockKey); err != nil {
		return fmt.Errorf("lock metric partition %s: %w", name, err)
	}
	if _, err := tx.Exec(ctx, ddl); err != nil {
		return fmt.Errorf("create metric partition %s: %w", name, err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit metric partition %s: %w", name, err)
	}

	s.partMu.Lock()
	s.knownParts[name] = true
	s.partMu.Unlock()
	return nil
}

// PurgeExpired drops daily sample partitions older than the maximum active workspace retention window
// and removes expired rows for workspaces with shorter retention windows.
func (s *PGStore) PurgeExpired(ctx context.Context, now time.Time) error {
	wsRows, err := s.pool.Query(ctx, `
		SELECT w.id::text, coalesce(ms.retention_days, $1)
		FROM workspaces w
		LEFT JOIN monitoring_settings ms ON ms.workspace_id = w.id
		WHERE w.deleted_at IS NULL`, DefaultRetentionDays)
	if err != nil {
		return fmt.Errorf("load workspace monitoring retention: %w", err)
	}
	defer wsRows.Close()

	wsRetention := make(map[string]int)
	maxRetention := 0
	for wsRows.Next() {
		var wsID string
		var days int
		if err := wsRows.Scan(&wsID, &days); err != nil {
			return err
		}
		if days < MinRetentionDays {
			days = MinRetentionDays
		}
		if days > MaxRetentionDays {
			days = MaxRetentionDays
		}
		wsRetention[wsID] = days
		if days > maxRetention {
			maxRetention = days
		}
	}
	if err := wsRows.Err(); err != nil {
		return err
	}
	if maxRetention < MinRetentionDays {
		maxRetention = DefaultRetentionDays
	}
	cutoffDay := now.UTC().Truncate(24*time.Hour).AddDate(0, 0, -maxRetention)

	rows, err := s.pool.Query(ctx, `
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
	defer rows.Close()

	var dropNames []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		suffix := strings.TrimPrefix(name, "metric_samples_")
		if len(suffix) != 8 {
			continue
		}
		day, err := time.Parse("20060102", suffix)
		if err != nil {
			continue
		}
		if day.Before(cutoffDay) {
			dropNames = append(dropNames, name)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, name := range dropNames {
		if _, err := s.pool.Exec(ctx, "DROP TABLE IF EXISTS "+pgx.Identifier{name}.Sanitize()); err != nil {
			s.logger.Warn("monitoring_drop_partition_failed", "partition", name, "error", err)
			continue
		}
		s.partMu.Lock()
		delete(s.knownParts, name)
		s.partMu.Unlock()
	}
	_, _ = s.pool.Exec(ctx, `DELETE FROM metric_series WHERE last_seen_at < $1`, cutoffDay)

	// Enforce shorter per-workspace retention windows inside shared daily partitions.
	for wsID, days := range wsRetention {
		if days >= maxRetention {
			continue
		}
		wsCutoff := now.UTC().Add(-time.Duration(days) * 24 * time.Hour)
		_, _ = s.pool.Exec(ctx, `DELETE FROM metric_samples WHERE workspace_id = $1 AND ts < $2`, wsID, wsCutoff)
		_, _ = s.pool.Exec(ctx, `DELETE FROM metric_series WHERE workspace_id = $1 AND last_seen_at < $2`, wsID, wsCutoff)
	}
	return nil
}

// workspaceRetentionDays returns the effective retention window for a workspace.
func (s *PGStore) workspaceRetentionDays(ctx context.Context, workspaceID string) int {
	var days int
	if err := s.pool.QueryRow(ctx, `SELECT retention_days FROM monitoring_settings WHERE workspace_id = $1`, workspaceID).Scan(&days); err != nil {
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

	rows, err := s.pool.Query(ctx, `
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
		RETURNING fingerprint, id`,
		workspaceID, fingerprints, metricNames, targetKinds, targetIDs, plugins, bytesToStrings(labelsArr), firstSeens, lastSeens, lastValues)
	if err != nil {
		return 0, fmt.Errorf("upsert metric series: %w", err)
	}
	defer rows.Close()

	fpToID := make(map[string]int64, len(seriesMap))
	for rows.Next() {
		var fp string
		var id int64
		if err := rows.Scan(&fp, &id); err != nil {
			return 0, err
		}
		fpToID[fp] = id
	}
	if err := rows.Err(); err != nil {
		return 0, err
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

// ListMetrics returns distinct observed metric names within the workspace's retention window.
func (s *PGStore) ListMetrics(ctx context.Context, workspaceID, targetKind, targetID, query string) ([]MetricDescriptor, error) {
	retentionCutoff := s.now().Add(-time.Duration(s.workspaceRetentionDays(ctx, workspaceID)) * 24 * time.Hour)
	args := []any{workspaceID, retentionCutoff}
	conds := []string{"workspace_id = $1", "last_seen_at >= $2"}
	if targetKind = strings.TrimSpace(targetKind); targetKind != "" {
		args = append(args, targetKind)
		conds = append(conds, fmt.Sprintf("target_kind = $%d", len(args)))
	}
	if targetID = strings.TrimSpace(targetID); targetID != "" {
		args = append(args, targetID)
		conds = append(conds, fmt.Sprintf("target_id = $%d", len(args)))
	}
	if query = strings.TrimSpace(query); query != "" {
		args = append(args, "%"+query+"%")
		conds = append(conds, fmt.Sprintf("(metric_name ILIKE $%d OR plugin ILIKE $%d)", len(args), len(args)))
	}

	sql := `
		SELECT metric_name,
		       (array_agg(target_kind ORDER BY last_seen_at DESC))[1] AS target_kind,
		       (array_agg(plugin ORDER BY last_seen_at DESC))[1] AS plugin,
		       count(*)::int AS series_count,
		       max(last_seen_at) AS last_seen_at,
		       (array_agg(last_value ORDER BY last_seen_at DESC))[1] AS last_value
		FROM metric_series
		WHERE ` + strings.Join(conds, " AND ") + `
		GROUP BY metric_name
		ORDER BY metric_name ASC
		LIMIT 500`

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]MetricDescriptor, 0)
	for rows.Next() {
		var item MetricDescriptor
		if err := rows.Scan(&item.MetricName, &item.TargetKind, &item.Plugin, &item.SeriesCount, &item.LastSeenAt, &item.LastValue); err != nil {
			return nil, err
		}
		item.LastSeenAt = item.LastSeenAt.UTC()
		out = append(out, item)
	}
	return out, rows.Err()
}

// ListLabels returns observed label keys and values across recent metric series in the workspace.
func (s *PGStore) ListLabels(ctx context.Context, workspaceID, metricName, targetKind, targetID string) ([]LabelFacet, error) {
	retentionCutoff := s.now().Add(-time.Duration(s.workspaceRetentionDays(ctx, workspaceID)) * 24 * time.Hour)
	args := []any{workspaceID, retentionCutoff}
	conds := []string{"ms.workspace_id = $1", "ms.last_seen_at >= $2"}
	if metricName = strings.TrimSpace(metricName); metricName != "" {
		args = append(args, metricName)
		conds = append(conds, fmt.Sprintf("ms.metric_name = $%d", len(args)))
	}
	if kinds := normalizeQueryTargetKinds(targetKind, nil); len(kinds) == 1 {
		args = append(args, kinds[0])
		conds = append(conds, fmt.Sprintf("ms.target_kind = $%d", len(args)))
	} else if len(kinds) > 1 {
		args = append(args, kinds)
		conds = append(conds, fmt.Sprintf("ms.target_kind = ANY($%d::text[])", len(args)))
	}
	if targetID = strings.TrimSpace(targetID); targetID != "" {
		args = append(args, targetID)
		conds = append(conds, fmt.Sprintf("ms.target_id = $%d", len(args)))
	}

	sql := `
		SELECT kv.key, array_agg(DISTINCT kv.value ORDER BY kv.value) AS values
		FROM metric_series ms
		CROSS JOIN LATERAL jsonb_each_text(ms.labels) AS kv(key, value)
		WHERE ` + strings.Join(conds, " AND ") + `
		  AND kv.key <> ''
		  AND kv.value <> ''
		  AND kv.key NOT LIKE 'podgents\_%' ESCAPE '\'
		GROUP BY kv.key
		ORDER BY kv.key ASC
		LIMIT 60`

	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]LabelFacet, 0)
	for rows.Next() {
		var item LabelFacet
		if err := rows.Scan(&item.Key, &item.Values); err != nil {
			return nil, err
		}
		if len(item.Values) > 100 {
			item.Values = item.Values[:100]
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// QueryRange reads bucketed time-series points from PostgreSQL range partitions using date_bin,
// clamping the requested range to the workspace's configured retention_days window.
func (s *PGStore) QueryRange(ctx context.Context, req QueryRequest) (QueryResult, error) {
	req, agg, empty, err := s.prepareQueryRequest(ctx, req, defaultQuerySeries)
	if err != nil {
		return QueryResult{}, err
	}
	if empty {
		return QueryResult{
			MetricName:  req.MetricName,
			From:        req.From.UTC(),
			To:          req.To.UTC(),
			StepSeconds: req.StepSeconds,
			Aggregation: agg,
			Series:      make([]QuerySeries, 0),
		}, nil
	}

	seriesList, seriesIndex, seriesIDs, truncated, err := s.resolveQuerySeries(ctx, req)
	if err != nil {
		return QueryResult{}, err
	}

	result := QueryResult{
		MetricName:  req.MetricName,
		From:        req.From.UTC(),
		To:          req.To.UTC(),
		StepSeconds: req.StepSeconds,
		Aggregation: agg,
		Series:      seriesList,
		Truncated:   truncated,
	}
	if len(seriesIDs) == 0 {
		return result, nil
	}

	aggExpr := "avg(value)"
	switch agg {
	case "max":
		aggExpr = "max(value)"
	case "min":
		aggExpr = "min(value)"
	case "sum":
		aggExpr = "sum(value)"
	case "last":
		aggExpr = "(array_agg(value ORDER BY ts DESC))[1]"
	}

	sampleRows, err := s.pool.Query(ctx, fmt.Sprintf(`
		SELECT series_id,
		       date_bin(make_interval(secs => $5), ts, timestamptz '1970-01-01 00:00:00+00') AS bucket,
		       %s AS val
		FROM metric_samples
		WHERE workspace_id = $1
		  AND series_id = ANY($2::bigint[])
		  AND ts >= $3
		  AND ts <= $4
		GROUP BY series_id, bucket
		ORDER BY series_id, bucket ASC`, aggExpr),
		req.WorkspaceID, seriesIDs, req.From.UTC(), req.To.UTC(), req.StepSeconds)
	if err != nil {
		return QueryResult{}, err
	}
	defer sampleRows.Close()

	for sampleRows.Next() {
		var sid int64
		var bucket time.Time
		var val float64
		if err := sampleRows.Scan(&sid, &bucket, &val); err != nil {
			return QueryResult{}, err
		}
		if idx, ok := seriesIndex[sid]; ok {
			result.Series[idx].Points = append(result.Series[idx].Points, QueryPoint{
				Timestamp: bucket.UTC().UnixMilli(),
				Value:     val,
			})
		}
	}
	return result, sampleRows.Err()
}

// QueryRawRange reads unbucketed raw samples within [From, To] for accurate range aggregations and rate evaluation.
func (s *PGStore) QueryRawRange(ctx context.Context, req QueryRequest) (QueryResult, error) {
	req, agg, empty, err := s.prepareQueryRequest(ctx, req, defaultRawQuerySeries)
	if err != nil {
		return QueryResult{}, err
	}
	if empty {
		return QueryResult{
			MetricName:  req.MetricName,
			From:        req.From.UTC(),
			To:          req.To.UTC(),
			StepSeconds: req.StepSeconds,
			Aggregation: agg,
			Series:      make([]QuerySeries, 0),
		}, nil
	}

	seriesList, seriesIndex, seriesIDs, truncated, err := s.resolveQuerySeries(ctx, req)
	if err != nil {
		return QueryResult{}, err
	}

	result := QueryResult{
		MetricName:  req.MetricName,
		From:        req.From.UTC(),
		To:          req.To.UTC(),
		StepSeconds: req.StepSeconds,
		Aggregation: agg,
		Series:      seriesList,
		Truncated:   truncated,
	}
	if len(seriesIDs) == 0 {
		return result, nil
	}

	sampleRows, err := s.pool.Query(ctx, `
		SELECT series_id, ts, value
		FROM metric_samples
		WHERE workspace_id = $1
		  AND series_id = ANY($2::bigint[])
		  AND ts >= $3
		  AND ts <= $4
		ORDER BY series_id, ts ASC`,
		req.WorkspaceID, seriesIDs, req.From.UTC(), req.To.UTC())
	if err != nil {
		return QueryResult{}, err
	}
	defer sampleRows.Close()

	for sampleRows.Next() {
		var sid int64
		var ts time.Time
		var val float64
		if err := sampleRows.Scan(&sid, &ts, &val); err != nil {
			return QueryResult{}, err
		}
		if idx, ok := seriesIndex[sid]; ok {
			result.Series[idx].Points = append(result.Series[idx].Points, QueryPoint{
				Timestamp: ts.UTC().UnixMilli(),
				Value:     val,
			})
		}
	}
	return result, sampleRows.Err()
}

func (s *PGStore) prepareQueryRequest(ctx context.Context, req QueryRequest, defaultLimit int) (QueryRequest, string, bool, error) {
	now := s.now()
	if req.To.IsZero() {
		req.To = now
	}
	if req.From.IsZero() {
		req.From = req.To.Add(-1 * time.Hour)
	}
	if req.From.After(req.To) {
		req.From, req.To = req.To, req.From
	}
	retentionCutoff := now.Add(-time.Duration(s.workspaceRetentionDays(ctx, req.WorkspaceID)) * 24 * time.Hour)
	if req.From.Before(retentionCutoff) {
		req.From = retentionCutoff
	}
	if req.StepSeconds <= 0 {
		req.StepSeconds = autoStepSeconds(req.To.Sub(req.From))
	}
	if req.Limit <= 0 {
		req.Limit = defaultLimit
	}
	if req.Limit > maxQuerySeriesHard {
		req.Limit = maxQuerySeriesHard
	}
	agg := normalizeAggregation(req.Aggregation)
	if req.To.Before(retentionCutoff) {
		return req, agg, true, nil
	}
	return req, agg, false, nil
}

func (s *PGStore) resolveQuerySeries(ctx context.Context, req QueryRequest) ([]QuerySeries, map[int64]int, []int64, bool, error) {
	args := []any{req.WorkspaceID, req.MetricName, req.From.UTC(), req.To.UTC()}
	conds := []string{
		"workspace_id = $1",
		"metric_name = $2",
		"last_seen_at >= $3",
		"first_seen_at <= $4",
	}
	if targetKinds := normalizeQueryTargetKinds(req.TargetKind, req.TargetKinds); len(targetKinds) == 1 {
		args = append(args, targetKinds[0])
		conds = append(conds, fmt.Sprintf("target_kind = $%d", len(args)))
	} else if len(targetKinds) > 1 {
		args = append(args, targetKinds)
		conds = append(conds, fmt.Sprintf("target_kind = ANY($%d::text[])", len(args)))
	}
	if targetIDs := mergeUniqueStrings(req.TargetID, req.TargetIDs, 100); len(targetIDs) == 1 {
		args = append(args, targetIDs[0])
		conds = append(conds, fmt.Sprintf("target_id = $%d", len(args)))
	} else if len(targetIDs) > 1 {
		args = append(args, targetIDs)
		conds = append(conds, fmt.Sprintf("target_id = ANY($%d::text[])", len(args)))
	}
	if clusterIDs := mergeUniqueStrings("", req.ClusterIDs, 100); len(clusterIDs) > 0 {
		args = append(args, clusterIDs)
		p := len(args)
		// Match cluster metrics, cluster-labeled app/container metrics, and machines registered to those clusters.
		conds = append(conds, fmt.Sprintf(
			"((target_kind = 'cluster' AND target_id = ANY($%d::text[])) OR labels->>'cluster_id' = ANY($%d::text[]) OR (target_kind = 'machine' AND target_id IN (SELECT machine_id::text FROM cluster_nodes WHERE workspace_id = $1 AND cluster_id::text = ANY($%d::text[]) AND machine_id IS NOT NULL AND state <> 'removed')))",
			p, p, p,
		))
	}
	if req.Plugin != "" {
		args = append(args, req.Plugin)
		conds = append(conds, fmt.Sprintf("plugin = $%d", len(args)))
	}
	if labelIn := mergeLabelFilters(req.Labels, req.LabelIn); len(labelIn) > 0 {
		keys := make([]string, 0, len(labelIn))
		for k := range labelIn {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			vals := labelIn[k]
			if len(vals) == 1 {
				args = append(args, k, vals[0])
				conds = append(conds, fmt.Sprintf("labels->>$%d = $%d", len(args)-1, len(args)))
			} else if len(vals) > 1 {
				args = append(args, k, vals)
				conds = append(conds, fmt.Sprintf("labels->>$%d = ANY($%d::text[])", len(args)-1, len(args)))
			}
		}
	}

	limit := req.Limit
	if limit <= 0 {
		limit = defaultQuerySeries
	}
	seriesRows, err := s.pool.Query(ctx, `
		SELECT id, metric_name, target_kind, target_id, plugin, labels, last_value
		FROM metric_series
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY last_seen_at DESC
		LIMIT `+fmt.Sprintf("%d", limit+1), args...)
	if err != nil {
		return nil, nil, nil, false, err
	}
	defer seriesRows.Close()

	seriesList := make([]QuerySeries, 0)
	seriesIndex := map[int64]int{}
	seriesIDs := make([]int64, 0)
	truncated := false
	for seriesRows.Next() {
		if len(seriesList) >= limit {
			truncated = true
			continue
		}
		var item QuerySeries
		var rawLabels []byte
		if err := seriesRows.Scan(&item.SeriesID, &item.MetricName, &item.TargetKind, &item.TargetID, &item.Plugin, &rawLabels, &item.Latest); err != nil {
			return nil, nil, nil, false, err
		}
		item.Labels = map[string]string{}
		_ = json.Unmarshal(rawLabels, &item.Labels)
		item.Points = make([]QueryPoint, 0)
		seriesIndex[item.SeriesID] = len(seriesList)
		seriesList = append(seriesList, item)
		seriesIDs = append(seriesIDs, item.SeriesID)
	}
	if err := seriesRows.Err(); err != nil {
		return nil, nil, nil, false, err
	}
	return seriesList, seriesIndex, seriesIDs, truncated, nil
}

// volatileDisplayLabels are display-only labels excluded from series fingerprints
// so renaming an app, cluster, environment, or workspace does not split the time series.
var volatileDisplayLabels = map[string]bool{
	"app_name":         true,
	"cluster_name":     true,
	"environment_name": true,
	"workspace_name":   true,
}

func seriesFingerprint(name, targetKind, targetID, plugin string, labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		if volatileDisplayLabels[k] {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s", name, targetKind, targetID, plugin)
	for _, k := range keys {
		_, _ = fmt.Fprintf(h, "\x00%s=%s", k, labels[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func normalizeTargetKind(kind string, labels map[string]string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "" && labels != nil {
		k = strings.ToLower(strings.TrimSpace(labels["podgents_target_kind"]))
	}
	switch k {
	case "machine", "cluster", "environment", "app", "system", "container", "custom":
		return k
	default:
		return "machine"
	}
}

func firstLabel(labels map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(labels[k]); v != "" {
			return v
		}
	}
	return ""
}

func sanitizeLabels(labels map[string]string) map[string]string {
	out := make(map[string]string, len(labels))
	for k, v := range labels {
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" || k == "__name__" || v == "" {
			continue
		}
		k = truncateRunes(k, 128)
		v = truncateRunes(v, 512)
		out[k] = v
	}
	return out
}

// truncateRunes truncates s to at most maxRunes valid UTF-8 runes.
func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

func autoStepSeconds(span time.Duration) int {
	switch {
	case span <= 30*time.Minute:
		return 15
	case span <= 2*time.Hour:
		return 30
	case span <= 6*time.Hour:
		return 60
	case span <= 24*time.Hour:
		return 300
	case span <= 72*time.Hour:
		return 900
	default:
		return 1800
	}
}

func normalizeAggregation(agg string) string {
	switch strings.ToLower(strings.TrimSpace(agg)) {
	case "max", "min", "sum", "last":
		return strings.ToLower(strings.TrimSpace(agg))
	default:
		return "avg"
	}
}

func bytesToStrings(items [][]byte) []string {
	out := make([]string, len(items))
	for i, b := range items {
		out[i] = string(b)
	}
	return out
}

func normalizeQueryTargetKinds(single string, many []string) []string {
	raw := mergeUniqueStrings(single, many, 16)
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw)+1)
	out := make([]string, 0, len(raw)+1)
	add := func(kind string) {
		k := strings.ToLower(strings.TrimSpace(kind))
		if k == "" || k == "all" || seen[k] {
			return
		}
		seen[k] = true
		out = append(out, k)
	}
	for _, item := range raw {
		k := strings.ToLower(strings.TrimSpace(item))
		add(k)
		// Container metrics from Kubernetes are stored under target_kind='app'.
		if k == "container" {
			add("app")
		}
	}
	return out
}

func mergeUniqueStrings(single string, many []string, limit int) []string {
	seen := make(map[string]bool, len(many)+1)
	out := make([]string, 0, len(many)+1)
	appendItem := func(val string) {
		trimmed := strings.TrimSpace(val)
		if trimmed == "" || seen[trimmed] {
			return
		}
		if limit > 0 && len(out) >= limit {
			return
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	if single != "" {
		for _, part := range strings.Split(single, ",") {
			appendItem(part)
		}
	}
	for _, item := range many {
		for _, part := range strings.Split(item, ",") {
			appendItem(part)
		}
	}
	return out
}

func mergeLabelFilters(exact map[string]string, multi map[string][]string) map[string][]string {
	if len(exact) == 0 && len(multi) == 0 {
		return nil
	}
	out := make(map[string][]string, len(exact)+len(multi))
	for k, vals := range multi {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		cleaned := mergeUniqueStrings("", vals, 50)
		if len(cleaned) > 0 {
			out[key] = cleaned
		}
	}
	for k, v := range exact {
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		if key == "" || val == "" {
			continue
		}
		out[key] = mergeUniqueStrings(val, out[key], 50)
	}
	return out
}
