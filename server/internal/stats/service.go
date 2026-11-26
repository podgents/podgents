package stats

import (
	"context"
	"encoding/base64"
	"fmt"
	"strings"
	"time"
	_ "time/tzdata" // Self-hosted images may lack the system timezone database; embedding tzdata keeps the tz parameter resolvable.

	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Options holds the runtime parameters of the stats service.
type Options struct {
	// OfflineAfter matches the machine module: no contact for longer than this marks offline.
	OfflineAfter time.Duration
	// InstanceStaleAfter is the validity period of instance health evidence; older is marked stale.
	InstanceStaleAfter time.Duration
	// ResourceSampleTTL is the validity period of CPU/memory samples; expired samples are stale and re-sampled on the next run.
	ResourceSampleTTL time.Duration
	// SampleTimeout is the per-target sampling timeout; SampleBudget is the overall budget for one full refresh.
	SampleTimeout time.Duration
	SampleBudget  time.Duration
	// MaxSampleTargets caps targets sampled per refresh (the rest keep existing samples and are reported as partial).
	MaxSampleTargets int
	// SampleResources takes one real resource sample from the cluster metrics read path.
	// nil means no cluster access: only persisted samples are read, the cluster is not contacted.
	SampleResources func(ctx context.Context, target SampleTarget) (ResourceSample, error)
	// Now lets tests inject time.
	Now func() time.Time
}

// Service aggregates stats. It only reads existing business tables and writes no stats facts.
type Service struct {
	pool *pgxpool.Pool
	opts Options
}

// New constructs the stats service.
func New(pool *pgxpool.Pool, opts Options) *Service {
	if opts.OfflineAfter <= 0 {
		opts.OfflineAfter = 90 * time.Second
	}
	if opts.InstanceStaleAfter <= 0 {
		opts.InstanceStaleAfter = 15 * time.Minute
	}
	if opts.ResourceSampleTTL <= 0 {
		opts.ResourceSampleTTL = 60 * time.Second
	}
	if opts.SampleTimeout <= 0 {
		opts.SampleTimeout = 3 * time.Second
	}
	if opts.SampleBudget <= 0 {
		opts.SampleBudget = 5 * time.Second
	}
	if opts.MaxSampleTargets <= 0 {
		opts.MaxSampleTargets = 12
	}
	if opts.Now == nil {
		opts.Now = func() time.Time { return time.Now().UTC() }
	}
	return &Service{pool: pool, opts: opts}
}

func (s *Service) now() time.Time { return s.opts.Now().UTC() }

// scopeArgs generates placeholders incrementally to avoid manual numbering errors.
type scopeArgs struct {
	args []any
}

func (a *scopeArgs) add(value any) string {
	a.args = append(a.args, value)
	return fmt.Sprintf("$%d", len(a.args))
}

// runsScope returns the common subquery for run stats, including visible-topic filtering.
//
// Visibility matches topic.CanViewTopic: workspace members see public topics; private
// topics are visible only to non-removed user participants. The same SQL condition avoids
// leaking the existence of private topics via fetch-then-check.
func runsScope(workspaceID string, viewer Viewer, filter Filter) (string, []any, string) {
	args := &scopeArgs{}
	workspace := args.add(workspaceID)
	from := args.add(filter.From)
	to := args.add(filter.To)
	user := args.add(viewer.UserID)

	conditions := []string{
		"r.workspace_id = " + workspace,
		"r.created_at >= " + from,
		"r.created_at < " + to,
		"t.deleted_at IS NULL",
		"(t.visibility = 'public' OR EXISTS (" +
			"SELECT 1 FROM topic_participants p " +
			"WHERE p.workspace_id = t.workspace_id AND p.topic_id = t.id " +
			"AND p.participant_kind = 'user' AND p.participant_id = " + user +
			" AND p.removed_at IS NULL))",
	}
	if filter.ProjectID != "" {
		conditions = append(conditions, "t.project_id = "+args.add(filter.ProjectID))
	}
	if filter.TopicID != "" {
		conditions = append(conditions, "r.topic_id = "+args.add(filter.TopicID))
	}
	if filter.AgentID != "" {
		conditions = append(conditions, "r.agent_id = "+args.add(filter.AgentID))
	}
	if filter.Tool != "" {
		conditions = append(conditions, "EXISTS (SELECT 1 FROM run_attempts fa "+
			"WHERE fa.workspace_id = r.workspace_id AND fa.run_id = r.id AND fa.tool = "+args.add(filter.Tool)+")")
	}

	query := `SELECT r.id, r.topic_id, r.agent_id, r.state, r.result_outcome, r.attempt_count,
	                 r.created_at, r.updated_at, r.usage, t.project_id, t.title
	          FROM runs r
	          JOIN topics t ON t.workspace_id = r.workspace_id AND t.id = r.topic_id
	          WHERE ` + strings.Join(conditions, " AND ")
	return query, args.args, workspace
}

// releasesScope returns the common subquery for release stats, including app authorization filtering.
// restricted=false means all apps are visible by role; empty appIDs with restricted=true is short-circuited by the caller.
func releasesScope(workspaceID string, filter Filter, restricted bool, appIDs []string) (string, []any) {
	args := &scopeArgs{}
	workspace := args.add(workspaceID)
	from := args.add(filter.From)
	to := args.add(filter.To)

	conditions := []string{
		"rel.workspace_id = " + workspace,
		"rel.created_at >= " + from,
		"rel.created_at < " + to,
	}
	if filter.AppID != "" {
		conditions = append(conditions, "rel.app_id = "+args.add(filter.AppID))
	}
	if filter.EnvironmentID != "" {
		conditions = append(conditions, "rel.environment_id = "+args.add(filter.EnvironmentID))
	}
	if filter.ProjectID != "" {
		// project_apps.app_id is text (for historical reasons); compare as string without assuming matching types.
		conditions = append(conditions, "EXISTS (SELECT 1 FROM project_apps pa "+
			"WHERE pa.workspace_id = rel.workspace_id AND pa.project_id = "+args.add(filter.ProjectID)+
			" AND pa.app_id = rel.app_id::text)")
	}
	if restricted {
		conditions = append(conditions, "rel.app_id::text = ANY("+args.add(appIDs)+")")
	}
	query := `SELECT rel.id, rel.app_id, rel.environment_id, rel.intent, rel.state,
	                 coalesce(rel.rollback_of_release_id::text, '') AS rollback_of_release_id,
	                 coalesce(rel.retry_of_release_id::text, '') AS retry_of_release_id,
	                 rel.actor_kind, rel.created_at, rel.finished_at
	          FROM releases rel
	          WHERE ` + strings.Join(conditions, " AND ")
	return query, args.args
}

// deliveryScope computes the visible app scope.
func deliveryScope(viewer Viewer) (string, bool, []string) {
	if viewer.AllApps {
		return ScopeAllApps, false, nil
	}
	if len(viewer.AppIDs) == 0 {
		return ScopeNoAppAccess, true, nil
	}
	return ScopeAuthorizedApps, true, viewer.AppIDs
}

// DefaultTimezone returns the user's personal timezone, falling back to UTC when unset or unparsable.
// This keeps bucketing and display without an explicit tz aligned with user preference instead of silently using the server timezone.
func (s *Service) DefaultTimezone(ctx context.Context, userID string) *time.Location {
	var name string
	if userID == "" {
		return time.UTC
	}
	err := s.pool.QueryRow(ctx, `SELECT timezone FROM users WHERE id = $1`, userID).Scan(&name)
	if err != nil {
		return time.UTC
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return time.UTC
	}
	return loc
}

// Overview returns the stats overview.
func (s *Service) Overview(ctx context.Context, workspaceID string, viewer Viewer, filter Filter) (Overview, error) {
	if err := validateWindow(filter); err != nil {
		return Overview{}, err
	}
	now := s.now()
	dScope, restricted, appIDs := deliveryScope(viewer)

	overview := Overview{
		GeneratedAt: now,
		Range:       Range{From: filter.From.UTC(), To: filter.To.UTC()},
		Filters:     filterView(filter),
		Scope:       Scope{Runs: ScopeRunsMemberVisible, Delivery: dScope},
	}
	runs, err := s.runsSection(ctx, workspaceID, viewer, filter)
	if err != nil {
		return Overview{}, err
	}
	overview.Runs = runs

	if dScope == ScopeNoAppAccess {
		overview.Releases = ReleasesSection{
			SuccessRate:  MissingNumber(ReasonNoAppAccess),
			DurationMS:   Percentile{MS: MissingNumber(ReasonNoAppAccess)},
			Completeness: CompletenessMissing,
		}
		// Machine counts are not app-scoped, so real values are still returned; only app-related instance and sample values are denied.
		total, online, machineErr := s.machineCounts(ctx, workspaceID, now)
		if machineErr != nil {
			return Overview{}, machineErr
		}
		missing := MissingNumber(ReasonNoAppAccess)
		overview.Resources = Resources{
			MachinesTotal:  total,
			MachinesOnline: online,
			CPUCoresUsed:   missing,
			MemoryBytes:    missing,
			CPUUnit:        "cores",
			MemoryUnit:     "bytes",
			SampleReason:   ReasonNoAppAccess,
			Instances: Instances{
				Total:        missing,
				Healthy:      missing,
				Completeness: CompletenessMissing,
				Reason:       ReasonNoAppAccess,
			},
			Completeness: CompletenessMissing,
		}
	} else {
		releases, err := s.releasesSection(ctx, workspaceID, filter, restricted, appIDs)
		if err != nil {
			return Overview{}, err
		}
		overview.Releases = releases
		resources, err := s.resourcesSection(ctx, workspaceID, filter, restricted, appIDs, now)
		if err != nil {
			return Overview{}, err
		}
		overview.Resources = resources
	}

	attention, err := s.attention(ctx, workspaceID, viewer, filter, restricted, appIDs)
	if err != nil {
		return Overview{}, err
	}
	overview.Attention = attention

	// Compare with the previous equal-length window: the fixed length keeps both windows' absolute boundaries independent of language/timezone.
	previousFrom := filter.From.Add(-filter.To.Sub(filter.From))
	previousFilter := filter
	previousFilter.From, previousFilter.To = previousFrom, filter.From
	previousRuns, err := s.runsSection(ctx, workspaceID, viewer, previousFilter)
	if err != nil {
		return Overview{}, err
	}
	comparison := &Comparison{
		Range:            Range{From: previousFrom.UTC(), To: filter.From.UTC()},
		RunsTotal:        previousRuns.Total,
		RunsTotalPercent: growthRate(overview.Runs.Total, previousRuns.Total),
		SuccessRate:      previousRuns.SuccessRate,
	}
	if dScope == ScopeNoAppAccess {
		comparison.ReleasesTotal = MissingNumber(ReasonNoAppAccess)
		comparison.ReleasesTotalPercent = MissingNumber(ReasonNoAppAccess)
	} else {
		previousReleases, err := s.releasesSection(ctx, workspaceID, previousFilter, restricted, appIDs)
		if err != nil {
			return Overview{}, err
		}
		comparison.ReleasesTotal = NewNumber(float64(previousReleases.Total))
		comparison.ReleasesTotalPercent = growthRate(overview.Releases.Total, previousReleases.Total)
	}
	overview.Previous = comparison
	overview.Completeness = mergeCompleteness(overview.Runs.Completeness, overview.Runs.Tokens.Completeness,
		overview.Releases.Completeness, overview.Resources.Completeness)
	return overview, nil
}

// runsSection gets run counts, wait/run percentiles and usage aggregates in one query.
func (s *Service) runsSection(ctx context.Context, workspaceID string, viewer Viewer, filter Filter) (RunsSection, error) {
	scope, args, workspace := runsScope(workspaceID, viewer, filter)
	// Usage is aggregated per actual attempt: every retry consumes tokens while runs.usage keeps only the last,
	// so summing it would undercount. Data comes from run_attempts and is not double-counted elsewhere.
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
	// Counts come from database facts and are exact; usage completeness is expressed by tokens.completeness.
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
//
// Machine counts are not app-scoped; instance health comes from persisted evidence; CPU/memory
// comes from real cluster metrics API samples. Missing, stale, partial and denied are
// reported distinctly and never filled with 0.
func (s *Service) resourcesSection(ctx context.Context, workspaceID string, filter Filter,
	restricted bool, appIDs []string, now time.Time) (Resources, error) {
	resources := Resources{CPUUnit: "cores", MemoryUnit: "bytes"}
	total, online, err := s.machineCounts(ctx, workspaceID, now)
	if err != nil {
		return Resources{}, err
	}
	resources.MachinesTotal, resources.MachinesOnline = total, online

	args := &scopeArgs{}
	workspace := args.add(workspaceID)
	conditions := []string{"dt.workspace_id = " + workspace, "dt.state <> 'exited'"}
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
	query := `WITH active AS (
	    SELECT dt.app_id, dt.environment_id, dt.cluster_id
	    FROM deployment_targets dt
	    WHERE ` + strings.Join(conditions, " AND ") + `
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
	if err := s.pool.QueryRow(ctx, query, args.args...).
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

// sampledResources holds the CPU/memory aggregate and ready-to-render values.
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

// machineCounts returns the workspace's unrevoked and online machine counts. Machines are not
// app-scoped, so real counts are returned even without app authorization and never treated as 0.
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

// attention collects records needing attention: unsuccessful releases, failed runs, succeeded retries.
func (s *Service) attention(ctx context.Context, workspaceID string, viewer Viewer, filter Filter,
	restricted bool, appIDs []string) ([]AttentionItem, error) {
	items := make([]AttentionItem, 0, 8)
	scope, args, _ := runsScope(workspaceID, viewer, filter)
	query := `WITH scoped AS (` + scope + `)
	SELECT id, topic_id, agent_id, state, attempt_count, updated_at
	FROM scoped
	WHERE state = 'failed' OR (state = 'succeeded' AND attempt_count > 1)
	ORDER BY updated_at DESC, id DESC
	LIMIT 5`
	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	for rows.Next() {
		var id, topicID, agentID, state string
		var attemptCount int
		var updatedAt time.Time
		if err := rows.Scan(&id, &topicID, &agentID, &state, &attemptCount, &updatedAt); err != nil {
			rows.Close()
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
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
		items = append(items, item)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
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
	relRows, err := s.pool.Query(ctx, relQuery, relArgs...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer relRows.Close()
	for relRows.Next() {
		var id, appID, environmentID, state string
		var createdAt time.Time
		if err := relRows.Scan(&id, &appID, &environmentID, &state, &createdAt); err != nil {
			return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		severity := "warn"
		if state == "failed" {
			severity = "error"
		}
		items = append(items, AttentionItem{
			Kind: "release_not_succeeded", Code: "release_" + state, Severity: severity,
			ResourceType: "release", ResourceID: id, AppID: appID,
			EnvironmentID: environmentID, OccurredAt: createdAt.UTC(),
		})
	}
	if err := relRows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	sortAttention(items)
	if len(items) > 10 {
		items = items[:10]
	}
	return items, nil
}

func sortAttention(items []AttentionItem) {
	// Newest first; stable ordering makes equal timestamps reproducible by resource id.
	for i := 1; i < len(items); i++ {
		for j := i; j > 0; j-- {
			if items[j].OccurredAt.After(items[j-1].OccurredAt) ||
				(items[j].OccurredAt.Equal(items[j-1].OccurredAt) && items[j].ResourceID < items[j-1].ResourceID) {
				items[j], items[j-1] = items[j-1], items[j]
				continue
			}
			break
		}
	}
}

// validateWindow validates the absolute time window.
func validateWindow(filter Filter) error {
	if filter.From.IsZero() || filter.To.IsZero() {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "from", "reason": "required"})
	}
	if !filter.To.After(filter.From) {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "to", "reason": "must_be_after_from"})
	}
	if filter.To.Sub(filter.From) > 366*24*time.Hour {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "to", "reason": "range_too_large"})
	}
	return nil
}

func filterView(filter Filter) FilterView {
	return FilterView{
		ProjectID:     filter.ProjectID,
		TopicID:       filter.TopicID,
		AgentID:       filter.AgentID,
		Tool:          filter.Tool,
		AppID:         filter.AppID,
		EnvironmentID: filter.EnvironmentID,
	}
}

func nullableMillis(value *float64) NullableNumber {
	if value == nil {
		return MissingNumber(ReasonNoSamples)
	}
	return NewNumber(*value)
}

func numberFromPointer(value *float64) NullableNumber {
	if value == nil {
		// No attempt reported this field: that is missing, not 0.
		return MissingNumber(ReasonNoUsage)
	}
	return NewNumber(*value)
}

func sumPointer(first, second *float64) NullableNumber {
	if first == nil || second == nil {
		return MissingNumber(ReasonNoUsage)
	}
	return NewNumber(*first + *second)
}

// parseCursor parses a keyset cursor (RFC3339Nano time + resource ID).
func parseCursor(cursor string) (time.Time, string, error) {
	if cursor == "" {
		return time.Time{}, "", nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return time.Time{}, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "cursor"})
	}
	parts := strings.SplitN(string(decoded), "|", 2)
	if len(parts) != 2 {
		return time.Time{}, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "cursor"})
	}
	parsed, err := time.Parse(time.RFC3339Nano, parts[0])
	if err != nil {
		return time.Time{}, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "cursor"})
	}
	return parsed.UTC(), parts[1], nil
}

func formatCursor(at time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(at.UTC().Format(time.RFC3339Nano) + "|" + id))
}
