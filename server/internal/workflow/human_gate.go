package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/topic"
)

var errGateWaiting = errors.New("workflow: waiting for a person")

// Keep the active-run uniqueness constraint while parked. An open gate step
// and a released lease are committed together; neither a worker nor the
// interrupted-run sweep owns the run until the submission queues it again.
const waitingGate = `EXISTS (SELECT 1 FROM workflow_run_steps g
	WHERE g.run_id = workflow_runs.id AND g.kind = 'human_gate' AND g.status = 'running')`
const runStatus = `CASE WHEN status = 'running' AND ` + waitingGate + ` THEN 'waiting' ELSE status END`

// Decisions and all downstream outputs inherit the card topic's visibility.
const gateVisible = `(NOT EXISTS (SELECT 1 FROM workflow_run_steps g
    WHERE g.run_id = workflow_runs.id AND g.kind='human_gate') OR EXISTS (
    SELECT 1 FROM topics t WHERE t.id=workflow_runs.topic_id AND t.workspace_id=workflow_runs.workspace_id
    AND t.deleted_at IS NULL AND (t.visibility='public' OR EXISTS (
        SELECT 1 FROM topic_participants tp WHERE tp.workspace_id=t.workspace_id AND tp.topic_id=t.id
        AND tp.participant_kind='user' AND tp.participant_id=$4 AND tp.removed_at IS NULL))))`

// The public started_at stays unchanged. Only budget calculations discount
// completed waits, including when a later agent step loses its lease.
const budgetStart = `(coalesce(started_at, created_at) + coalesce((
	SELECT sum(g.finished_at - g.started_at) FROM workflow_run_steps g
	WHERE g.run_id = workflow_runs.id AND g.kind = 'human_gate' AND g.status = 'succeeded'
), interval '0'))`

// GateResult is the normalized, server-validated interaction, not the reply text.
type GateResult struct {
	MessageID string         `json:"message_id"`
	BlockID   string         `json:"block_id"`
	Kind      string         `json:"kind"`
	ActorID   string         `json:"actor_id,omitempty"`
	Decision  string         `json:"decision,omitempty"`
	Values    map[string]any `json:"values,omitempty"`
	Note      string         `json:"note,omitempty"`
}

func normalizeGate(step *Step) error {
	if kind := step.Gate["type"]; kind != "confirm" && kind != "form" {
		return invalid("steps", "gate_requires_confirm_or_form")
	}
	blocks, err := topic.NormalizeBlocks([]topic.MessageBlock{step.Gate})
	if err != nil {
		return err
	}
	gate := blocks[0]
	if respondent, ok := step.Gate["respondent"].(string); !ok || strings.TrimSpace(respondent) == "" {
		gate["respondent"] = "owner"
	}
	*step = Step{ID: step.ID, Kind: StepHumanGate, Gate: gate}
	return nil
}

func (step *RunStep) readGate() {
	var result GateResult
	if json.Unmarshal([]byte(step.Output), &result) != nil {
		return
	}
	step.MessageID, step.BlockID = result.MessageID, result.BlockID
	if step.Status == StatusRunning {
		step.Status, step.Output = StatusWaiting, ""
	} else if step.Status == StatusSucceeded {
		step.Result = &result
	}
}

func (ex *execution) executeGate(step Step, parentID string, iteration int) error {
	ex.stepSeq++
	if rec, ok := ex.history.pop(step.ID, parentID, iteration); ok {
		if rec.status != StatusSucceeded {
			return stepFailure(rec)
		}
		var result GateResult
		if err := json.Unmarshal([]byte(rec.output), &result); err != nil {
			return err
		}
		ex.gate = &result
		ex.keep(rec.output)
		return nil
	}
	if err := normalizeGate(&step); err != nil {
		return err
	}
	id := uuid.NewString()
	meta := ex.messageMeta("", id)
	meta["type"] = StepHumanGate
	message := topic.MessageInput{Blocks: []topic.MessageBlock{step.Gate}, Meta: meta}
	// Card, topic binding, step and lease release must become visible together,
	// even when this is the very first step and the topic does not exist yet.
	var parked bool
	message.ParkGate = func(ctx context.Context, tx pgx.Tx, msg topic.Message) error {
		if step.Gate["respondent"] == "owner" {
			var human bool
			if err := tx.QueryRow(ctx, `SELECT owner_kind='user' FROM topics WHERE id=$1`, msg.TopicID).Scan(&human); err != nil {
				return unavailable()
			}
			if !human {
				return invalid("gate.respondent", "topic_has_no_human_owner")
			}
		}
		tag, err := tx.Exec(ctx, `UPDATE workflow_runs SET topic_id=$3, lease_owner='', lease_expires_at=NULL
			WHERE workspace_id=$1 AND id=$2 AND status='running' AND lease_owner=$4 AND lease_expires_at > clock_timestamp()`,
			ex.run.WorkspaceID, ex.run.ID, msg.TopicID, ex.leaseToken)
		if err != nil {
			return unavailable()
		}
		if tag.RowsAffected() != 1 {
			return errLostLease
		}
		link, _ := json.Marshal(GateResult{MessageID: msg.ID, BlockID: step.Gate["id"].(string), Kind: step.Gate["type"].(string)})
		_, err = tx.Exec(ctx, `INSERT INTO workflow_run_steps
			(id,workspace_id,run_id,step_id,parent_step_id,kind,status,iteration,input,output,started_at)
			VALUES ($1,$2,$3,$4,$5,'human_gate','running',$6,$7,$8,clock_timestamp())`,
			id, ex.run.WorkspaceID, ex.run.ID, step.ID, parentID, iteration, step.Gate["title"], string(link))
		if err != nil {
			return unavailable()
		}
		parked = true
		return nil
	}
	topicID := ex.topicID
	if topicID == "" {
		topicID = ex.workflow.TargetTopicID
	}
	var err error
	if topicID == "" {
		in := ex.runTopicInput()
		in.FirstMessage = message
		_, err = ex.service.topics.CreateWithActor(ex.ctx, ex.run.WorkspaceID, topic.UserActor(ex.actorID), in, topic.RequestMeta{})
	} else {
		_, err = ex.service.topics.PostMessage(ex.ctx, ex.run.WorkspaceID, topicID, topic.UserActor(ex.actorID), message, topic.RequestMeta{})
	}
	if parked {
		// A post-commit topic read (or an ambiguous commit) must not fail an already parked run.
		// On rollback, the lease expires and the unrecorded gate is retried.
		return errGateWaiting
	}
	if err != nil {
		if interrupt := ex.ctxInterruption(); interrupt != nil {
			return interrupt
		}
		return err
	}
	return unavailable()
}

// ResolveGateTx is called inside SubmitInteraction after authorization, block
// validation and deduplication. A restart after commit cannot lose the wakeup:
// the ordinary queued-run scanner will also dispatch this continuation.
func (s *Service) ResolveGateTx(ctx context.Context, tx pgx.Tx, workspaceID string, msg topic.Message, answer topic.MessageInteraction) (func(), error) {
	runID, _ := msg.Meta["automation_run_id"].(string)
	stepID, _ := msg.Meta["automation_step_id"].(string)
	var workflowID string
	err := tx.QueryRow(ctx, `UPDATE workflow_runs SET status='queued'
		WHERE workspace_id=$1 AND id=$2 AND topic_id=$3 AND status='running' AND lease_owner='' AND lease_expires_at IS NULL
		RETURNING workflow_id::text`, workspaceID, runID, msg.TopicID).Scan(&workflowID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, conflict("gate_closed")
	}
	if err != nil {
		return nil, unavailable()
	}
	result := GateResult{MessageID: msg.ID, BlockID: answer.BlockID, ActorID: answer.ActorID, Kind: answer.Kind}
	result.Note, _ = answer.Payload["note"].(string)
	result.Values, _ = answer.Payload["values"].(map[string]any)
	result.Decision, _ = answer.Payload["decision"].(string)
	if answer.Kind == "form" {
		result.Decision = "submitted"
		if answer.Payload["cancelled"] == true {
			result.Decision = "cancelled"
		}
	}
	data, err := json.Marshal(result)
	if err != nil {
		return nil, invalid("payload", "invalid_payload")
	}
	// The interaction records submission time. The gate's wait ends only when
	// a worker actually claims the queued continuation with a slot.
	tag, err := tx.Exec(ctx, `UPDATE workflow_run_steps SET status='succeeded',output=$4
		WHERE workspace_id=$1 AND run_id=$2 AND id=$3 AND kind='human_gate' AND status='running'
		AND output::jsonb->>'message_id'=$5 AND output::jsonb->>'block_id'=$6`, workspaceID, runID, stepID, string(data), msg.ID, answer.BlockID)
	if err != nil {
		return nil, unavailable()
	}
	if tag.RowsAffected() != 1 {
		return nil, conflict("gate_closed")
	}
	return func() {
		wake := func() { s.launchExecute(runID, workflowID, workspaceID) }
		// A fast click may race the parking worker's deferred slot release.
		s.mu.Lock()
		if s.active[runID] {
			s.wake[runID] = wake
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		wake()
	}, nil
}

// Gate predicates bypass both the helper model and textual matching. In
// particular an earlier confirmation or a note cannot approve a later request.
func (ex *execution) gateDecision(condition string) (bool, error) {
	if ex.gate == nil {
		return false, fmt.Errorf("workflow: no human decision")
	}
	if condition == "gate.approved" {
		return ex.gate.Decision == "confirmed" || ex.gate.Decision == "submitted", nil
	}
	key, want, ok := strings.Cut(condition, "==")
	if !ok {
		return false, invalid("condition", "invalid_gate_predicate")
	}
	key, want = strings.TrimSpace(key), strings.TrimSpace(want)
	if key == "gate.decision" {
		return ex.gate.Decision == want, nil
	}
	if name, ok := strings.CutPrefix(key, "gate.values."); ok && name != "" {
		value, exists := ex.gate.Values[name]
		return exists && fmt.Sprint(value) == want, nil
	}
	return false, invalid("condition", "invalid_gate_predicate")
}
