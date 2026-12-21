// Package run implements execution scheduling, context assembly and reliable recovery.
//
// Source-of-truth boundaries:
//   - Trigger candidates, work items and message watermarks belong to the topic package;
//     this package only claims and consumes them, never keeping a second message truth.
//   - Runs, run_attempts, run_inputs and run_contexts are owned exclusively by this package:
//     one logical execution may have several attempts, and retries do not create new logical work.
//   - External side effects and per-call privilege escalation belong to the agent package:
//     this package revokes unexecuted requests when a run ends, authorizes tool requests live
//     against the latest config version, and never replays a result of unknown outcome.
//
// Serial and parallel:
//   - At most one non-terminal run per topic and agent (partial unique index plus machine row lock);
//     different agents or topics may run in parallel, queued by machine capacity.
//   - Disconnects do not trigger an immediate rerun: when a lease expires, attempts that never
//     started may be re-dispatched; started attempts only move to waiting/reconciling and must be
//     reconciled by the executor, so the same logical work is never executed in parallel.
package run

import (
	"encoding/json"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Run is one logical execution. state holds a v1.RunState; terminal states never return to running.
type Run struct {
	ID               string   `json:"id"`
	WorkspaceID      string   `json:"workspace_id"`
	TopicID          string   `json:"topic_id"`
	RoundID          string   `json:"round_id"`
	AgentID          string   `json:"agent_id"`
	MachineID        string   `json:"machine_id,omitempty"`
	TargetSlotID     string   `json:"target_slot_id,omitempty"`
	AttemptedSlotIDs []string `json:"attempted_slot_ids,omitempty"`
	WorkItemID       string   `json:"work_item_id"`
	CorrelationID    string   `json:"correlation_id"`
	Trigger          string   `json:"trigger"`
	Provenance       string   `json:"provenance,omitempty"`
	InputWatermark   int64    `json:"input_watermark"`
	OriginUserID     string   `json:"origin_user_id"`
	ConfigVersion    int      `json:"config_version"`
	State            string   `json:"state"`
	WaitingReason    string   `json:"waiting_reason,omitempty"`
	AttemptCount     int      `json:"attempt_count"`
	CurrentAttemptID string   `json:"current_attempt_id,omitempty"`
	FailureStage     string   `json:"failure_stage,omitempty"`
	FailureReason    string   `json:"failure_reason,omitempty"`
	FailureDetail    string   `json:"failure_detail,omitempty"`
	Retryable        bool     `json:"retryable"`
	ContinueKey      string   `json:"continue_key,omitempty"`
	ResultOutcome    string   `json:"result_outcome,omitempty"`
	ResultMessageID  string   `json:"result_message_id,omitempty"`
	// ResultPreview is a one-line summary read back from the linked reply; not persisted
	// and not limited by the chat message window.
	ResultPreview string `json:"result_preview,omitempty"`
	// CancelRequestedAt/CancelRequestedBy hold when and by whom the user asked to cancel.
	// The run state stays unchanged while the executor is still running and settles to
	// cancelled afterwards; queued runs settle immediately.
	CancelRequestedAt *time.Time `json:"cancel_requested_at,omitempty"`
	CancelRequestedBy string     `json:"cancel_requested_by,omitempty"`
	Usage             *v1.Usage  `json:"usage,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	Attempts          []Attempt  `json:"attempts"`
	Inputs            []RunInput `json:"inputs"`
}

// Attempt is one actual execution try. Late reports apply only to their own attempt and never overwrite a newer one.
type Attempt struct {
	ID              string           `json:"attempt_id"`
	RunID           string           `json:"run_id"`
	AttemptNo       int              `json:"attempt_no"`
	State           string           `json:"state"`
	DaemonInstance  string           `json:"daemon_instance,omitempty"`
	MachineID       string           `json:"machine_id,omitempty"`
	SlotID          string           `json:"slot_id,omitempty"`
	Tool            string           `json:"tool"`
	ToolVersion     string           `json:"tool_version,omitempty"`
	Model           string           `json:"model,omitempty"`
	ConfigVersion   int              `json:"config_version"`
	SessionRef      string           `json:"session_ref,omitempty"`
	SessionEpoch    int              `json:"session_epoch,omitempty"`
	SessionReuse    string           `json:"session_reuse,omitempty"`
	DirRef          string           `json:"dir_ref,omitempty"`
	DirReuse        string           `json:"dir_reuse,omitempty"`
	ContextGap      string           `json:"context_gap,omitempty"`
	PrefixHash      string           `json:"prompt_prefix_hash,omitempty"`
	TopicStateHash  string           `json:"-"`
	BootstrapTokens int64            `json:"-"`
	DeltaTokens     int64            `json:"-"`
	FailureStage    string           `json:"failure_stage,omitempty"`
	FailureReason   string           `json:"failure_reason,omitempty"`
	FailureDetail   string           `json:"failure_detail,omitempty"`
	Retryable       bool             `json:"retryable"`
	ContinueKey     string           `json:"continue_key,omitempty"`
	Usage           *v1.Usage        `json:"usage,omitempty"`
	ToolCalls       []v1.RunToolCall `json:"tool_calls,omitempty"`
	// ToolCallCount counts this attempt's tool calls. List responses omit the trace itself and
	// report only the count (0 included, so a client never has to distinguish "absent" from "no calls");
	// run detail returns both.
	ToolCallCount int `json:"tool_call_count"`
	// FileChanges holds this attempt's file change stats; absent means unknown (old daemon or
	// not sampled), so the page omits the whole row rather than fabricating zeros. Stored in the
	// existing run_attempts.result jsonb; no new table.
	FileChanges     *v1.FileChanges `json:"file_changes,omitempty"`
	LateReports     int             `json:"late_reports,omitempty"`
	LeaseExpiresAt  *time.Time      `json:"lease_expires_at,omitempty"`
	LastHeartbeatAt *time.Time      `json:"last_heartbeat_at,omitempty"`
	StartedAt       *time.Time      `json:"started_at,omitempty"`
	FinishedAt      *time.Time      `json:"finished_at,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	DurationMS      int64           `json:"duration_ms,omitempty"`
}

// RunInput is an input (work item) delivered to a run.
type RunInput struct {
	ID         string     `json:"id"`
	RunID      string     `json:"run_id"`
	MessageID  string     `json:"message_id,omitempty"`
	Watermark  int64      `json:"watermark"`
	Mode       string     `json:"mode"`
	State      string     `json:"state"`
	CreatedAt  time.Time  `json:"created_at"`
	ConsumedAt *time.Time `json:"consumed_at,omitempty"`
}

const runColumns = `
	id, workspace_id, topic_id, round_id, agent_id, coalesce(machine_id::text, ''),
	target_slot_id, attempted_slot_ids,
	work_item_id, correlation_id, trigger, provenance, input_watermark, origin_user_id, config_version,
	state, waiting_reason, attempt_count, coalesce(current_attempt_id::text, ''),
	failure_stage, failure_reason, failure_detail, retryable, continue_key, result_outcome,
	coalesce(result_message_id::text, ''), usage, created_at, updated_at,
	cancel_requested_at, coalesce(cancel_requested_by::text, '')`

const runColumnsAliased = `
	r.id, r.workspace_id, r.topic_id, r.round_id, r.agent_id, coalesce(r.machine_id::text, ''),
	r.target_slot_id, r.attempted_slot_ids,
	r.work_item_id, r.correlation_id, r.trigger, r.provenance, r.input_watermark, r.origin_user_id, r.config_version,
	r.state, r.waiting_reason, r.attempt_count, coalesce(r.current_attempt_id::text, ''),
	r.failure_stage, r.failure_reason, r.failure_detail, r.retryable, r.continue_key, r.result_outcome,
	coalesce(r.result_message_id::text, ''), r.usage, r.created_at, r.updated_at,
	r.cancel_requested_at, coalesce(r.cancel_requested_by::text, '')`

const attemptColumns = `
	id, run_id, attempt_no, state, daemon_instance, coalesce(machine_id::text, ''), slot_id,
	tool, tool_version, model, config_version, session_ref, session_epoch, session_reuse, dir_ref, dir_reuse,
	context_gap, prefix_hash, topic_state_hash, bootstrap_tokens, delta_tokens, failure_stage, failure_reason, failure_detail, retryable,
	continue_key, usage, tool_calls, coalesce(result, '{}'::jsonb),
	late_reports, lease_expires_at, last_heartbeat_at, started_at, finished_at, created_at`

// attemptSummaryColumns is the list projection: an attempt minus its tool call trace. The trace is
// per-call evidence (each entry carries tool name, arguments and result) and grows to thousands of
// bytes per attempt, which a list that only shows state, timing and usage must not ship. The count
// is kept so progress badges stay accurate; `GET /runs/{run_id}` is the read path for the trace.
const attemptSummaryColumns = `
	id, run_id, attempt_no, state, daemon_instance, coalesce(machine_id::text, ''), slot_id,
	tool, tool_version, model, config_version, session_ref, session_epoch, session_reuse, dir_ref, dir_reuse,
	context_gap, prefix_hash, topic_state_hash, bootstrap_tokens, delta_tokens, failure_stage, failure_reason, failure_detail, retryable,
	continue_key, usage,
	case when jsonb_typeof(tool_calls) = 'array' then jsonb_array_length(tool_calls) else 0 end,
	coalesce(result, '{}'::jsonb),
	late_reports, lease_expires_at, last_heartbeat_at, started_at, finished_at, created_at`

// The input ID is the work item ID: an input is a claimed work item, so the run side
// does not mint a second input key.
const inputColumns = `
	work_item_id::text, run_id, coalesce(message_id::text, ''), watermark, mode, state, created_at, consumed_at`

func runScanDest(item *Run, usage *[]byte) []any {
	return []any{
		&item.ID, &item.WorkspaceID, &item.TopicID, &item.RoundID, &item.AgentID,
		&item.MachineID, &item.TargetSlotID, &item.AttemptedSlotIDs,
		&item.WorkItemID, &item.CorrelationID, &item.Trigger, &item.Provenance, &item.InputWatermark,
		&item.OriginUserID, &item.ConfigVersion, &item.State, &item.WaitingReason,
		&item.AttemptCount, &item.CurrentAttemptID, &item.FailureStage, &item.FailureReason,
		&item.FailureDetail, &item.Retryable, &item.ContinueKey, &item.ResultOutcome,
		&item.ResultMessageID, usage,
		&item.CreatedAt, &item.UpdatedAt, &item.CancelRequestedAt, &item.CancelRequestedBy,
	}
}

func finalizeRun(item *Run, usage []byte) {
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	if item.CancelRequestedAt != nil {
		utc := item.CancelRequestedAt.UTC()
		item.CancelRequestedAt = &utc
	}
	item.Usage = sqlkit.UnmarshalJSONOr(usage, (*v1.Usage)(nil))
	item.Attempts = []Attempt{}
	item.Inputs = []RunInput{}
}

func scanRun(row sqlkit.Scanner) (Run, error) {
	var item Run
	var usage []byte
	if err := row.Scan(runScanDest(&item, &usage)...); err != nil {
		return Run{}, err
	}
	finalizeRun(&item, usage)
	return item, nil
}

func scanAttempt(row sqlkit.Scanner) (Attempt, error) {
	var item Attempt
	var usage, toolCalls, resultJSON []byte
	err := row.Scan(&item.ID, &item.RunID, &item.AttemptNo, &item.State, &item.DaemonInstance,
		&item.MachineID, &item.SlotID, &item.Tool, &item.ToolVersion, &item.Model, &item.ConfigVersion,
		&item.SessionRef, &item.SessionEpoch, &item.SessionReuse, &item.DirRef, &item.DirReuse, &item.ContextGap,
		&item.PrefixHash, &item.TopicStateHash, &item.BootstrapTokens, &item.DeltaTokens, &item.FailureStage, &item.FailureReason, &item.FailureDetail,
		&item.Retryable, &item.ContinueKey, &usage,
		&toolCalls, &resultJSON, &item.LateReports, &item.LeaseExpiresAt, &item.LastHeartbeatAt,
		&item.StartedAt, &item.FinishedAt, &item.CreatedAt)
	if err != nil {
		return Attempt{}, err
	}
	item.ToolCalls = sqlkit.UnmarshalJSONOr(toolCalls, ([]v1.RunToolCall)(nil))
	item.ToolCallCount = len(item.ToolCalls)
	return finishAttempt(item, usage, resultJSON)
}

// scanAttemptSummary reads attemptSummaryColumns: the tool call trace is replaced by its count.
func scanAttemptSummary(row sqlkit.Scanner) (Attempt, error) {
	var item Attempt
	var usage, resultJSON []byte
	err := row.Scan(&item.ID, &item.RunID, &item.AttemptNo, &item.State, &item.DaemonInstance,
		&item.MachineID, &item.SlotID, &item.Tool, &item.ToolVersion, &item.Model, &item.ConfigVersion,
		&item.SessionRef, &item.SessionEpoch, &item.SessionReuse, &item.DirRef, &item.DirReuse, &item.ContextGap,
		&item.PrefixHash, &item.TopicStateHash, &item.BootstrapTokens, &item.DeltaTokens, &item.FailureStage, &item.FailureReason, &item.FailureDetail,
		&item.Retryable, &item.ContinueKey, &usage,
		&item.ToolCallCount, &resultJSON, &item.LateReports, &item.LeaseExpiresAt, &item.LastHeartbeatAt,
		&item.StartedAt, &item.FinishedAt, &item.CreatedAt)
	if err != nil {
		return Attempt{}, err
	}
	return finishAttempt(item, usage, resultJSON)
}

// finishAttempt applies the timestamp, usage and result normalisation shared by both projections.
func finishAttempt(item Attempt, usage, resultJSON []byte) (Attempt, error) {
	item.CreatedAt = item.CreatedAt.UTC()
	if item.LeaseExpiresAt != nil {
		utc := item.LeaseExpiresAt.UTC()
		item.LeaseExpiresAt = &utc
	}
	if item.LastHeartbeatAt != nil {
		utc := item.LastHeartbeatAt.UTC()
		item.LastHeartbeatAt = &utc
	}
	if item.StartedAt != nil {
		utc := item.StartedAt.UTC()
		item.StartedAt = &utc
	}
	if item.FinishedAt != nil {
		utc := item.FinishedAt.UTC()
		item.FinishedAt = &utc
		if item.StartedAt != nil {
			item.DurationMS = utc.Sub(*item.StartedAt).Milliseconds()
		}
	}
	item.Usage = sqlkit.UnmarshalJSONOr(usage, (*v1.Usage)(nil))
	if len(resultJSON) > 0 {
		// Legacy or old-daemon result may be an empty object or lack the key: keep it unknown (nil).
		var stored struct {
			FileChanges *v1.FileChanges `json:"file_changes"`
		}
		if err := json.Unmarshal(resultJSON, &stored); err == nil {
			item.FileChanges = stored.FileChanges
		}
	}
	return item, nil
}

func scanInput(row sqlkit.Scanner) (RunInput, error) {
	var item RunInput
	err := row.Scan(&item.ID, &item.RunID, &item.MessageID, &item.Watermark, &item.Mode,
		&item.State, &item.CreatedAt, &item.ConsumedAt)
	if err != nil {
		return RunInput{}, err
	}
	item.CreatedAt = item.CreatedAt.UTC()
	if item.ConsumedAt != nil {
		utc := item.ConsumedAt.UTC()
		item.ConsumedAt = &utc
	}
	return item, nil
}

// validTrigger reports whether value is a known run trigger source.
func validTrigger(value string) bool {
	switch value {
	case "mention", "direct", "group_first", "group_handoff", "automation", "free", "start", "schedule":
		return true
	}
	return false
}

// triggerFromWork returns the first displayable trigger from the work item triggers; defaults to free when unknown.
func triggerFromWork(triggers []string) string {
	for _, candidate := range []string{"automation", "schedule", "mention", "group_first", "group_handoff", "direct", "start", "free"} {
		for _, trigger := range triggers {
			if trigger == candidate {
				return candidate
			}
		}
	}
	return "free"
}
