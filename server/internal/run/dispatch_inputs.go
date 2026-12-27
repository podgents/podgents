package run

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/machine"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

type activeRunInputTarget struct {
	ID        string
	TopicID   string
	RobotID   string
	RoundID   string
	Watermark int64
	Tool      string
}

// inputsForLease returns inputs not yet consumed by this run (including message bodies), for the Daemon to append or resume.
func (s *Service) inputsForLease(ctx context.Context, q sqlkit.Querier, workspaceID, runID string) ([]v1.RunInput, error) {
	out, err := sqlkit.QueryAll(ctx, q, `
		SELECT i.work_item_id::text, coalesce(i.message_id::text, ''), i.watermark, i.mode, i.created_at,
		       coalesce(m.author_kind, ''), coalesce(m.author_id::text, ''),
		       coalesce(u.display_name, a.name, ''),
		       coalesce(m.body_format, ''), coalesce(m.body, '')
		FROM run_inputs i
		LEFT JOIN topic_messages m ON m.id = i.message_id AND m.workspace_id = i.workspace_id
		LEFT JOIN users u ON m.author_kind = 'user' AND u.id::text = m.author_id
		LEFT JOIN agents a ON m.author_kind = 'agent' AND a.id::text = m.author_id
		WHERE i.workspace_id = $1 AND i.run_id = $2 AND i.state = 'delivered'
		  AND (m.id IS NULL OR m.withdrawn_at IS NULL)
		ORDER BY i.watermark, i.created_at`,
		func(sc sqlkit.Scanner) (v1.RunInput, error) {
			var item v1.RunInput
			if err := sc.Scan(&item.ID, &item.MessageID, &item.Watermark, &item.Mode, &item.CreatedAt,
				&item.AuthorKind, &item.AuthorID, &item.AuthorName, &item.BodyFormat, &item.Body); err != nil {
				return v1.RunInput{}, err
			}
			item.CreatedAt = item.CreatedAt.UTC()
			return item, nil
		}, workspaceID, runID)
	if err != nil {
		return nil, unavailable()
	}
	return out, nil
}

// attachInputsTx delivers arrived new work to in-flight runs on this machine.
// Only inputs in still-open rounds with a watermark above the run start are handled; when the tool
// does not support appending, inputs are marked queued and resumed after the current round ends.
func (s *Service) attachInputsTx(ctx context.Context, tx pgx.Tx, m machine.Credential,
	now time.Time) ([]v1.EventEnvelope, error) {
	active, err := sqlkit.QueryAll(ctx, tx, `
		SELECT r.id, r.topic_id, r.agent_id, r.round_id, r.input_watermark,
		       coalesce(a.tool, '')
		FROM runs r
		LEFT JOIN run_attempts a ON a.id = r.current_attempt_id
		WHERE r.workspace_id = $1 AND r.machine_id = $2 AND r.state IN ('leased', 'running')
		  AND r.cancel_requested_at IS NULL
		ORDER BY r.created_at
		FOR UPDATE OF r`,
		func(sc sqlkit.Scanner) (activeRunInputTarget, error) {
			var item activeRunInputTarget
			err := sc.Scan(&item.ID, &item.TopicID, &item.RobotID, &item.RoundID, &item.Watermark, &item.Tool)
			return item, err
		}, m.WorkspaceID, m.MachineID)
	if err != nil {
		return nil, unavailable()
	}
	if len(active) == 0 {
		return []v1.EventEnvelope{}, nil
	}

	pendingByRun, err := s.pendingWorkForRunsTx(ctx, tx, m.WorkspaceID, active)
	if err != nil {
		return nil, err
	}

	events := make([]v1.EventEnvelope, 0)
	for _, item := range active {
		candidates := pendingByRun[item.ID]
		if len(candidates) == 0 {
			continue
		}
		mode := v1.InputModeQueued
		if m.SupportsCapability(item.Tool, "append_input") {
			mode = v1.InputModeAppended
		}
		for _, work := range candidates {
			// Recheck pending & non-withdrawn state under FOR SHARE (m -> w order matching WithdrawMessage)
			// so a concurrent withdrawal cannot slip past READ COMMITTED snapshots and be resurrected.
			tag, err := tx.Exec(ctx, `
				INSERT INTO run_inputs (workspace_id, run_id, work_item_id, message_id, watermark, mode, state)
				SELECT $1, $2, w.id, w.trigger_message_id, $4, $5, 'delivered'
				FROM topic_messages m
				JOIN topic_work_items w ON w.trigger_message_id = m.id AND w.workspace_id = m.workspace_id
				WHERE w.workspace_id = $1 AND w.id = $3 AND w.state = 'pending' AND m.withdrawn_at IS NULL
				FOR SHARE OF m, w
				ON CONFLICT (workspace_id, work_item_id) DO UPDATE
				SET run_id = EXCLUDED.run_id, mode = EXCLUDED.mode, state = 'delivered',
				    consumed_at = NULL
				WHERE run_inputs.state = 'requeued'`,
				m.WorkspaceID, item.ID, work.ID, work.InputWatermark, mode)
			if err != nil {
				return nil, v1.NewAPIError(v1.ErrInternal, nil)
			}
			if tag.RowsAffected() == 0 {
				continue
			}
			events = append(events, v1.EventEnvelope{
				WorkspaceID: m.WorkspaceID,
				Type:        v1.EventRunInputAppended,
				Source:      v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
				Subject: v1.Subject{TopicID: item.TopicID, RoundID: item.RoundID, RunID: item.ID,
					AgentID: item.RobotID, MessageID: work.TriggerMessageID},
				Causality: v1.Causality{TraceID: uuid.NewString(), CorrelationID: work.SourceEventKey,
					InputWatermark: work.InputWatermark},
				Payload: mustPayload(v1.RunInputAppendedPayload{
					MessageID: work.TriggerMessageID, Mode: mode, Watermark: work.InputWatermark,
				}),
			})
		}
	}
	return events, nil
}

// pendingWorkForRunsTx batch-loads up to 10 deliverable pending work items per active run
// in a single query, avoiding N+1 lookups across active runs on the same machine.
func (s *Service) pendingWorkForRunsTx(ctx context.Context, tx pgx.Tx, workspaceID string, active []activeRunInputTarget) (map[string][]topic.WorkItem, error) {
	runIDs := make([]string, len(active))
	topicIDs := make([]string, len(active))
	agentIDs := make([]string, len(active))
	roundIDs := make([]string, len(active))
	watermarks := make([]int64, len(active))
	for i, item := range active {
		runIDs[i] = item.ID
		topicIDs[i] = item.TopicID
		agentIDs[i] = item.RobotID
		roundIDs[i] = item.RoundID
		watermarks[i] = item.Watermark
	}

	out, err := sqlkit.QueryGrouped(ctx, tx, `
		WITH active_runs AS (
			SELECT * FROM unnest($2::uuid[], $3::uuid[], $4::uuid[], $5::uuid[], $6::bigint[])
			AS t(run_id, topic_id, agent_id, round_id, after_watermark)
		),
		ranked AS (
			SELECT ar.run_id::text AS run_id,
			       w.id, w.topic_id, coalesce(w.round_id::text, '') AS round_id, w.agent_id, w.source_event_key,
			       w.triggers, coalesce(w.trigger_message_id::text, '') AS trigger_message_id,
			       coalesce(w.trigger_handoff_id::text, '') AS trigger_handoff_id,
			       w.input_watermark, w.origin_user_id, w.state, w.outcome, w.created_at, w.claimed_at, w.completed_at,
			       ROW_NUMBER() OVER (PARTITION BY ar.run_id ORDER BY w.input_watermark, w.created_at) AS rn
			FROM active_runs ar
			JOIN topic_work_items w
			  ON w.workspace_id = $1 AND w.topic_id = ar.topic_id AND w.agent_id = ar.agent_id
			 AND w.round_id = ar.round_id AND w.state = 'pending'
			 AND w.input_watermark > ar.after_watermark
			 AND w.trigger_message_id IS NOT NULL
			JOIN topic_rounds rd ON rd.id = w.round_id AND rd.workspace_id = w.workspace_id AND rd.state = 'open'
			JOIN topic_messages m ON m.id = w.trigger_message_id AND m.workspace_id = w.workspace_id AND m.withdrawn_at IS NULL
		)
		SELECT run_id, id, topic_id, round_id, agent_id, source_event_key,
		       triggers, trigger_message_id, trigger_handoff_id,
		       input_watermark, origin_user_id, state, outcome, created_at, claimed_at, completed_at
		FROM ranked
		WHERE rn <= 10
		ORDER BY run_id, input_watermark, created_at`,
		func(sc sqlkit.Scanner) (string, topic.WorkItem, error) {
			var runID string
			var item topic.WorkItem
			if err := sc.Scan(&runID, &item.ID, &item.TopicID, &item.RoundID, &item.AgentID, &item.SourceEventKey,
				&item.Triggers, &item.TriggerMessageID, &item.TriggerHandoffID, &item.InputWatermark,
				&item.OriginUserID, &item.State, &item.Outcome, &item.CreatedAt, &item.ClaimedAt,
				&item.CompletedAt); err != nil {
				return "", topic.WorkItem{}, err
			}
			item.WorkspaceID = workspaceID
			return runID, item, nil
		}, workspaceID, runIDs, topicIDs, agentIDs, roundIDs, watermarks)
	if err != nil {
		return nil, unavailable()
	}
	return out, nil
}
