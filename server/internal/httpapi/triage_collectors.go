package httpapi

import (
	"context"
	"strings"

	"github.com/podgents/podgents/server/internal/alerting"
	"github.com/podgents/podgents/server/internal/auth"
	"github.com/podgents/podgents/server/internal/bot"
	"github.com/podgents/podgents/server/internal/run"
	"github.com/podgents/podgents/server/internal/topic"
	"github.com/podgents/podgents/server/internal/workflow"
)

func (s *Server) collectTriageElevations(
	ctx context.Context, workspaceID, userID string, membership auth.Membership, limit int,
) ([]triageItem, int, error) {
	ops, count, err := s.Agents.ListPendingOperations(
		ctx, workspaceID, userID, membership.Role, membership.Permissions, membership.AppIDs, limit,
	)
	if err != nil {
		return nil, 0, err
	}
	out := make([]triageItem, 0, len(ops))
	for _, op := range ops {
		opCopy := op
		canDecide := opCopy.CanDecide != nil && *opCopy.CanDecide
		link := "topics"
		if opCopy.TopicID != "" && opCopy.RunID != "" {
			link = "topics/" + opCopy.TopicID + "/runs/" + opCopy.RunID
		} else if opCopy.TopicID != "" {
			link = "topics/" + opCopy.TopicID
		}
		tier, severity := 1, "high"
		if !canDecide {
			tier, severity = 4, "low"
		}
		out = append(out, triageItem{
			ID:           triageKindElevation + ":" + opCopy.ID,
			Kind:         triageKindElevation,
			Severity:     severity,
			Title:        opCopy.PermissionPoint,
			Subtitle:     opCopy.TargetResource,
			TopicID:      opCopy.TopicID,
			TopicTitle:   opCopy.TopicTitle,
			AgentID:      opCopy.AgentID,
			AgentName:    opCopy.AgentName,
			AgentAvatar:  opCopy.AgentAvatar,
			Link:         link,
			CanAct:       canDecide,
			CreatedAt:    formatTimeUTC(opCopy.RequestedAt),
			ExpiresAt:    formatTimeUTC(opCopy.ExpiresAt),
			Elevation:    &opCopy,
			sortTier:     tier,
			sortKindRank: 1,
			sortTime:     opCopy.ExpiresAt,
			sortAscBy:    true,
		})
	}
	return out, count, nil
}

func (s *Server) collectTriageTakeovers(
	ctx context.Context, workspaceID string, actor bot.Actor, limit int,
) ([]triageItem, int, error) {
	items, count, err := s.Bots.ListActiveTakeovers(ctx, workspaceID, actor, limit)
	if err != nil {
		return nil, 0, err
	}
	out := make([]triageItem, 0, len(items))
	for _, tk := range items {
		tkCopy := tk
		link := "agents/" + tkCopy.AgentID + "/bot"
		if tkCopy.TopicID != "" {
			link = "topics/" + tkCopy.TopicID
		}
		out = append(out, triageItem{
			ID:           triageKindTakeover + ":" + tkCopy.ID,
			Kind:         triageKindTakeover,
			Severity:     "high",
			Title:        tkCopy.Reason,
			Subtitle:     tkCopy.TargetURL,
			TopicID:      tkCopy.TopicID,
			TopicTitle:   tkCopy.TopicTitle,
			AgentID:      tkCopy.AgentID,
			AgentName:    tkCopy.AgentName,
			AgentAvatar:  tkCopy.AgentAvatar,
			Link:         link,
			CanAct:       tkCopy.CanAct,
			CreatedAt:    formatTimeUTC(tkCopy.CreatedAt),
			ExpiresAt:    formatTimeUTC(tkCopy.ExpiresAt),
			Takeover:     &tkCopy,
			sortTier:     1,
			sortKindRank: 2,
			sortTime:     tkCopy.CreatedAt,
		})
	}
	return out, count, nil
}

func (s *Server) collectTriageInteractions(
	ctx context.Context, workspaceID, userID string, limit int,
) ([]triageItem, int, error) {
	items, count, err := s.Topics.ListPendingInteractions(ctx, workspaceID, userID, limit)
	if err != nil {
		return nil, 0, err
	}
	out := make([]triageItem, 0, len(items))
	for _, item := range items {
		itemCopy := item
		agentID := ""
		if itemCopy.AuthorKind == "agent" {
			agentID = itemCopy.AuthorID
		}
		tier, severity := 2, "medium"
		if itemCopy.BlockType == "confirm" && interactionBlockSeverity(itemCopy.Block) == "danger" {
			tier, severity = 1, "high"
		}
		out = append(out, triageItem{
			ID:           triageKindInteraction + ":" + itemCopy.MessageID + ":" + itemCopy.BlockID,
			Kind:         triageKindInteraction,
			Severity:     severity,
			Title:        interactionBlockTitle(itemCopy.Block, itemCopy.BlockType),
			Subtitle:     interactionBlockSubtitle(itemCopy.Block),
			TopicID:      itemCopy.TopicID,
			TopicTitle:   itemCopy.TopicTitle,
			AgentID:      agentID,
			AgentName:    itemCopy.AuthorName,
			AgentAvatar:  itemCopy.AuthorAvatar,
			Link:         "topics/" + itemCopy.TopicID,
			CanAct:       itemCopy.CanRespond,
			CreatedAt:    formatTimeUTC(itemCopy.CreatedAt),
			Interaction:  &itemCopy,
			sortTier:     tier,
			sortKindRank: 4,
			sortTime:     itemCopy.CreatedAt,
		})
	}
	return out, count, nil
}

func (s *Server) collectTriageAlerts(
	ctx context.Context, workspaceID string, hasInfra, allApps bool, allowedAppIDs []string, canRespond bool, limit int,
) ([]triageItem, int, error) {
	filter := alerting.EventFilter{
		Status:          alerting.StateFiring,
		Limit:           limit,
		ExcludeSilenced: true,
	}
	if !hasInfra {
		filter.ScopeKind = alerting.ScopeApp
		if !allApps {
			filter.AllowedAppIDs = allowedAppIDs
		}
	}
	events, count, err := s.Alerting.ListTriageEvents(ctx, workspaceID, filter)
	if err != nil {
		return nil, 0, err
	}
	out := make([]triageItem, 0, len(events))
	for _, ev := range events {
		evCopy := ev
		tier, severity := 2, "medium"
		switch evCopy.Severity {
		case alerting.SeverityCritical:
			tier, severity = 1, "critical"
		case alerting.SeverityInfo:
			tier, severity = 3, "low"
		}
		out = append(out, triageItem{
			ID:           triageKindAlert + ":" + evCopy.ID,
			Kind:         triageKindAlert,
			Severity:     severity,
			Title:        evCopy.RuleName,
			Subtitle:     evCopy.TargetName,
			Link:         "monitoring/alerts?event=" + evCopy.ID,
			CanAct:       canRespond,
			CreatedAt:    formatTimeUTC(evCopy.StartedAt),
			Alert:        &evCopy,
			sortTier:     tier,
			sortKindRank: 3,
			sortTime:     evCopy.StartedAt,
		})
	}
	return out, count, nil
}

func (s *Server) collectTriageRunFailures(
	ctx context.Context, workspaceID, userID string, limit int,
) ([]triageItem, int, error) {
	runs, count, err := s.Runs.ListPendingFailedRuns(ctx, workspaceID, userID, limit)
	if err != nil {
		return nil, 0, err
	}
	out := make([]triageItem, 0, len(runs))
	for _, item := range runs {
		out = append(out, triageRunFailureItem(item))
	}
	return out, count, nil
}

func (s *Server) collectTriageWorkflowFailures(
	ctx context.Context, workspaceID, userID string, limit int,
) ([]triageItem, int, error) {
	runs, count, err := s.Workflows.ListPendingFailedRuns(ctx, workspaceID, userID, limit)
	if err != nil {
		return nil, 0, err
	}
	out := make([]triageItem, 0, len(runs))
	for _, item := range runs {
		out = append(out, triageWorkflowFailureItem(item))
	}
	return out, count, nil
}

func triageRunFailureItem(item run.PendingFailedRun) triageItem {
	return triageItem{
		ID:          triageKindFailure + ":run:" + item.ID,
		Kind:        triageKindFailure,
		Severity:    "medium",
		Title:       firstNonEmpty(item.AgentName, item.TopicTitle, item.ID),
		Subtitle:    firstNonEmpty(item.FailureReason, item.FailureDetail, item.State),
		TopicID:     item.TopicID,
		TopicTitle:  item.TopicTitle,
		AgentID:     item.AgentID,
		AgentName:   item.AgentName,
		AgentAvatar: item.AgentAvatar,
		Link:        "topics/" + item.TopicID + "/runs/" + item.ID,
		CanAct:      true,
		CreatedAt:   formatTimeUTC(item.UpdatedAt),
		Failure: &triageFailureDetail{
			Source:         "run",
			RunID:          item.ID,
			State:          item.State,
			FailureStage:   item.FailureStage,
			FailureReason:  item.FailureReason,
			FailureDetail:  item.FailureDetail,
			FailureVersion: item.FailureVersion,
			Retryable:      item.Retryable,
			AttemptCount:   item.AttemptCount,
		},
		sortTier:     3,
		sortKindRank: 5,
		sortTime:     item.UpdatedAt,
	}
}

func triageWorkflowFailureItem(item workflow.PendingFailedRun) triageItem {
	return triageItem{
		ID:        triageKindFailure + ":automation:" + item.RunID,
		Kind:      triageKindFailure,
		Severity:  "medium",
		Title:     firstNonEmpty(item.WorkflowName, item.WorkflowID),
		Subtitle:  item.Error,
		Link:      "automations/" + item.WorkflowID,
		CanAct:    item.CanManage,
		CreatedAt: formatTimeUTC(item.FinishedAt),
		Failure: &triageFailureDetail{
			Source:        "automation",
			RunID:         item.RunID,
			WorkflowID:    item.WorkflowID,
			WorkflowName:  item.WorkflowName,
			State:         workflow.StatusFailed,
			FailureDetail: item.Error,
			Trigger:       item.Trigger,
		},
		sortTier:     3,
		sortKindRank: 5,
		sortTime:     item.FinishedAt,
	}
}

func interactionBlockTitle(block topic.MessageBlock, fallback string) string {
	if raw, ok := block["title"].(string); ok && strings.TrimSpace(raw) != "" {
		return strings.TrimSpace(raw)
	}
	return fallback
}

func interactionBlockSubtitle(block topic.MessageBlock) string {
	if raw, ok := block["description"].(string); ok && strings.TrimSpace(raw) != "" {
		return strings.TrimSpace(raw)
	}
	return ""
}

func interactionBlockSeverity(block topic.MessageBlock) string {
	if raw, ok := block["severity"].(string); ok {
		return strings.TrimSpace(raw)
	}
	return ""
}
