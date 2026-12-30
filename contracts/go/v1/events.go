package v1

import (
	"encoding/json"
	"sort"
)

// EventType is the stable identifier for an event type, used in envelopes and the JSON Schema index.
type EventType string

// Event type list. Events are the only channel for what happened between frontend and backend:
// Agent state, message state, and release progress in the UI must be derived from these events;
// fixed timers must not fake progress.
//
// Naming: <resource>.<past fact>, all past tense; one fact event per business action,
// with display state derived by clients via contracts such as DerivePresence/DeriveRoundSilence.
const (
	// Message lifecycle.
	EventMessageCreated    EventType = "message.created"
	EventMessageDelivered  EventType = "message.delivered"
	EventMessageProcessed  EventType = "message.processed"
	EventMessageFailed     EventType = "message.failed"
	EventMessageWithdrawn  EventType = "message.withdrawn"
	EventMessageInteracted EventType = "message.interacted"

	// Discussion rounds.
	EventRoundOpened EventType = "round.opened"
	EventRoundEnded  EventType = "round.ended"
	EventRoundSilent EventType = "round.silent"

	// Runs and attempts.
	EventRunQueued        EventType = "run.queued"
	EventRunLeased        EventType = "run.leased"
	EventRunStarted       EventType = "run.started"
	EventRunInputAppended EventType = "run.input_appended"
	EventRunProgress      EventType = "run.progress"
	EventRunWaiting       EventType = "run.waiting"
	EventRunSucceeded     EventType = "run.succeeded"
	EventRunFailed        EventType = "run.failed"
	// EventRunCancelled means the user aborted the run: a human decision, not a failure; do not show "retry".
	EventRunCancelled     EventType = "run.cancelled"
	EventRunNoReply       EventType = "run.no_reply"
	EventRunResultUnknown EventType = "run.result_unknown"

	// One-time privilege approvals.
	EventOperationRequested EventType = "operation.requested"
	EventOperationDecided   EventType = "operation.decided"
	EventOperationExpired   EventType = "operation.expired"
	EventOperationVoided    EventType = "operation.voided"
	EventOperationResult    EventType = "operation.result"

	// Apps, builds, and config.
	EventAppVersionCreated    EventType = "app.version.created"
	EventAppBuildStageChanged EventType = "app.build.stage_changed"
	EventAppBuildFinished     EventType = "app.build.finished"
	EventAppConfigSaved       EventType = "app.config.saved"

	// App releases.
	EventReleaseCreated       EventType = "release.created"
	EventReleasePrecheckDone  EventType = "release.precheck_done"
	EventReleaseStageChanged  EventType = "release.stage_changed"
	EventReleaseTargetChanged EventType = "release.target_changed"
	EventReleaseFinished      EventType = "release.finished"

	// Bots.
	EventBotUpdated            EventType = "bot.updated"
	EventBotMemoryUpdated      EventType = "bot.memory.updated"
	EventBotMemoryEntryUpdated EventType = "bot.memory_entry.updated"
	EventBotTodoUpdated        EventType = "bot.todo.updated"
	EventBotWakeupUpdated      EventType = "bot.wakeup.updated"
	EventBotWatcherUpdated     EventType = "bot.watcher.updated"
	EventBotWebhookUpdated     EventType = "bot.webhook.updated"
	EventBotTakeoverUpdated    EventType = "bot.takeover.updated"

	// Agent integrations.
	EventAgentIntegrationUpdated EventType = "agent.integration.updated"

	// Projects and project tasks.
	EventProjectUpdated     EventType = "project.updated"
	EventProjectTaskUpdated EventType = "project.task.updated"
)

// MessageCreatedPayload: a user/Agent message was persisted. kind distinguishes human/agent/system.
type MessageCreatedPayload struct {
	Kind       string `json:"kind" jsonschema:"enum=user,enum=agent,enum=system"`
	AuthorID   string `json:"author_id"`
	BodyFormat string `json:"body_format" jsonschema:"enum=markdown,enum=code,enum=attachment_only"`
	AgentRunID string `json:"agent_run_id,omitempty"`
	VisibleTo  string `json:"visible_to" jsonschema:"enum=participants,enum=workspace"`
}

// MessageDeliveredPayload: the message reached the target Agent's current run or queue (not yet processed).
type MessageDeliveredPayload struct {
	Status          MessageState `json:"status"`
	AppendedToRunID string       `json:"appended_to_run_id,omitempty"`
	QueuedForRunID  string       `json:"queued_for_run_id,omitempty"`
}

// MessageProcessedPayload: the target Agent processed up to this message; watermark is that Agent's input watermark.
type MessageProcessedPayload struct {
	Watermark int64  `json:"watermark"`
	RunID     string `json:"run_id,omitempty"`
	// Reply false means the Agent chose not to speak (run.no_reply) and does not enter the chat.
	Reply bool `json:"reply"`
}

// MessageFailedPayload: message send/upload failed; the client keeps the input and may retry.
type MessageFailedPayload struct {
	Code      ErrorCode `json:"code"`
	Retryable bool      `json:"retryable"`
}

// MessageWithdrawnPayload: the author withdrew an unread message before any agent read it.
type MessageWithdrawnPayload struct {
	WithdrawnBy string `json:"withdrawn_by"`
}

// MessageInteractedPayload: a user submitted an interactive block (form, confirm, or checklist) on a message.
type MessageInteractedPayload struct {
	BlockID        string `json:"block_id"`
	Kind           string `json:"kind" jsonschema:"enum=form,enum=confirm,enum=checklist"`
	ActorID        string `json:"actor_id"`
	ReplyMessageID string `json:"reply_message_id,omitempty"`
}

// RoundOpenedPayload: a new discussion round opened. trigger identifies who started it.
type RoundOpenedPayload struct {
	TriggerMessageID string `json:"trigger_message_id"`
	Mode             string `json:"mode" jsonschema:"enum=directed,enum=free"`
}

// RoundEndedPayload: the user ended automatic replies for this round (topic state unchanged, in-flight runs not cancelled).
type RoundEndedPayload struct {
	EndedBy   string `json:"ended_by"`
	InFlight  int    `json:"in_flight"`
	Cancelled int    `json:"cancelled_free_replies"`
}

// RoundSilentPayload: the round is silent: all participating Agents processed the current message and nothing is running or queued.
// Silence is a derived result, not topic completion.
type RoundSilentPayload struct {
	Watermark int64 `json:"watermark"`
}

// RunQueuedPayload: logical work was enqueued.
type RunQueuedPayload struct {
	CorrelationID string `json:"correlation_id"`
	QueuePosition int    `json:"queue_position"`
	// retried means a user asked a finished failed or unverified run to run again.
	Reason string `json:"reason" jsonschema:"enum=capacity,enum=serial_topic_agent,enum=round_ended_pending,enum=retried,enum=failover"`
}

// RunLeasedPayload: a Daemon leased the run. lease_expires_at is UTC.
type RunLeasedPayload struct {
	LeaseExpiresAt string `json:"lease_expires_at"`
	DaemonInstance string `json:"daemon_instance"`
}

// RunStartedPayload: the run actually started.
type RunStartedPayload struct {
	Tool         string `json:"tool" jsonschema:"enum=claude-code, enum=codex, enum=pi, enum=gemini, enum=qoder, enum=qoderclicn, enum=cursor, enum=codebuddy, enum=qwen, enum=kimi, enum=copilot, enum=opencode, enum=deveco, enum=codearts, enum=openclaw, enum=hermes, enum=reasonix, enum=kiro, enum=traecli, enum=grok, enum=antigravity, enum=qwenpaw, enum=mcode, enum=dsh, enum=dim, enum=zeroclaw, enum=cline, enum=kilo, enum=goose, enum=command-code, enum=mistral-vibe, enum=crush"`
	ToolVersion  string `json:"tool_version"`
	Model        string `json:"model"`
	SessionReuse string `json:"session_reuse" jsonschema:"enum=resumed,enum=rebuilt,enum=new"`
	DirReuse     string `json:"dir_reuse" jsonschema:"enum=resumed,enum=recreated,enum=new"`
	// ContextGap discloses the gap when the session/directory cannot be restored; silently using a wrong directory is not allowed.
	ContextGap string `json:"context_gap,omitempty"`
}

// RunInputAppendedPayload: input appended during a run; queued means the tool cannot append and continues after the run ends.
type RunInputAppendedPayload struct {
	MessageID string `json:"message_id"`
	Mode      string `json:"mode" jsonschema:"enum=appended,enum=queued"`
	Watermark int64  `json:"watermark"`
}

// RunProgressPayload: tool call and phase progress. Exposes only visible events, no hidden reasoning.
type RunProgressPayload struct {
	Phase      string `json:"phase" jsonschema:"enum=thinking,enum=tool_call,enum=tool_result"`
	ToolCallID string `json:"tool_call_id,omitempty"`
	ToolName   string `json:"tool_name,omitempty"`
	SummaryKey string `json:"summary_key,omitempty"`
	ElapsedMS  int64  `json:"elapsed_ms,omitempty"`
}

// RunCancelledPayload: the user aborted the run. cancelled_by identifies the user who cancelled.
type RunCancelledPayload struct {
	AttemptID   string `json:"attempt_id,omitempty"`
	CancelledBy string `json:"cancelled_by,omitempty"`
	// InFlight reports whether the executor was still running at cancellation: true means the state settles after the executor finishes.
	InFlight bool `json:"in_flight,omitempty"`
}

// RunWaitingPayload: progress needs an external condition: machine offline, tool not authenticated/installed, or awaiting reconciliation.
type RunWaitingPayload struct {
	Reason    string `json:"reason" jsonschema:"enum=machine_offline,enum=tool_not_installed,enum=tool_not_authenticated,enum=tool_version_unsupported,enum=reconciling,enum=capacity"`
	DetailKey string `json:"detail_key,omitempty"`
}

// RunSucceededPayload: the run succeeded. Missing usage fields mean the tool did not report them, not zero.
type RunSucceededPayload struct {
	AttemptID       string `json:"attempt_id"`
	DurationMS      int64  `json:"duration_ms"`
	Usage           *Usage `json:"usage,omitempty"`
	ResultMessageID string `json:"result_message_id,omitempty"`
}

// Usage keeps raw and normalized fields separate; cache is part of input.
type Usage struct {
	InputTokens         *int64 `json:"input_tokens,omitempty"`
	OutputTokens        *int64 `json:"output_tokens,omitempty"`
	CacheReadTokens     *int64 `json:"cache_read_tokens,omitempty"`
	CacheCreationTokens *int64 `json:"cache_creation_tokens,omitempty"`
	// ContextTokens is the last LLM step's total input size (including cache), representing live session occupancy.
	ContextTokens *int64 `json:"context_tokens,omitempty"`
	// ContextWindow is the tool-reported model context window in tokens when available.
	ContextWindow *int64 `json:"context_window,omitempty"`
	// InitialInputTokens is the first LLM step's total input size in this attempt for cross-turn cache probing.
	InitialInputTokens *int64 `json:"initial_input_tokens,omitempty"`
	// InitialCacheReadTokens is the first LLM step's cached input tokens in this attempt.
	InitialCacheReadTokens *int64 `json:"initial_cache_read_tokens,omitempty"`
	// CacheTTLSeconds is the provider-reported ephemeral cache TTL tier in seconds (for example 300 or 3600).
	CacheTTLSeconds *int64 `json:"cache_ttl_seconds,omitempty"`
	// Completeness partial means some fields are missing; stats must not fill them with 0.
	Completeness string `json:"completeness" jsonschema:"enum=complete,enum=partial,enum=missing"`
}

// RunFailedPayload: failures must include stage and recoverability so the UI can offer a continue entry.
type RunFailedPayload struct {
	AttemptID    string    `json:"attempt_id"`
	Code         ErrorCode `json:"code"`
	FailureStage string    `json:"failure_stage" jsonschema:"enum=lease,enum=spawn,enum=tool,enum=auth,enum=context,enum=quota,enum=report,enum=unknown"`
	Retryable    bool      `json:"retryable"`
	ContinueKey  string    `json:"continue_key,omitempty"`
}

// RunNoReplyPayload: the Agent chose not to speak: no chat message, no other Agent triggered, but usage still counts.
type RunNoReplyPayload struct {
	Watermark int64  `json:"watermark"`
	Usage     *Usage `json:"usage,omitempty"`
}

// RunResultUnknownPayload: result unknown (an external action may have taken effect): verify first, do not blindly replay.
type RunResultUnknownPayload struct {
	AttemptID  string `json:"attempt_id"`
	VerifyKey  string `json:"verify_key"`
	ExternalOp string `json:"external_operation_id,omitempty"`
}

// OperationRequestedPayload: one-time privilege request bound to target, params digest, and logical operation.
type OperationRequestedPayload struct {
	PermissionPoint string `json:"permission_point"`
	TargetResource  string `json:"target_resource"`
	ParamsDigest    string `json:"params_digest"`
	ExpiresAt       string `json:"expires_at"`
	SummaryKey      string `json:"summary_key"`
}

// OperationDecidedPayload: approved or rejected; an approval is valid only for this operation_id.
type OperationDecidedPayload struct {
	Decision     string `json:"decision" jsonschema:"enum=approved,enum=rejected"`
	DecidedBy    string `json:"decided_by"`
	ApproverRole string `json:"approver_role" jsonschema:"enum=superadmin,enum=admin,enum=member"`
}

// OperationExpiredPayload: the request expired; a late approval must not revive it.
type OperationExpiredPayload struct {
	Reason string `json:"reason" jsonschema:"enum=ttl,enum=run_finished,enum=params_changed,enum=permission_revoked"`
}

// OperationVoidedPayload: the request was voided because the run ended, params changed, or permission was revoked.
type OperationVoidedPayload struct {
	Reason string `json:"reason" jsonschema:"enum=run_finished,enum=params_changed,enum=permission_revoked"`
}

// OperationResultPayload: actual result of the privileged operation; explicitly unknown when unclear.
type OperationResultPayload struct {
	State            OperationState `json:"state"`
	Code             ErrorCode      `json:"code,omitempty"`
	ExternalEvidence string         `json:"external_evidence,omitempty"`
}

// AppVersionCreatedPayload: an app version was created: source builds pin the commit, existing images pin the digest.
// Emitted only on a successful build/resolve; failed builds produce no deployable version.
type AppVersionCreatedPayload struct {
	Source       string `json:"source" jsonschema:"enum=git,enum=image"`
	CommitSHA    string `json:"commit_sha,omitempty"`
	ImageDigest  string `json:"image_digest"`
	ImageRef     string `json:"image_ref"`
	Architecture string `json:"architecture,omitempty"`
	OS           string `json:"os,omitempty"`
	BuildID      string `json:"build_id,omitempty"`
}

// AppBuildStageChangedPayload: build stage changed: queued, preparing, resolving, building, pushing, inspecting.
type AppBuildStageChangedPayload struct {
	Stage string `json:"stage" jsonschema:"enum=queued,enum=preparing,enum=resolving,enum=building,enum=pushing,enum=inspecting,enum=succeeded,enum=failed"`
	Kind  string `json:"kind,omitempty" jsonschema:"enum=build,enum=image"`
	// RetryOf is the original build this retry targets; retries reuse the same params snapshot.
	RetryOf string `json:"retry_of,omitempty"`
}

// AppBuildFinishedPayload: final build state. Failed/unknown builds produce no version and must not appear deployable.
type AppBuildFinishedPayload struct {
	State        string `json:"state" jsonschema:"enum=succeeded,enum=failed,enum=cancelled,enum=unknown"`
	Stage        string `json:"stage,omitempty"`
	AppVersionID string `json:"app_version_id,omitempty"`
	Code         string `json:"code,omitempty"`
	Message      string `json:"message,omitempty"`
}

// AppConfigSavedPayload: an app environment config version was saved; pending means it is not yet effective on all targets.
type AppConfigSavedPayload struct {
	EnvironmentID string `json:"environment_id"`
	ConfigVersion int64  `json:"config_version"`
	AppVersionID  string `json:"app_version_id"`
	DeployIntent  bool   `json:"deploy_intent"`
	Pending       bool   `json:"pending"`
}

// ReleaseCreatedPayload: a release record was created; the snapshot is fixed at creation.
type ReleaseCreatedPayload struct {
	AppID            string   `json:"app_id"`
	EnvironmentID    string   `json:"environment_id"`
	AppVersionID     string   `json:"app_version_id"`
	AppConfigVersion int64    `json:"app_config_version"`
	TargetIDs        []string `json:"target_ids"`
	Intent           string   `json:"intent" jsonschema:"enum=deploy,enum=rollback,enum=retry_failed"`
	SnapshotDigest   string   `json:"snapshot_digest"`
}

// ReleasePrecheckDonePayload: prechecks list all missing items together; on failure no operation starts.
type ReleasePrecheckDonePayload struct {
	OK      bool        `json:"ok"`
	Reasons []ErrorCode `json:"reasons,omitempty"`
}

// ReleaseStageChangedPayload: release stage: preparing, deploying, verifying health, verifying ingress, finished.
type ReleaseStageChangedPayload struct {
	Stage string `json:"stage" jsonschema:"enum=preparing,enum=deploying,enum=verifying_health,enum=verifying_ingress,enum=finished"`
}

// ReleaseTargetChangedPayload: per-target result; retry retries only failed targets with the original snapshot.
type ReleaseTargetChangedPayload struct {
	TargetState     TargetState `json:"state"`
	EffectiveConfig int64       `json:"effective_config_version,omitempty"`
	Health          string      `json:"health" jsonschema:"enum=unknown,enum=ready,enum=not_ready"`
	Ingress         string      `json:"ingress" jsonschema:"enum=unknown,enum=ready,enum=not_ready,enum=not_configured"`
	RetryOfTarget   bool        `json:"retry_of_target,omitempty"`
	Code            ErrorCode   `json:"code,omitempty"`
}

// ReleaseFinishedPayload: overall result; partial success must not display as success.
type ReleaseFinishedPayload struct {
	State   ReleaseState `json:"state"`
	Exited  []string     `json:"exited_target_ids,omitempty"`
	Reasons []ErrorCode  `json:"reasons,omitempty"`
}

// BotUpdatedPayload: a bot's mode, pause state, or configuration changed.
type BotUpdatedPayload struct {
	Enabled        bool   `json:"enabled"`
	AutonomyPaused bool   `json:"autonomy_paused"`
	State          string `json:"state" jsonschema:"enum=disabled,enum=offline,enum=working,enum=queued,enum=needs_you,enum=budget_reached,enum=paused,enum=sleeping"`
	HomeTopicID    string `json:"home_topic_id,omitempty"`
	Version        int    `json:"version"`
}

// BotMemoryUpdatedPayload: a bot's persistent memory document was updated or cleared.
type BotMemoryUpdatedPayload struct {
	SizeBytes     int    `json:"size_bytes"`
	MaxBytes      int    `json:"max_bytes"`
	Version       int    `json:"version"`
	UpdatedByKind string `json:"updated_by_kind" jsonschema:"enum=user,enum=agent,enum=system"`
	UpdatedByID   string `json:"updated_by_id"`
}

// BotMemoryEntryUpdatedPayload: a bot long-term memory entry was created, updated, deleted, or consolidated.
type BotMemoryEntryUpdatedPayload struct {
	EntryID string `json:"entry_id,omitempty"`
	Action  string `json:"action" jsonschema:"enum=created,enum=updated,enum=deleted,enum=consolidated"`
	Kind    string `json:"kind,omitempty" jsonschema:"enum=semantic,enum=episodic,enum=procedural"`
	Status  string `json:"status,omitempty" jsonschema:"enum=active,enum=superseded,enum=archived"`
	Version int    `json:"version,omitempty"`
}

// BotTodoUpdatedPayload: a bot open-work item was created, updated, or deleted.
type BotTodoUpdatedPayload struct {
	TodoID  string `json:"todo_id"`
	Action  string `json:"action" jsonschema:"enum=created,enum=updated,enum=deleted"`
	Status  string `json:"status,omitempty" jsonschema:"enum=open,enum=done,enum=cancelled"`
	Version int    `json:"version,omitempty"`
}

// BotWakeupUpdatedPayload: a bot wakeup record was created or transitioned state.
type BotWakeupUpdatedPayload struct {
	WakeupID string `json:"wakeup_id"`
	Source   string `json:"source" jsonschema:"enum=followup,enum=routine,enum=heartbeat,enum=alert,enum=manual_wake,enum=watcher,enum=webhook,enum=takeover"`
	Status   string `json:"status" jsonschema:"enum=scheduled,enum=queued,enum=running,enum=completed,enum=silent,enum=skipped_quiet_hours,enum=skipped_budget,enum=skipped_done,enum=skipped_unchanged,enum=skipped_filtered,enum=failed,enum=cancelled"`
	RunID    string `json:"run_id,omitempty"`
	TodoID   string `json:"todo_id,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// BotWatcherUpdatedPayload: a bot change watcher was created, updated, checked, or deleted.
type BotWatcherUpdatedPayload struct {
	WatcherID string `json:"watcher_id"`
	Action    string `json:"action" jsonschema:"enum=created,enum=updated,enum=checked,enum=deleted"`
	Kind      string `json:"kind,omitempty" jsonschema:"enum=http,enum=command,enum=file"`
	Enabled   bool   `json:"enabled"`
	Version   int    `json:"version,omitempty"`
}

// BotWebhookUpdatedPayload: a bot inbound webhook was created, updated, rotated, or deleted (never contains secrets or path tokens).
type BotWebhookUpdatedPayload struct {
	WebhookID string `json:"webhook_id"`
	Action    string `json:"action" jsonschema:"enum=created,enum=updated,enum=secret_rotated,enum=deleted"`
	Enabled   bool   `json:"enabled"`
	Version   int    `json:"version,omitempty"`
}

// BotTakeoverUpdatedPayload: a bot human-takeover request was created or transitioned state.
type BotTakeoverUpdatedPayload struct {
	TakeoverID       string `json:"takeover_id"`
	Action           string `json:"action" jsonschema:"enum=requested,enum=started,enum=released,enum=completed,enum=skipped,enum=expired,enum=cancelled"`
	Status           string `json:"status" jsonschema:"enum=pending,enum=in_control,enum=completed,enum=skipped,enum=expired,enum=cancelled"`
	ControllerUserID string `json:"controller_user_id,omitempty"`
	ResumeWakeupID   string `json:"resume_wakeup_id,omitempty"`
	Version          int    `json:"version,omitempty"`
}

// AgentIntegrationUpdatedPayload: an agent external integration was created, updated, deleted, or changed connection state.
type AgentIntegrationUpdatedPayload struct {
	IntegrationID string `json:"integration_id"`
	Provider      string `json:"provider"`
	Action        string `json:"action" jsonschema:"enum=created,enum=updated,enum=deleted,enum=status_changed"`
	Status        string `json:"status,omitempty" jsonschema:"enum=disconnected,enum=connecting,enum=connected,enum=error"`
	Enabled       bool   `json:"enabled"`
	Version       int    `json:"version,omitempty"`
}

// ProjectUpdatedPayload: a project's configuration, status, or lead mode changed.
type ProjectUpdatedPayload struct {
	ProjectID    string `json:"project_id"`
	Status       string `json:"status" jsonschema:"enum=planned,enum=active,enum=paused,enum=completed,enum=cancelled"`
	LeadAgentID  string `json:"lead_agent_id,omitempty"`
	LeadTopicID  string `json:"lead_topic_id,omitempty"`
	DispatchMode string `json:"dispatch_mode,omitempty" jsonschema:"enum=review_before_dispatch,enum=autonomous"`
	Version      int    `json:"version"`
}

// ProjectTaskUpdatedPayload: a project task was created, updated, dispatched, or deleted.
type ProjectTaskUpdatedPayload struct {
	ProjectID string `json:"project_id"`
	TaskID    string `json:"task_id"`
	Action    string `json:"action" jsonschema:"enum=created,enum=updated,enum=dispatched,enum=deleted"`
	Status    string `json:"status,omitempty" jsonschema:"enum=backlog,enum=todo,enum=in_progress,enum=in_review,enum=blocked,enum=done,enum=cancelled"`
	TopicID   string `json:"topic_id,omitempty"`
	Version   int    `json:"version,omitempty"`
}

// payloadRegistry maps event types to payload prototypes. New events must be registered here,
// otherwise validation and JSON Schema generation fail, preventing events without a contract.
var payloadRegistry = map[EventType]func() any{
	EventMessageCreated:    func() any { return &MessageCreatedPayload{} },
	EventMessageDelivered:  func() any { return &MessageDeliveredPayload{} },
	EventMessageProcessed:  func() any { return &MessageProcessedPayload{} },
	EventMessageFailed:     func() any { return &MessageFailedPayload{} },
	EventMessageWithdrawn:  func() any { return &MessageWithdrawnPayload{} },
	EventMessageInteracted: func() any { return &MessageInteractedPayload{} },

	EventRoundOpened: func() any { return &RoundOpenedPayload{} },
	EventRoundEnded:  func() any { return &RoundEndedPayload{} },
	EventRoundSilent: func() any { return &RoundSilentPayload{} },

	EventRunQueued:        func() any { return &RunQueuedPayload{} },
	EventRunLeased:        func() any { return &RunLeasedPayload{} },
	EventRunStarted:       func() any { return &RunStartedPayload{} },
	EventRunInputAppended: func() any { return &RunInputAppendedPayload{} },
	EventRunProgress:      func() any { return &RunProgressPayload{} },
	EventRunWaiting:       func() any { return &RunWaitingPayload{} },
	EventRunSucceeded:     func() any { return &RunSucceededPayload{} },
	EventRunFailed:        func() any { return &RunFailedPayload{} },
	EventRunCancelled:     func() any { return &RunCancelledPayload{} },
	EventRunNoReply:       func() any { return &RunNoReplyPayload{} },
	EventRunResultUnknown: func() any { return &RunResultUnknownPayload{} },

	EventOperationRequested: func() any { return &OperationRequestedPayload{} },
	EventOperationDecided:   func() any { return &OperationDecidedPayload{} },
	EventOperationExpired:   func() any { return &OperationExpiredPayload{} },
	EventOperationVoided:    func() any { return &OperationVoidedPayload{} },
	EventOperationResult:    func() any { return &OperationResultPayload{} },

	EventAppVersionCreated:    func() any { return &AppVersionCreatedPayload{} },
	EventAppBuildStageChanged: func() any { return &AppBuildStageChangedPayload{} },
	EventAppBuildFinished:     func() any { return &AppBuildFinishedPayload{} },
	EventAppConfigSaved:       func() any { return &AppConfigSavedPayload{} },

	EventReleaseCreated:       func() any { return &ReleaseCreatedPayload{} },
	EventReleasePrecheckDone:  func() any { return &ReleasePrecheckDonePayload{} },
	EventReleaseStageChanged:  func() any { return &ReleaseStageChangedPayload{} },
	EventReleaseTargetChanged: func() any { return &ReleaseTargetChangedPayload{} },
	EventReleaseFinished:      func() any { return &ReleaseFinishedPayload{} },

	EventBotUpdated:              func() any { return &BotUpdatedPayload{} },
	EventBotMemoryUpdated:        func() any { return &BotMemoryUpdatedPayload{} },
	EventBotMemoryEntryUpdated:   func() any { return &BotMemoryEntryUpdatedPayload{} },
	EventBotTodoUpdated:          func() any { return &BotTodoUpdatedPayload{} },
	EventBotWakeupUpdated:        func() any { return &BotWakeupUpdatedPayload{} },
	EventBotWatcherUpdated:       func() any { return &BotWatcherUpdatedPayload{} },
	EventBotWebhookUpdated:       func() any { return &BotWebhookUpdatedPayload{} },
	EventBotTakeoverUpdated:      func() any { return &BotTakeoverUpdatedPayload{} },
	EventAgentIntegrationUpdated: func() any { return &AgentIntegrationUpdatedPayload{} },
	EventProjectUpdated:          func() any { return &ProjectUpdatedPayload{} },
	EventProjectTaskUpdated:      func() any { return &ProjectTaskUpdatedPayload{} },
}

// requiredSubject lists the minimum subject identifiers each event requires.
var requiredSubject = map[EventType][]string{
	EventMessageCreated:    {"topic_id", "message_id"},
	EventMessageDelivered:  {"topic_id", "message_id", "agent_id"},
	EventMessageProcessed:  {"topic_id", "message_id", "agent_id"},
	EventMessageFailed:     {"topic_id", "message_id"},
	EventMessageWithdrawn:  {"topic_id", "message_id"},
	EventMessageInteracted: {"topic_id", "message_id"},

	EventRoundOpened: {"topic_id", "round_id"},
	EventRoundEnded:  {"topic_id", "round_id"},
	EventRoundSilent: {"topic_id", "round_id"},

	// Run events must include agent_id: the UI shows state per Agent and must not require the client to look up run→agent.
	EventRunQueued:        {"topic_id", "run_id", "agent_id"},
	EventRunLeased:        {"topic_id", "run_id", "agent_id", "attempt_id", "machine_id"},
	EventRunStarted:       {"topic_id", "run_id", "agent_id", "attempt_id", "machine_id"},
	EventRunInputAppended: {"topic_id", "run_id", "agent_id", "message_id"},
	EventRunProgress:      {"topic_id", "run_id", "agent_id", "attempt_id"},
	EventRunWaiting:       {"topic_id", "run_id", "agent_id"},
	EventRunSucceeded:     {"topic_id", "run_id", "agent_id", "attempt_id"},
	EventRunFailed:        {"topic_id", "run_id", "agent_id", "attempt_id"},
	EventRunCancelled:     {"topic_id", "run_id", "agent_id"},
	EventRunNoReply:       {"topic_id", "run_id", "agent_id"},
	EventRunResultUnknown: {"topic_id", "run_id", "agent_id", "attempt_id"},

	EventOperationRequested: {"topic_id", "run_id", "operation_id"},
	EventOperationDecided:   {"operation_id"},
	EventOperationExpired:   {"operation_id"},
	EventOperationVoided:    {"operation_id"},
	EventOperationResult:    {"operation_id"},

	EventAppVersionCreated:    {"app_id", "app_version_id"},
	EventAppBuildStageChanged: {"app_id", "build_id"},
	EventAppBuildFinished:     {"app_id", "build_id"},
	EventAppConfigSaved:       {"app_id"},

	EventReleaseCreated:       {"release_id"},
	EventReleasePrecheckDone:  {"release_id"},
	EventReleaseStageChanged:  {"release_id"},
	EventReleaseTargetChanged: {"release_id", "target_id"},
	EventReleaseFinished:      {"release_id"},

	EventBotUpdated:              {"agent_id"},
	EventBotMemoryUpdated:        {"agent_id"},
	EventBotMemoryEntryUpdated:   {"agent_id"},
	EventBotTodoUpdated:          {"agent_id"},
	EventBotWakeupUpdated:        {"agent_id"},
	EventBotWatcherUpdated:       {"agent_id"},
	EventBotWebhookUpdated:       {"agent_id"},
	EventBotTakeoverUpdated:      {"agent_id"},
	EventAgentIntegrationUpdated: {"agent_id"},
	EventProjectUpdated:          {"project_id"},
	EventProjectTaskUpdated:      {"project_id", "task_id"},
}

// EventTypes returns registered event types sorted by name ascending (generated artifacts depend on this order).
func EventTypes() []EventType {
	out := make([]EventType, 0, len(payloadRegistry))
	for t := range payloadRegistry {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// PayloadFor returns a payload prototype pointer for the event type, for decoding or schema generation.
func PayloadFor(t EventType) (any, bool) {
	factory, ok := payloadRegistry[t]
	if !ok {
		return nil, false
	}
	return factory(), true
}

// RequiredSubject returns the subject field names required by the event type.
func RequiredSubject(t EventType) []string {
	return requiredSubject[t]
}

// DecodePayload decodes the event payload into its concrete type.
func DecodePayload(e EventEnvelope) (any, error) {
	if err := e.Validate(); err != nil {
		return nil, err
	}
	payload, _ := PayloadFor(e.Type)
	if err := json.Unmarshal(e.Payload, payload); err != nil {
		return nil, err
	}
	return payload, nil
}
