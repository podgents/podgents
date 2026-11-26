package topic

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/events"
)

// RunFailureNotice is one terminal run outcome shown in the topic where the run happened.
// It carries no failure text of its own: the note links the run, and clients render the
// reason from the metadata so the wording stays localized.
type RunFailureNotice struct {
	RunID         string
	TopicID       string
	AgentID       string
	RoundID       string
	OriginUserID  string
	Outcome       string
	FailureStage  string
	FailureReason string
	FailureDetail string
	// UpdatedAt is when the run last changed state; it distinguishes two failures of the same run
	// without depending on attempt rows, which queue-time failures never create.
	UpdatedAt time.Time
	CanRetry  bool
}

// RunNoticeObserver turns terminal run events into a message from the Agent whose run ended.
// A run that ends with neither a reply nor a visible trace leaves the conversation silent, so
// failures and unverified results are posted under that Agent, where the user can act on them.
type RunNoticeObserver struct {
	topics *Service
	log    *slog.Logger
}

// NewRunNoticeObserver builds the observer used by the control plane event publisher.
func NewRunNoticeObserver(topics *Service, log *slog.Logger) *RunNoticeObserver {
	if log == nil {
		log = slog.Default()
	}
	return &RunNoticeObserver{topics: topics, log: log}
}

// HandleEvent reacts only to terminal run outcomes that already committed.
func (n *RunNoticeObserver) HandleEvent(ctx context.Context, envelope v1.EventEnvelope) {
	if n == nil || n.topics == nil {
		return
	}
	switch envelope.Type {
	case v1.EventRunFailed, v1.EventRunResultUnknown:
	default:
		return
	}
	if envelope.Subject.RunID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
	defer cancel()
	notice, ok, err := n.topics.loadRunFailureNotice(ctx, envelope.WorkspaceID, envelope.Subject.RunID)
	if err != nil {
		n.log.Error("run_notice_load_failed", "error", err,
			"workspace_id", envelope.WorkspaceID, "run_id", envelope.Subject.RunID)
		return
	}
	if !ok {
		return
	}
	if err := n.topics.PostRunFailureNotice(ctx, envelope.WorkspaceID, notice); err != nil {
		n.log.Error("run_notice_post_failed", "error", err,
			"workspace_id", envelope.WorkspaceID, "run_id", notice.RunID)
	}
}

// loadRunFailureNotice reads the committed run facts. It reports ok=false for runs that are
// still active, already cancelled, or whose agent is gone; those states are not failures.
func (s *Service) loadRunFailureNotice(ctx context.Context, workspaceID, runID string) (RunFailureNotice, bool, error) {
	var notice RunFailureNotice
	var agentEnabled bool
	err := s.pool.QueryRow(ctx, `
		SELECT r.topic_id::text, r.round_id::text, r.agent_id::text, r.origin_user_id::text,
		       r.state, r.failure_stage, r.failure_reason, r.failure_detail, r.updated_at,
		       a.enabled AND a.deleted_at IS NULL
		FROM runs r
		JOIN agents a ON a.id = r.agent_id AND a.workspace_id = r.workspace_id
		WHERE r.workspace_id = $1 AND r.id = $2`,
		workspaceID, runID).Scan(&notice.TopicID, &notice.RoundID, &notice.AgentID, &notice.OriginUserID,
		&notice.Outcome, &notice.FailureStage, &notice.FailureReason, &notice.FailureDetail, &notice.UpdatedAt,
		&agentEnabled)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RunFailureNotice{}, false, nil
		}
		return RunFailureNotice{}, false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	notice.RunID = runID
	if notice.Outcome != string(v1.RunFailed) && notice.Outcome != string(v1.RunUnknown) {
		return RunFailureNotice{}, false, nil
	}
	// A disabled agent cannot execute again; retrying would only reproduce the same failure.
	notice.CanRetry = agentEnabled
	return notice, true, nil
}

// PostRunFailureNotice writes the run outcome into its topic as a message from the Agent whose
// run ended: the failure belongs to that Agent, not to a separate notice. The message triggers
// no Agent, and each failure writes its own entry in the conversation.
func (s *Service) PostRunFailureNotice(ctx context.Context, workspaceID string, notice RunFailureNotice) error {
	if notice.RunID == "" || notice.AgentID == "" || notice.TopicID == "" {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	item, err := s.loadTopic(ctx, tx, workspaceID, notice.TopicID, false)
	if err != nil {
		return err
	}
	// Automation run topics stay out of the conversation; a not started subtopic has no runs.
	if item.Hidden || (item.ParentTopicID != "" && item.StartedAt == nil) {
		return nil
	}
	meta := map[string]any{
		"type":           "run_failed",
		"run_id":         notice.RunID,
		"agent_id":       notice.AgentID,
		"outcome":        notice.Outcome,
		"failure_stage":  notice.FailureStage,
		"failure_reason": notice.FailureReason,
		"can_retry":      notice.CanRetry,
	}
	if notice.FailureReason == "tool_idle_timeout" && strings.TrimSpace(notice.FailureDetail) != "" {
		meta["failure_detail"] = strings.TrimSpace(notice.FailureDetail)
	}
	result, err := s.startMessageTx(ctx, tx, &item, messageDraft{
		AuthorKind: "agent", AuthorID: notice.AgentID, CausedBy: notice.OriginUserID,
		BodyFormat: "markdown", Body: runFailureBody(notice),
		Meta: meta, DedupeKey: runFailureDedupeKey(notice),
		RoundID: notice.RoundID, Trigger: false,
	})
	if err != nil {
		return err
	}
	if result.Replayed {
		_ = tx.Rollback(ctx)
		return nil
	}
	s.audit(ctx, tx, workspaceID, Actor{Kind: "system", ID: "controlplane", UserID: notice.OriginUserID},
		"topic.run_failure_notice_posted", "topic", item.ID, map[string]any{
			"run_id": notice.RunID, "agent_id": notice.AgentID, "outcome": notice.Outcome,
		}, RequestMeta{})
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitMessageEvents(ctx, item, result, "", RequestMeta{})
	s.emitSilenceIfNeeded(ctx, workspaceID, item.ID)
	return nil
}

// ReopenWorkTx returns a finished work item to the claimed state so the same logical work can
// run again under a new attempt. It reports agent_busy when another work item of the same agent
// is already claimed in this topic.
func (s *Service) ReopenWorkTx(ctx context.Context, tx pgx.Tx, workspaceID, workID string) error {
	if _, err := uuid.Parse(workID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	var topicID, triggerMessageID string
	err := tx.QueryRow(ctx, `
		UPDATE topic_work_items SET state = 'claimed', outcome = '', claimed_at = now(), completed_at = NULL
		WHERE workspace_id = $1 AND id = $2 AND state = 'completed'
		RETURNING topic_id::text, coalesce(trigger_message_id::text, '')`,
		workspaceID, workID).Scan(&topicID, &triggerMessageID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "work_not_finished", "work_id": workID,
			})
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "agent_busy", "work_id": workID,
			})
		}
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.refreshMessageStateTx(ctx, tx, workspaceID, topicID, triggerMessageID)
}

// PostRunFailureNoticeByRunID loads the committed run and posts its note. It serves failures that
// never reached an executor (a run closed while queued), where no attempt exists to carry an event.
func (s *Service) PostRunFailureNoticeByRunID(ctx context.Context, workspaceID, runID string) error {
	notice, ok, err := s.loadRunFailureNotice(ctx, workspaceID, runID)
	if err != nil || !ok {
		return err
	}
	return s.PostRunFailureNotice(ctx, workspaceID, notice)
}

// runFailureDedupeKey keeps one note per failed attempt: the same failure arriving twice never
// produces a second note, while a retry that fails again does (the user needs that feedback).
func runFailureDedupeKey(notice RunFailureNotice) string {
	return "run:" + notice.RunID + ":failure:" + notice.UpdatedAt.UTC().Format(time.RFC3339Nano)
}

// runFailureBody is the stored text of the message. Clients render their own localized line,
// so the body stays a one-line fact for history and non-browser consumers.
func runFailureBody(notice RunFailureNotice) string {
	if notice.Outcome == string(v1.RunUnknown) {
		return "执行中断，结果未确认。"
	}
	return "执行出错。"
}

var _ events.Observer = (*RunNoticeObserver)(nil)
