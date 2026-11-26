package stats

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Resource sampling for CPU and memory.
//
// CPU and memory are current values, not historical totals. The control plane
// calls the real read path on demand (cluster metrics.k8s.io) for one sample and
// persists it; stats only read the latest sample:
//
//   - sample present → return real values, units and sample time, summed after
//     app/environment filtering;
//   - no sample → null + stable reason code (not collected / no sample / read
//     failed), never 0;
//   - stale sample, partial targets and missing app access are expressed as
//     stale / partial_sample / no_app_access.
//
// No separate monitoring system or background collector: stats requests that
// need no samples never touch the cluster.

const (
	// sampleRetention is the sample retention limit; collection also prunes to avoid unbounded table growth.
	// Targets with no sample beyond retention are treated as "not collected" (not 0): stats only need the latest sample and freshness.
	sampleRetention = 24 * time.Hour
	// sampleConcurrency caps concurrent collections per refresh so one query does not saturate every target cluster.
	sampleConcurrency = 4
)

// SampleTarget is the target of one resource sample (app × environment × cluster).
type SampleTarget struct {
	WorkspaceID   string
	AppID         string
	EnvironmentID string
	ClusterID     string
	Namespace     string
}

func (t SampleTarget) key() string {
	return t.AppID + "|" + t.EnvironmentID + "|" + t.ClusterID
}

// ResourceSample is the result of one real collection.
// Empty MissingReason means CPUMillicores/MemoryBytes are a real sample; non-empty means no sample,
// in which case the values are meaningless and callers must never treat them as 0.
type ResourceSample struct {
	CPUMillicores int64
	MemoryBytes   int64
	Pods          int
	SampledAt     *time.Time
	MissingReason string
}

// storedSample is one persisted sample. Nil CPU/memory means the row records "no sample".
type storedSample struct {
	ObservedAt    time.Time
	SampledAt     *time.Time
	CPUMillicores *int64
	MemoryBytes   *int64
	Pods          int
	Reason        string
}

func (s storedSample) hasValues() bool {
	return s.CPUMillicores != nil && s.MemoryBytes != nil
}

// resourceTargets returns the active deployment targets visible to this stats query.
// Targets come from deployment_targets and namespaces from environment_clusters (same source as deploys).
func (s *Service) resourceTargets(ctx context.Context, workspaceID string, filter Filter,
	restricted bool, appIDs []string) ([]SampleTarget, error) {
	args := &scopeArgs{}
	conditions := []string{"dt.workspace_id = " + args.add(workspaceID), "dt.state <> 'exited'"}
	if filter.AppID != "" {
		conditions = append(conditions, "dt.app_id = "+args.add(filter.AppID))
	}
	if filter.EnvironmentID != "" {
		conditions = append(conditions, "dt.environment_id = "+args.add(filter.EnvironmentID))
	}
	if filter.ProjectID != "" {
		conditions = append(conditions, "EXISTS (SELECT 1 FROM project_apps pa "+
			"WHERE pa.workspace_id = dt.workspace_id AND pa.project_id = "+args.add(filter.ProjectID)+
			" AND pa.app_id = dt.app_id::text)")
	}
	if restricted {
		conditions = append(conditions, "dt.app_id::text = ANY("+args.add(appIDs)+")")
	}
	query := `SELECT dt.app_id::text, dt.environment_id::text, dt.cluster_id::text, ec.namespace
	          FROM deployment_targets dt
	          JOIN environment_clusters ec
	            ON ec.workspace_id = dt.workspace_id AND ec.environment_id = dt.environment_id
	           AND ec.cluster_id = dt.cluster_id AND ec.state = 'active'
	          WHERE ` + strings.Join(conditions, " AND ") + `
	          ORDER BY dt.app_id, dt.environment_id, dt.cluster_id`
	rows, err := s.pool.Query(ctx, query, args.args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	targets := make([]SampleTarget, 0, 8)
	for rows.Next() {
		target := SampleTarget{WorkspaceID: workspaceID}
		if err := rows.Scan(&target.AppID, &target.EnvironmentID, &target.ClusterID,
			&target.Namespace); err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		targets = append(targets, target)
	}
	if rows.Err() != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return targets, nil
}

// latestSamples reads the latest sample per target; only rows within retention are used.
//
// One indexed row per target via LATERAL + LIMIT 1, costing in proportion to
// target count rather than history size — the sample table can grow without the
// query becoming a full table scan.
func (s *Service) latestSamples(ctx context.Context, workspaceID string,
	targets []SampleTarget, now time.Time) (map[string]storedSample, error) {
	samples := make(map[string]storedSample, len(targets))
	if len(targets) == 0 {
		return samples, nil
	}
	appIDs := make([]string, 0, len(targets))
	environmentIDs := make([]string, 0, len(targets))
	clusterIDs := make([]string, 0, len(targets))
	for _, target := range targets {
		appIDs = append(appIDs, target.AppID)
		environmentIDs = append(environmentIDs, target.EnvironmentID)
		clusterIDs = append(clusterIDs, target.ClusterID)
	}
	rows, err := s.pool.Query(ctx, `
		WITH wanted AS (
		    SELECT * FROM unnest($2::text[], $3::text[], $4::text[])
		        AS t(app_id, environment_id, cluster_id)
		)
		SELECT t.app_id, t.environment_id, t.cluster_id,
		       s.observed_at, s.sampled_at, s.cpu_millicores, s.memory_bytes,
		       coalesce(s.pods, 0), coalesce(s.reason, '')
		FROM wanted t
		LEFT JOIN LATERAL (
		    SELECT rs.observed_at, rs.sampled_at, rs.cpu_millicores, rs.memory_bytes,
		           rs.pods, rs.reason
		    FROM resource_samples rs
		    WHERE rs.workspace_id = $1
		      AND rs.app_id = t.app_id::uuid
		      AND rs.environment_id = t.environment_id::uuid
		      AND rs.cluster_id = t.cluster_id::uuid
		      AND rs.observed_at >= $5
		    ORDER BY rs.observed_at DESC
		    LIMIT 1
		) s ON true`,
		workspaceID, appIDs, environmentIDs, clusterIDs, now.Add(-sampleRetention))
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			appID, environmentID, clusterID string
			observedAt                      *time.Time
			sample                          storedSample
		)
		if err := rows.Scan(&appID, &environmentID, &clusterID, &observedAt,
			&sample.SampledAt, &sample.CPUMillicores, &sample.MemoryBytes,
			&sample.Pods, &sample.Reason); err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if observedAt == nil {
			// No sample within retention for this target; leave the default and do not add to the map.
			continue
		}
		sample.ObservedAt = observedAt.UTC()
		if sample.SampledAt != nil {
			utc := sample.SampledAt.UTC()
			sample.SampledAt = &utc
		}
		key := SampleTarget{AppID: appID, EnvironmentID: environmentID, ClusterID: clusterID}.key()
		samples[key] = sample
	}
	if rows.Err() != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return samples, nil
}

type sampleResult struct {
	target SampleTarget
	sample ResourceSample
	reason string
}

// refreshSamples collects a fresh sample for stale or never-collected targets.
//
// A single query refreshes at most MaxSampleTargets targets (never-collected first,
// then oldest), with a fixed concurrency, all bounded by SampleBudget: prefer
// honestly returning "partial samples" over letting a stats request wait forever.
func (s *Service) refreshSamples(ctx context.Context, workspaceID string, targets []SampleTarget,
	samples map[string]storedSample, now time.Time) (map[string]storedSample, error) {
	if s.opts.SampleResources == nil || len(targets) == 0 {
		return samples, nil
	}
	stale := make([]SampleTarget, 0, len(targets))
	for _, target := range targets {
		sample, ok := samples[target.key()]
		if ok && now.Sub(sample.ObservedAt) <= s.opts.ResourceSampleTTL {
			continue
		}
		stale = append(stale, target)
	}
	if len(stale) == 0 {
		return samples, nil
	}
	sort.SliceStable(stale, func(left, right int) bool {
		leftSample, leftOK := samples[stale[left].key()]
		rightSample, rightOK := samples[stale[right].key()]
		if leftOK != rightOK {
			return !leftOK
		}
		return leftSample.ObservedAt.Before(rightSample.ObservedAt)
	})
	if limit := s.opts.MaxSampleTargets; limit > 0 && len(stale) > limit {
		stale = stale[:limit]
	}
	budgetCtx, cancel := context.WithTimeout(ctx, s.opts.SampleBudget)
	defer cancel()

	workers := sampleConcurrency
	if len(stale) < workers {
		workers = len(stale)
	}
	jobs := make(chan SampleTarget)
	results := make(chan sampleResult, len(stale))
	var wait sync.WaitGroup
	for index := 0; index < workers; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			for target := range jobs {
				results <- s.collectSample(budgetCtx, target)
			}
		}()
	}
	for _, target := range stale {
		select {
		case jobs <- target:
		case <-budgetCtx.Done():
		}
	}
	close(jobs)
	wait.Wait()
	close(results)

	for result := range results {
		record := storedSample{ObservedAt: now, SampledAt: result.sample.SampledAt}
		if result.reason == "" {
			cpu, memory := result.sample.CPUMillicores, result.sample.MemoryBytes
			record.CPUMillicores, record.MemoryBytes = &cpu, &memory
			record.Pods = result.sample.Pods
		} else {
			record.Reason = result.reason
		}
		if err := s.recordSample(ctx, result.target, record); err != nil {
			return samples, err
		}
		samples[result.target.key()] = record
	}
	// Retention cleanup: failure does not affect this result; the next collection retries it.
	_, _ = s.pool.Exec(ctx, `DELETE FROM resource_samples WHERE workspace_id = $1 AND observed_at < $2`,
		workspaceID, now.Add(-sampleRetention))
	return samples, nil
}

// collectSample collects one target's sample; any failure becomes a stable reason code, never faked as success.
func (s *Service) collectSample(ctx context.Context, target SampleTarget) sampleResult {
	callCtx, cancel := context.WithTimeout(ctx, s.opts.SampleTimeout)
	defer cancel()
	sample, err := s.opts.SampleResources(callCtx, target)
	result := sampleResult{target: target, sample: sample}
	switch {
	case err != nil:
		result.reason = ReasonMetricsUnavailable
	case sample.MissingReason != "":
		result.reason = sample.MissingReason
	}
	return result
}

// recordSample persists one collection result. Both sampled and unsampled are recorded so "read failed" and "never collected" differ,
// and failures also count toward the TTL so stats requests do not retry the same unavailable cluster repeatedly.
func (s *Service) recordSample(ctx context.Context, target SampleTarget, record storedSample) error {
	reason := record.Reason
	if record.hasValues() {
		reason = ""
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO resource_samples (workspace_id, app_id, environment_id, cluster_id, namespace,
		    observed_at, sampled_at, cpu_millicores, memory_bytes, pods, reason)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
		target.WorkspaceID, target.AppID, target.EnvironmentID, target.ClusterID, target.Namespace,
		record.ObservedAt.UTC(), record.SampledAt, record.CPUMillicores, record.MemoryBytes,
		record.Pods, reason)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return nil
}

// resourceAggregate is the CPU/memory result aggregated over the visible scope and filters.
type resourceAggregate struct {
	CPUMillicores  *int64
	MemoryBytes    *int64
	SampledAt      *time.Time
	ObservedAt     *time.Time
	Stale          bool
	Reason         string
	TargetsTotal   int
	TargetsSampled int
	Completeness   string
}

// aggregateResourceSamples aggregates samples and distinguishes present/partial/stale/missing/never-collected/read-failed.
func aggregateResourceSamples(targets []SampleTarget, samples map[string]storedSample,
	now time.Time, ttl time.Duration) resourceAggregate {
	aggregate := resourceAggregate{TargetsTotal: len(targets)}
	if len(targets) == 0 {
		// No active deployment targets: nothing to measure, so honestly mark "not collected" without degrading overview completeness.
		aggregate.Reason = ReasonNotSampled
		aggregate.Completeness = CompletenessComplete
		return aggregate
	}
	var (
		freshCPU, staleCPU       int64
		freshMemory, staleMemory int64
		freshCount, staleCount   int
		missing                  int
		failureReason            string
	)
	for _, target := range targets {
		sample, ok := samples[target.key()]
		switch {
		case !ok:
			missing++
		case sample.hasValues() && now.Sub(sample.ObservedAt) <= ttl:
			freshCPU += *sample.CPUMillicores
			freshMemory += *sample.MemoryBytes
			freshCount++
			if sample.SampledAt != nil && (aggregate.SampledAt == nil || sample.SampledAt.After(*aggregate.SampledAt)) {
				aggregate.SampledAt = sample.SampledAt
			}
			if aggregate.ObservedAt == nil || sample.ObservedAt.After(*aggregate.ObservedAt) {
				observed := sample.ObservedAt
				aggregate.ObservedAt = &observed
			}
		case sample.hasValues():
			staleCPU += *sample.CPUMillicores
			staleMemory += *sample.MemoryBytes
			staleCount++
			if sample.SampledAt != nil && (aggregate.SampledAt == nil || sample.SampledAt.After(*aggregate.SampledAt)) {
				aggregate.SampledAt = sample.SampledAt
			}
			if aggregate.ObservedAt == nil || sample.ObservedAt.After(*aggregate.ObservedAt) {
				observed := sample.ObservedAt
				aggregate.ObservedAt = &observed
			}
		default:
			missing++
			if failureReason == "" && sample.Reason != "" {
				failureReason = sample.Reason
			}
		}
	}
	aggregate.TargetsSampled = freshCount
	switch {
	case freshCount == len(targets):
		cpu, memory := freshCPU, freshMemory
		aggregate.CPUMillicores, aggregate.MemoryBytes = &cpu, &memory
		aggregate.Completeness = CompletenessComplete
	case freshCount > 0:
		cpu, memory := freshCPU, freshMemory
		aggregate.CPUMillicores, aggregate.MemoryBytes = &cpu, &memory
		aggregate.Reason = ReasonPartialSample
		aggregate.Completeness = CompletenessPartial
	case staleCount > 0:
		// Only stale samples: report the last real sample values and mark them stale; the UI must not treat them as current.
		cpu, memory := staleCPU, staleMemory
		aggregate.CPUMillicores, aggregate.MemoryBytes = &cpu, &memory
		aggregate.Stale = true
		aggregate.Reason = ReasonStale
		aggregate.Completeness = CompletenessPartial
	case failureReason != "":
		aggregate.Reason = failureReason
		aggregate.Completeness = CompletenessMissing
	default:
		aggregate.Reason = ReasonNotSampled
		aggregate.Completeness = CompletenessMissing
	}
	return aggregate
}
