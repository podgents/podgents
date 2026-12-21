package stats

import (
	"context"
	"time"
	_ "time/tzdata" // Self-hosted images may lack the system timezone database; embedding tzdata keeps the tz parameter resolvable.

	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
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

// tokenRollupSelectSQL aggregates attempt counts and JSONB token fields for run_attempts queries.
const tokenRollupSelectSQL = `
	count(*) AS attempts,
	count(*) FILTER (WHERE usage IS NOT NULL
	                 AND coalesce(usage ->> 'completeness', 'missing') <> 'missing') AS usage_samples,
	sum(CASE WHEN jsonb_typeof(usage -> 'input_tokens') = 'number'
	         THEN (usage ->> 'input_tokens')::numeric END) AS input_tokens,
	sum(CASE WHEN jsonb_typeof(usage -> 'output_tokens') = 'number'
	         THEN (usage ->> 'output_tokens')::numeric END) AS output_tokens,
	sum(CASE WHEN jsonb_typeof(usage -> 'cache_read_tokens') = 'number'
	         THEN (usage ->> 'cache_read_tokens')::numeric END) AS cache_read,
	sum(CASE WHEN jsonb_typeof(usage -> 'cache_creation_tokens') = 'number'
	         THEN (usage ->> 'cache_creation_tokens')::numeric END) AS cache_creation,
	count(*) FILTER (WHERE usage IS NOT NULL
	                 AND coalesce(usage ->> 'completeness', 'missing') <> 'missing'
	                 AND jsonb_typeof(usage -> 'input_tokens') <> 'number') AS input_missing,
	count(*) FILTER (WHERE usage IS NOT NULL
	                 AND coalesce(usage ->> 'completeness', 'missing') <> 'missing'
	                 AND jsonb_typeof(usage -> 'output_tokens') <> 'number') AS output_missing`

// runsScope returns the common subquery for run stats, including visible-topic filtering.
func runsScope(workspaceID string, viewer Viewer, filter Filter) (string, []any, string) {
	w := sqlkit.NewWhere()
	workspace := w.AddArg(workspaceID)
	w.And("r.workspace_id = " + workspace)
	w.And("r.created_at >= ?", filter.From)
	w.And("r.created_at < ?", filter.To)
	w.And("t.deleted_at IS NULL")
	w.And(`(t.visibility = 'public' OR EXISTS (
		SELECT 1 FROM topic_participants p
		WHERE p.workspace_id = t.workspace_id AND p.topic_id = t.id
		  AND p.participant_kind = 'user' AND p.participant_id = ?
		  AND p.removed_at IS NULL))`, viewer.UserID)
	w.AndEqNonEmpty("t.project_id", filter.ProjectID)
	w.AndEqNonEmpty("r.topic_id", filter.TopicID)
	w.AndEqNonEmpty("r.agent_id", filter.AgentID)
	if filter.Tool != "" {
		w.And("EXISTS (SELECT 1 FROM run_attempts fa WHERE fa.workspace_id = r.workspace_id AND fa.run_id = r.id AND fa.tool = ?)", filter.Tool)
	}

	query := `SELECT r.id, r.topic_id, r.agent_id, r.state, r.result_outcome, r.attempt_count,
	                 r.created_at, r.updated_at, r.usage, t.project_id, t.title
	          FROM runs r
	          JOIN topics t ON t.workspace_id = r.workspace_id AND t.id = r.topic_id
	          ` + w.Clause()
	return query, w.Args(), workspace
}

// releasesScope returns the common subquery for release stats, including app authorization filtering.
func releasesScope(workspaceID string, filter Filter, restricted bool, appIDs []string) (string, []any) {
	w := sqlkit.NewWhere()
	w.AndEq("rel.workspace_id", workspaceID)
	w.And("rel.created_at >= ?", filter.From)
	w.And("rel.created_at < ?", filter.To)
	w.AndEqNonEmpty("rel.app_id", filter.AppID)
	w.AndEqNonEmpty("rel.environment_id", filter.EnvironmentID)
	if filter.ProjectID != "" {
		// project_apps.app_id is text; compare as string without assuming matching types.
		w.And("EXISTS (SELECT 1 FROM project_apps pa WHERE pa.workspace_id = rel.workspace_id AND pa.project_id = ? AND pa.app_id = rel.app_id::text)", filter.ProjectID)
	}
	if restricted {
		w.AndAny("rel.app_id::text", appIDs)
	}
	query := `SELECT rel.id, rel.app_id, rel.environment_id, rel.intent, rel.state,
	                 coalesce(rel.rollback_of_release_id::text, '') AS rollback_of_release_id,
	                 coalesce(rel.retry_of_release_id::text, '') AS retry_of_release_id,
	                 rel.actor_kind, rel.created_at, rel.finished_at
	          FROM releases rel
	          ` + w.Clause()
	return query, w.Args()
}

// deploymentTargetsWhere builds the shared WHERE clause for active deployment_targets queries.
func deploymentTargetsWhere(workspaceID string, filter Filter, restricted bool, appIDs []string) (*sqlkit.WhereBuilder, string) {
	w := sqlkit.NewWhere()
	workspace := w.AddArg(workspaceID)
	w.And("dt.workspace_id = " + workspace)
	w.And("dt.state <> 'exited'")
	w.AndEqNonEmpty("dt.app_id", filter.AppID)
	w.AndEqNonEmpty("dt.environment_id", filter.EnvironmentID)
	if filter.ProjectID != "" {
		w.And("EXISTS (SELECT 1 FROM project_apps pa WHERE pa.workspace_id = dt.workspace_id AND pa.project_id = ? AND pa.app_id = dt.app_id::text)", filter.ProjectID)
	}
	if restricted {
		w.AndAny("dt.app_id::text", appIDs)
	}
	return w, workspace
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
func (s *Service) DefaultTimezone(ctx context.Context, userID string) *time.Location {
	if userID == "" {
		return time.UTC
	}
	name, err := sqlkit.QueryScalar[string](ctx, s.pool, `SELECT timezone FROM users WHERE id = $1`, userID)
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
		// Machine counts are not app-scoped; only app-related instance and sample values are denied.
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

	// Compare with the previous equal-length window so absolute boundaries are independent of display timezone.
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
	ts, id, err := sqlkit.DecodeTimeIDCursor(cursor)
	if err != nil {
		return time.Time{}, "", v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "cursor"})
	}
	return ts.UTC(), id, nil
}

func formatCursor(at time.Time, id string) string {
	return sqlkit.EncodeTimeIDCursor(at, id)
}
