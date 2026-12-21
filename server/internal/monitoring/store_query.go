package monitoring

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// ListMetrics returns distinct observed metric names within the workspace's retention window.
func (s *PGStore) ListMetrics(ctx context.Context, workspaceID, targetKind, targetID, query string) ([]MetricDescriptor, error) {
	retentionCutoff := s.now().Add(-time.Duration(s.workspaceRetentionDays(ctx, workspaceID)) * 24 * time.Hour)
	w := sqlkit.NewWhere()
	w.AndEq("workspace_id", workspaceID)
	w.And("last_seen_at >= ?", retentionCutoff)
	w.AndEqNonEmpty("target_kind", targetKind)
	w.AndEqNonEmpty("target_id", targetID)
	if query = strings.TrimSpace(query); query != "" {
		p := w.AddArg("%" + query + "%")
		w.And("(metric_name ILIKE " + p + " OR plugin ILIKE " + p + ")")
	}

	return sqlkit.QueryAll(ctx, s.pool, `
		SELECT metric_name,
		       (array_agg(target_kind ORDER BY last_seen_at DESC))[1] AS target_kind,
		       (array_agg(plugin ORDER BY last_seen_at DESC))[1] AS plugin,
		       count(*)::int AS series_count,
		       max(last_seen_at) AS last_seen_at,
		       (array_agg(last_value ORDER BY last_seen_at DESC))[1] AS last_value
		FROM metric_series
		`+w.Clause()+`
		GROUP BY metric_name
		ORDER BY metric_name ASC
		LIMIT 500`, func(r sqlkit.Scanner) (MetricDescriptor, error) {
		var item MetricDescriptor
		if err := r.Scan(&item.MetricName, &item.TargetKind, &item.Plugin, &item.SeriesCount, &item.LastSeenAt, &item.LastValue); err != nil {
			return MetricDescriptor{}, err
		}
		item.LastSeenAt = item.LastSeenAt.UTC()
		return item, nil
	}, w.Args()...)
}

// ListLabels returns observed label keys and values across recent metric series in the workspace.
func (s *PGStore) ListLabels(ctx context.Context, workspaceID, metricName, targetKind, targetID string) ([]LabelFacet, error) {
	retentionCutoff := s.now().Add(-time.Duration(s.workspaceRetentionDays(ctx, workspaceID)) * 24 * time.Hour)
	w := sqlkit.NewWhere()
	w.AndEq("ms.workspace_id", workspaceID)
	w.And("ms.last_seen_at >= ?", retentionCutoff)
	w.AndEqNonEmpty("ms.metric_name", metricName)
	if kinds := normalizeQueryTargetKinds(targetKind, nil); len(kinds) == 1 {
		w.AndEq("ms.target_kind", kinds[0])
	} else if len(kinds) > 1 {
		w.And("ms.target_kind = ANY(?::text[])", kinds)
	}
	w.AndEqNonEmpty("ms.target_id", targetID)

	return sqlkit.QueryAll(ctx, s.pool, `
		SELECT kv.key, array_agg(DISTINCT kv.value ORDER BY kv.value) AS values
		FROM metric_series ms
		CROSS JOIN LATERAL jsonb_each_text(ms.labels) AS kv(key, value)
		`+w.Clause()+`
		  AND kv.key <> ''
		  AND kv.value <> ''
		  AND kv.key NOT LIKE 'podgents\_%' ESCAPE '\'
		GROUP BY kv.key
		ORDER BY kv.key ASC
		LIMIT 60`, func(r sqlkit.Scanner) (LabelFacet, error) {
		var item LabelFacet
		if err := r.Scan(&item.Key, &item.Values); err != nil {
			return LabelFacet{}, err
		}
		if len(item.Values) > 100 {
			item.Values = item.Values[:100]
		}
		return item, nil
	}, w.Args()...)
}

// QueryRange reads bucketed time-series points from PostgreSQL range partitions using date_bin,
// clamping the requested range to the workspace's configured retention_days window.
func (s *PGStore) QueryRange(ctx context.Context, req QueryRequest) (QueryResult, error) {
	req, agg, empty, err := s.prepareQueryRequest(ctx, req, defaultQuerySeries)
	if err != nil {
		return QueryResult{}, err
	}
	if empty {
		return emptyQueryResult(req, agg), nil
	}
	seriesList, seriesIndex, seriesIDs, truncated, err := s.resolveQuerySeries(ctx, req)
	if err != nil {
		return QueryResult{}, err
	}
	result := QueryResult{
		MetricName: req.MetricName, From: req.From.UTC(), To: req.To.UTC(),
		StepSeconds: req.StepSeconds, Aggregation: agg, Series: seriesList, Truncated: truncated,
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

	err = s.scanSamplePoints(ctx, &result, seriesIndex, fmt.Sprintf(`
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
	return result, err
}

// QueryRawRange reads unbucketed raw samples within [From, To] for accurate range aggregations and rate evaluation.
func (s *PGStore) QueryRawRange(ctx context.Context, req QueryRequest) (QueryResult, error) {
	req, agg, empty, err := s.prepareQueryRequest(ctx, req, defaultRawQuerySeries)
	if err != nil {
		return QueryResult{}, err
	}
	if empty {
		return emptyQueryResult(req, agg), nil
	}
	seriesList, seriesIndex, seriesIDs, truncated, err := s.resolveQuerySeries(ctx, req)
	if err != nil {
		return QueryResult{}, err
	}
	result := QueryResult{
		MetricName: req.MetricName, From: req.From.UTC(), To: req.To.UTC(),
		StepSeconds: req.StepSeconds, Aggregation: agg, Series: seriesList, Truncated: truncated,
	}
	if len(seriesIDs) == 0 {
		return result, nil
	}

	err = s.scanSamplePoints(ctx, &result, seriesIndex, `
		SELECT series_id, ts, value
		FROM metric_samples
		WHERE workspace_id = $1
		  AND series_id = ANY($2::bigint[])
		  AND ts >= $3
		  AND ts <= $4
		ORDER BY series_id, ts ASC`,
		req.WorkspaceID, seriesIDs, req.From.UTC(), req.To.UTC())
	return result, err
}

func emptyQueryResult(req QueryRequest, agg string) QueryResult {
	return QueryResult{
		MetricName:  req.MetricName,
		From:        req.From.UTC(),
		To:          req.To.UTC(),
		StepSeconds: req.StepSeconds,
		Aggregation: agg,
		Series:      make([]QuerySeries, 0),
	}
}

func (s *PGStore) scanSamplePoints(ctx context.Context, result *QueryResult, seriesIndex map[int64]int, query string, args ...any) error {
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var sid int64
		var ts time.Time
		var val float64
		if err := rows.Scan(&sid, &ts, &val); err != nil {
			return err
		}
		if idx, ok := seriesIndex[sid]; ok {
			result.Series[idx].Points = append(result.Series[idx].Points, QueryPoint{
				Timestamp: ts.UTC().UnixMilli(),
				Value:     val,
			})
		}
	}
	return rows.Err()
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
	req.Limit = sqlkit.ClampLimit(req.Limit, defaultLimit, maxQuerySeriesHard)
	agg := normalizeAggregation(req.Aggregation)
	if req.To.Before(retentionCutoff) {
		return req, agg, true, nil
	}
	return req, agg, false, nil
}

func (s *PGStore) resolveQuerySeries(ctx context.Context, req QueryRequest) ([]QuerySeries, map[int64]int, []int64, bool, error) {
	w := sqlkit.NewWhere()
	w.AndEq("workspace_id", req.WorkspaceID)
	w.AndEq("metric_name", req.MetricName)
	w.And("last_seen_at >= ?", req.From.UTC())
	w.And("first_seen_at <= ?", req.To.UTC())

	if targetKinds := normalizeQueryTargetKinds(req.TargetKind, req.TargetKinds); len(targetKinds) == 1 {
		w.AndEq("target_kind", targetKinds[0])
	} else if len(targetKinds) > 1 {
		w.And("target_kind = ANY(?::text[])", targetKinds)
	}
	if targetIDs := mergeUniqueStrings(req.TargetID, req.TargetIDs, 100); len(targetIDs) == 1 {
		w.AndEq("target_id", targetIDs[0])
	} else if len(targetIDs) > 1 {
		w.And("target_id = ANY(?::text[])", targetIDs)
	}
	if clusterIDs := mergeUniqueStrings("", req.ClusterIDs, 100); len(clusterIDs) > 0 {
		p := w.AddArg(clusterIDs)
		// Match cluster metrics, cluster-labeled app/container metrics, and machines registered to those clusters.
		w.And(fmt.Sprintf(
			"((target_kind = 'cluster' AND target_id = ANY(%s::text[])) OR labels->>'cluster_id' = ANY(%s::text[]) OR (target_kind = 'machine' AND target_id IN (SELECT machine_id::text FROM cluster_nodes WHERE workspace_id = $1 AND cluster_id::text = ANY(%s::text[]) AND machine_id IS NOT NULL AND state <> 'removed')))",
			p, p, p,
		))
	}
	if req.Plugin != "" {
		w.AndEq("plugin", req.Plugin)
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
				w.And("labels->>? = ?", k, vals[0])
			} else if len(vals) > 1 {
				w.And("labels->>? = ANY(?::text[])", k, vals)
			}
		}
	}

	limit := req.Limit
	if limit <= 0 {
		limit = defaultQuerySeries
	}
	allSeries, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT id, metric_name, target_kind, target_id, plugin, labels, last_value
		FROM metric_series
		`+w.Clause()+`
		ORDER BY last_seen_at DESC
		LIMIT `+fmt.Sprintf("%d", limit+1), func(r sqlkit.Scanner) (QuerySeries, error) {
		var item QuerySeries
		var rawLabels []byte
		if err := r.Scan(&item.SeriesID, &item.MetricName, &item.TargetKind, &item.TargetID, &item.Plugin, &rawLabels, &item.Latest); err != nil {
			return QuerySeries{}, err
		}
		item.Labels = sqlkit.UnmarshalJSONOr(rawLabels, map[string]string{})
		item.Points = make([]QueryPoint, 0)
		return item, nil
	}, w.Args()...)
	if err != nil {
		return nil, nil, nil, false, err
	}

	seriesList, truncated := sqlkit.TrimPage(allSeries, limit)
	seriesIndex := make(map[int64]int, len(seriesList))
	seriesIDs := make([]int64, len(seriesList))
	for i, item := range seriesList {
		seriesIndex[item.SeriesID] = i
		seriesIDs[i] = item.SeriesID
	}
	return seriesList, seriesIndex, seriesIDs, truncated, nil
}
