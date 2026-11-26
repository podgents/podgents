package run

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// CancelTopic stops current work in a free discussion, not the topic itself.
// Closing automatic replies and cancelling pending work happen before signalling
// active runs, so a late reply cannot restart the discussion after this action.
func (s *Service) CancelTopic(ctx context.Context, workspaceID, topicID, actorUserID string) error {
	visible, err := s.topics.CanViewTopic(ctx, workspaceID, topicID, actorUserID)
	if err != nil {
		return err
	}
	if !visible {
		return notFound()
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var mode string
	// Serializes with message writes, while allowing FK key-share locks held by
	// a dispatcher that is already claiming work to complete.
	err = tx.QueryRow(ctx, `
		SELECT mode FROM topics
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
		FOR NO KEY UPDATE`, workspaceID, topicID).Scan(&mode)
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound()
	}
	if err != nil {
		return unavailable()
	}
	if mode != "free" {
		return invalid("mode", "free_discussion_required")
	}
	var participant bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM topic_participants
		WHERE workspace_id = $1 AND topic_id = $2 AND participant_kind = 'user'
		  AND participant_id = $3 AND removed_at IS NULL)`, workspaceID, topicID, actorUserID).Scan(&participant); err != nil {
		return unavailable()
	}
	if !participant {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_participant"})
	}
	now := s.now()
	ended, err := tx.Query(ctx, `
		UPDATE topic_rounds r
		SET state = 'ended', ended_at = $3, ended_by = $4,
		    end_in_flight = (SELECT count(*) FROM topic_work_items w
		      WHERE w.workspace_id = r.workspace_id AND w.round_id = r.id AND w.state = 'claimed'),
		    end_cancelled = (SELECT count(*) FROM topic_work_items w
		      WHERE w.workspace_id = r.workspace_id AND w.round_id = r.id AND w.state = 'pending'
		        AND NOT (w.triggers && ARRAY['mention', 'group_first', 'group_handoff', 'automation', 'start', 'direct']::text[]))
		WHERE workspace_id = $1 AND topic_id = $2 AND state = 'open'
		RETURNING id::text, end_in_flight, end_cancelled`, workspaceID, topicID, now, actorUserID)
	if err != nil {
		return unavailable()
	}
	var endedRounds []string
	var endedPayloads []v1.RoundEndedPayload
	for ended.Next() {
		var id string
		payload := v1.RoundEndedPayload{EndedBy: actorUserID}
		if err := ended.Scan(&id, &payload.InFlight, &payload.Cancelled); err != nil {
			ended.Close()
			return unavailable()
		}
		endedRounds = append(endedRounds, id)
		endedPayloads = append(endedPayloads, payload)
	}
	err = ended.Err()
	ended.Close()
	if err != nil {
		return unavailable()
	}
	// Includes explicitly requested pending work: this action says ALL, unlike
	// EndRound which intentionally preserves mentions and handoffs.
	if _, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'cancelled', completed_at = $3
		WHERE workspace_id = $1 AND topic_id = $2 AND state = 'pending'`, workspaceID, topicID, now); err != nil {
		return unavailable()
	}
	if err := tx.Commit(ctx); err != nil {
		return unavailable()
	}
	// Do not hold the topic lock while acquiring run locks: result submission
	// holds a run lock and writes its reply through a separate topic transaction.
	// Dispatchers already claiming pending work have committed by the update
	// above. Include their runs by discussion ID even if created after the cutoff;
	// genuinely new user messages after this action are outside its scope.
	rows, err := s.pool.Query(ctx, `
		SELECT id::text FROM runs
		WHERE workspace_id = $1 AND topic_id = $2
		  AND state IN ('queued', 'leased', 'running', 'waiting')
		  AND (created_at <= $3 OR round_id = ANY($4::uuid[]))
		ORDER BY id`, workspaceID, topicID, now, endedRounds)
	if err != nil {
		return unavailable()
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return unavailable()
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return unavailable()
	}
	// Reuse the single-run lifecycle: queued runs settle now, live executions
	// receive the request through their existing control channel. Retrying is
	// safe even if a cancellation call fails after the pending-work commit.
	for _, id := range ids {
		if _, _, err := s.Cancel(ctx, workspaceID, id, actorUserID); err != nil {
			return err
		}
	}
	// Other open clients refresh pending work even if there were no active runs.
	for index, roundID := range endedRounds {
		s.emit(ctx, v1.EventEnvelope{
			WorkspaceID: workspaceID, Type: v1.EventRoundEnded,
			Source:  v1.EventSource{Kind: v1.SourceKindUser, ID: actorUserID},
			Subject: v1.Subject{TopicID: topicID, RoundID: roundID},
			Payload: mustPayload(endedPayloads[index]),
		})
	}
	return nil
}
