package topic

import (
	"context"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/naming"
	"github.com/podgents/podgents/server/internal/routing"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Duplicate copies a work group's roster, prompt, first handler, routing rules, and avatar into a
// new group owned by the actor. Rules whose automation cannot run under the new group are omitted
// and counted in SkippedRules.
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

// duplicableRules batch-checks which automation rules reference enabled workspace-level workflows
// manageable by the actor and filters out rules that cannot be copied.
func (s *GroupService) duplicableRules(ctx context.Context, workspaceID, actorUserID string,
	rules []routing.Rule) ([]routing.Rule, int, error) {
	rawIDs := make([]string, 0)
	for _, rule := range rules {
		if rule.Then.Action == routing.ActionAutomation {
			if canon, ok := sqlkit.CanonicalUUID(rule.Then.AutomationID); ok {
				rawIDs = append(rawIDs, canon)
			}
		}
	}
	ids := sqlkit.UniqueNonEmpty(rawIDs)
	usable := make(map[string]bool, len(ids))
	if len(ids) > 0 {
		validIDs, err := sqlkit.QueryScalars[string](ctx, s.pool, `
			SELECT w.id::text FROM workflows w
			WHERE w.workspace_id = $1 AND w.id = ANY($2::uuid[]) AND w.deleted_at IS NULL AND w.enabled
			  AND w.work_group_id IS NULL
			  AND (w.created_by = $3 OR EXISTS (
			      SELECT 1 FROM workspace_members m
			      WHERE m.workspace_id = w.workspace_id AND m.user_id = $3
			        AND m.role IN ('admin', 'superadmin') AND m.removed_at IS NULL))`,
			workspaceID, ids, actorUserID)
		if err != nil {
			return nil, 0, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		for _, id := range validIDs {
			usable[id] = true
		}
	}
	out, skipped := filterDuplicableRules(rules, func(id string) bool {
		canon, ok := sqlkit.CanonicalUUID(id)
		return ok && usable[canon]
	})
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
	names, err := sqlkit.QueryScalars[string](ctx, s.pool,
		`SELECT name FROM work_groups WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	used := make(map[string]bool, len(names))
	for _, name := range names {
		used[strings.ToLower(name)] = true
	}
	name, ok := naming.Copy(base, maxGroupName, func(candidate string) bool {
		return used[strings.ToLower(candidate)]
	})
	if !ok {
		return "", v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "work_group_name_exists"})
	}
	return name, nil
}
