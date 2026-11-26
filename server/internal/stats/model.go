// Package stats aggregates raw records from each module into drillable, explainable statistics
// filtered by visibility scope (ST-01–ST-03).
//
// Principles:
//  1. No second source of truth. Runs and waits come from runs/run_attempts, usage from attempt
//     usage, releases from releases/release_targets, and resources from stored evidence in
//     machines/deployment_targets.
//  2. Time windows are always absolute UTC ranges [from, to); changing language or timezone does
//     not change the filter scope. Only bucket boundaries are computed in the display timezone,
//     and absolute instants are returned to avoid DST double-counting or gaps.
//  3. Missing is not zero: a zero denominator returns null; not sampled / no permission / partial
//     reporting are expressed via completeness and code.
//  4. Visibility comes from existing rules: private topics count participants only; members' app
//     scope is filtered by direct grants (WS-02, TP-03).
package stats

import "time"

// Filter is the absolute time window and dimension filters for a stats query.
// The window is the UTC half-open interval [From, To); an empty field means no filtering.
type Filter struct {
	From time.Time
	To   time.Time

	ProjectID     string
	TopicID       string
	AgentID       string
	Tool          string
	AppID         string
	EnvironmentID string
}

// Viewer is the member issuing the stats request: determines visible topics and app scope.
type Viewer struct {
	UserID string
	// AllApps true means all apps are visible by role (super admin/admin); otherwise filter by direct grants in AppIDs.
	AllApps bool
	AppIDs  []string
}

// Scope describes the visibility actually applied to this query, so the UI can distinguish
// "no permission" from "genuinely zero".
type Scope struct {
	// Runs is always member_visible_topics: public topics plus private topics the member participates in.
	Runs string `json:"runs"`
	// Delivery is all_apps / authorized_apps / no_app_access.
	Delivery string `json:"delivery"`
}

// Visibility scope values.
const (
	ScopeRunsMemberVisible = "member_visible_topics"
	ScopeAllApps           = "all_apps"
	ScopeAuthorizedApps    = "authorized_apps"
	ScopeNoAppAccess       = "no_app_access"
)

// Completeness values: missing must not be treated as zero.
const (
	CompletenessComplete = "complete"
	CompletenessPartial  = "partial"
	CompletenessMissing  = "missing"
)

// Missing reason codes (stable machine codes; human text is mapped by the client).
const (
	ReasonNotSampled  = "not_sampled"
	ReasonNoAppAccess = "no_app_access"
	ReasonNoUsage     = "usage_not_reported"
	ReasonNoSamples   = "no_samples"
	ReasonStale       = "stale"
	ReasonZeroBase    = "zero_denominator"
	// ReasonMetricsUnavailable means reading the cluster metrics API failed (cluster unreachable / credentials missing / metrics not ready).
	ReasonMetricsUnavailable = "metrics_unavailable"
	// ReasonPartialSample means some targets have samples and some do not; values exist but the measure is still incomplete.
	ReasonPartialSample = "partial_sample"
)

// Range echoes the query's absolute time window.
type Range struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// FilterView echoes the filters: the client uses it to confirm the server used the same conditions.
type FilterView struct {
	ProjectID     string `json:"project_id,omitempty"`
	TopicID       string `json:"topic_id,omitempty"`
	AgentID       string `json:"agent_id,omitempty"`
	Tool          string `json:"tool,omitempty"`
	AppID         string `json:"app_id,omitempty"`
	EnvironmentID string `json:"environment_id,omitempty"`
}

// NullableNumber is a possibly missing count/duration: Value is meaningless when Missing is true.
// This lets JSON distinguish "not sampled" from a genuine 0.
type NullableNumber struct {
	Value   float64 `json:"value"`
	Missing bool    `json:"missing"`
	Reason  string  `json:"reason,omitempty"`
}

// NewNumber returns a number with a value.
func NewNumber(value float64) NullableNumber { return NullableNumber{Value: value} }

// MissingNumber returns a missing number with a stable reason code.
func MissingNumber(reason string) NullableNumber {
	return NullableNumber{Missing: true, Reason: reason}
}

// MarshalJSON outputs null or a number so the frontend can render it directly.
func (n NullableNumber) MarshalJSON() ([]byte, error) {
	if n.Missing {
		return []byte("null"), nil
	}
	return marshalNumber(n.Value)
}

// Percentile is a median/quantile result with its sample size.
type Percentile struct {
	MS     NullableNumber `json:"ms"`
	Sample int            `json:"sample"`
}

// Tokens is the normalized usage summary. Cache reads and cache creation are **sub-items** of input and are not added again.
type Tokens struct {
	InputIncludingCache NullableNumber `json:"input_including_cache"`
	Output              NullableNumber `json:"output"`
	Total               NullableNumber `json:"total"`
	CacheRead           NullableNumber `json:"cache_read"`
	CacheCreation       NullableNumber `json:"cache_creation"`
	// Attempts is the number of attempts included; UsageSamples is the number of attempts that reported usage.
	Attempts     int    `json:"attempts"`
	UsageSamples int    `json:"usage_samples"`
	Completeness string `json:"completeness"`
	// MissingFields lists fields some attempts did not report (stable field names).
	MissingFields []string `json:"missing_fields,omitempty"`
}

// RunsSection is collaboration/run statistics (ST-01).
type RunsSection struct {
	Total     int `json:"total"`
	Succeeded int `json:"succeeded"`
	Failed    int `json:"failed"`
	Unknown   int `json:"unknown"`
	InFlight  int `json:"in_flight"`
	Waiting   int `json:"waiting"`
	// Terminal is the success-rate denominator: succeeded+failed+unknown.
	Terminal int `json:"terminal"`
	// SuccessRate null means a zero denominator (no terminal runs), not 0%.
	SuccessRate NullableNumber `json:"success_rate"`
	// WaitMS is the time from enqueue to first attempt start.
	WaitMS Percentile `json:"wait_ms"`
	// RunMS is the total actual runtime of attempts (excluding queueing and retry backoff).
	RunMS Percentile `json:"run_ms"`
	// NoReply is runs that decide not to speak: not posted to chat, but usage still counts.
	NoReply      int    `json:"no_reply"`
	Tokens       Tokens `json:"tokens"`
	Completeness string `json:"completeness"`
}

// ReleasesSection is delivery/run statistics (ST-02).
type ReleasesSection struct {
	Total       int            `json:"total"`
	Succeeded   int            `json:"succeeded"`
	Partial     int            `json:"partial"`
	Failed      int            `json:"failed"`
	InFlight    int            `json:"in_flight"`
	Terminal    int            `json:"terminal"`
	Rollbacks   int            `json:"rollbacks"`
	Retries     int            `json:"retries"`
	SuccessRate NullableNumber `json:"success_rate"`
	// DurationMS is the time from creation to completion for terminal releases; in-flight ones are excluded from the denominator.
	DurationMS   Percentile `json:"duration_ms"`
	Completeness string     `json:"completeness"`
}

// Instances is the persisted health observation summary (evidence from release_targets).
type Instances struct {
	Total   NullableNumber `json:"total"`
	Healthy NullableNumber `json:"healthy"`
	// ObservedAt is the latest observation time; Stale means the evidence is outdated and not a current health conclusion.
	ObservedAt   *time.Time `json:"observed_at,omitempty"`
	Stale        bool       `json:"stale"`
	Completeness string     `json:"completeness"`
	Reason       string     `json:"reason,omitempty"`
}

// Resources is resource and machine statistics (ST-02).
//
// CPU/memory come from real samples of the cluster metrics API (collected on demand and stored):
// when samples exist, the value, unit, and sample time are given; otherwise null + a reason code,
// never 0. Units are explicit so the UI does not have to guess.
type Resources struct {
	MachinesTotal  int            `json:"machines_total"`
	MachinesOnline int            `json:"machines_online"`
	Instances      Instances      `json:"instances"`
	CPUCoresUsed   NullableNumber `json:"cpu_cores_used"`
	MemoryBytes    NullableNumber `json:"memory_bytes_used"`
	// CPUUnit/MemoryUnit make units explicit: cores and bytes.
	CPUUnit    string `json:"cpu_unit"`
	MemoryUnit string `json:"memory_unit"`
	// SampleSampledAt is the newest metrics API sample time among samples included;
	// SampleObservedAt is the control plane's latest collection time.
	SampleSampledAt  *time.Time `json:"sample_sampled_at,omitempty"`
	SampleObservedAt *time.Time `json:"sample_observed_at,omitempty"`
	// SampleStale means only stale samples exist: the value is the last real sample, not the current value.
	SampleStale bool `json:"sample_stale"`
	// SampleReason is the reason code for missing/partial: not_sampled / no_samples / metrics_unavailable /
	// stale / partial_sample / no_app_access; empty when complete with samples.
	SampleReason string `json:"sample_reason,omitempty"`
	// SampleTargetsTotal/SampleTargetsSampled are the number of targets in scope and the number that actually have samples.
	SampleTargetsTotal   int    `json:"sample_targets_total"`
	SampleTargetsSampled int    `json:"sample_targets_sampled"`
	Completeness         string `json:"completeness"`
}

// AttentionItem is one "needs attention" record pointing at the raw resource; the client localizes text by code.
type AttentionItem struct {
	Kind          string    `json:"kind"`
	Code          string    `json:"code"`
	Severity      string    `json:"severity"`
	ResourceType  string    `json:"resource_type"`
	ResourceID    string    `json:"resource_id"`
	OccurredAt    time.Time `json:"occurred_at"`
	TopicID       string    `json:"topic_id,omitempty"`
	AgentID       string    `json:"agent_id,omitempty"`
	AppID         string    `json:"app_id,omitempty"`
	EnvironmentID string    `json:"environment_id,omitempty"`
	// AttemptCount is retry evidence (run_retried only).
	AttemptCount int `json:"attempt_count,omitempty"`
}

// Comparison is against the previous equal-length window; a null percentage means the previous period was 0 (growth rate undefined).
type Comparison struct {
	Range                Range          `json:"range"`
	RunsTotal            int            `json:"runs_total"`
	RunsTotalPercent     NullableNumber `json:"runs_total_percent"`
	SuccessRate          NullableNumber `json:"runs_success_rate"`
	ReleasesTotal        NullableNumber `json:"releases_total"`
	ReleasesTotalPercent NullableNumber `json:"releases_total_percent"`
}

// Overview is the stats overview: card values plus completeness and visibility scope.
type Overview struct {
	GeneratedAt time.Time       `json:"generated_at"`
	Range       Range           `json:"range"`
	Filters     FilterView      `json:"filters"`
	Scope       Scope           `json:"scope"`
	Runs        RunsSection     `json:"runs"`
	Releases    ReleasesSection `json:"releases"`
	Resources   Resources       `json:"resources"`
	Attention   []AttentionItem `json:"attention"`
	// Previous is the comparison with the previous equal-length window; the card's "vs. previous" comes from here, not computed client-side.
	Previous     *Comparison `json:"previous,omitempty"`
	Completeness string      `json:"completeness"`
}

// Bucket is one time bucket. Start/End are absolute UTC instants; Label is the calendar date of the bucket in the display timezone (machine format).
type Bucket struct {
	Start        time.Time `json:"start"`
	End          time.Time `json:"end"`
	Label        string    `json:"label"`
	Runs         int       `json:"runs"`
	Succeeded    int       `json:"succeeded"`
	Failed       int       `json:"failed"`
	InFlight     int       `json:"in_flight"`
	Tokens       Tokens    `json:"tokens"`
	Completeness string    `json:"completeness"`
}

// Series is statistics bucketed by time.
type Series struct {
	Range        Range      `json:"range"`
	Filters      FilterView `json:"filters"`
	Timezone     string     `json:"timezone"`
	Bucket       string     `json:"bucket"`
	Buckets      []Bucket   `json:"buckets"`
	Completeness string     `json:"completeness"`
}

// BreakdownRow is one dimension group's statistics.
type BreakdownRow struct {
	// Key is the group key: uuid, tool code, or unassigned.
	Key       string `json:"key"`
	Name      string `json:"name,omitempty"`
	Runs      int    `json:"runs"`
	Succeeded int    `json:"succeeded"`
	Failed    int    `json:"failed"`
	Unknown   int    `json:"unknown"`
	InFlight  int    `json:"in_flight"`
	// Terminal is the terminal count (in-flight excluded): succeeded+failed+unknown for runs,
	// succeeded+failed for releases (failed includes partial). Derived ratios must use it as the denominator.
	Terminal    int            `json:"terminal"`
	SuccessRate NullableNumber `json:"success_rate"`
	Tokens      Tokens         `json:"tokens"`
	Releases    int            `json:"releases"`
	Rollbacks   int            `json:"rollbacks"`
}

// Breakdown is the dimension grouping result. Total comes from raw records and does not equal the sum of rows (one app can belong to multiple projects).
type Breakdown struct {
	Range        Range          `json:"range"`
	Filters      FilterView     `json:"filters"`
	Dimension    string         `json:"dimension"`
	Scope        Scope          `json:"scope"`
	Total        RunsSection    `json:"total"`
	Rows         []BreakdownRow `json:"rows"`
	Completeness string         `json:"completeness"`
}

// RunRow is one row when drilling into raw run records.
type RunRow struct {
	ID            string         `json:"id"`
	TopicID       string         `json:"topic_id"`
	TopicTitle    string         `json:"topic_title"`
	ProjectID     string         `json:"project_id,omitempty"`
	AgentID       string         `json:"agent_id"`
	AgentName     string         `json:"agent_name"`
	Tool          string         `json:"tool"`
	State         string         `json:"state"`
	ResultOutcome string         `json:"result_outcome,omitempty"`
	AttemptCount  int            `json:"attempt_count"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	WaitMS        NullableNumber `json:"wait_ms"`
	DurationMS    NullableNumber `json:"duration_ms"`
	Usage         *UsageView     `json:"usage,omitempty"`
}

// UsageView is the usage reported by a single record (raw values, not summed across records).
type UsageView struct {
	InputIncludingCache *int64 `json:"input_including_cache,omitempty"`
	Output              *int64 `json:"output,omitempty"`
	CacheRead           *int64 `json:"cache_read,omitempty"`
	CacheCreation       *int64 `json:"cache_creation,omitempty"`
	Completeness        string `json:"completeness"`
}

// RunPage is the run drill-down result; an empty NextCursor means no more.
type RunPage struct {
	Items      []RunRow `json:"items"`
	NextCursor string   `json:"next_cursor,omitempty"`
}

// ReleaseRow is one row when drilling into raw release records.
type ReleaseRow struct {
	ID              string     `json:"id"`
	AppID           string     `json:"app_id"`
	AppName         string     `json:"app_name"`
	EnvironmentID   string     `json:"environment_id"`
	EnvironmentName string     `json:"environment_name"`
	Intent          string     `json:"intent"`
	State           string     `json:"state"`
	RollbackOf      string     `json:"rollback_of_release_id,omitempty"`
	RetryOf         string     `json:"retry_of_release_id,omitempty"`
	ActorKind       string     `json:"actor_kind"`
	CreatedAt       time.Time  `json:"created_at"`
	FinishedAt      *time.Time `json:"finished_at,omitempty"`
}

// ReleasePage is the release drill-down result.
type ReleasePage struct {
	Items      []ReleaseRow `json:"items"`
	NextCursor string       `json:"next_cursor,omitempty"`
}
