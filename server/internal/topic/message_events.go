package topic

import (
	"context"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// emitMessageEvents publishes message, delivery, and round-opened events after commit.
func (s *Service) emitMessageEvents(ctx context.Context, topic topicRow, result messageResult, runID string, meta RequestMeta) {
	trace := traceOr(meta.TraceID, meta.RequestID)
	if result.RoundOpened {
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: topic.WorkspaceID,
			Type:        v1.EventRoundOpened,
			Source:      v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject:     v1.Subject{TopicID: topic.ID, RoundID: result.Round.ID},
			Causality:   v1.Causality{TraceID: trace},
			Payload: mustPayload(v1.RoundOpenedPayload{
				TriggerMessageID: result.Message.ID, Mode: result.Round.Mode,
			}),
		})
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: topic.WorkspaceID,
		Type:        v1.EventMessageCreated,
		Source:      messageSource(result.Message),
		Subject:     v1.Subject{TopicID: topic.ID, RoundID: result.Message.RoundID, MessageID: result.Message.ID},
		Causality:   v1.Causality{TraceID: trace, CorrelationID: result.Message.ID},
		Payload: mustPayload(v1.MessageCreatedPayload{
			Kind: result.Message.AuthorKind, AuthorID: result.Message.AuthorID,
			BodyFormat: result.Message.BodyFormat, AgentRunID: runID, VisibleTo: visibleTo(topic),
		}),
	})
	for _, target := range result.Targets {
		if !target.Created {
			continue
		}
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: topic.WorkspaceID,
			Type:        v1.EventMessageDelivered,
			Source:      v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
			Subject:     v1.Subject{TopicID: topic.ID, MessageID: result.Message.ID, AgentID: target.AgentID},
			Causality:   v1.Causality{TraceID: trace, CorrelationID: result.Message.ID, InputWatermark: result.Message.Sequence},
			Payload:     mustPayload(v1.MessageDeliveredPayload{Status: v1.MessageDelivered}),
		})
	}
}

func messageSource(msg Message) v1.EventSource {
	switch msg.AuthorKind {
	case "agent":
		return v1.EventSource{Kind: v1.SourceKindAgent, ID: msg.AuthorID}
	case "user":
		return v1.EventSource{Kind: v1.SourceKindUser, ID: msg.AuthorID}
	default:
		return v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"}
	}
}

func (s *Service) emitProcessed(ctx context.Context, workspaceID, topicID string, work WorkItem,
	runID string, reply bool, watermark int64, meta RequestMeta) {
	if work.TriggerMessageID == "" {
		return
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventMessageProcessed,
		Source:      v1.EventSource{Kind: v1.SourceKindAgent, ID: work.AgentID},
		Subject: v1.Subject{
			TopicID: topicID, MessageID: work.TriggerMessageID, AgentID: work.AgentID,
			RunID: runID, RoundID: work.RoundID,
		},
		Causality: v1.Causality{
			TraceID: traceOr(meta.TraceID, meta.RequestID), CorrelationID: work.SourceEventKey,
			InputWatermark: watermark,
		},
		Payload: mustPayload(v1.MessageProcessedPayload{
			Watermark: watermark, RunID: runID, Reply: reply,
		}),
	})
}

// emitSilenceIfNeeded broadcasts round silence when no pending, claimed, or failed work remains.
func (s *Service) emitSilenceIfNeeded(ctx context.Context, workspaceID, topicID string) {
	var roundID string
	var watermark int64
	err := s.pool.QueryRow(ctx, `
		WITH open_round AS (
			SELECT r.id, r.silent_watermark, t.last_message_sequence AS watermark
			FROM topic_rounds r
			JOIN topics t ON t.id = r.topic_id AND t.workspace_id = r.workspace_id
			WHERE r.workspace_id = $1 AND r.topic_id = $2 AND r.state = 'open'
			  AND r.silent_watermark < t.last_message_sequence
		), blocked AS (
			SELECT 1
			FROM topic_work_items w
			JOIN open_round o ON o.id = w.round_id
			WHERE w.workspace_id = $1 AND w.topic_id = $2
			  AND (w.state IN ('pending', 'claimed')
			       OR (w.state = 'completed' AND w.outcome = 'failed'))
		)
		UPDATE topic_rounds r SET silent_watermark = o.watermark
		FROM open_round o
		WHERE r.id = o.id AND NOT EXISTS (SELECT 1 FROM blocked)
		RETURNING r.id::text, o.watermark`, workspaceID, topicID).Scan(&roundID, &watermark)
	if err != nil {
		if !sqlkit.IsNotFound(err) {
			s.log.Error("topic_silence_check_failed", "error", err, "workspace_id", workspaceID, "topic_id", topicID)
		}
		return
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventRoundSilent,
		Source:      v1.EventSource{Kind: v1.SourceKindSystem, ID: "controlplane"},
		Subject:     v1.Subject{TopicID: topicID, RoundID: roundID},
		Causality:   v1.Causality{TraceID: uuid.NewString(), InputWatermark: watermark},
		Payload:     mustPayload(v1.RoundSilentPayload{Watermark: watermark}),
	})
}
