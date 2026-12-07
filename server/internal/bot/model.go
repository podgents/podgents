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
	WakeupFailed            = "failed"
	WakeupCancelled         = "cancelled"
)

// Open Work todo statuses recorded in agent_bot_todos.
const (
	TodoOpen      = "open"
	TodoDone      = "done"
	TodoCancelled = "cancelled"
)

// Default guardrail values and upper bounds.
const (
	DefaultDailyWakeLimit           = 48
	MaxDailyWakeLimit               = 10000
	DefaultDailyTokenBudget         = 0
	DefaultMinWakeIntervalSeconds   = 60
	MaxMinWakeIntervalSeconds       = 86400
	DefaultHeartbeatIntervalMinutes = 60
	MinHeartbeatIntervalMinutes     = 5
	MaxHeartbeatIntervalMinutes     = 10080
	DefaultMemoryMaxBytes           = 8192
	MaxPendingFollowups             = 32
	MaxTodoTitleRunes               = 200
	MaxTodoNoteRunes                = 4000
	MaxWakeupPromptRunes            = 4000
	MaxHeartbeatPromptRunes         = 4000
	MaxSlotIDLength                 = 64
	DefaultSchedulerInterval        = 15 * time.Second
	StaleWakeupOrphanGrace          = 5 * time.Minute
	DefaultQuietStart               = "22:00"
	DefaultQuietEnd                 = "08:00"
	DefaultQuietTimezone            = "UTC"
	DefaultHeartbeatPrompt          = "检查待办事项、长期记忆与近期状态；若无需要处理或汇报的实质进展，仅输出 NO_REPLY。"
	DefaultManualWakePrompt         = "收到手动唤醒指令，请检查当前待办事项、记忆与最新对话并决定下一步行动。"
)

var (
	hhmmPattern = regexp.MustCompile(`^([01][0-9]|2[0-3]):([0-5][0-9])$`)
	validSource = map[string]bool{
		SourceFollowup:   true,
		SourceRoutine:    true,
		SourceHeartbeat:  true,
		SourceAlert:      true,
		SourceManualWake: true,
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
		WakeupFailed:            true,
		WakeupCancelled:         true,
	}
	validTodoStatus = map[string]bool{
		TodoOpen:      true,
		TodoDone:      true,
		TodoCancelled: true,
	}
)

// Actor identifies who invoked a Bot read or write operation.
type Actor struct {
	Kind       string // "user" | "agent" | "system"
	ID         string
	UserID     string
	ManagesAny bool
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

// StateFacts holds the raw runtime facts used to derive a bot's current state without guesswork.
type StateFacts struct {
	AgentEnabled     bool
	AgentArchived    bool
	BotEnabled       bool
	Offline          bool
	Working          bool
	Queued           bool
	PendingApprovals int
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
	if f.PendingApprovals > 0 {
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
	AgentID                  string     `json:"agent_id"`
	WorkspaceID              string     `json:"workspace_id"`
	Configured               bool       `json:"configured"`
	Enabled                  bool       `json:"enabled"`
	AutonomyPaused           bool       `json:"autonomy_paused"`
	DelegatedBy              string     `json:"delegated_by,omitempty"`
	DelegatedByName          string     `json:"delegated_by_name,omitempty"`
	HomeTopicID              string     `json:"home_topic_id,omitempty"`
	WakeSlotID               string     `json:"wake_slot_id"`
	QuietHours               QuietHours `json:"quiet_hours"`
	DailyWakeLimit           int        `json:"daily_wake_limit"`
	DailyTokenBudget         int64      `json:"daily_token_budget"`
	MinWakeIntervalSeconds   int        `json:"min_wake_interval_seconds"`
	HeartbeatEnabled         bool       `json:"heartbeat_enabled"`
	HeartbeatIntervalMinutes int        `json:"heartbeat_interval_minutes"`
	HeartbeatPrompt          string     `json:"heartbeat_prompt"`
	NextHeartbeatAt          *time.Time `json:"next_heartbeat_at,omitempty"`
	Version                  int        `json:"version"`
	CreatedAt                *time.Time `json:"created_at,omitempty"`
	UpdatedAt                *time.Time `json:"updated_at,omitempty"`
}

// Status holds the fact-derived operational projection for a bot.
type Status struct {
	State                string     `json:"state"`
	NextWakeAt           *time.Time `json:"next_wake_at,omitempty"`
	TodayWakeCount       int        `json:"today_wake_count"`
	TodayTokenUsage      int64      `json:"today_token_usage"`
	OpenTodoCount        int        `json:"open_todo_count"`
	PendingFollowupCount int        `json:"pending_followup_count"`
	RoutineCount         int        `json:"routine_count"`
	PendingApprovalCount int        `json:"pending_approval_count"`
	ActiveRunID          string     `json:"active_run_id,omitempty"`
	ActiveRunStartedAt   *time.Time `json:"active_run_started_at,omitempty"`
	ActiveWakeupSource   string     `json:"active_wakeup_source,omitempty"`
	LastWakeAt           *time.Time `json:"last_wake_at,omitempty"`
	LastWakeStatus       string     `json:"last_wake_status,omitempty"`
	MemoryBytes          int        `json:"memory_bytes"`
	MemoryMaxBytes       int        `json:"memory_max_bytes"`
	BrowserSession       string     `json:"browser_session"`
}

// View combines persisted bot configuration with live derived status.
type View struct {
	Config
	Status Status `json:"status"`
}

// UpdateInput updates bot configuration fields selectively.
type UpdateInput struct {
	Enabled                  *bool       `json:"enabled,omitempty"`
	AutonomyPaused           *bool       `json:"autonomy_paused,omitempty"`
	DelegatedBy              *string     `json:"delegated_by,omitempty"`
	WakeSlotID               *string     `json:"wake_slot_id,omitempty"`
	QuietHours               *QuietHours `json:"quiet_hours,omitempty"`
	DailyWakeLimit           *int        `json:"daily_wake_limit,omitempty"`
	DailyTokenBudget         *int64      `json:"daily_token_budget,omitempty"`
	MinWakeIntervalSeconds   *int        `json:"min_wake_interval_seconds,omitempty"`
	HeartbeatEnabled         *bool       `json:"heartbeat_enabled,omitempty"`
	HeartbeatIntervalMinutes *int        `json:"heartbeat_interval_minutes,omitempty"`
	HeartbeatPrompt          *string     `json:"heartbeat_prompt,omitempty"`
	IfMatch                  *int        `json:"-"`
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
