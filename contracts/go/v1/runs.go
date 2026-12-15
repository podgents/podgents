package v1

import "time"

// Execution scheduling protocol between the control plane and the daemon.
//
// The protocol carries only observed facts and the current lease: queue position, lease
// deadline, input watermark, attempt relations, session/directory continuation, and usage.
// The control plane assembles prompts; the daemon only executes under the lease and reports back.

// Reasons for a work claim result.
const (
	// ClaimReasonNoWork means no work is currently claimable.
	ClaimReasonNoWork = "no_work"
	// ClaimReasonCapacity means machine capacity is full; retry later.
	ClaimReasonCapacity = "capacity"
	// ClaimReasonBelowMinVersion means the daemon version is below the minimum announced by the
	// control plane: stop claiming new work; existing runs are unaffected. Recovers automatically
	// after upgrading above the minimum; no manual state change needed.
	ClaimReasonBelowMinVersion = "daemon_version_below_min"
)

// Input delivery modes, matching the run.input_appended event.
const (
	InputModeAppended = "appended"
	InputModeQueued   = "queued"
)

// Final states of a result report. cancelled means the user aborted the run: not a failure,
// and no reply is produced.
const (
	AttemptResultSucceeded = "succeeded"
	AttemptResultFailed    = "failed"
	AttemptResultCancelled = "cancelled"
	AttemptResultUnknown   = "unknown"
)

// NoReplyToken is the only content an agent outputs when the prompt asks it to stay silent.
// The control plane writes this marker in the prompt; the runner recognizes it as no_reply:
// the message does not enter the topic and does not trigger other agents.
const NoReplyToken = "NO_REPLY"

// RunClaimRequest is the request a daemon sends to claim work.
// DaemonInstance is a stable identity for this process: the executor identity for this attempt,
// used for reconciliation after disconnects.
type RunClaimRequest struct {
	DaemonInstance string `json:"daemon_instance"`
	Capacity       int    `json:"capacity,omitempty"`
}

// RunInput is one input delivered to a run.
type RunInput struct {
	// ID is the work item identifier; the daemon uses it for reconciliation after consuming,
	// independent of the message body.
	ID         string `json:"id"`
	MessageID  string `json:"message_id,omitempty"`
	Watermark  int64  `json:"watermark"`
	Mode       string `json:"mode" jsonschema:"enum=appended,enum=queued"`
	AuthorKind string `json:"author_kind,omitempty"`
	AuthorID   string `json:"author_id,omitempty"`
	// AuthorName is the speaker's display name: interjections must make clear who said this at
	// this moment; with only an id the runner cannot name the speaker in the appended content.
	AuthorName string    `json:"author_name,omitempty"`
	BodyFormat string    `json:"body_format,omitempty"`
	Body       string    `json:"body,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
}

// ContextSource is the origin of a message in context; truncation still preserves traceable
// range.
type ContextSource struct {
	MessageID  string `json:"message_id"`
	Sequence   int64  `json:"sequence"`
	AuthorKind string `json:"author_kind"`
	AuthorID   string `json:"author_id"`
	// Truncated means this message was truncated due to budget rather than included in full.
	Truncated bool `json:"truncated,omitempty"`
}

// RunSkill is injected skill content and its pinned version for one run.
type RunSkill struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version int    `json:"version"`
	Content string `json:"content"`
}

// RunSkillToggle is the enabled state for runtime-provided skills (skills the tool discovers
// itself) during one run.
//
// Runtime skills are not part of the workspace skill directory: the control plane sends only the
// enabled scope and the tool loads them; when the tool lacks per-item control, the daemon can
// only enable/disable all, and without a configured toggle the tool's default behavior applies.
type RunSkillToggle struct {
	Tool    string `json:"tool"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Enabled bool   `json:"enabled"`
}

// RunMcp is an MCP connection injected for one run. Secret appears only in this structure and
// must never be written to logs or events.
type RunMcp struct {
	ConnectionID string         `json:"connection_id"`
	Name         string         `json:"name"`
	Endpoint     string         `json:"endpoint"`
	Config       map[string]any `json:"config,omitempty"`
	Secret       string         `json:"secret,omitempty"`
}

// RunExecution is the configuration actually used by a run (including decrypted sensitive
// values).
// Sent only once in a claim response authenticated by machine credentials; must not be written
// to logs, events, audit, or run details.
type RunExecution struct {
	ConfigVersion   int    `json:"config_version"`
	SkillSetVersion string `json:"skill_set_version,omitempty"`
	Tool            string `json:"tool"`
	ToolVersion     string `json:"tool_version,omitempty"`
	Model           string `json:"model,omitempty"`
	// ThinkingLevel is the thinking level in effect for this run; empty means the tool default.
	ThinkingLevel string `json:"thinking_level,omitempty"`
	// FastMode is the fast-mode switch from config; may be enabled only when the model reports
	// a faster tier.
	FastMode bool `json:"fast_mode,omitempty"`
	// ServiceTier is the tool tier identifier for fast mode (e.g. Codex priority); empty when
	// disabled.
	ServiceTier string `json:"service_tier,omitempty"`
	// LaunchArgs are custom launch arguments from agent config, appended item by item to the end
	// of the tool command line (no shell).
	LaunchArgs       []string          `json:"launch_args,omitempty"`
	RolePrompt       string            `json:"role_prompt"`
	WorkDir          string            `json:"work_dir"`
	PermissionPoints []string          `json:"permission_points"`
	Skills           []RunSkill        `json:"skills"`
	RuntimeSkills    []RunSkillToggle  `json:"runtime_skills,omitempty"`
	McpServers       []RunMcp          `json:"mcp_servers"`
	Variables        map[string]string `json:"variables"`
	// ModelService is set only for runs on a bundled-Pi runtime (official or local): the
	// workspace-configured endpoint and credential the runner writes into the tool's own model
	// configuration.
	// It contains a decrypted key and follows the same rule as Variables: never logged, never
	// written to events or run details.
	ModelService *RunModelService `json:"model_service,omitempty"`
	// VirtualDesktop tells the Daemon whether this run uses a local virtual desktop,
	// the workspace remote dynamic pool, or automatic local-first fallback to the pool.
	VirtualDesktop *RunVirtualDesktop `json:"virtual_desktop,omitempty"`
}

// RunVirtualDesktop carries virtual desktop routing metadata for a Bot run.
type RunVirtualDesktop struct {
	Mode       string `json:"mode"`
	AgentID    string `json:"agent_id,omitempty"`
	DesktopID  string `json:"desktop_id,omitempty"`
	MachineID  string `json:"machine_id,omitempty"`
	Resolution string `json:"resolution,omitempty"`
	PoolReady  bool   `json:"pool_ready,omitempty"`
}

// RunModelService is the workspace model endpoint used by a run on a bundled-Pi runtime.
type RunModelService struct {
	BaseURL string `json:"base_url"`
	// API is the endpoint protocol (openai-completions, openai-responses, anthropic-messages).
	API          string     `json:"api"`
	APIKey       string     `json:"api_key,omitempty"`
	DefaultModel string     `json:"default_model,omitempty"`
	Models       []RunModel `json:"models,omitempty"`
}

// RunModel is one model offered by the workspace model service.
type RunModel struct {
	ID            string `json:"id"`
	Name          string `json:"name,omitempty"`
	Reasoning     bool   `json:"reasoning,omitempty"`
	Vision        bool   `json:"vision,omitempty"`
	ContextWindow int    `json:"context_window,omitempty"`
	MaxTokens     int    `json:"max_tokens,omitempty"`
	// ThinkingLevels are the reasoning levels the endpoint declares; empty means unreported.
	ThinkingLevels []string `json:"thinking_levels,omitempty"`
}

// RunAttachment is one attachment in this round's context, delivered to the runner with the
// lease.
//
// The control plane states in the prompt which attachments exist; the runner fetches the content
// into the local working directory per this list, then hands local paths to the tool (images
// also go through local files, opened with the tool's own image reading). Content is not
// transferred in the lease — only location and metadata — to keep binaries out of the scheduling
// protocol.
type RunAttachment struct {
	FileID   string `json:"file_id"`
	Name     string `json:"name"`
	MimeType string `json:"mime_type,omitempty"`
	Size     int64  `json:"size_bytes,omitempty"`
	// MessageID/Sequence identify the source message so the runner can match it in the prompt.
	MessageID string `json:"message_id,omitempty"`
	Sequence  int64  `json:"sequence,omitempty"`
	// Kind is classified by MIME: image / text / pdf / audio / video / other.
	Kind string `json:"kind" jsonschema:"enum=image,enum=text,enum=pdf,enum=audio,enum=video,enum=other"`
}

// RunLease is a successfully claimed lease. The control plane has assembled the prompt and
// input scope.
type RunLease struct {
	RunID          string `json:"run_id"`
	AttemptID      string `json:"attempt_id"`
	TopicID        string `json:"topic_id"`
	TopicTitle     string `json:"topic_title,omitempty"`
	RoundID        string `json:"round_id"`
	AgentID        string `json:"agent_id"`
	AgentName      string `json:"agent_name,omitempty"`
	BrowserSession string `json:"browser_session,omitempty"`
	SlotID         string `json:"slot_id,omitempty"`
	MachineID      string `json:"machine_id"`
	// CorrelationID is the logical work identifier: reused on retries, not recreated.
	CorrelationID  string    `json:"correlation_id"`
	Trigger        string    `json:"trigger"`
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
	Tool           string    `json:"tool"`
	ToolVersion    string    `json:"tool_version,omitempty"`
	Model          string    `json:"model,omitempty"`
	ThinkingLevel  string    `json:"thinking_level,omitempty"`
	FastMode       bool      `json:"fast_mode,omitempty"`
	ServiceTier    string    `json:"service_tier,omitempty"`
	ConfigVersion  int       `json:"config_version"`
	// RunToken is the short-lived credential for this run: the running agent passes it
	// to the podgents CLI (PODGENTS_TOKEN) to operate the platform through the same entry point as
	// humans; one credential covers all commands. Authorization follows the run initiator's
	// personal grant for this agent plus their own role/app grants. Sent only once in
	// a claim response authenticated by machine credentials.
	RunToken string `json:"run_token,omitempty"`
	// OriginUserID is the user who triggered the run: run credential visibility is determined by
	// this user, not declared by the agent.
	OriginUserID string `json:"origin_user_id,omitempty"`
	// Execution is the config snapshot in effect for this run; retries reuse the same
	// version.
	Execution *RunExecution `json:"execution,omitempty"`
	// PromptPrefix is the stable prefix (role, skills, tool description): identical across rounds
	// while config is unchanged.
	PromptPrefix     string `json:"prompt_prefix"`
	PromptPrefixHash string `json:"prompt_prefix_hash"`
	// DynamicContext is this round's dynamic content (messages, attachments, background,
	// unprocessed input).
	DynamicContext string `json:"dynamic_context"`
	// ResumePrompt is an optional delta prompt used when the daemon resumes an active session,
	// avoiding re-sending static instructions and already-seen history while preserving cache hits.
	ResumePrompt string `json:"resume_prompt,omitempty"`
	// ResumeAfterSequence is the highest message sequence already synced into the active session.
	ResumeAfterSequence int64 `json:"resume_after_sequence,omitempty"`
	// ForceNewSession instructs the daemon to clear any cached local session and start fresh.
	ForceNewSession bool `json:"force_new_session,omitempty"`
	// RotationReason records why a fresh session was requested when ForceNewSession is set.
	RotationReason string `json:"rotation_reason,omitempty"`
	// SessionRef/DirRef are the suggested sessions and directories to continue; the daemon
	// verifies them and reports the actual result.
	SessionRef       string `json:"session_ref,omitempty"`
	SessionAvailable bool   `json:"session_available"`
	DirRef           string `json:"dir_ref"`
	DirAvailable     bool   `json:"dir_available"`
	// AppendSupported comes from tool capabilities reported by the machine, not self-declared by
	// the daemon at claim time.
	AppendSupported bool `json:"append_supported"`
	// Inputs are the inputs delivered to this run (including unprocessed inputs after history
	// trimming).
	Inputs  []RunInput      `json:"inputs"`
	Sources []ContextSource `json:"sources"`
	// TrimmedMessages is the number of history entries trimmed for budget; full history is not
	// guaranteed.
	TrimmedMessages int `json:"trimmed_messages"`
	// Attachments are the attachments in this round's context (including those on unprocessed
	// inputs). The runner fetches them locally; if unavailable it must say so truthfully in the
	// reply and must not pretend to have read them.
	Attachments []RunAttachment `json:"attachments,omitempty"`
	// ContextBudgetTokens is the budget used for this assembly; the UI explains trimming based
	// on the actual value.
	ContextBudgetTokens int `json:"context_budget_tokens"`
}

// RunClaimResponse is a claim result. Lease is nil when there is no work, and Reason explains
// why.
type RunClaimResponse struct {
	Lease  *RunLease `json:"lease,omitempty"`
	Reason string    `json:"reason,omitempty" jsonschema:"enum=no_work,enum=capacity"`
}

// RunLeaseRenewRequest is a lease renewal request.
type RunLeaseRenewRequest struct {
	AttemptID      string `json:"attempt_id"`
	DaemonInstance string `json:"daemon_instance"`
}

// RunLeaseRenewResponse is a renewal result; when LeaseLost is true the runner must stop
// progressing and report back.
type RunLeaseRenewResponse struct {
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
	RunState       string    `json:"run_state"`
	// CancelRequested means the user has requested aborting this run: the runner should end the
	// process promptly and report cancelled. Independent of RunState because cancellation only
	// settles after the runner confirms completion.
	CancelRequested bool `json:"cancel_requested,omitempty"`
}

// RunControlResponse is a lightweight control-plane query by the runner: no lease writes, no
// idempotency key. The daemon polls it once per input polling tick to respond to cancel requests
// quickly (revoke-only, no progress authority).
type RunControlResponse struct {
	RunState        string `json:"run_state"`
	CancelRequested bool   `json:"cancel_requested,omitempty"`
}

// RunStartedRequest reports that execution actually started. Session and directory continuation
// results must be given separately.
type RunStartedRequest struct {
	AttemptID      string `json:"attempt_id"`
	DaemonInstance string `json:"daemon_instance"`
	Tool           string `json:"tool"`
	ToolVersion    string `json:"tool_version"`
	Model          string `json:"model"`
	// SessionReuse/DirReuse take resumed|rebuilt|new and resumed|recreated|new.
	SessionReuse string `json:"session_reuse"`
	DirReuse     string `json:"dir_reuse"`
	SessionRef   string `json:"session_ref,omitempty"`
	DirRef       string `json:"dir_ref"`
	// ContextGap explains the rebuild reason and gap; required when rebuilding a session or
	// directory.
	ContextGap string `json:"context_gap,omitempty"`
	// StartedAt is the process start time recorded locally by the daemon, used for reconciliation.
	StartedAt time.Time `json:"started_at,omitempty"`
	PID       int       `json:"pid,omitempty"`
}

// RunStartedResponse confirms the start and returns the effective config version.
type RunStartedResponse struct {
	RunState       string    `json:"run_state"`
	ConfigVersion  int       `json:"config_version"`
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
}

// RunProgressRequest is one visible progress update (tool call/phase). Contains no hidden
// reasoning.
// DaemonInstance matches other reports: the executor identity must match the current attempt so
// stale instances cannot write progress.
type RunProgressRequest struct {
	AttemptID      string `json:"attempt_id"`
	DaemonInstance string `json:"daemon_instance"`
	Phase          string `json:"phase" jsonschema:"enum=thinking,enum=tool_call,enum=tool_result"`
	ToolCallID     string `json:"tool_call_id,omitempty"`
	ToolName       string `json:"tool_name,omitempty"`
	SummaryKey     string `json:"summary_key,omitempty"`
	ElapsedMS      int64  `json:"elapsed_ms,omitempty"`
}

// Runtime log streams.
//
// A log is a contiguous fragment of tool events transcribed by the runner into readable text:
// assistant output, tool calls and results, errors. It is not the tool's raw JSON lines and not
// chat messages: it only serves "what this run actually did".
const (
	RunLogStreamAssistant = "assistant"
	RunLogStreamTool      = "tool"
	RunLogStreamSystem    = "system"
)

// RunLogAppendChunk is one log fragment uploaded by the runner. Index increments from 1 within
// a single attempt; the server is idempotent on (attempt_id, index), so network retries produce
// no duplicate logs.
type RunLogAppendChunk struct {
	Index   int64  `json:"index"`
	Stream  string `json:"stream" jsonschema:"enum=assistant,enum=tool,enum=system"`
	Content string `json:"content"`
}

// RunLogAppendRequest is the input for batch-appending logs from the runner.
type RunLogAppendRequest struct {
	AttemptID      string              `json:"attempt_id"`
	DaemonInstance string              `json:"daemon_instance"`
	Chunks         []RunLogAppendChunk `json:"chunks"`
}

// RunLogChunk is one log returned to the UI. ID is the server-assigned global order, used as an
// incremental cursor.
type RunLogChunk struct {
	ID        int64     `json:"id"`
	AttemptID string    `json:"attempt_id,omitempty"`
	Stream    string    `json:"stream" jsonschema:"enum=assistant,enum=tool,enum=system"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

// RunLogPage is one page of logs. Tail requests return the latest fragments; Items remain in
// ascending ID order.
type RunLogPage struct {
	Items   []RunLogChunk `json:"items"`
	LastID  int64         `json:"last_id"`
	HasMore bool          `json:"has_more"`
}

// RunToolCall is a structured summary of one tool call (full output not stored).
type RunToolCall struct {
	ID           string `json:"id,omitempty"`
	Name         string `json:"name"`
	Status       string `json:"status,omitempty"`
	DurationMS   int64  `json:"duration_ms,omitempty"`
	ArgsDigest   string `json:"args_digest,omitempty"`
	ResultDigest string `json:"result_digest,omitempty"`
	Summary      string `json:"summary,omitempty"`
}

// RunReply is the visible reply produced by a run.
type RunReply struct {
	BodyFormat    string   `json:"body_format" jsonschema:"enum=markdown,enum=code,enum=attachment_only"`
	Body          string   `json:"body"`
	Mentions      []string `json:"mentions,omitempty"`
	AttachmentIDs []string `json:"attachment_ids,omitempty"`
}

// RunFailure is a non-recoverable failure; it must include the stage and retryability.
//
// Reason is a stable machine reason code (e.g. workdir_too_long, tool_exited, tool_timeout); the
// UI localizes by code. Detail is redacted diagnostic text (no tokens, length-limited); it
// supplements only and is not used for decisions.
type RunFailure struct {
	Stage       string    `json:"stage" jsonschema:"enum=lease,enum=spawn,enum=tool,enum=auth,enum=context,enum=report,enum=reconcile,enum=unknown"`
	Reason      string    `json:"reason,omitempty"`
	Code        ErrorCode `json:"code,omitempty"`
	Retryable   bool      `json:"retryable"`
	ContinueKey string    `json:"continue_key,omitempty"`
	Detail      string    `json:"detail,omitempty"`
}

// FileChange is the change stats for a single file in one attempt. It contains only
// workspace-relative paths and line counts, no file content, no digests/hashes, and no
// attribution of changes.
type FileChange struct {
	// Path is the workspace-relative path (the new path for renames).
	Path string `json:"path"`
	// FromPath appears only on renames and is the original path.
	FromPath string `json:"from_path,omitempty"`
	// Added/Removed are line counts; binary files are not counted (Binary=true).
	Added   int  `json:"added"`
	Removed int  `json:"removed"`
	Binary  bool `json:"binary,omitempty"`
	// Untracked means the file did not exist when the attempt started (newly created).
	Untracked bool `json:"untracked,omitempty"`
}

// FileChanges holds file change stats for one attempt (optional; absent = unknown).
//
// Semantics (ART-02):
//   - Base is the git commit at attempt start; Items are changes relative to that baseline,
//     **excluding paths already dirty at start**, so causality is not claimed: changes that
//     existed before the start are not recorded as agent output.
//   - A non-empty Reason means stats are unavailable (not a git worktree, no baseline, git
//     unavailable, limit exceeded); Items is empty then.
//   - Truncated=true means only some files were counted (TooManyFiles/SizeExceeded).
//   - Older daemons / historical runs lack this field -> unknown; the UI omits the row rather
//     than fabricating zeros.
type FileChanges struct {
	Base         string       `json:"base,omitempty"`
	Reason       string       `json:"reason,omitempty"`
	Items        []FileChange `json:"items"`
	TotalAdded   int          `json:"total_added"`
	TotalRemoved int          `json:"total_removed"`
	Truncated    bool         `json:"truncated"`
	SampledFiles int          `json:"sampled_files"`
}

// Stable reason codes for file change stats (reported by the daemon, stored as-is by the
// control plane).
const (
	FileChangesNotGitWorktree = "not_git_worktree"
	FileChangesNoBase         = "no_base"
	FileChangesGitUnavailable = "git_unavailable"
	FileChangesTooManyFiles   = "too_many_files"
	FileChangesSizeExceeded   = "size_exceeded"
)

// RunResultRequest reports the execution result.
type RunResultRequest struct {
	AttemptID      string `json:"attempt_id"`
	DaemonInstance string `json:"daemon_instance"`
	// State is succeeded|failed|cancelled|unknown; outcome indicates whether there is a visible
	// reply.
	State      string        `json:"state" jsonschema:"enum=succeeded,enum=failed,enum=cancelled,enum=unknown"`
	Outcome    string        `json:"outcome,omitempty" jsonschema:"enum=replied,enum=no_reply"`
	Reply      *RunReply     `json:"reply,omitempty"`
	Failure    *RunFailure   `json:"failure,omitempty"`
	Usage      *Usage        `json:"usage,omitempty"`
	DurationMS int64         `json:"duration_ms"`
	ToolCalls  []RunToolCall `json:"tool_calls,omitempty"`
	// SessionRef/DirRef are the actual references at run end, for later continuation
	// verification.
	SessionRef string `json:"session_ref,omitempty"`
	DirRef     string `json:"dir_ref,omitempty"`
	// ResultKey is the idempotency key of the daemon's local result record; duplicate
	// submissions return the first result.
	ResultKey string `json:"result_key,omitempty"`
	// FileChanges is optional file change stats; absent means unknown (older daemon/not
	// sampled).
	FileChanges *FileChanges `json:"file_changes,omitempty"`
}

// RunResultResponse confirms the result is persisted. Duplicate submissions return the same
// result.
type RunResultResponse struct {
	RunID           string `json:"run_id"`
	AttemptID       string `json:"attempt_id"`
	State           string `json:"state"`
	Outcome         string `json:"outcome,omitempty"`
	ResultMessageID string `json:"result_message_id,omitempty"`
	Duplicate       bool   `json:"duplicate"`
}

// RunReconcileRequest reconciles state after reconnect. The daemon reports local ledger facts
// and does not assert server state.
type RunReconcileRequest struct {
	AttemptID      string `json:"attempt_id"`
	DaemonInstance string `json:"daemon_instance"`
	// ProcessState is running|exited|unknown; when exited, LocalResult indicates whether a local
	// result was stored.
	ProcessState string `json:"process_state" jsonschema:"enum=running,enum=exited,enum=unknown"`
	LocalResult  bool   `json:"local_result"`
	SessionRef   string `json:"session_ref,omitempty"`
	DirRef       string `json:"dir_ref,omitempty"`
	FailureStage string `json:"failure_stage,omitempty" jsonschema:"enum=lease,enum=spawn,enum=tool,enum=auth,enum=context,enum=report,enum=reconcile,enum=unknown"`
}

// Reconcile actions.
const (
	// ReconcileContinue means the attempt is still current and the runner is still running:
	// renew the lease and continue.
	ReconcileContinue = "continue"
	// ReconcileSubmitResult means the runner exited but a local result exists: submit the result
	// first.
	ReconcileSubmitResult = "submit_result"
	// ReconcileFail means the runner exited with no result: close as failed, do not rerun the
	// same attempt.
	ReconcileFail = "fail"
	// ReconcileSuperseded means the attempt was superseded by a new one: discard the local result
	// and stop progressing.
	ReconcileSuperseded = "superseded"
	// ReconcileUnknown means the runner state cannot be confirmed: keep waiting for manual
	// verification; do not rerun in parallel.
	ReconcileUnknown = "unknown"
)

// RunReconcileResponse gives the action after reconciliation.
type RunReconcileResponse struct {
	Action         string    `json:"action" jsonschema:"enum=continue,enum=submit_result,enum=fail,enum=superseded,enum=unknown"`
	RunState       string    `json:"run_state"`
	LeaseExpiresAt time.Time `json:"lease_expires_at,omitempty"`
	Reason         string    `json:"reason,omitempty"`
}

// RunToolRequest is a permission check for one tool proxy call. The control plane decides using
// the latest config version and live permissions.
type RunToolRequest struct {
	AttemptID       string         `json:"attempt_id"`
	DaemonInstance  string         `json:"daemon_instance"`
	PermissionPoint string         `json:"permission_point"`
	AppID           string         `json:"app_id,omitempty"`
	Target          string         `json:"target"`
	Params          map[string]any `json:"params,omitempty"`
	SummaryKey      string         `json:"summary_key,omitempty"`
	OperationID     string         `json:"operation_id,omitempty"`
}

// RunElevation is a one-off elevation request summary created or reused when a tool request
// lacks permission. Only a digest of parameters is kept; tool parameters (which may contain
// secrets) are not sent back.
type RunElevation struct {
	ID              string    `json:"id"`
	State           string    `json:"state"`
	PermissionPoint string    `json:"permission_point"`
	AppID           string    `json:"app_id,omitempty"`
	TargetResource  string    `json:"target_resource"`
	ParamsDigest    string    `json:"params_digest"`
	SummaryKey      string    `json:"summary_key"`
	ExpiresAt       time.Time `json:"expires_at"`
}

// RunToolResponse is the authorization outcome for a tool request. A non-empty Operation means
// an elevation request was created/reused.
type RunToolResponse struct {
	Allowed       bool          `json:"allowed"`
	Elevated      bool          `json:"elevated"`
	ConfigVersion int           `json:"config_version"`
	Operation     *RunElevation `json:"operation,omitempty"`
}
