// Package bot implements always-on Bot mode layered onto existing agents:
// lifecycle configuration, fact-derived status, persistent MEMORY.md, Open Work
// todos, delayed follow-ups, periodic heartbeats, guardrails, and wakeup history.
package bot

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/identity"
)

// RequestMeta carries request identifiers for auditing and event causality.
type RequestMeta = identity.RequestMeta

// Derived bot operational states, ordered by precedence in DeriveState.
const (
	StateDisabled      = "disabled"
	StateOffline       = "offline"
	StateWorking       = "working"
	StateQueued        = "queued"
	StateNeedsYou      = "needs_you"
	StateBudgetReached = "budget_reached"
	StatePaused        = "paused"
	StateSleeping      = "sleeping"
)

// Wakeup sources recorded in agent_bot_wakeups.
const (
	SourceFollowup   = "followup"
	SourceRoutine    = "routine"
	SourceHeartbeat  = "heartbeat"
	SourceAlert      = "alert"
	SourceManualWake = "manual_wake"
	SourceWatcher    = "watcher"
	SourceWebhook    = "webhook"
	SourceTakeover   = "takeover"
)

// Wakeup lifecycle statuses recorded in agent_bot_wakeups.
const (
	WakeupScheduled         = "scheduled"
	WakeupQueued            = "queued"
	WakeupRunning           = "running"
	WakeupCompleted         = "completed"
	WakeupSilent            = "silent"
	WakeupSkippedQuietHours = "skipped_quiet_hours"
	WakeupSkippedBudget     = "skipped_budget"
	WakeupSkippedDone       = "skipped_done"
	WakeupSkippedUnchanged  = "skipped_unchanged"
	WakeupSkippedFiltered   = "skipped_filtered"
	WakeupFailed            = "failed"
	WakeupCancelled         = "cancelled"
)

// Watcher kinds supported by agent_bot_watchers.
const (
	WatcherKindHTTP    = "http"
	WatcherKindCommand = "command"
	WatcherKindFile    = "file"
)

// JSON field filter operators shared by watchers and inbound webhooks.
const (
	FilterOpEquals   = "equals"
	FilterOpContains = "contains"
)

// Open Work todo statuses recorded in agent_bot_todos.
const (
	TodoOpen      = "open"
	TodoDone      = "done"
	TodoCancelled = "cancelled"
)

// Human takeover lifecycle statuses recorded in agent_bot_takeovers.
const (
	TakeoverPending   = "pending"
	TakeoverInControl = "in_control"
	TakeoverCompleted = "completed"
	TakeoverSkipped   = "skipped"
	TakeoverExpired   = "expired"
	TakeoverCancelled = "cancelled"
)

// Long-term memory cognitive kinds recorded in agent_bot_memory_entries.
const (
	MemoryKindSemantic   = "semantic"
	MemoryKindEpisodic   = "episodic"
	MemoryKindProcedural = "procedural"
)

// Long-term memory lifecycle statuses recorded in agent_bot_memory_entries.
const (
	MemoryStatusActive     = "active"
	MemoryStatusSuperseded = "superseded"
	MemoryStatusArchived   = "archived"
)

// Default guardrail values and upper bounds.
const (
	DefaultDailyWakeLimit               = 48
	MaxDailyWakeLimit                   = 10000
	DefaultDailyTokenBudget             = 0
	DefaultMinWakeIntervalSeconds       = 60
	MaxMinWakeIntervalSeconds           = 86400
	DefaultHeartbeatIntervalMinutes     = 60
	MinHeartbeatIntervalMinutes         = 5
	MaxHeartbeatIntervalMinutes         = 10080
	DefaultMemoryMaxBytes               = 8192
	MaxMemoryEntriesPerBot              = 2000
	MaxMemorySummaryRunes               = 200
	MaxMemoryContentRunes               = 2000
	MaxMemoryTags                       = 12
	MaxMemoryTagRunes                   = 40
	DefaultMemoryImportance             = 3
	MinMemoryImportance                 = 1
	MaxMemoryImportance                 = 5
	DefaultMemoryRecallLimit            = 8
	MaxMemoryRecallLimit                = 30
	DefaultPromptRecallLimit            = 6
	MaxPendingFollowups                 = 32
	MaxTodoTitleRunes                   = 200
	MaxTodoNoteRunes                    = 4000
	MaxWakeupPromptRunes                = 4000
	MaxHeartbeatPromptRunes             = 4000
	MaxSlotIDLength                     = 64
	DefaultSchedulerInterval            = 15 * time.Second
	StaleWakeupOrphanGrace              = 5 * time.Minute
	DefaultQuietStart                   = "22:00"
	DefaultQuietEnd                     = "08:00"
	DefaultQuietTimezone                = "UTC"
	DefaultHeartbeatPrompt              = "检查待办事项、长期记忆与近期状态；若无需要处理或汇报的实质进展，仅输出 NO_REPLY。"
	DefaultManualWakePrompt             = "收到手动唤醒指令，请检查当前待办事项、记忆与最新对话并决定下一步行动。"
	DefaultWatcherPrompt                = "监测目标发生变更，请结合下方摘要判断是否需要处理或汇报；若无需通知，仅输出 NO_REPLY。"
	DefaultWebhookPrompt                = "收到外部 Webhook 事件，请结合下方负载判断是否需要处理或汇报；若无需通知，仅输出 NO_REPLY。"
	MinWatcherIntervalMinutes           = 5
	MaxWatcherIntervalMinutes           = 1440
	DefaultWatcherIntervalMinutes       = 15
	MaxWatchersPerBot                   = 32
	MaxWebhooksPerBot                   = 16
	MaxWatcherNameRunes                 = 80
	MaxWebhookNameRunes                 = 80
	MaxWatcherTargetBytes               = 2048
	MaxWatcherCWDBytes                  = 512
	MaxWatcherHeaders                   = 16
	MaxWatcherHeaderKeyBytes            = 64
	MaxWatcherHeaderValueBytes          = 512
	DefaultHTTPWatcherTimeoutSeconds    = 15
	MaxHTTPWatcherTimeoutSeconds        = 30
	DefaultCommandWatcherTimeoutSeconds = 30
	MaxCommandWatcherTimeoutSeconds     = 60
	MaxHTTPWatcherBytes                 = 512 * 1024
	MaxWebhookBodyBytes                 = 512 * 1024
	MaxWatcherSnapshotBytes             = 8192
	MaxWatcherReportSnapshotBytes       = 64 * 1024
	MaxWatcherDiffBytes                 = 4096
	MaxWatcherErrorRunes                = 400
	MaxWebhookPayloadExcerptRunes       = 2400
	MaxWebhookIDLength                  = 128
	MaxFilterItems                      = 32
	MaxFilterPathLength                 = 128
	MaxFilterValueRunes                 = 200
	WatcherClaimLease                   = 2 * time.Minute
	WebhookReplayWindow                 = 5 * time.Minute
	WebhookDeliveryRetention            = 10 * time.Minute
	WebhookSecretPrefix                 = "whsec_"
	WebhookPathTokenPrefix              = "whk_"
	MaxActiveTakeoversPerBot            = 16
	MaxTakeoverReasonRunes              = 1000
	MaxTakeoverNoteRunes                = 2000
	MaxTakeoverURLBytes                 = 2048
	MaxBrowserSessionNameLength         = 64
	DefaultTakeoverTTLSeconds           = 24 * 60 * 60
	MinTakeoverTTLSeconds               = 60
	MaxTakeoverTTLSeconds               = 7 * 24 * 60 * 60
	DefaultMachineOfflineAfter          = 90 * time.Second
)

var (
	hhmmPattern        = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)
	browserSessionExpr = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`)
	validSource        = map[string]bool{
		SourceFollowup:   true,
		SourceRoutine:    true,
		SourceHeartbeat:  true,
		SourceAlert:      true,
		SourceManualWake: true,
		SourceWatcher:    true,
		SourceWebhook:    true,
		SourceTakeover:   true,
	}
	validWakeupStatus = map[string]bool{
		WakeupScheduled:         true,
		WakeupQueued:            true,
		WakeupRunning:           true,
		WakeupCompleted:         true,
		WakeupSilent:            true,
		WakeupSkippedQuietHours: true,
		WakeupSkippedBudget:     true,
		WakeupSkippedDone:       true,
		WakeupSkippedUnchanged:  true,
		WakeupSkippedFiltered:   true,
		WakeupFailed:            true,
		WakeupCancelled:         true,
	}
	validWatcherKind = map[string]bool{
		WatcherKindHTTP:    true,
		WatcherKindCommand: true,
		WatcherKindFile:    true,
	}
	validTodoStatus = map[string]bool{
		TodoOpen:      true,
		TodoDone:      true,
		TodoCancelled: true,
	}
	validTakeoverStatus = map[string]bool{
		TakeoverPending:   true,
		TakeoverInControl: true,
		TakeoverCompleted: true,
		TakeoverSkipped:   true,
		TakeoverExpired:   true,
		TakeoverCancelled: true,
	}
	validMemoryKind = map[string]bool{
		MemoryKindSemantic:   true,
		MemoryKindEpisodic:   true,
		MemoryKindProcedural: true,
	}
	validMemoryStatus = map[string]bool{
		MemoryStatusActive:     true,
		MemoryStatusSuperseded: true,
		MemoryStatusArchived:   true,
	}
)

// IsExternalProvenance reports whether a run provenance originated from an untrusted external
// watcher or inbound webhook signal.
func IsExternalProvenance(provenance string) bool {
	return provenance == SourceWatcher || provenance == SourceWebhook
}

// Actor identifies who invoked a Bot read or write operation.
type Actor struct {
	Kind       string // "user" | "agent" | "system"
	ID         string
	UserID     string
	RunID      string
	ManagesAny bool
	Provenance string
}

// IsExternalProvenance reports whether the actor is an agent run triggered by an external watcher or webhook.
func (a Actor) IsExternalProvenance() bool {
	return a.Kind == "agent" && IsExternalProvenance(a.Provenance)
}

// UserActor constructs a human actor.
func UserActor(userID string, managesAny bool) Actor {
	return Actor{Kind: "user", ID: userID, UserID: userID, ManagesAny: managesAny}
}

// AgentActor constructs an agent run actor with its originating user.
func AgentActor(agentID, originUserID string) Actor {
	return Actor{Kind: "agent", ID: agentID, UserID: originUserID}
}

// QuietHours defines a daily recurring window during which autonomous wakeups are skipped.
type QuietHours struct {
	Enabled  bool   `json:"enabled"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Timezone string `json:"timezone"`
}

// DefaultQuietHours returns the default disabled quiet-hours configuration.
func DefaultQuietHours() QuietHours {
	return QuietHours{
		Enabled:  false,
		Start:    DefaultQuietStart,
		End:      DefaultQuietEnd,
		Timezone: DefaultQuietTimezone,
	}
}

// NormalizeQuietHours validates HH:MM bounds and IANA timezone name.
func NormalizeQuietHours(in QuietHours) (QuietHours, error) {
	out := QuietHours{
		Enabled:  in.Enabled,
		Start:    strings.TrimSpace(in.Start),
		End:      strings.TrimSpace(in.End),
		Timezone: strings.TrimSpace(in.Timezone),
	}
	if out.Start == "" {
		out.Start = DefaultQuietStart
	}
	if out.End == "" {
		out.End = DefaultQuietEnd
	}
	if out.Timezone == "" {
		out.Timezone = DefaultQuietTimezone
	}
	if !hhmmPattern.MatchString(out.Start) {
		return QuietHours{}, invalid("quiet_hours.start", "invalid_hhmm")
	}
	if !hhmmPattern.MatchString(out.End) {
		return QuietHours{}, invalid("quiet_hours.end", "invalid_hhmm")
	}
	if _, err := time.LoadLocation(out.Timezone); err != nil {
		return QuietHours{}, invalid("quiet_hours.timezone", "invalid_timezone")
	}
	if out.Enabled && out.Start == out.End {
		return QuietHours{}, invalid("quiet_hours", "empty_window")
	}
	return out, nil
}

func parseMinutesOfDay(hhmm string) (int, bool) {
	parts := hhmmPattern.FindStringSubmatch(strings.TrimSpace(hhmm))
	if len(parts) != 3 {
		return 0, false
	}
	h, _ := strconv.Atoi(parts[1])
	m, _ := strconv.Atoi(parts[2])
	return h*60 + m, true
}

// IsInQuietHours reports whether now falls inside the configured quiet-hours window, and when
// true returns the UTC timestamp at which the current window ends.
func IsInQuietHours(qh QuietHours, now time.Time) (bool, time.Time) {
	if !qh.Enabled {
		return false, time.Time{}
	}
	startMin, okStart := parseMinutesOfDay(qh.Start)
	endMin, okEnd := parseMinutesOfDay(qh.End)
	if !okStart || !okEnd || startMin == endMin {
		return false, time.Time{}
	}
	loc := loadLocationOrUTC(qh.Timezone)
	local := now.In(loc)
	curMin := local.Hour()*60 + local.Minute()
	year, month, day := local.Date()
	endHour, endMinute := endMin/60, endMin%60

	if startMin < endMin {
		// Same-day window, e.g. 13:00..15:00.
		if curMin >= startMin && curMin < endMin {
			end := time.Date(year, month, day, endHour, endMinute, 0, 0, loc).UTC()
			return true, end
		}
		return false, time.Time{}
	}
	// Overnight window wrapping midnight, e.g. 22:00..08:00.
	if curMin >= startMin {
		end := time.Date(year, month, day+1, endHour, endMinute, 0, 0, loc).UTC()
		return true, end
	}
	if curMin < endMin {
		end := time.Date(year, month, day, endHour, endMinute, 0, 0, loc).UTC()
		return true, end
	}
	return false, time.Time{}
}

// DayWindow returns the [start, end) UTC bounds of the current calendar day in timezone.
func DayWindow(timezone string, now time.Time) (time.Time, time.Time) {
	loc := loadLocationOrUTC(timezone)
	local := now.In(loc)
	year, month, day := local.Date()
	start := time.Date(year, month, day, 0, 0, 0, 0, loc).UTC()
	end := time.Date(year, month, day+1, 0, 0, 0, 0, loc).UTC()
	return start, end
}

func loadLocationOrUTC(timezone string) *time.Location {
	tz := strings.TrimSpace(timezone)
	if tz == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return time.UTC
	}
	return loc
}

// BrowserSessionName returns the deterministic agent-browser session identifier for a bot.
// It stays short enough to avoid Unix domain socket path limits on macOS.
func BrowserSessionName(agentID string) string {
	compact := strings.ReplaceAll(strings.TrimSpace(strings.ToLower(agentID)), "-", "")
	if len(compact) > 12 {
		compact = compact[:12]
	}
	if compact == "" {
		return "bot"
	}
	return "bot-" + compact
}

// ValidateBrowserSessionName checks that a session name is safe for agent-browser socket/stream filenames.
func ValidateBrowserSessionName(name string) bool {
	return len(name) > 0 && len(name) <= MaxBrowserSessionNameLength && browserSessionExpr.MatchString(name)
}

// StateFacts holds the raw runtime facts used to derive a bot's current state without guesswork.
type StateFacts struct {
	AgentEnabled     bool
	AgentArchived    bool
	BotEnabled       bool
	Offline          bool
	Working          bool
	Queued           bool
	PendingApprovals int
	PendingTakeovers int
	DailyWakeLimit   int
	TodayWakeCount   int
	DailyTokenBudget int64
	TodayTokenUsage  int64
	AutonomyPaused   bool
}

// DeriveState maps observed facts to the single highest-priority bot state:
// disabled > offline > working > queued > needs_you > budget_reached > paused > sleeping.
func DeriveState(f StateFacts) string {
	if !f.AgentEnabled || f.AgentArchived || !f.BotEnabled {
		return StateDisabled
	}
	if f.Offline {
		return StateOffline
	}
	if f.Working {
		return StateWorking
	}
	if f.Queued {
		return StateQueued
	}
	if f.PendingApprovals > 0 || f.PendingTakeovers > 0 {
		return StateNeedsYou
	}
	if (f.DailyWakeLimit > 0 && f.TodayWakeCount >= f.DailyWakeLimit) ||
		(f.DailyTokenBudget > 0 && f.TodayTokenUsage >= f.DailyTokenBudget) {
		return StateBudgetReached
	}
	if f.AutonomyPaused {
		return StatePaused
	}
	return StateSleeping
}

// IsAgentOffline reports whether an agent has no online, unblocked execution slot available.
func IsAgentOffline(a agent.Agent) bool {
	if len(a.RuntimePool.Slots) > 0 {
		for _, slot := range a.RuntimePool.Slots {
			if !slot.Enabled {
				continue
			}
			if slot.Runtime != nil && slot.Runtime.MachineState == "online" && len(slot.Runtime.Blockers) == 0 {
				return false
			}
		}
		return true
	}
	if a.Runtime == nil {
		return true
	}
	return a.Runtime.MachineState != "online" || len(a.Runtime.Blockers) > 0
}

// Config is the persisted agent_bots configuration record.
type Config struct {
	AgentID                   string     `json:"agent_id"`
	WorkspaceID               string     `json:"workspace_id"`
	Configured                bool       `json:"configured"`
	Enabled                   bool       `json:"enabled"`
	AutonomyPaused            bool       `json:"autonomy_paused"`
	DelegatedBy               string     `json:"delegated_by,omitempty"`
	DelegatedByName           string     `json:"delegated_by_name,omitempty"`
	HomeTopicID               string     `json:"home_topic_id,omitempty"`
	WakeSlotID                string     `json:"wake_slot_id"`
	QuietHours                QuietHours `json:"quiet_hours"`
	DailyWakeLimit            int        `json:"daily_wake_limit"`
	DailyTokenBudget          int64      `json:"daily_token_budget"`
	MinWakeIntervalSeconds    int        `json:"min_wake_interval_seconds"`
	HeartbeatEnabled          bool       `json:"heartbeat_enabled"`
	HeartbeatIntervalMinutes  int        `json:"heartbeat_interval_minutes"`
	HeartbeatPrompt           string     `json:"heartbeat_prompt"`
	NextHeartbeatAt           *time.Time `json:"next_heartbeat_at,omitempty"`
	ContextAutoCompact        bool       `json:"context_auto_compact"`
	ContextSoftLimitTokens    int        `json:"context_soft_limit_tokens"`
	ContextIdleRefreshMinutes int        `json:"context_idle_refresh_minutes"`
	Version                   int        `json:"version"`
	CreatedAt                 *time.Time `json:"created_at,omitempty"`
	UpdatedAt                 *time.Time `json:"updated_at,omitempty"`
}

// ContextStatus summarizes the active Bot conversation session occupancy, cache efficiency, and rolling summary.
type ContextStatus struct {
	SessionEpoch          int        `json:"session_epoch"`
	SessionActive         bool       `json:"session_active"`
	Tool                  string     `json:"tool,omitempty"`
	Model                 string     `json:"model,omitempty"`
	ContextTokens         int64      `json:"context_tokens"`
	ContextWindow         int64      `json:"context_window"`
	SoftLimitTokens       int64      `json:"soft_limit_tokens"`
	TurnCount             int        `json:"turn_count"`
	LastInputTokens       int64      `json:"last_input_tokens"`
	LastCacheReadTokens   int64      `json:"last_cache_read_tokens"`
	CacheHitRatio         *float64   `json:"cache_hit_ratio,omitempty"`
	SummaryPresent        bool       `json:"summary_present"`
	SummaryCoveredThrough int64      `json:"summary_covered_through"`
	HistoryFloorSequence  int64      `json:"history_floor_sequence"`
	CompactionCount       int        `json:"compaction_count"`
	CompactorKind         string     `json:"compactor_kind,omitempty"`
	TotalRotations        int        `json:"total_rotations"`
	SessionStartedAt      *time.Time `json:"session_started_at,omitempty"`
	LastActivityAt        *time.Time `json:"last_activity_at,omitempty"`
	LastCompactedAt       *time.Time `json:"last_compacted_at,omitempty"`
	LastRotatedAt         *time.Time `json:"last_rotated_at,omitempty"`
	LastRotationReason    string     `json:"last_rotation_reason,omitempty"`
	PendingRotationReason string     `json:"pending_rotation_reason,omitempty"`
}

// ContextView is the full Bot context management inspection payload including the rolling handoff summary.
type ContextView struct {
	ContextStatus
	Summary                   string     `json:"summary"`
	Version                   int        `json:"version"`
	AutoCompact               bool       `json:"auto_compact"`
	ConfiguredSoftLimitTokens int        `json:"configured_soft_limit_tokens"`
	IdleRefreshMinutes        int        `json:"idle_refresh_minutes"`
	UpdatedAt                 *time.Time `json:"updated_at,omitempty"`
}

// Status holds the fact-derived operational projection for a bot.
type Status struct {
	State                string         `json:"state"`
	NextWakeAt           *time.Time     `json:"next_wake_at,omitempty"`
	TodayWakeCount       int            `json:"today_wake_count"`
	TodayTokenUsage      int64          `json:"today_token_usage"`
	OpenTodoCount        int            `json:"open_todo_count"`
	PendingFollowupCount int            `json:"pending_followup_count"`
	RoutineCount         int            `json:"routine_count"`
	WatcherCount         int            `json:"watcher_count"`
	WebhookCount         int            `json:"webhook_count"`
	TodayZeroTokenSkips  int            `json:"today_zero_token_skips"`
	PendingApprovalCount int            `json:"pending_approval_count"`
	PendingTakeoverCount int            `json:"pending_takeover_count"`
	ActiveTakeoverID     string         `json:"active_takeover_id,omitempty"`
	ActiveTakeoverStatus string         `json:"active_takeover_status,omitempty"`
	ActiveRunID          string         `json:"active_run_id,omitempty"`
	ActiveRunStartedAt   *time.Time     `json:"active_run_started_at,omitempty"`
	ActiveWakeupSource   string         `json:"active_wakeup_source,omitempty"`
	LastWakeAt           *time.Time     `json:"last_wake_at,omitempty"`
	LastWakeStatus       string         `json:"last_wake_status,omitempty"`
	MemoryBytes          int            `json:"memory_bytes"`
	MemoryMaxBytes       int            `json:"memory_max_bytes"`
	MemoryEntryCount     int            `json:"memory_entry_count"`
	BrowserSession       string         `json:"browser_session"`
	Context              *ContextStatus `json:"context,omitempty"`
}

// View combines persisted bot configuration with live derived status.
type View struct {
	Config
	Status Status `json:"status"`
}

// UpdateInput updates bot configuration fields selectively.
type UpdateInput struct {
	Enabled                   *bool       `json:"enabled,omitempty"`
	AutonomyPaused            *bool       `json:"autonomy_paused,omitempty"`
	DelegatedBy               *string     `json:"delegated_by,omitempty"`
	WakeSlotID                *string     `json:"wake_slot_id,omitempty"`
	QuietHours                *QuietHours `json:"quiet_hours,omitempty"`
	DailyWakeLimit            *int        `json:"daily_wake_limit,omitempty"`
	DailyTokenBudget          *int64      `json:"daily_token_budget,omitempty"`
	MinWakeIntervalSeconds    *int        `json:"min_wake_interval_seconds,omitempty"`
	HeartbeatEnabled          *bool       `json:"heartbeat_enabled,omitempty"`
	HeartbeatIntervalMinutes  *int        `json:"heartbeat_interval_minutes,omitempty"`
	HeartbeatPrompt           *string     `json:"heartbeat_prompt,omitempty"`
	ContextAutoCompact        *bool       `json:"context_auto_compact,omitempty"`
	ContextSoftLimitTokens    *int        `json:"context_soft_limit_tokens,omitempty"`
	ContextIdleRefreshMinutes *int        `json:"context_idle_refresh_minutes,omitempty"`
	IfMatch                   *int        `json:"-"`
}

// WakeInput triggers an immediate manual wake in the bot's home topic.
type WakeInput struct {
	Prompt string `json:"prompt,omitempty"`
	SlotID string `json:"slot_id,omitempty"`
}

// Memory is the persistent compact MEMORY.md document for a bot.
type Memory struct {
	WorkspaceID    string     `json:"workspace_id"`
	AgentID        string     `json:"agent_id"`
	Content        string     `json:"content"`
	SizeBytes      int        `json:"size_bytes"`
	MaxBytes       int        `json:"max_bytes"`
	RemainingBytes int        `json:"remaining_bytes"`
	Version        int        `json:"version"`
	UpdatedByKind  string     `json:"updated_by_kind,omitempty"`
	UpdatedByID    string     `json:"updated_by_id,omitempty"`
	UpdatedAt      *time.Time `json:"updated_at,omitempty"`
}

// MemoryEntry is one structured long-term memory record (semantic, episodic, or procedural).
type MemoryEntry struct {
	ID            string     `json:"id"`
	WorkspaceID   string     `json:"workspace_id"`
	AgentID       string     `json:"agent_id"`
	Kind          string     `json:"kind"`
	Summary       string     `json:"summary"`
	Content       string     `json:"content"`
	Tags          []string   `json:"tags"`
	Importance    int        `json:"importance"`
	Pinned        bool       `json:"pinned"`
	Status        string     `json:"status"`
	SupersededBy  string     `json:"superseded_by,omitempty"`
	RecallCount   int        `json:"recall_count"`
	LastRecalled  *time.Time `json:"last_recalled_at,omitempty"`
	Retention     float64    `json:"retention"`
	SourceKind    string     `json:"source_kind"`
	SourceID      string     `json:"source_id,omitempty"`
	SourceTopicID string     `json:"source_topic_id,omitempty"`
	SourceRunID   string     `json:"source_run_id,omitempty"`
	Provenance    string     `json:"provenance,omitempty"`
	HasEmbedding  bool       `json:"has_embedding"`
	Version       int        `json:"version"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
	ArchivedAt    *time.Time `json:"archived_at,omitempty"`
}

// MemoryEntryCreateInput creates a new atomic long-term memory entry.
type MemoryEntryCreateInput struct {
	Kind          string   `json:"kind"`
	Summary       string   `json:"summary"`
	Content       string   `json:"content"`
	Tags          []string `json:"tags,omitempty"`
	Importance    int      `json:"importance,omitempty"`
	Pinned        bool     `json:"pinned,omitempty"`
	SupersedesID  string   `json:"supersedes_id,omitempty"`
	SourceTopicID string   `json:"source_topic_id,omitempty"`
}

// MemoryEntryUpdateInput partially updates an existing long-term memory entry.
type MemoryEntryUpdateInput struct {
	Kind       *string   `json:"kind,omitempty"`
	Summary    *string   `json:"summary,omitempty"`
	Content    *string   `json:"content,omitempty"`
	Tags       *[]string `json:"tags,omitempty"`
	Importance *int      `json:"importance,omitempty"`
	Pinned     *bool     `json:"pinned,omitempty"`
	Status     *string   `json:"status,omitempty"`
	IfMatch    *int      `json:"-"`
}

// MemoryEntryFilter scopes long-term memory listing.
type MemoryEntryFilter struct {
	Kind   string
	Status string
	Tag    string
	Pinned *bool
	Query  string
	Limit  int
}

// MemoryRecallInput queries long-term memory with hybrid relevance, decay, salience, and MMR.
type MemoryRecallInput struct {
	Query           string   `json:"query"`
	Kind            string   `json:"kind,omitempty"`
	Tags            []string `json:"tags,omitempty"`
	Limit           int      `json:"limit,omitempty"`
	IncludeArchived bool     `json:"include_archived,omitempty"`
	Reinforce       *bool    `json:"reinforce,omitempty"`
}

// MemoryRecallItem pairs a recalled memory entry with its score breakdown.
type MemoryRecallItem struct {
	Entry     MemoryEntry `json:"entry"`
	Score     float64     `json:"score"`
	Relevance float64     `json:"relevance"`
	Retention float64     `json:"retention"`
	Salience  float64     `json:"salience"`
}

// MemoryRecallResult is returned by POST /bot/memory/recall.
type MemoryRecallResult struct {
	Query          string             `json:"query"`
	Mode           string             `json:"mode"`
	CandidateCount int                `json:"candidate_count"`
	Items          []MemoryRecallItem `json:"items"`
}

// MemoryConsolidateInput configures an explicit memory consolidation pass.
type MemoryConsolidateInput struct {
	Distill bool `json:"distill,omitempty"`
}

// MemoryConsolidateResult reports what changed during a consolidation pass.
type MemoryConsolidateResult struct {
	ArchivedCount   int      `json:"archived_count"`
	SupersededCount int      `json:"superseded_count"`
	DistilledCount  int      `json:"distilled_count"`
	DistilledIDs    []string `json:"distilled_ids,omitempty"`
}

// Todo is one Open Work item tracked by a bot.
type Todo struct {
	ID            string     `json:"id"`
	WorkspaceID   string     `json:"workspace_id"`
	AgentID       string     `json:"agent_id"`
	Title         string     `json:"title"`
	Note          string     `json:"note"`
	Status        string     `json:"status"`
	DueAt         *time.Time `json:"due_at,omitempty"`
	FollowUpAt    *time.Time `json:"follow_up_at,omitempty"`
	CreatedByKind string     `json:"created_by_kind"`
	CreatedByID   string     `json:"created_by_id"`
	Version       int        `json:"version"`
	CreatedAt     time.Time  `json:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at"`
}

// TodoCreateInput creates a new Open Work item.
type TodoCreateInput struct {
	Title      string     `json:"title"`
	Note       string     `json:"note,omitempty"`
	DueAt      *time.Time `json:"due_at,omitempty"`
	FollowUpAt *time.Time `json:"follow_up_at,omitempty"`
}

// TodoUpdateInput partially updates an Open Work item.
type TodoUpdateInput struct {
	Title           *string    `json:"title,omitempty"`
	Note            *string    `json:"note,omitempty"`
	Status          *string    `json:"status,omitempty"`
	DueAt           *time.Time `json:"due_at,omitempty"`
	ClearDueAt      bool       `json:"clear_due_at,omitempty"`
	FollowUpAt      *time.Time `json:"follow_up_at,omitempty"`
	ClearFollowUpAt bool       `json:"clear_follow_up_at,omitempty"`
	IfMatch         *int       `json:"-"`
}

// Wakeup is one scheduled, active, silent, skipped, or completed bot activation.
type Wakeup struct {
	ID            string     `json:"id"`
	WorkspaceID   string     `json:"workspace_id"`
	AgentID       string     `json:"agent_id"`
	Source        string     `json:"source"`
	SourceID      string     `json:"source_id,omitempty"`
	Provenance    string     `json:"provenance,omitempty"`
	CreatedByKind string     `json:"created_by_kind,omitempty"`
	CreatedByID   string     `json:"created_by_id,omitempty"`
	OriginUserID  string     `json:"origin_user_id,omitempty"`
	TodoID        string     `json:"todo_id,omitempty"`
	Prompt        string     `json:"prompt"`
	SlotID        string     `json:"slot_id,omitempty"`
	ScheduledAt   time.Time  `json:"scheduled_at"`
	Status        string     `json:"status"`
	RunID         string     `json:"run_id,omitempty"`
	WorkItemID    string     `json:"work_item_id,omitempty"`
	Reason        string     `json:"reason,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	FinishedAt    *time.Time `json:"finished_at,omitempty"`
}

// FollowupCreateInput schedules a delayed one-time followup wakeup.
type FollowupCreateInput struct {
	Prompt      string     `json:"prompt"`
	ScheduledAt *time.Time `json:"scheduled_at,omitempty"`
	InSeconds   int        `json:"in_seconds,omitempty"`
	TodoID      string     `json:"todo_id,omitempty"`
	SlotID      string     `json:"slot_id,omitempty"`
}

// WakeupFilter scopes wakeup history listing.
type WakeupFilter struct {
	Source string
	Status string
	Limit  int
}

// FieldFilter checks one dotted JSON path with exact equality or case-insensitive substring match.
type FieldFilter struct {
	Path  string `json:"path"`
	Op    string `json:"op"`
	Value string `json:"value"`
}

// WatcherFilter defines optional zero-token pre-filtering rules applied after a digest change.
type WatcherFilter struct {
	Keywords     []string      `json:"keywords,omitempty"`
	FieldFilters []FieldFilter `json:"field_filters,omitempty"`
}

// WatcherConfig holds optional kind-specific probe settings (never store secrets here).
type WatcherConfig struct {
	Method         string            `json:"method,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	CWD            string            `json:"cwd,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
}

// Watcher is a zero-token change detector bound to a Bot.
type Watcher struct {
	ID                 string        `json:"id"`
	WorkspaceID        string        `json:"workspace_id"`
	AgentID            string        `json:"agent_id"`
	Name               string        `json:"name"`
	Kind               string        `json:"kind"`
	Target             string        `json:"target"`
	Config             WatcherConfig `json:"config"`
	Filter             WatcherFilter `json:"filter"`
	Prompt             string        `json:"prompt"`
	SlotID             string        `json:"slot_id,omitempty"`
	IntervalMinutes    int           `json:"interval_minutes"`
	Enabled            bool          `json:"enabled"`
	LastDigest         string        `json:"last_digest,omitempty"`
	LastCheckedAt      *time.Time    `json:"last_checked_at,omitempty"`
	LastChangedAt      *time.Time    `json:"last_changed_at,omitempty"`
	LastError          string        `json:"last_error,omitempty"`
	NextCheckAt        *time.Time    `json:"next_check_at,omitempty"`
	SkipUnchangedCount int64         `json:"skip_unchanged_count"`
	SkipFilteredCount  int64         `json:"skip_filtered_count"`
	TriggerCount       int64         `json:"trigger_count"`
	CreatedByKind      string        `json:"created_by_kind,omitempty"`
	CreatedByID        string        `json:"created_by_id,omitempty"`
	OriginUserID       string        `json:"origin_user_id,omitempty"`
	Version            int           `json:"version"`
	CreatedAt          time.Time     `json:"created_at"`
	UpdatedAt          time.Time     `json:"updated_at"`
}

// WatcherCreateInput creates a new zero-token change watcher for a Bot.
type WatcherCreateInput struct {
	Name            string        `json:"name"`
	Kind            string        `json:"kind"`
	Target          string        `json:"target"`
	Config          WatcherConfig `json:"config,omitempty"`
	Filter          WatcherFilter `json:"filter,omitempty"`
	Prompt          string        `json:"prompt,omitempty"`
	SlotID          string        `json:"slot_id,omitempty"`
	IntervalMinutes int           `json:"interval_minutes,omitempty"`
	Enabled         *bool         `json:"enabled,omitempty"`
}

// WatcherUpdateInput partially updates an existing Bot watcher.
type WatcherUpdateInput struct {
	Name            *string        `json:"name,omitempty"`
	Target          *string        `json:"target,omitempty"`
	Config          *WatcherConfig `json:"config,omitempty"`
	Filter          *WatcherFilter `json:"filter,omitempty"`
	Prompt          *string        `json:"prompt,omitempty"`
	SlotID          *string        `json:"slot_id,omitempty"`
	IntervalMinutes *int           `json:"interval_minutes,omitempty"`
	Enabled         *bool          `json:"enabled,omitempty"`
	IfMatch         *int           `json:"-"`
}

// WatcherRunResult summarizes one synchronous HTTP check, queued daemon dispatch, or daemon report.
type WatcherRunResult struct {
	Status   string  `json:"status"`
	Changed  bool    `json:"changed"`
	Digest   string  `json:"digest,omitempty"`
	Diff     string  `json:"diff,omitempty"`
	Reason   string  `json:"reason,omitempty"`
	Error    string  `json:"error,omitempty"`
	WakeupID string  `json:"wakeup_id,omitempty"`
	Watcher  Watcher `json:"watcher"`
}

// DaemonWatcherTask describes a command or file watcher assigned to a Daemon for local probing.
type DaemonWatcherTask struct {
	ID             string        `json:"id"`
	AgentID        string        `json:"agent_id"`
	Name           string        `json:"name"`
	Kind           string        `json:"kind"`
	Target         string        `json:"target"`
	Config         WatcherConfig `json:"config"`
	LastDigest     string        `json:"last_digest,omitempty"`
	LastSnapshot   string        `json:"last_snapshot,omitempty"`
	MaxBytes       int           `json:"max_bytes"`
	TimeoutSeconds int           `json:"timeout_seconds"`
}

// DaemonWatcherClaim is returned by POST /api/v1/machines/bot-watchers/claim.
type DaemonWatcherClaim struct {
	Assigned bool               `json:"assigned"`
	Watcher  *DaemonWatcherTask `json:"watcher,omitempty"`
}

// DaemonWatcherReport carries the SHA-256 digest and bounded snapshot/diff from a Daemon probe.
type DaemonWatcherReport struct {
	Digest   string `json:"digest,omitempty"`
	Snapshot string `json:"snapshot,omitempty"`
	Diff     string `json:"diff,omitempty"`
	Bytes    int    `json:"bytes,omitempty"`
	Error    string `json:"error,omitempty"`
}

// Webhook is a signed inbound webhook endpoint bound to a Bot (secret material is never included).
type Webhook struct {
	ID                string        `json:"id"`
	WorkspaceID       string        `json:"workspace_id"`
	AgentID           string        `json:"agent_id"`
	Name              string        `json:"name"`
	IngestPath        string        `json:"ingest_path,omitempty"`
	WebhookURL        string        `json:"webhook_url,omitempty"`
	SecretVersion     int           `json:"secret_version"`
	EventTypes        []string      `json:"event_types"`
	Keywords          []string      `json:"keywords"`
	FieldFilters      []FieldFilter `json:"field_filters"`
	Prompt            string        `json:"prompt"`
	SlotID            string        `json:"slot_id,omitempty"`
	Enabled           bool          `json:"enabled"`
	LastReceivedAt    *time.Time    `json:"last_received_at,omitempty"`
	LastTriggeredAt   *time.Time    `json:"last_triggered_at,omitempty"`
	SkipFilteredCount int64         `json:"skip_filtered_count"`
	TriggerCount      int64         `json:"trigger_count"`
	CreatedByKind     string        `json:"created_by_kind,omitempty"`
	CreatedByID       string        `json:"created_by_id,omitempty"`
	OriginUserID      string        `json:"origin_user_id,omitempty"`
	Version           int           `json:"version"`
	CreatedAt         time.Time     `json:"created_at"`
	UpdatedAt         time.Time     `json:"updated_at"`
}

// WebhookWithSecret is returned only once on webhook creation or secret rotation.
type WebhookWithSecret struct {
	Webhook
	Secret string `json:"secret"`
}

// WebhookCreateInput creates a new signed inbound webhook for a Bot.
type WebhookCreateInput struct {
	Name         string        `json:"name"`
	EventTypes   []string      `json:"event_types,omitempty"`
	Keywords     []string      `json:"keywords,omitempty"`
	FieldFilters []FieldFilter `json:"field_filters,omitempty"`
	Prompt       string        `json:"prompt,omitempty"`
	SlotID       string        `json:"slot_id,omitempty"`
	Enabled      *bool         `json:"enabled,omitempty"`
}

// WebhookUpdateInput partially updates a Bot inbound webhook without altering its secret.
type WebhookUpdateInput struct {
	Name         *string        `json:"name,omitempty"`
	EventTypes   *[]string      `json:"event_types,omitempty"`
	Keywords     *[]string      `json:"keywords,omitempty"`
	FieldFilters *[]FieldFilter `json:"field_filters,omitempty"`
	Prompt       *string        `json:"prompt,omitempty"`
	SlotID       *string        `json:"slot_id,omitempty"`
	Enabled      *bool          `json:"enabled,omitempty"`
	IfMatch      *int           `json:"-"`
}

// WebhookTestInput optionally overrides the event type and payload of a synthetic test event.
type WebhookTestInput struct {
	EventType string `json:"event_type,omitempty"`
	Payload   any    `json:"payload,omitempty"`
}

// WebhookDeliveryResult reports the outcome of an inbound or test webhook delivery.
type WebhookDeliveryResult struct {
	Status            string `json:"status"`
	Reason            string `json:"reason,omitempty"`
	WakeupID          string `json:"wakeup_id,omitempty"`
	DeliveryID        string `json:"delivery_id,omitempty"`
	EventType         string `json:"event_type,omitempty"`
	SignatureVerified bool   `json:"signature_verified,omitempty"`
}

// Takeover is a non-blocking human-in-the-loop assistance request posted in a Bot's home topic.
type Takeover struct {
	ID               string     `json:"id"`
	WorkspaceID      string     `json:"workspace_id"`
	AgentID          string     `json:"agent_id"`
	TopicID          string     `json:"topic_id"`
	RunID            string     `json:"run_id,omitempty"`
	MessageID        string     `json:"message_id,omitempty"`
	Reason           string     `json:"reason"`
	TargetURL        string     `json:"target_url,omitempty"`
	SessionName      string     `json:"session_name"`
	Status           string     `json:"status"`
	ControllerUserID string     `json:"controller_user_id,omitempty"`
	ControllerName   string     `json:"controller_name,omitempty"`
	ResolvedByUserID string     `json:"resolved_by_user_id,omitempty"`
	ResolvedByName   string     `json:"resolved_by_name,omitempty"`
	Note             string     `json:"note,omitempty"`
	ResumeWakeupID   string     `json:"resume_wakeup_id,omitempty"`
	Provenance       string     `json:"-"`
	CreatedByKind    string     `json:"created_by_kind"`
	CreatedByID      string     `json:"created_by_id,omitempty"`
	OriginUserID     string     `json:"origin_user_id,omitempty"`
	Version          int        `json:"version"`
	ExpiresAt        time.Time  `json:"expires_at"`
	TakenOverAt      *time.Time `json:"taken_over_at,omitempty"`
	ResolvedAt       *time.Time `json:"resolved_at,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

// TakeoverCreateInput creates a pending human takeover card in a Bot's home topic.
type TakeoverCreateInput struct {
	Reason           string `json:"reason"`
	TargetURL        string `json:"target_url,omitempty"`
	SessionName      string `json:"session_name,omitempty"`
	ExpiresInSeconds int    `json:"expires_in_seconds,omitempty"`
}

// TakeoverResolveInput carries an optional human note when completing, skipping, or cancelling a takeover.
type TakeoverResolveInput struct {
	Note string `json:"note,omitempty"`
}

// TakeoverFilter scopes takeover listing for a Bot.
type TakeoverFilter struct {
	Status string
	Limit  int
}

// StageTarget describes an authorized remote browser/desktop relay target for a Bot.
type StageTarget struct {
	WorkspaceID string `json:"workspace_id"`
	AgentID     string `json:"agent_id"`
	AgentName   string `json:"agent_name"`
	MachineID   string `json:"machine_id"`
	MachineName string `json:"machine_name"`
	SessionName string `json:"session_name"`
	TakeoverID  string `json:"takeover_id,omitempty"`
	UserID      string `json:"user_id"`
	UserName    string `json:"user_name"`
	IsManager   bool   `json:"is_manager"`
}

func invalid(field, reason string) error {
	return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": field, "reason": reason})
}

func conflict(reason string, extra ...map[string]any) error {
	details := map[string]any{"reason": reason}
	for _, m := range extra {
		for k, v := range m {
			details[k] = v
		}
	}
	return v1.NewAPIError(v1.ErrConflict, details)
}

func notFound(resource string) error {
	return v1.NewAPIError(v1.ErrNotFound, map[string]any{"resource": resource})
}

func forbidden(reason string) error {
	return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": reason})
}

func unavailable() error {
	return v1.NewAPIError(v1.ErrUnavailable, nil)
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func earliestTime(candidates ...*time.Time) *time.Time {
	var best *time.Time
	for _, c := range candidates {
		if c == nil || c.IsZero() {
			continue
		}
		u := c.UTC()
		if best == nil || u.Before(*best) {
			copyU := u
			best = &copyU
		}
	}
	return best
}

func validateSlotExists(a agent.Agent, slotID string) error {
	slotID = strings.TrimSpace(slotID)
	if slotID == "" {
		return nil
	}
	if len(slotID) > MaxSlotIDLength {
		return invalid("slot_id", "too_long")
	}
	if len(a.RuntimePool.Slots) == 0 {
		if slotID == "slot-1" {
			return nil
		}
		return invalid("slot_id", fmt.Sprintf("unknown_slot:%s", slotID))
	}
	for _, slot := range a.RuntimePool.Slots {
		if slot.ID == slotID {
			return nil
		}
	}
	return invalid("slot_id", "unknown_slot")
}
