// Package bot implements always-on Bot mode layered onto existing agents:
// lifecycle configuration, fact-derived status, persistent MEMORY.md, Open Work
// todos, delayed follow-ups, periodic heartbeats, guardrails, and wakeup history.
package bot

import (
	"time"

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
	DefaultMemoryMaxBytes               = 32768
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
	DefaultHeartbeatPrompt              = "检查待办事项、长期记忆与近期状态；若有值得沉淀的长期偏好/经验或需替代的过时记忆可静默整理；若无需要处理或汇报的实质进展，仅输出 NO_REPLY。"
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
	validSource = map[string]bool{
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
