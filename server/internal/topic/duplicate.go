package topic

import (
	"context"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/naming"
	"github.com/podgents/podgents/server/internal/routing"
)

// Duplicate copies a work group's roster, prompt, first handler, routing rules and avatar into a
// new group owned by the actor. Rules whose automation cannot run under the new group are left
// out of the copy and counted in SkippedRules; Agent usability is re-checked by Create.
func (s *GroupService) Duplicate(ctx context.Context, workspaceID, groupID, actorUserID string, meta RequestMeta) (Group, error) {
	if _, err := uuid.Parse(groupID); err != nil {
		return Group{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	source, err := s.Get(ctx, workspaceID, groupID, actorUserID)
	if err != nil {
		return Group{}, err
	}
	name, err := s.copyName(ctx, workspaceID, source.Name)
	if err != nil {
		return Group{}, err
	}
	rules, skipped, err := s.duplicableRules(ctx, workspaceID, actorUserID, source.RoutingRules)
	if err != nil {
		return Group{}, err
	}
	in := GroupWrite{
		Name:                name,
		Description:         source.Description,
		GroupPrompt:         source.Prompt,
		FirstHandlerAgentID: source.FirstHandlerAgentID,
		RoutingRules:        rules,
		Avatar:              source.Avatar,
	}
	for _, member := range source.Members {
		in.Members = append(in.Members, member.ID)
	}
	created, err := s.Create(ctx, workspaceID, actorUserID, in, meta)
	if err != nil {
		return Group{}, err
	}
	created.SkippedRules = skipped
	return created, nil
}

// duplicableRules keeps every rule that the new group can evaluate as-is. Automation rules are
// kept only when the automation is a workspace-level, enabled recipe the actor may manage;
// group-bound automations belong to the source group and would run against its roster.
func (s *GroupService) duplicableRules(ctx context.Context, workspaceID, actorUserID string,
	rules []routing.Rule) ([]routing.Rule, int, error) {
	usable := map[string]bool{}
	for _, rule := range rules {
		if rule.Then.Action != routing.ActionAutomation {
			continue
		}
		automationID := rule.Then.AutomationID
		if _, checked := usable[automationID]; checked {
			continue
		}
		var ok bool
		if err := s.pool.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM workflows w
				WHERE w.workspace_id = $1 AND w.id = $2 AND w.deleted_at IS NULL AND w.enabled
				  AND w.work_group_id IS NULL
				  AND (w.created_by = $3 OR EXISTS (
				      SELECT 1 FROM workspace_members m
				      WHERE m.workspace_id = w.workspace_id AND m.user_id = $3
				        AND m.role IN ('admin', 'superadmin') AND m.removed_at IS NULL))
			)`, workspaceID, automationID, actorUserID).Scan(&ok); err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		usable[automationID] = ok
	}
	out, skipped := filterDuplicableRules(rules, func(id string) bool { return usable[id] })
	return out, skipped, nil
}

// filterDuplicableRules keeps non-automation rules and automation rules whose recipe can run for the new group.
func filterDuplicableRules(rules []routing.Rule, usable func(string) bool) ([]routing.Rule, int) {
	out := make([]routing.Rule, 0, len(rules))
	skipped := 0
	for _, rule := range rules {
		if rule.Then.Action != routing.ActionAutomation || usable(rule.Then.AutomationID) {
			out = append(out, rule)
			continue
		}
		skipped++
	}
	return out, skipped
}

// copyName picks the first unused "<name> (n)" within the group name limit.
func (s *GroupService) copyName(ctx context.Context, workspaceID, base string) (string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT name FROM work_groups WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	used := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		used[strings.ToLower(name)] = true
	}
	if rows.Err() != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	name, ok := naming.Copy(base, maxGroupName, func(candidate string) bool {
		return used[strings.ToLower(candidate)]
	})
	if !ok {
		return "", v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "work_group_name_exists"})
	}
	return name, nil
}
