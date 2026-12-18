package topic

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	roundColumns = `
		r.id::text, r.topic_id::text, r.state, r.mode, r.opened_at, r.ended_at,
		coalesce(r.ended_by::text, ''), r.end_in_flight, r.end_cancelled, r.watermark,
		CASE WHEN r.state = 'open' THEN NOT EXISTS (
			SELECT 1 FROM topic_work_items w
			WHERE w.workspace_id = r.workspace_id AND w.topic_id = r.topic_id AND w.round_id = r.id
			  AND (w.state IN ('pending', 'claimed')
			       OR (w.state = 'completed' AND w.outcome = 'failed'))
		) ELSE false END`

	roundInsertReturning = `
		id::text, topic_id::text, state, mode, opened_at, ended_at,
		coalesce(ended_by::text, ''), end_in_flight, end_cancelled, watermark, false`
)

func scanRound(row sqlkit.Scanner) (Round, error) {
	var item Round
	var endedAt *time.Time
	err := row.Scan(&item.ID, &item.TopicID, &item.State, &item.Mode, &item.OpenedAt, &endedAt,
		&item.EndedBy, &item.InFlight, &item.Cancelled, &item.Watermark, &item.Silent)
	if err != nil {
		return Round{}, err
	}
	item.OpenedAt = item.OpenedAt.UTC()
	if endedAt != nil {
		utc := endedAt.UTC()
		item.EndedAt = &utc
	}
	return item, nil
}

func (s *Service) loadRound(ctx context.Context, q sqlkit.Querier, workspaceID, topicID, roundID string) (Round, error) {
	if _, err := uuid.Parse(roundID); err != nil {
		return Round{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	item, err := sqlkit.QueryOneOrNotFound(ctx, q, v1.NewAPIError(v1.ErrNotFound, nil),
		`SELECT `+roundColumns+` FROM topic_rounds r WHERE r.workspace_id = $1 AND r.topic_id = $2 AND r.id = $3`,
		scanRound, workspaceID, topicID, roundID)
	if err != nil {
		return Round{}, mapDBErr(err, v1.ErrUnavailable)
	}
	return item, nil
}

func (s *Service) openRound(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string) (*Round, error) {
	item, err := scanRound(q.QueryRow(ctx, `SELECT `+roundColumns+`
		FROM topic_rounds r
		WHERE r.workspace_id = $1 AND r.topic_id = $2 AND r.state = 'open'`,
		workspaceID, topicID))
	if sqlkit.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return &item, nil
}

// currentRound returns the open round if any, otherwise the most recent round.
func (s *Service) currentRound(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string) (*Round, error) {
	item, err := scanRound(q.QueryRow(ctx, `SELECT `+roundColumns+`
		FROM topic_rounds r
		WHERE r.workspace_id = $1 AND r.topic_id = $2
		ORDER BY (r.state = 'open') DESC, r.opened_at DESC, r.id DESC
		LIMIT 1`, workspaceID, topicID))
	if sqlkit.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return &item, nil
}

func (s *Service) resolveRoundTx(ctx context.Context, tx pgx.Tx, topic topicRow, msg Message, fixedRoundID string) (Round, bool, error) {
	if fixedRoundID != "" {
		round, err := s.loadRound(ctx, tx, topic.WorkspaceID, topic.ID, fixedRoundID)
		return round, false, err
	}
	if open, err := s.openRound(ctx, tx, topic.WorkspaceID, topic.ID); err != nil {
		return Round{}, false, err
	} else if open != nil {
		return *open, false, nil
	}
	if msg.AuthorKind == "system" {
		if latest, err := s.currentRound(ctx, tx, topic.WorkspaceID, topic.ID); err != nil {
			return Round{}, false, err
		} else if latest != nil {
			return *latest, false, nil
		}
	}
	openedBy := msg.CausedBy
	if openedBy == "" && msg.AuthorKind == "user" {
		openedBy = msg.AuthorID
	}
	round, err := s.insertRoundTx(ctx, tx, topic, msg.ID, openedBy, msg.Sequence)
	if err != nil {
		return Round{}, false, err
	}
	return round, true, nil
}

func (s *Service) insertRoundTx(ctx context.Context, tx pgx.Tx, topic topicRow,
	triggerMessageID, openedBy string, watermark int64) (Round, error) {
	round, err := scanRound(tx.QueryRow(ctx, `
		INSERT INTO topic_rounds (
			workspace_id, topic_id, state, mode, trigger_message_id, opened_by, watermark
		) VALUES ($1,$2,'open',$3,NULLIF($4,'')::uuid,NULLIF($5,'')::uuid,$6)
		RETURNING `+roundInsertReturning,
		topic.WorkspaceID, topic.ID, topic.Mode, triggerMessageID, openedBy, watermark))
	if err != nil {
		return Round{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return round, nil
}

// EndRound cancels unstarted free replies in the round while keeping explicit and in-flight work.
func (s *Service) EndRound(ctx context.Context, workspaceID, topicID, roundID string, actor Actor, meta RequestMeta) (Round, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicMessage)
	if err != nil {
		return Round{}, err
	}
	type txOut struct {
		round        Round
		alreadyEnded bool
	}
	committed, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (txOut, error) {
		topic, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
		if err != nil {
			return txOut{}, err
		}
		if err := s.authorizeActorVisible(ctx, tx, topic, actor, actorUserID); err != nil {
			return txOut{}, err
		}
		kind, participantID := participantIsAgent(actor, actorUserID)
		ok, err := isParticipant(ctx, tx, workspaceID, topicID, kind, participantID)
		if err != nil {
			return txOut{}, err
		}
		if !ok {
			return txOut{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_participant"})
		}
		round, err := sqlkit.QueryOneOrNotFound(ctx, tx, v1.NewAPIError(v1.ErrNotFound, nil),
			`SELECT `+roundColumns+` FROM topic_rounds r WHERE r.workspace_id = $1 AND r.topic_id = $2 AND r.id = $3 FOR UPDATE OF r`,
			scanRound, workspaceID, topicID, roundID)
		if err != nil {
			return txOut{}, mapDBErr(err, v1.ErrUnavailable)
		}
		if round.State == "ended" {
			return txOut{round: round, alreadyEnded: true}, nil
		}
		cancelled, err := tx.Exec(ctx, `
			UPDATE topic_work_items
			SET state = 'cancelled', completed_at = now()
			WHERE workspace_id = $1 AND topic_id = $2 AND round_id = $3 AND state = 'pending'
			  AND NOT (triggers && $4::text[])`, workspaceID, topicID, roundID, explicitTriggers)
		if err != nil {
			return txOut{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		inFlight, err := sqlkit.QueryScalar[int](ctx, tx, `
			SELECT count(*) FROM topic_work_items
			WHERE workspace_id = $1 AND topic_id = $2 AND round_id = $3 AND state = 'claimed'`,
			workspaceID, topicID, roundID)
		if err != nil {
			return txOut{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		endedAt := s.now().UTC()
		if _, err := tx.Exec(ctx, `
			UPDATE topic_rounds
			SET state = 'ended', ended_at = $4, ended_by = $5, end_in_flight = $6, end_cancelled = $7
			WHERE workspace_id = $1 AND topic_id = $2 AND id = $3`,
			workspaceID, topicID, roundID, endedAt, actorUserID, inFlight, cancelled.RowsAffected()); err != nil {
			return txOut{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.audit(ctx, tx, workspaceID, actor, "topic.round_ended", "topic", topicID, map[string]any{
			"round_id": roundID, "in_flight": inFlight, "cancelled_free_replies": cancelled.RowsAffected(),
		}, meta)
		round.State = "ended"
		round.EndedAt = &endedAt
		round.EndedBy = actorUserID
		round.InFlight = inFlight
		round.Cancelled = int(cancelled.RowsAffected())
		round.Silent = false
		return txOut{round: round}, nil
	})
	if err != nil {
		return Round{}, err
	}
	if !committed.alreadyEnded {
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: workspaceID,
			Type:        v1.EventRoundEnded,
			Source:      sourceFor(actor),
			Subject:     v1.Subject{TopicID: topicID, RoundID: roundID},
			Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID)},
			Payload: mustPayload(v1.RoundEndedPayload{
				EndedBy: actorUserID, InFlight: committed.round.InFlight, Cancelled: committed.round.Cancelled,
			}),
		})
	}
	return committed.round, nil
}
