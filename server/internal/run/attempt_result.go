package run

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/topic"
)

// ReportResult persists the execution result. Duplicate submissions for the same attempt are
// idempotent updates and do not duplicate messages or side effects.
func (s *Service) ReportResult(ctx context.Context, m machine.Credential, runID string,
	req v1.RunResultRequest, meta RequestMeta) (v1.RunResultResponse, error) {
	switch req.State {
	case v1.AttemptResultSucceeded, v1.AttemptResultFailed, v1.AttemptResultCancelled, v1.AttemptResultUnknown:
	default:
		return v1.RunResultResponse{}, invalid("state", "invalid_value")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.RunResultResponse{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	run, err := s.requireOwnedRun(ctx, tx, m, runID, true)
	if err != nil {
		return v1.RunResultResponse{}, err
	}
	attempt, err := s.requireCurrentAttempt(ctx, tx, run, req.AttemptID, req.DaemonInstance)
	if err != nil {
		return v1.RunResultResponse{}, err
	}
	if v1.IsTerminalRun(v1.RunState(run.State)) && attempt.State != "leased" && attempt.State != "running" {
		return v1.RunResultResponse{
			RunID: run.ID, AttemptID: attempt.ID, State: run.State,
			Outcome: run.ResultOutcome, ResultMessageID: run.ResultMessageID, Duplicate: true,
		}, nil
	}
	now := s.now()
	if req.DurationMS < 0 {
		return v1.RunResultResponse{}, invalid("duration_ms", "negative")
	}
	toolCallsJSON, _ := json.Marshal(req.ToolCalls)
	usageJSON, _ := json.Marshal(req.Usage)
	resultJSON, changesAccepted := encodeFileChanges(req.FileChanges)
	if req.FileChanges != nil && !changesAccepted {
		s.logger().Warn("file_changes_rejected", "run_id", run.ID, "attempt_id", attempt.ID,
			"reason", "invalid_payload")
	}

	// Persist attempt state first so a failed message write cannot leave the attempt continuable.
	if _, err := tx.Exec(ctx, `
		UPDATE run_attempts
		SET state = $3, usage = $4, tool_calls = $5, failure_stage = $6, retryable = $7,
		    continue_key = $8, session_ref = coalesce(nullif($9, ''), session_ref),
		    failure_reason = $11, failure_detail = $12,
		    finished_at = $10, updated_at = $10, lease_expires_at = NULL,
		    result = coalesce($13::jsonb, result)
		WHERE workspace_id = $1 AND id = $2`,
		m.WorkspaceID, attempt.ID, attemptStateFor(req.State), usageJSON, toolCallsJSON,
		failureStage(req), failureRetryable(req), failureContinueKey(req),
		strings.TrimSpace(req.SessionRef), now, failureReason(req), failureDetail(req),
		resultJSON); err != nil {
		return v1.RunResultResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	attemptEpoch := attempt.SessionEpoch
	if attemptEpoch < 1 {
		attemptEpoch = 1
	}
	failReason := failureReason(req)
	if err := s.updateRunContextOnNonSuccessTx(ctx, tx, m.WorkspaceID, run, attempt, req, failReason, attemptEpoch, now); err != nil {
		return v1.RunResultResponse{}, err
	}

	resultMessageID := ""
	terminalState := string(v1.RunSucceeded)
	outcome := strings.TrimSpace(req.Outcome)
	switch req.State {
	case v1.AttemptResultFailed:
		terminalState = string(v1.RunFailed)
		outcome = ""
	case v1.AttemptResultUnknown:
		terminalState = string(v1.RunUnknown)
		outcome = ""
	case v1.AttemptResultCancelled:
		terminalState = string(v1.RunCancelled)
		outcome = ""
	}

	var posted topic.Message
	spoke := false
	if req.State == v1.AttemptResultSucceeded {
		if posted, spoke, err = s.topics.RunReply(ctx, tx, m.WorkspaceID, run.TopicID, run.ID); err != nil {
			return v1.RunResultResponse{}, err
		}
		if outcome == "replied" && !spoke {
			if req.Reply == nil || strings.TrimSpace(req.Reply.Body) == "" {
				return v1.RunResultResponse{}, invalid("reply", "required_when_replied")
			}
			if isNoReplyToken(req.Reply.Body) {
				outcome = "no_reply"
			}
		}
		if err := s.recordSlotSuccessTx(ctx, tx, m.WorkspaceID, run.AgentID, attempt.SlotID, now); err != nil {
			return v1.RunResultResponse{}, err
		}
	}

	prevAttemptedSlots := copySlotIDs(run.AttemptedSlotIDs)
	attemptedSlots, failoverQueued, err := s.evaluateFailoverTx(ctx, tx, m.WorkspaceID, run, attempt, req, failReason, now)
	if err != nil {
		return v1.RunResultResponse{}, err
	}
	retryQueued := req.State == v1.AttemptResultFailed && !failoverQueued && autoRetryable(req) && run.AttemptCount < s.opts.RetryMaxAttempts

	var publishReply func()
	replyMeta := topic.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID}
	var replySequence int64
	if req.State == v1.AttemptResultSucceeded && spoke {
		outcome = "replied"
		resultMessageID = posted.ID
		replySequence = posted.Sequence
		if publishReply, err = s.topics.CompleteRunReplyTx(ctx, tx, m.WorkspaceID, topic.CompleteRunReplyInput{
			TopicID: run.TopicID, AgentID: run.AgentID, WorkID: run.WorkItemID, RunID: run.ID,
		}, replyMeta); err != nil {
			return v1.RunResultResponse{}, err
		}
	} else if req.State == v1.AttemptResultSucceeded && outcome == "replied" {
		var message topic.Message
		message, publishReply, err = s.topics.AppendAgentMessageTx(ctx, tx, m.WorkspaceID, topic.AgentMessageInput{
			TopicID: run.TopicID, AgentID: run.AgentID, WorkID: run.WorkItemID, RunID: run.ID,
			BodyFormat: req.Reply.BodyFormat, Body: fallbackReplyBody(req.Reply.Body),
			Mentions: req.Reply.Mentions, AttachmentIDs: req.Reply.AttachmentIDs,
			DedupeKey: "run:" + attempt.ID, RequestedBy: run.OriginUserID,
		}, replyMeta)
		if err != nil {
			return v1.RunResultResponse{}, err
		}
		resultMessageID = message.ID
		replySequence = message.Sequence
	} else if req.State == v1.AttemptResultSucceeded && outcome == "no_reply" {
		if publishReply, err = s.topics.RecordNoReplyTx(ctx, tx, m.WorkspaceID, topic.NoReplyInput{
			TopicID: run.TopicID, AgentID: run.AgentID, WorkID: run.WorkItemID, RunID: run.ID,
		}, replyMeta); err != nil {
			return v1.RunResultResponse{}, err
		}
	} else if req.State == v1.AttemptResultCancelled {
		if err := s.topics.CancelWorkTx(ctx, tx, m.WorkspaceID, run.WorkItemID); err != nil {
			return v1.RunResultResponse{}, err
		}
	} else if req.State == v1.AttemptResultSucceeded {
		return v1.RunResultResponse{}, invalid("outcome", "required_when_succeeded")
	} else if !failoverQueued && !retryQueued {
		if err := s.topics.FailWorkTx(ctx, tx, m.WorkspaceID, run.WorkItemID, false); err != nil {
			return v1.RunResultResponse{}, err
		}
	}

	if req.State == v1.AttemptResultSucceeded {
		if err := s.updateRunContextOnSuccessTx(ctx, tx, m.WorkspaceID, run, attempt, req, spoke, posted.Body, replySequence, attemptEpoch, now); err != nil {
			return v1.RunResultResponse{}, err
		}
	}

	if err := s.requeueInputsTx(ctx, tx, run); err != nil {
		return v1.RunResultResponse{}, err
	}

	if failoverQueued {
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'queued', waiting_reason = '', machine_id = NULL,
			       target_slot_id = '', attempted_slot_ids = $10, current_attempt_id = NULL,
			       failure_stage = $3, retryable = true, continue_key = $4,
			       failure_reason = $8, failure_detail = $9,
			       next_attempt_at = $5, usage = $6, updated_at = $7
			WHERE workspace_id = $1 AND id = $2`,
			m.WorkspaceID, run.ID, failureStage(req), failureContinueKey(req), now,
			usageJSON, now, failureReason(req), failureDetail(req), attemptedSlots); err != nil {
			return v1.RunResultResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		terminalState = string(v1.RunQueued)
	} else if retryQueued {
		nextAttemptAt := now.Add(s.retryBackoff(run.AttemptCount))
		if isSessionRecoveryReason(failReason) {
			nextAttemptAt = now
		}
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = 'queued', waiting_reason = '', target_slot_id = '', current_attempt_id = NULL,
			       attempted_slot_ids = $10,
			       failure_stage = $3, retryable = true, continue_key = $4,
			       failure_reason = $8, failure_detail = $9,
			       next_attempt_at = $5, usage = $6, updated_at = $7
			WHERE workspace_id = $1 AND id = $2`,
			m.WorkspaceID, run.ID, failureStage(req), failureContinueKey(req), nextAttemptAt,
			usageJSON, now, failureReason(req), failureDetail(req), prevAttemptedSlots); err != nil {
			return v1.RunResultResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		terminalState = string(v1.RunQueued)
	} else {
		if _, err := tx.Exec(ctx, `
			UPDATE runs SET state = $3, waiting_reason = '', result_outcome = $4,
			       result_message_id = NULLIF($5, '')::uuid, failure_stage = $6,
			       retryable = $7, continue_key = $8, usage = $9,
			       attempted_slot_ids = $13,
			       failure_reason = $11, failure_detail = $12, updated_at = $10
			WHERE workspace_id = $1 AND id = $2`,
			m.WorkspaceID, run.ID, terminalState, outcome, resultMessageID,
			failureStage(req), failureRetryable(req), failureContinueKey(req), usageJSON, now,
			failureReason(req), failureDetail(req), attemptedSlots); err != nil {
			return v1.RunResultResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.RunResultResponse{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if publishReply != nil {
		publishReply()
	}

	// Void pending elevation requests when the run ends so late approvals no longer apply.
	if !failoverQueued && !retryQueued {
		if _, err := s.agents.VoidRunOperations(ctx, m.WorkspaceID, run.ID, "run_finished",
			agent.RequestMeta{RequestID: meta.RequestID, TraceID: meta.TraceID}); err != nil {
			s.logger().Error("run_void_operations_failed", "error", err, "run_id", run.ID)
		}
	}

	s.emitResultEvent(ctx, m.WorkspaceID, run, attempt, req, meta, terminalState, outcome, resultMessageID, failoverQueued)

	return v1.RunResultResponse{
		RunID: run.ID, AttemptID: attempt.ID, State: terminalState, Outcome: outcome,
		ResultMessageID: resultMessageID,
	}, nil
}

func (s *Service) updateRunContextOnNonSuccessTx(ctx context.Context, tx pgx.Tx, workspaceID string,
	run Run, attempt Attempt, req v1.RunResultRequest, failReason string, attemptEpoch int, now time.Time) error {
	if req.State == v1.AttemptResultFailed && isSessionRecoveryReason(failReason) {
		rotReason := rotationReasonForFailure(failReason)
		if _, err := tx.Exec(ctx, `
			UPDATE run_contexts
			SET session_ref = '',
			    pending_rotation_reason = $5,
			    updated_at = $6
			WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND tool = $4
			  AND session_epoch = $7`,
			workspaceID, run.TopicID, run.AgentID, attempt.Tool, rotReason, now, attemptEpoch); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	}
	if req.State != v1.AttemptResultSucceeded {
		if sessionRef := strings.TrimSpace(req.SessionRef); sessionRef != "" {
			dirRef := strings.TrimSpace(req.DirRef)
			if dirRef == "" {
				dirRef = attempt.DirRef
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO run_contexts (workspace_id, topic_id, agent_id, tool, session_ref,
					session_epoch, session_updated_at, dir_ref, dir_updated_at, updated_at)
				VALUES ($1,$2,$3,$4,$5,$8,$6,$7,$6,$6)
				ON CONFLICT (workspace_id, topic_id, agent_id, tool) DO UPDATE
				SET session_ref = EXCLUDED.session_ref, session_updated_at = EXCLUDED.session_updated_at,
				    dir_ref = EXCLUDED.dir_ref, dir_updated_at = EXCLUDED.dir_updated_at,
				    updated_at = EXCLUDED.updated_at
				WHERE run_contexts.session_epoch = $8 AND run_contexts.pending_rotation_reason = ''`,
				workspaceID, run.TopicID, run.AgentID, attempt.Tool, sessionRef, now, dirRef, attemptEpoch); err != nil {
				return v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
	}
	return nil
}

func copySlotIDs(src []string) []string {
	out := make([]string, len(src))
	copy(out, src)
	return out
}

func (s *Service) evaluateFailoverTx(ctx context.Context, tx pgx.Tx, workspaceID string,
	run Run, attempt Attempt, req v1.RunResultRequest, failReason string, now time.Time) ([]string, bool, error) {
	attemptedSlots := copySlotIDs(run.AttemptedSlotIDs)
	if req.State != v1.AttemptResultFailed {
		return attemptedSlots, false, nil
	}
	if attempt.SlotID != "" {
		seenSlot := false
		for _, id := range attemptedSlots {
			if id == attempt.SlotID {
				seenSlot = true
				break
			}
		}
		if !seenSlot {
			attemptedSlots = append(attemptedSlots, attempt.SlotID)
		}
	}
	eligibleForFailover := !isSessionRecoveryReason(failReason) && (isFailoverReason(failReason) || failureRetryable(req))
	hasBackup, policy, err := s.hasFailoverCandidateTx(ctx, tx, workspaceID, run.AgentID, attemptedSlots, now)
	if err != nil {
		return nil, false, err
	}
	if attempt.SlotID != "" && eligibleForFailover && hasBackup && policy.Enabled {
		if err := s.recordSlotFailureTx(ctx, tx, workspaceID, run.AgentID, attempt.SlotID, failReason, policy.CooldownSeconds, now); err != nil {
			return nil, false, err
		}
	}
	maxFailover := s.opts.RetryMaxAttempts
	if policy.MaxAttempts > maxFailover {
		maxFailover = policy.MaxAttempts
	}
	failoverQueued := hasBackup && policy.Enabled && eligibleForFailover && run.AttemptCount < maxFailover
	return attemptedSlots, failoverQueued, nil
}

func (s *Service) emitResultEvent(ctx context.Context, workspaceID string, run Run, attempt Attempt,
	req v1.RunResultRequest, meta RequestMeta, terminalState, outcome, resultMessageID string, failoverQueued bool) {
	switch terminalState {
	case string(v1.RunQueued):
		if failoverQueued {
			s.emit(ctx, v1.EventEnvelope{
				WorkspaceID: workspaceID, Type: v1.EventRunQueued,
				Source:  v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
				Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID, AgentID: run.AgentID},
				Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID),
					CorrelationID: run.CorrelationID, InputWatermark: run.InputWatermark},
				Payload: mustPayload(v1.RunQueuedPayload{
					CorrelationID: run.CorrelationID, QueuePosition: 1, Reason: "failover",
				}),
			})
		}
	case string(v1.RunSucceeded):
		if outcome == "no_reply" {
			s.emit(ctx, v1.EventEnvelope{
				WorkspaceID: workspaceID, Type: v1.EventRunNoReply,
				Source:  v1.EventSource{Kind: v1.SourceKindAgent, ID: run.AgentID},
				Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID, AgentID: run.AgentID},
				Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID),
					CorrelationID: run.CorrelationID, InputWatermark: run.InputWatermark},
				Payload: mustPayload(v1.RunNoReplyPayload{Watermark: run.InputWatermark, Usage: req.Usage}),
			})
		} else {
			s.emit(ctx, v1.EventEnvelope{
				WorkspaceID: workspaceID, Type: v1.EventRunSucceeded,
				Source: v1.EventSource{Kind: v1.SourceKindAgent, ID: run.AgentID},
				Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID,
					AgentID: run.AgentID, AttemptID: attempt.ID},
				Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID),
					CorrelationID: run.CorrelationID, InputWatermark: run.InputWatermark},
				Payload: mustPayload(v1.RunSucceededPayload{
					AttemptID: attempt.ID, DurationMS: req.DurationMS, Usage: req.Usage,
					ResultMessageID: resultMessageID,
				}),
			})
		}
	case string(v1.RunCancelled):
		cancelledBy := run.CancelRequestedBy
		if cancelledBy == "" {
			cancelledBy = run.OriginUserID
		}
		s.emitCancelled(ctx, run, attempt.ID, cancelledBy, true, run)
	case string(v1.RunUnknown):
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: workspaceID, Type: v1.EventRunResultUnknown,
			Source: v1.EventSource{Kind: v1.SourceKindAgent, ID: run.AgentID},
			Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID,
				AgentID: run.AgentID, AttemptID: attempt.ID},
			Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID),
				CorrelationID: run.CorrelationID},
			Payload: mustPayload(v1.RunResultUnknownPayload{
				AttemptID: attempt.ID, VerifyKey: "run.verify_external_state",
			}),
		})
	default:
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: workspaceID, Type: v1.EventRunFailed,
			Source: v1.EventSource{Kind: v1.SourceKindAgent, ID: run.AgentID},
			Subject: v1.Subject{TopicID: run.TopicID, RoundID: run.RoundID, RunID: run.ID,
				AgentID: run.AgentID, AttemptID: attempt.ID},
			Causality: v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID),
				CorrelationID: run.CorrelationID, InputWatermark: run.InputWatermark},
			Payload: mustPayload(v1.RunFailedPayload{
				AttemptID: attempt.ID, Code: failureCode(req), FailureStage: failureStage(req),
				Retryable: failureRetryable(req), ContinueKey: failureContinueKey(req),
			}),
		})
	}
}
