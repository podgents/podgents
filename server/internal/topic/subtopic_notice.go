package topic

import (
	"context"
	"fmt"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	// SubtopicNoticeIdle reports that the current round has no further agent runs.
	SubtopicNoticeIdle = "idle"
	// SubtopicNoticeFailed reports a terminal run failure.
	SubtopicNoticeFailed = "failed"
	// SubtopicNoticeUnknown reports a run whose result cannot be verified.
	SubtopicNoticeUnknown = "unknown"
)

// subtopicNotice is one parent-facing fact about a subtopic. Key is the message dedupe key;
// the same key never produces a second parent message or a second creator work item.
type subtopicNotice struct {
	Reason          string
	Key             string
	ExpectedStatus  string
	ExpectedVersion int
	RoundID         string
	RunID           string
	AgentID         string
	CompletedWork   int
}

// NotifySubtopicStatus reports a terminal business status. It is called after the status update
// commits, so the notice reflects the saved version and a later status change supersedes it.
func (s *Service) NotifySubtopicStatus(ctx context.Context, workspaceID, childID, status string, version int) error {
	if status != "done" && status != "cancelled" {
		return nil
	}
	return s.postSubtopicNotice(ctx, workspaceID, childID, subtopicNotice{
		Reason: status, ExpectedStatus: status, ExpectedVersion: version,
		Key: fmt.Sprintf("subtopic:%s:status:%d", childID, version),
	})
}

// NotifySubtopicIdle reports a settled round, once per distinct number of completed work items.
func (s *Service) NotifySubtopicIdle(ctx context.Context, workspaceID, childID, roundID string) error {
	child, err := s.loadTopic(ctx, s.pool, workspaceID, childID, false)
	if err != nil {
		return err
	}
	if child.ParentTopicID == "" || child.StartedAt == nil ||
		child.Status == "done" || child.Status == "cancelled" {
		return nil
	}
	var completed int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM topic_work_items
		WHERE workspace_id = $1 AND topic_id = $2 AND round_id = $3
		  AND state = 'completed' AND outcome IN ('replied', 'no_reply')`,
		workspaceID, childID, roundID).Scan(&completed); err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if completed == 0 {
		return nil
	}
	return s.postSubtopicNotice(ctx, workspaceID, childID, subtopicNotice{
		Reason: SubtopicNoticeIdle, RoundID: roundID, CompletedWork: completed,
		Key: fmt.Sprintf("subtopic:%s:idle:%s:%d", childID, roundID, completed),
	})
}

// NotifySubtopicRunFailure reports a terminal run failure or an unknown result.
func (s *Service) NotifySubtopicRunFailure(ctx context.Context, workspaceID, childID, runID, agentID, reason string) error {
	return s.postSubtopicNotice(ctx, workspaceID, childID, subtopicNotice{
		Reason: reason, RunID: runID, AgentID: agentID,
		Key: fmt.Sprintf("subtopic:%s:run:%s", childID, runID),
	})
}

// postSubtopicNotice writes one system message to the parent and, for an agent creator, one
// mention work item. It never copies child text and never triggers other parent agents.
func (s *Service) postSubtopicNotice(ctx context.Context, workspaceID, childID string, notice subtopicNotice) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	child, err := s.loadTopic(ctx, tx, workspaceID, childID, false)
	if err != nil {
		return err
	}
	if child.ParentTopicID == "" {
		return nil
	}
	if notice.ExpectedStatus != "" && child.Status != notice.ExpectedStatus {
		return nil
	}
	if notice.ExpectedVersion > 0 && child.Version != notice.ExpectedVersion {
		return nil
	}
	if (notice.Reason == SubtopicNoticeIdle || notice.Reason == SubtopicNoticeFailed ||
		notice.Reason == SubtopicNoticeUnknown) && child.StartedAt == nil {
		return nil
	}
	if notice.Reason == SubtopicNoticeIdle && (child.Status == "done" || child.Status == "cancelled") {
		return nil
	}
	parent, err := s.loadTopic(ctx, tx, workspaceID, child.ParentTopicID, false)
	if err != nil {
		return err
	}
	if parent.Hidden || (parent.ParentTopicID != "" && parent.StartedAt == nil) {
		return nil
	}

	target, targetKind, err := s.subtopicNoticeTarget(ctx, tx, child, parent)
	if err != nil {
		return err
	}
	meta := map[string]any{
		"type":           "subtopic_event",
		"reason":         notice.Reason,
		"child_topic_id": child.ID,
		"child_status":   child.Status,
	}
	if child.Visibility == "public" {
		meta["public_title"] = child.Title
	}
	if notice.RoundID != "" {
		meta["round_id"] = notice.RoundID
		meta["completed_work"] = notice.CompletedWork
	}
	if notice.RunID != "" {
		meta["run_id"] = notice.RunID
	}
	if notice.AgentID != "" {
		meta["agent_id"] = notice.AgentID
	}
	mentions := []string{}
	if target != "" {
		mentions = append(mentions, target)
	}
	result, err := s.startMessageTx(ctx, tx, &parent, messageDraft{
		AuthorKind: "system", AuthorID: "system", CausedBy: child.CreatedBy,
		BodyFormat: "markdown", Body: subtopicNoticeBody(child, notice.Reason),
		Mentions: mentions, Meta: meta, DedupeKey: notice.Key, Trigger: false,
	})
	if err != nil {
		return err
	}
	if result.Replayed {
		_ = tx.Rollback(ctx)
		return nil
	}
	if target != "" && targetKind == "agent" {
		created, err := s.recordWorkItemTx(ctx, tx, parent, result.Round, target,
			[]string{TriggerMention}, notice.Key, result.Message.ID, "", result.Message.Sequence, child.CreatedBy)
		if err != nil {
			return err
		}
		if created {
			result.Targets = append(result.Targets, targetHit{AgentID: target, Triggers: []string{TriggerMention}, Created: true})
		}
		if err := s.refreshMessageStateTx(ctx, tx, workspaceID, parent.ID, result.Message.ID); err != nil {
			return err
		}
	}
	s.audit(ctx, tx, workspaceID, Actor{Kind: "system", ID: "controlplane", UserID: child.CreatedBy},
		"topic.subtopic_notice_posted", "topic", parent.ID, map[string]any{
			"child_topic_id": child.ID, "reason": notice.Reason, "target": target,
		}, RequestMeta{})
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitMessageEvents(ctx, parent, result, "", RequestMeta{})
	s.emitSilenceIfNeeded(ctx, workspaceID, parent.ID)
	return nil
}

// PostSystemNotice appends a non-triggering system message to a topic so automated lifecycle
// events (such as alert recovery) are attributed to the system rather than a workspace user.
func (s *Service) PostSystemNotice(ctx context.Context, workspaceID, topicID, causedBy, body string, meta map[string]any) error {
	return s.PostSystemNoticeOnce(ctx, workspaceID, topicID, causedBy, "", body, meta)
}

// PostSystemNoticeOnce allows a durable producer to retry delivery after a restart.
func (s *Service) PostSystemNoticeOnce(ctx context.Context, workspaceID, topicID, causedBy, key, body string, meta map[string]any) error {
	body = strings.TrimSpace(body)
	if topicID == "" || body == "" {
		return nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	item, err := s.loadTopic(ctx, tx, workspaceID, topicID, key != "")
	if err != nil {
		return err
	}
	result, err := s.startMessageTx(ctx, tx, &item, messageDraft{
		AuthorKind: "system",
		AuthorID:   "system",
		CausedBy:   causedBy,
		BodyFormat: "markdown",
		Body:       body,
		Meta:       meta,
		DedupeKey:  key,
		Trigger:    false,
	})
	if err != nil {
		return err
	}
	if result.Replayed {
		return nil
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.emitMessageEvents(ctx, item, result, "", RequestMeta{})
	return nil
}

// subtopicNoticeBody gives the run context a readable fact. Private child titles stay out of
// both the body and the metadata.
func subtopicNoticeBody(child topicRow, reason string) string {
	subject := "子话题"
	if child.Visibility == "public" {
		subject = "子话题「" + child.Title + "」"
	}
	switch reason {
	case "done":
		return subject + "已完成。"
	case "cancelled":
		return subject + "已取消。"
	case SubtopicNoticeIdle:
		return subject + "本轮已结束，没有后续 Agent 运行。"
	case SubtopicNoticeFailed:
		return subject + "执行出错，需要处理。"
	case SubtopicNoticeUnknown:
		return subject + "执行结果待确认。"
	default:
		return subject + "状态已更新。"
	}
}

// subtopicNoticeTarget picks the creator, then the parent owner, requiring the target to still
// be able to see the parent and (for agents) to be usable by the child's originating user.
func (s *Service) subtopicNoticeTarget(ctx context.Context, q sqlkit.Querier, child, parent topicRow) (string, string, error) {
	candidates := []struct{ Kind, ID string }{
		{child.CreatorKind, child.CreatorID},
		{parent.OwnerKind, parent.OwnerID},
	}
	seen := map[string]bool{}
	for _, candidate := range candidates {
		if candidate.ID == "" {
			continue
		}
		key := candidate.Kind + ":" + candidate.ID
		if seen[key] {
			continue
		}
		seen[key] = true
		ok, err := s.noticeTargetVisible(ctx, q, child, parent, candidate.Kind, candidate.ID)
		if err != nil {
			return "", "", err
		}
		if ok {
			return candidate.ID, candidate.Kind, nil
		}
	}
	return "", "", nil
}

func (s *Service) noticeTargetVisible(ctx context.Context, q sqlkit.Querier, child, parent topicRow, kind, id string) (bool, error) {
	switch kind {
	case "user":
		role, err := memberRole(ctx, q, parent.WorkspaceID, id)
		if err != nil {
			return false, err
		}
		if role == "" {
			return false, nil
		}
		if parent.Visibility == "private" {
			return isParticipant(ctx, q, parent.WorkspaceID, parent.ID, "user", id)
		}
		return true, nil
	case "agent":
		origin, err := memberRole(ctx, q, parent.WorkspaceID, child.CreatedBy)
		if err != nil {
			return false, err
		}
		if origin == "" {
			return false, nil
		}
		ok, err := isParticipant(ctx, q, parent.WorkspaceID, parent.ID, "agent", id)
		if err != nil || !ok {
			return false, err
		}
		brief, err := loadAgentBrief(ctx, q, parent.WorkspaceID, id)
		if err != nil {
			return false, nil
		}
		if !brief.Enabled || brief.Deleted {
			return false, nil
		}
		return s.canUse(ctx, q, parent.WorkspaceID, id, child.CreatedBy, brief.CreatedBy == child.CreatedBy)
	default:
		return false, nil
	}
}
