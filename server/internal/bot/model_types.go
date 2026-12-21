package bot

import (
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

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
	DesktopPreference        string     `json:"desktop_preference"`
	DesktopSource            string     `json:"desktop_source"`
	DesktopMachineID         string     `json:"desktop_machine_id,omitempty"`
	NextHeartbeatAt          *time.Time `json:"next_heartbeat_at,omitempty"`
	Version                  int        `json:"version"`
	CreatedAt                *time.Time `json:"created_at,omitempty"`
	UpdatedAt                *time.Time `json:"updated_at,omitempty"`
}

// Status holds the fact-derived operational projection for a bot.
type Status struct {
	State                string                       `json:"state"`
	NextWakeAt           *time.Time                   `json:"next_wake_at,omitempty"`
	TodayWakeCount       int                          `json:"today_wake_count"`
	TodayTokenUsage      int64                        `json:"today_token_usage"`
	OpenTodoCount        int                          `json:"open_todo_count"`
	PendingFollowupCount int                          `json:"pending_followup_count"`
	RoutineCount         int                          `json:"routine_count"`
	WatcherCount         int                          `json:"watcher_count"`
	WebhookCount         int                          `json:"webhook_count"`
	TodayZeroTokenSkips  int                          `json:"today_zero_token_skips"`
	PendingApprovalCount int                          `json:"pending_approval_count"`
	PendingTakeoverCount int                          `json:"pending_takeover_count"`
	ActiveTakeoverID     string                       `json:"active_takeover_id,omitempty"`
	ActiveTakeoverStatus string                       `json:"active_takeover_status,omitempty"`
	ActiveRunID          string                       `json:"active_run_id,omitempty"`
	ActiveRunTopicID     string                       `json:"active_run_topic_id,omitempty"`
	ActiveRunTopicTitle  string                       `json:"active_run_topic_title,omitempty"`
	ActiveRunStartedAt   *time.Time                   `json:"active_run_started_at,omitempty"`
	ActiveWakeupSource   string                       `json:"active_wakeup_source,omitempty"`
	LastWakeAt           *time.Time                   `json:"last_wake_at,omitempty"`
	LastWakeStatus       string                       `json:"last_wake_status,omitempty"`
	MemoryBytes          int                          `json:"memory_bytes"`
	MemoryMaxBytes       int                          `json:"memory_max_bytes"`
	MemoryEntryCount     int                          `json:"memory_entry_count"`
	BrowserSession       string                       `json:"browser_session"`
	VirtualDesktop       *v1.BotVirtualDesktopSummary `json:"virtual_desktop,omitempty"`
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
	DesktopPreference        *string     `json:"desktop_preference,omitempty"`
	DesktopSource            *string     `json:"desktop_source,omitempty"`
	DesktopMachineID         *string     `json:"desktop_machine_id,omitempty"`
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
