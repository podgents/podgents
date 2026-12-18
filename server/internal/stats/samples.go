package stats

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	// sampleRetention limits persisted sample history; targets without samples within retention are treated as unsampled.
	sampleRetention = 24 * time.Hour
	// sampleConcurrency caps concurrent metrics fetches per refresh.
	sampleConcurrency = 4
)

// SampleTarget is the target of one resource sample (app x environment x cluster).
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
// Empty MissingReason means CPUMillicores/MemoryBytes are valid; non-empty means no sample.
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
func (s *Service) resourceTargets(ctx context.Context, workspaceID string, filter Filter,
	restricted bool, appIDs []string) ([]SampleTarget, error) {
	w, _ := deploymentTargetsWhere(workspaceID, filter, restricted, appIDs)
	query := `SELECT dt.app_id::text, dt.environment_id::text, dt.cluster_id::text, ec.namespace
	          FROM deployment_targets dt
	          JOIN environment_clusters ec
	            ON ec.workspace_id = dt.workspace_id AND ec.environment_id = dt.environment_id
	           AND ec.cluster_id = dt.cluster_id AND ec.state = 'active'
	          ` + w.Clause() + `
	          ORDER BY dt.app_id, dt.environment_id, dt.cluster_id`
	targets, err := sqlkit.QueryAllCap(ctx, s.pool, 8, query, func(sc sqlkit.Scanner) (SampleTarget, error) {
		target := SampleTarget{WorkspaceID: workspaceID}
		err := sc.Scan(&target.AppID, &target.EnvironmentID, &target.ClusterID, &target.Namespace)
		return target, err
	}, w.Args()...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return targets, nil
}

// latestSamples reads the latest sample per target within retention via LATERAL + LIMIT 1.
func (s *Service) latestSamples(ctx context.Context, workspaceID string,
	targets []SampleTarget, now time.Time) (map[string]storedSample, error) {
	samples := make(map[string]storedSample, len(targets))
	if len(targets) == 0 {
		return samples, nil
	}
	appIDs := make([]string, len(targets))
	environmentIDs := make([]string, len(targets))
	clusterIDs := make([]string, len(targets))
	for i, target := range targets {
		appIDs[i] = target.AppID
		environmentIDs[i] = target.EnvironmentID
		clusterIDs[i] = target.ClusterID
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

// refreshSamples collects fresh samples for stale or never-collected targets and persists them in a single batch.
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
	slices.SortStableFunc(stale, func(left, right SampleTarget) int {
		leftSample, leftOK := samples[left.key()]
		rightSample, rightOK := samples[right.key()]
		if leftOK != rightOK {
			if !leftOK {
				return -1
			}
			return 1
		}
		if leftSample.ObservedAt.Before(rightSample.ObservedAt) {
			return -1
		}
		if rightSample.ObservedAt.Before(leftSample.ObservedAt) {
			return 1
		}
		return 0
	})
	if limit := s.opts.MaxSampleTargets; limit > 0 && len(stale) > limit {
		stale = stale[:limit]
	}
	budgetCtx, cancel := context.WithTimeout(ctx, s.opts.SampleBudget)
	defer cancel()

	workers := min(sampleConcurrency, len(stale))
	jobs := make(chan SampleTarget)
	results := make(chan sampleResult, len(stale))
	var wait sync.WaitGroup
	for range workers {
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

	type pendingRecord struct {
		target SampleTarget
		record storedSample
	}
	pending := make([]pendingRecord, 0, len(stale))
	var batch pgx.Batch
	for result := range results {
		record := storedSample{ObservedAt: now, SampledAt: result.sample.SampledAt}
		if result.reason == "" {
			cpu, memory := result.sample.CPUMillicores, result.sample.MemoryBytes
			record.CPUMillicores, record.MemoryBytes = &cpu, &memory
			record.Pods = result.sample.Pods
		} else {
			record.Reason = result.reason
		}
		reason := record.Reason
		if record.hasValues() {
			reason = ""
		}
		batch.Queue(`
			INSERT INTO resource_samples (workspace_id, app_id, environment_id, cluster_id, namespace,
			    observed_at, sampled_at, cpu_millicores, memory_bytes, pods, reason)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			result.target.WorkspaceID, result.target.AppID, result.target.EnvironmentID,
			result.target.ClusterID, result.target.Namespace,
			record.ObservedAt.UTC(), record.SampledAt, record.CPUMillicores, record.MemoryBytes,
			record.Pods, reason)
		pending = append(pending, pendingRecord{target: result.target, record: record})
	}
	if err := sqlkit.ExecBatch(ctx, s.pool, &batch); err != nil {
		return samples, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	for _, item := range pending {
		samples[item.target.key()] = item.record
	}
	// Prune expired samples; failure does not affect this response.
	_, _ = s.pool.Exec(ctx, `DELETE FROM resource_samples WHERE workspace_id = $1 AND observed_at < $2`,
		workspaceID, now.Add(-sampleRetention))
	return samples, nil
}

// collectSample collects one target's sample and maps errors to a stable reason code.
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

func (a *resourceAggregate) trackTimes(sample storedSample) {
	if sample.SampledAt != nil && (a.SampledAt == nil || sample.SampledAt.After(*a.SampledAt)) {
		a.SampledAt = sample.SampledAt
	}
	if a.ObservedAt == nil || sample.ObservedAt.After(*a.ObservedAt) {
		observed := sample.ObservedAt
		a.ObservedAt = &observed
	}
}

// aggregateResourceSamples aggregates samples and distinguishes present, partial, stale, and missing states.
func aggregateResourceSamples(targets []SampleTarget, samples map[string]storedSample,
	now time.Time, ttl time.Duration) resourceAggregate {
	aggregate := resourceAggregate{TargetsTotal: len(targets)}
	if len(targets) == 0 {
		aggregate.Reason = ReasonNotSampled
		aggregate.Completeness = CompletenessComplete
		return aggregate
	}
	var (
		freshCPU, staleCPU       int64
		freshMemory, staleMemory int64
		freshCount, staleCount   int
		failureReason            string
	)
	for _, target := range targets {
		sample, ok := samples[target.key()]
		switch {
		case !ok:
			continue
		case sample.hasValues() && now.Sub(sample.ObservedAt) <= ttl:
			freshCPU += *sample.CPUMillicores
			freshMemory += *sample.MemoryBytes
			freshCount++
			aggregate.trackTimes(sample)
		case sample.hasValues():
			staleCPU += *sample.CPUMillicores
			staleMemory += *sample.MemoryBytes
			staleCount++
			aggregate.trackTimes(sample)
		default:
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
