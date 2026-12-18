package stats

import (
	"cmp"
	"context"
	"slices"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// runsSection gets run counts, wait/run percentiles and usage aggregates in one query.
func (s *Service) runsSection(ctx context.Context, workspaceID string, viewer Viewer, filter Filter) (RunsSection, error) {
	scope, args, workspace := runsScope(workspaceID, viewer, filter)
	// Aggregate usage per attempt so retried runs are not undercounted.
	query := `WITH scoped AS (` + scope + `),
	attempts AS (
	    SELECT a.id, a.usage, a.tool, a.started_at, a.finished_at, a.run_id
	    FROM scoped s
	    JOIN run_attempts a ON a.workspace_id = ` + workspace + ` AND a.run_id = s.id
	),
	waits AS (
	    SELECT EXTRACT(EPOCH FROM (min(a.started_at) - s.created_at)) * 1000 AS ms
	    FROM scoped s
	    JOIN run_attempts a ON a.workspace_id = ` + workspace + ` AND a.run_id = s.id
	    WHERE a.started_at IS NOT NULL
	    GROUP BY s.id, s.created_at
	),
	durations AS (
	    SELECT EXTRACT(EPOCH FROM (sum(a.finished_at - a.started_at))) * 1000 AS ms
	    FROM scoped s
	    JOIN run_attempts a ON a.workspace_id = ` + workspace + ` AND a.run_id = s.id
	    WHERE a.started_at IS NOT NULL AND a.finished_at IS NOT NULL
	    GROUP BY s.id
	)
	SELECT
	    (SELECT count(*) FROM scoped),
	    (SELECT count(*) FROM scoped WHERE state = 'succeeded'),
	    (SELECT count(*) FROM scoped WHERE state = 'failed'),
	    (SELECT count(*) FROM scoped WHERE state = 'unknown'),
	    (SELECT count(*) FROM scoped WHERE state IN ('queued', 'leased', 'running')),
	    (SELECT count(*) FROM scoped WHERE state = 'waiting'),
	    (SELECT count(*) FROM scoped WHERE result_outcome = 'no_reply'),
	    (SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY ms) FROM waits),
	    (SELECT count(*) FROM waits),
	    (SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY ms) FROM durations),
	    (SELECT count(*) FROM durations),
	    (SELECT count(*) FROM attempts),
	    (SELECT sum(CASE WHEN jsonb_typeof(usage -> 'input_tokens') = 'number'
	                     THEN (usage ->> 'input_tokens')::numeric END) FROM attempts),
	    (SELECT sum(CASE WHEN jsonb_typeof(usage -> 'output_tokens') = 'number'
	                     THEN (usage ->> 'output_tokens')::numeric END) FROM attempts),
	    (SELECT sum(CASE WHEN jsonb_typeof(usage -> 'cache_read_tokens') = 'number'
	                     THEN (usage ->> 'cache_read_tokens')::numeric END) FROM attempts),
	    (SELECT sum(CASE WHEN jsonb_typeof(usage -> 'cache_creation_tokens') = 'number'
	                     THEN (usage ->> 'cache_creation_tokens')::numeric END) FROM attempts),
	    (SELECT count(*) FROM attempts
	     WHERE usage IS NOT NULL AND coalesce(usage ->> 'completeness', 'missing') <> 'missing'),
	    (SELECT count(*) FROM attempts
	     WHERE usage IS NOT NULL AND coalesce(usage ->> 'completeness', 'missing') <> 'missing'
	       AND jsonb_typeof(usage -> 'input_tokens') <> 'number'),
	    (SELECT count(*) FROM attempts
	     WHERE usage IS NOT NULL AND coalesce(usage ->> 'completeness', 'missing') <> 'missing'
	       AND jsonb_typeof(usage -> 'output_tokens') <> 'number')`

	var (
		section            RunsSection
		waitMS, durationMS *float64
		waitSamples        int
		durationSamples    int
		attempts           int
		inputTokens        *float64
		outputTokens       *float64
		cacheRead          *float64
		cacheCreation      *float64
		usageSamples       int
		inputMissing       int
		outputMissing      int
	)
	err := s.pool.QueryRow(ctx, query, args...).Scan(
		&section.Total, &section.Succeeded, &section.Failed, &section.Unknown,
		&section.InFlight, &section.Waiting, &section.NoReply,
		&waitMS, &waitSamples, &durationMS, &durationSamples,
		&attempts, &inputTokens, &outputTokens, &cacheRead, &cacheCreation,
		&usageSamples, &inputMissing, &outputMissing,
	)
	if err != nil {
		return RunsSection{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	section.Terminal = section.Succeeded + section.Failed + section.Unknown
	section.SuccessRate = successRate(section.Succeeded, section.Terminal)
	section.WaitMS = Percentile{MS: nullableMillis(waitMS), Sample: waitSamples}
	section.RunMS = Percentile{MS: nullableMillis(durationMS), Sample: durationSamples}
	section.Tokens = tokensFromAggregates(attempts, usageSamples, inputTokens, outputTokens,
		cacheRead, cacheCreation, inputMissing, outputMissing)
	section.Completeness = CompletenessComplete
	return section, nil
}

// releasesSection aggregates release outcomes, rollbacks and durations.
func (s *Service) releasesSection(ctx context.Context, workspaceID string, filter Filter,
	restricted bool, appIDs []string) (ReleasesSection, error) {
	scope, args := releasesScope(workspaceID, filter, restricted, appIDs)
	query := `WITH scoped AS (` + scope + `)
	SELECT
	    count(*),
	    count(*) FILTER (WHERE state = 'succeeded'),
	    count(*) FILTER (WHERE state = 'partial'),
	    count(*) FILTER (WHERE state = 'failed'),
	    count(*) FILTER (WHERE state IN ('created', 'deploying')),
	    count(*) FILTER (WHERE intent = 'rollback'),
	    count(*) FILTER (WHERE intent = 'retry_failed'),
	    percentile_cont(0.5) WITHIN GROUP (
	        ORDER BY EXTRACT(EPOCH FROM (finished_at - created_at)) * 1000
	    ) FILTER (WHERE state IN ('succeeded', 'partial', 'failed') AND finished_at IS NOT NULL),
	    count(*) FILTER (WHERE state IN ('succeeded', 'partial', 'failed') AND finished_at IS NOT NULL)
	FROM scoped`
	var (
		section         ReleasesSection
		durationMS      *float64
		durationSamples int
	)
	err := s.pool.QueryRow(ctx, query, args...).Scan(
		&section.Total, &section.Succeeded, &section.Partial, &section.Failed, &section.InFlight,
		&section.Rollbacks, &section.Retries, &durationMS, &durationSamples,
	)
	if err != nil {
		return ReleasesSection{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	section.Terminal = section.Succeeded + section.Partial + section.Failed
	section.SuccessRate = successRate(section.Succeeded, section.Terminal)
	section.DurationMS = Percentile{MS: nullableMillis(durationMS), Sample: durationSamples}
	section.Completeness = CompletenessComplete
	return section, nil
}

// resourcesSection aggregates machine online status, instance health and CPU/memory samples.
func (s *Service) resourcesSection(ctx context.Context, workspaceID string, filter Filter,
	restricted bool, appIDs []string, now time.Time) (Resources, error) {
	resources := Resources{CPUUnit: "cores", MemoryUnit: "bytes"}
	total, online, err := s.machineCounts(ctx, workspaceID, now)
	if err != nil {
		return Resources{}, err
	}
	resources.MachinesTotal, resources.MachinesOnline = total, online

	w, workspace := deploymentTargetsWhere(workspaceID, filter, restricted, appIDs)
	query := `WITH active AS (
	    SELECT dt.app_id, dt.environment_id, dt.cluster_id
	    FROM deployment_targets dt
	    ` + w.Clause() + `
	),
	latest AS (
	    SELECT DISTINCT ON (t.app_id, t.environment_id, t.cluster_id)
	           t.replicas, t.health, t.evidence, t.updated_at
	    FROM release_targets t
	    JOIN active a ON a.app_id = t.app_id AND a.environment_id = t.environment_id
	                 AND a.cluster_id = t.cluster_id
	    WHERE t.workspace_id = ` + workspace + ` AND t.state <> 'exited'
	    ORDER BY t.app_id, t.environment_id, t.cluster_id, t.updated_at DESC
	)
	SELECT count(*),
	       coalesce(sum(coalesce(CASE WHEN jsonb_typeof(evidence -> 'desired_replicas') = 'number'
	                                  THEN (evidence ->> 'desired_replicas')::numeric END, replicas)), 0),
	       coalesce(sum(coalesce(CASE WHEN jsonb_typeof(evidence -> 'ready_replicas') = 'number'
	                                  THEN (evidence ->> 'ready_replicas')::numeric END, 0)), 0),
	       max(updated_at)
	FROM latest`
	var (
		targets    int
		desired    float64
		ready      float64
		observedAt *time.Time
	)
	if err := s.pool.QueryRow(ctx, query, w.Args()...).
		Scan(&targets, &desired, &ready, &observedAt); err != nil {
		return Resources{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	instances := Instances{
		Total:        NewNumber(desired),
		Healthy:      NewNumber(ready),
		Completeness: CompletenessComplete,
	}
	if observedAt != nil {
		utc := observedAt.UTC()
		instances.ObservedAt = &utc
		instances.Stale = now.Sub(utc) > s.opts.InstanceStaleAfter
		if instances.Stale {
			instances.Reason = ReasonStale
			instances.Completeness = CompletenessPartial
		}
	}
	resources.Instances = instances
	usage, err := s.resourceUsage(ctx, workspaceID, filter, restricted, appIDs, now)
	if err != nil {
		return Resources{}, err
	}
	resources.CPUCoresUsed = usage.cpu
	resources.MemoryBytes = usage.memory
	resources.SampleSampledAt = usage.aggregate.SampledAt
	resources.SampleObservedAt = usage.aggregate.ObservedAt
	resources.SampleStale = usage.aggregate.Stale
	resources.SampleReason = usage.aggregate.Reason
	resources.SampleTargetsTotal = usage.aggregate.TargetsTotal
	resources.SampleTargetsSampled = usage.aggregate.TargetsSampled
	resources.Completeness = mergeCompleteness(instances.Completeness, usage.aggregate.Completeness)
	return resources, nil
}

type sampledResources struct {
	cpu, memory NullableNumber
	aggregate   resourceAggregate
}

// resourceUsage reads existing samples, re-samples stale targets and aggregates CPU/memory values.
func (s *Service) resourceUsage(ctx context.Context, workspaceID string, filter Filter,
	restricted bool, appIDs []string, now time.Time) (sampledResources, error) {
	targets, err := s.resourceTargets(ctx, workspaceID, filter, restricted, appIDs)
	if err != nil {
		return sampledResources{}, err
	}
	samples, err := s.latestSamples(ctx, workspaceID, targets, now)
	if err != nil {
		return sampledResources{}, err
	}
	samples, err = s.refreshSamples(ctx, workspaceID, targets, samples, now)
	if err != nil {
		return sampledResources{}, err
	}
	aggregate := aggregateResourceSamples(targets, samples, now, s.opts.ResourceSampleTTL)
	usage := sampledResources{aggregate: aggregate}
	if aggregate.CPUMillicores == nil || aggregate.MemoryBytes == nil {
		reason := aggregate.Reason
		if reason == "" {
			reason = ReasonNotSampled
		}
		usage.cpu, usage.memory = MissingNumber(reason), MissingNumber(reason)
		return usage, nil
	}
	usage.cpu = NewNumber(float64(*aggregate.CPUMillicores) / 1000)
	usage.memory = NewNumber(float64(*aggregate.MemoryBytes))
	return usage, nil
}

// machineCounts returns the workspace's unrevoked and online machine counts.
func (s *Service) machineCounts(ctx context.Context, workspaceID string, now time.Time) (int, int, error) {
	onlineCutoff := now.Add(-s.opts.OfflineAfter)
	var total, online int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE revoked_at IS NULL),
		       count(*) FILTER (WHERE revoked_at IS NULL AND last_seen_at IS NOT NULL
		                        AND last_seen_at >= $2)
		FROM machines WHERE workspace_id = $1 AND kind IN ('user', 'desktop')`, workspaceID, onlineCutoff).Scan(&total, &online)
	if err != nil {
		return 0, 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return total, online, nil
}

// attention collects records needing attention: unsuccessful releases, failed runs, and succeeded retries.
func (s *Service) attention(ctx context.Context, workspaceID string, viewer Viewer, filter Filter,
	restricted bool, appIDs []string) ([]AttentionItem, error) {
	scope, args, _ := runsScope(workspaceID, viewer, filter)
	runQuery := `WITH scoped AS (` + scope + `)
	SELECT id, topic_id, agent_id, state, attempt_count, updated_at
	FROM scoped
	WHERE state = 'failed' OR (state = 'succeeded' AND attempt_count > 1)
	ORDER BY updated_at DESC, id DESC
	LIMIT 5`
	items, err := sqlkit.QueryAllCap(ctx, s.pool, 8, runQuery, func(sc sqlkit.Scanner) (AttentionItem, error) {
		var id, topicID, agentID, state string
		var attemptCount int
		var updatedAt time.Time
		if err := sc.Scan(&id, &topicID, &agentID, &state, &attemptCount, &updatedAt); err != nil {
			return AttentionItem{}, err
		}
		item := AttentionItem{
			ResourceType: "run", ResourceID: id, TopicID: topicID, AgentID: agentID,
			OccurredAt: updatedAt.UTC(),
		}
		if state == "failed" {
			item.Kind, item.Code, item.Severity = "run_failed", "run_failed", "error"
		} else {
			item.Kind, item.Code, item.Severity = "run_retried", "run_retried_succeeded", "info"
			item.AttemptCount = attemptCount
		}
		return item, nil
	}, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	if restricted && len(appIDs) == 0 {
		return items, nil
	}
	relScope, relArgs := releasesScope(workspaceID, filter, restricted, appIDs)
	relQuery := `WITH scoped AS (` + relScope + `)
	SELECT id, app_id, environment_id, state, created_at
	FROM scoped
	WHERE state IN ('partial', 'failed')
	ORDER BY created_at DESC, id DESC
	LIMIT 5`
	relItems, err := sqlkit.QueryAll(ctx, s.pool, relQuery, func(sc sqlkit.Scanner) (AttentionItem, error) {
		var id, appID, environmentID, state string
		var createdAt time.Time
		if err := sc.Scan(&id, &appID, &environmentID, &state, &createdAt); err != nil {
			return AttentionItem{}, err
		}
		severity := "warn"
		if state == "failed" {
			severity = "error"
		}
		return AttentionItem{
			Kind: "release_not_succeeded", Code: "release_" + state, Severity: severity,
			ResourceType: "release", ResourceID: id, AppID: appID,
			EnvironmentID: environmentID, OccurredAt: createdAt.UTC(),
		}, nil
	}, relArgs...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	items = append(items, relItems...)
	sortAttention(items)
	if len(items) > 10 {
		items = items[:10]
	}
	return items, nil
}

// sortAttention sorts attention items newest first, breaking timestamp ties by ResourceID ascending.
func sortAttention(items []AttentionItem) {
	slices.SortFunc(items, func(a, b AttentionItem) int {
		if a.OccurredAt.After(b.OccurredAt) {
			return -1
		}
		if b.OccurredAt.After(a.OccurredAt) {
			return 1
		}
		return cmp.Compare(a.ResourceID, b.ResourceID)
	})
}
