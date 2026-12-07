package workflow

import (
	"context"
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/naming"
)

// Duplicate copies a recipe's steps, trigger, look and group binding into a new recipe owned by
// the actor. The copy starts disabled so a scheduled or event-driven duplicate cannot fire twice
// alongside the source; the owner can enable it when ready.
func (s *Service) Duplicate(ctx context.Context, workspaceID, workflowID, userID string) (Workflow, error) {
	source, err := s.Get(ctx, workspaceID, workflowID, userID)
	if err != nil {
		return Workflow{}, err
	}
	name, err := s.copyName(ctx, workspaceID, source.Name)
	if err != nil {
		return Workflow{}, err
	}
	silent := source.SilentOnNoReply
	in := Write{
		WorkGroupID:     source.WorkGroupID,
		BotAgentID:      source.BotAgentID,
		TargetTopicID:   source.TargetTopicID,
		SilentOnNoReply: &silent,
		SlotID:          source.SlotID,
		Name:            name,
		Description:     source.Description,
		Icon:            source.Icon,
		Color:           source.Color,
		Enabled:         false,
		HideTopic:       source.HideTopic,
		Trigger:         copyTrigger(source.Trigger, s.now()),
		Steps:           source.Steps,
	}
	return s.Create(ctx, workspaceID, userID, in)
}

// copyTrigger keeps a future one-time schedule, while an elapsed one falls back to manual:
// the duplicate is disabled, and a past instant is not a valid creation trigger.
func copyTrigger(trigger Trigger, now time.Time) Trigger {
	if trigger.Kind != TriggerSchedule || trigger.Mode != "at" {
		return trigger
	}
	at, err := time.Parse(time.RFC3339, trigger.At)
	if err != nil || !at.After(now) {
		return Trigger{Kind: TriggerManual}
	}
	return trigger
}

// copyName picks the first unused "<name> (n)" within the recipe name limit.
func (s *Service) copyName(ctx context.Context, workspaceID, base string) (string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT name FROM workflows WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID)
	if err != nil {
		return "", unavailable()
	}
	defer rows.Close()
	used := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return "", unavailable()
		}
		used[strings.ToLower(name)] = true
	}
	if rows.Err() != nil {
		return "", unavailable()
	}
	name, ok := naming.Copy(base, maxNameRunes, func(candidate string) bool {
		return used[strings.ToLower(candidate)]
	})
	if !ok {
		return "", conflict("workflow_name_exists")
	}
	return name, nil
}
