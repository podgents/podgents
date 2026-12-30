package topic

import (
	"context"
	"log/slog"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/events"
)

// SubtopicNotifier turns committed round and run events into parent-facing notices.
// It is a derived consumer: failures are logged and never change the business result.
type SubtopicNotifier struct {
	topics *Service
	log    *slog.Logger
}

// NewSubtopicNotifier builds the observer used by the control plane event publisher.
func NewSubtopicNotifier(topics *Service, log *slog.Logger) *SubtopicNotifier {
	if log == nil {
		log = slog.Default()
	}
	return &SubtopicNotifier{topics: topics, log: log}
}

// HandleEvent reacts only to settled rounds and terminal run outcomes.
func (n *SubtopicNotifier) HandleEvent(ctx context.Context, envelope v1.EventEnvelope) {
	if n == nil || n.topics == nil {
		return
	}
	switch envelope.Type {
	case v1.EventRoundSilent:
		if envelope.Subject.TopicID == "" || envelope.Subject.RoundID == "" {
			return
		}
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
		defer cancel()
		if err := n.topics.NotifySubtopicIdle(ctx, envelope.WorkspaceID, envelope.Subject.TopicID, envelope.Subject.RoundID); err != nil {
			n.log.Error("subtopic_idle_notice_failed", "error", err,
				"workspace_id", envelope.WorkspaceID, "topic_id", envelope.Subject.TopicID)
		}
		if err := n.topics.Projects().NotifyTaskIdle(ctx, envelope.WorkspaceID, envelope.Subject.TopicID, envelope.Subject.RoundID); err != nil {
			n.log.Error("project_task_idle_notice_failed", "error", err,
				"workspace_id", envelope.WorkspaceID, "topic_id", envelope.Subject.TopicID)
		}
	case v1.EventRunFailed, v1.EventRunResultUnknown:
		n.handleRun(ctx, envelope)
	}
}

func (n *SubtopicNotifier) handleRun(parent context.Context, envelope v1.EventEnvelope) {
	if envelope.Subject.TopicID == "" || envelope.Subject.RunID == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 8*time.Second)
	defer cancel()
	var state string
	if err := n.topics.pool.QueryRow(ctx, `
		SELECT state FROM runs WHERE workspace_id = $1 AND id = $2`,
		envelope.WorkspaceID, envelope.Subject.RunID).Scan(&state); err != nil {
		return
	}
	reason := SubtopicNoticeFailed
	want := "failed"
	if envelope.Type == v1.EventRunResultUnknown {
		reason = SubtopicNoticeUnknown
		want = "unknown"
	}
	if state != want {
		return
	}
	if err := n.topics.NotifySubtopicRunFailure(ctx, envelope.WorkspaceID,
		envelope.Subject.TopicID, envelope.Subject.RunID, envelope.Subject.AgentID, reason); err != nil {
		n.log.Error("subtopic_run_notice_failed", "error", err,
			"workspace_id", envelope.WorkspaceID, "topic_id", envelope.Subject.TopicID,
			"run_id", envelope.Subject.RunID)
	}
	if err := n.topics.Projects().NotifyTaskRunFailure(ctx, envelope.WorkspaceID,
		envelope.Subject.TopicID, envelope.Subject.RunID, envelope.Subject.AgentID, reason); err != nil {
		n.log.Error("project_task_run_notice_failed", "error", err,
			"workspace_id", envelope.WorkspaceID, "topic_id", envelope.Subject.TopicID,
			"run_id", envelope.Subject.RunID)
	}
}

var _ events.Observer = (*SubtopicNotifier)(nil)
