package topic

import (
	"context"
	"encoding/json"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/avatar"
	"github.com/podgents/podgents/server/internal/routing"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func normalizeGroupWrite(in *GroupWrite) error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return invalid("name", "name_required")
	}
	if utf8.RuneCountInString(in.Name) > maxGroupName {
		return invalid("name", "name_too_long")
	}
	in.Description = strings.TrimSpace(in.Description)
	in.GroupPrompt = strings.TrimSpace(in.GroupPrompt)
	if utf8.RuneCountInString(in.GroupPrompt) > maxGroupPrompt {
		return invalid("group_prompt", "group_prompt_too_long")
	}
	in.Members = dedupeStrings(in.Members)
	if len(in.Members) == 0 {
		return invalid("members", "members_required")
	}
	if len(in.Members) > maxGroupAgents {
		return invalid("members", "too_many_members")
	}
	in.FirstHandlerAgentID = strings.TrimSpace(in.FirstHandlerAgentID)
	rules, err := routing.Normalize(in.RoutingRules, in.Members)
	if err != nil {
		return routing.APIError(err)
	}
	in.RoutingRules = rules
	for i, agentID := range in.Members {
		parsed, ok := sqlkit.CanonicalUUID(agentID)
		if !ok {
			return invalid("members", "invalid_agent_id")
		}
		in.Members[i] = parsed
	}
	in.Members = dedupeStrings(in.Members)
	if in.FirstHandlerAgentID != "" {
		parsed, ok := sqlkit.CanonicalUUID(in.FirstHandlerAgentID)
		if !ok {
			return invalid("members", "invalid_agent_id")
		}
		in.FirstHandlerAgentID = parsed
	}
	value, err := avatar.Parse(avatar.KindGroup, in.Avatar)
	if err != nil {
		return err
	}
	in.Avatar = value.String()
	return nil
}

// validateGroupAgents batch-loads roster agents and verifies existence, enabled state, and usage eligibility.
func (s *GroupService) validateGroupAgents(ctx context.Context, tx pgx.Tx, workspaceID, actorUserID string, in GroupWrite) error {
	briefs, err := loadAgentBriefs(ctx, tx, workspaceID, in.Members)
	if err != nil {
		return err
	}
	member := make(map[string]bool, len(in.Members))
	for _, agentID := range in.Members {
		brief, ok := briefs[agentID]
		if !ok || brief.Kind == "direct_model" {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "agent_id", "reason": "agent_not_found", "agent_id": agentID,
			})
		}
		if brief.Deleted {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "members", "reason": "agent_deleted", "agent_id": agentID,
			})
		}
		if !brief.Enabled {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_disabled", "agent_id": agentID})
		}
		usable, err := s.canUse(ctx, tx, workspaceID, agentID, actorUserID, brief.CreatedBy == actorUserID)
		if err != nil {
			return err
		}
		if !usable {
			return v1.NewAPIError(v1.ErrAgentUsageDenied, map[string]any{"agent_id": agentID})
		}
		member[agentID] = true
	}
	if in.FirstHandlerAgentID != "" && !member[in.FirstHandlerAgentID] {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "first_handler_agent_id", "reason": "first_handler_not_in_members",
		})
	}
	return nil
}

// validateGroupAutomations batch-verifies that all automation rules target enabled workflows accessible in this group.
func (s *GroupService) validateGroupAutomations(ctx context.Context, tx pgx.Tx, workspaceID, groupID, actorUserID string, rules []routing.Rule) error {
	rawIDs := make([]string, 0)
	for _, rule := range rules {
		if rule.Then.Action == routing.ActionAutomation {
			if canon, ok := sqlkit.CanonicalUUID(rule.Then.AutomationID); ok {
				rawIDs = append(rawIDs, canon)
			}
		}
	}
	ids := sqlkit.UniqueNonEmpty(rawIDs)
	if len(ids) == 0 {
		for _, rule := range rules {
			if rule.Then.Action == routing.ActionAutomation {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "routing_rules", "reason": "automation_unavailable",
					"automation_id": rule.Then.AutomationID,
				})
			}
		}
		return nil
	}
	validIDs, err := sqlkit.QueryScalars[string](ctx, tx, `
		SELECT w.id::text FROM workflows w
		WHERE w.workspace_id = $1 AND w.id = ANY($2::uuid[]) AND w.deleted_at IS NULL AND w.enabled
		  AND (w.work_group_id IS NULL OR w.work_group_id = $3::uuid)
		  AND (w.created_by = $4 OR EXISTS (
		      SELECT 1 FROM workspace_members m
		      WHERE m.workspace_id = w.workspace_id AND m.user_id = $4
		        AND m.role IN ('admin', 'superadmin') AND m.removed_at IS NULL))`,
		workspaceID, ids, groupID, actorUserID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	valid := make(map[string]bool, len(validIDs))
	for _, id := range validIDs {
		valid[id] = true
	}
	for _, rule := range rules {
		if rule.Then.Action != routing.ActionAutomation {
			continue
		}
		canon, ok := sqlkit.CanonicalUUID(rule.Then.AutomationID)
		if !ok || !valid[canon] {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "routing_rules", "reason": "automation_unavailable",
				"automation_id": rule.Then.AutomationID,
			})
		}
	}
	return nil
}

// groupMemberAvailable reports whether viewerID may use the agent in a topic.
func groupMemberAvailable(workspaceID, viewerID, ownerID, visibility string, enabled bool) bool {
	if !enabled {
		return false
	}
	return authz.CanUseAgent(authz.UsageEligibility{
		AgentWorkspaceID:   workspaceID,
		AgentPublic:        visibility == "public",
		AgentOwnerID:       ownerID,
		RequestUserID:      viewerID,
		RequestWorkspaceID: workspaceID,
	}).Allowed
}

func scanGroupRow(s sqlkit.Scanner) (Group, error) {
	var item Group
	var rulesRaw []byte
	if err := s.Scan(&item.ID, &item.Name, &item.Description, &item.Prompt,
		&item.FirstHandlerAgentID, &rulesRaw, &item.Avatar, &item.CreatedBy,
		&item.CreatedAt, &item.UpdatedAt, &item.Version, &item.ArchivedAt); err != nil {
		return Group{}, err
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	if item.ArchivedAt != nil {
		archived := item.ArchivedAt.UTC()
		item.ArchivedAt = &archived
	}
	if len(rulesRaw) > 0 {
		if err := json.Unmarshal(rulesRaw, &item.RoutingRules); err != nil {
			return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if item.RoutingRules == nil {
		item.RoutingRules = []routing.Rule{}
	}
	item.Members = []GroupMember{}
	return item, nil
}

func loadGroupMembers(ctx context.Context, q sqlkit.Querier, workspaceID string, groupIDs []string, viewerID string) (map[string][]GroupMember, error) {
	if len(groupIDs) == 0 {
		return map[string][]GroupMember{}, nil
	}
	members, err := sqlkit.QueryGrouped(ctx, q, `
		SELECT gm.group_id::text, a.id::text, a.name, a.enabled, a.visibility, a.created_by::text
		FROM work_group_members gm
		JOIN agents a ON a.id = gm.agent_id AND a.workspace_id = gm.workspace_id AND a.deleted_at IS NULL
		WHERE gm.workspace_id = $1 AND gm.group_id = ANY($2::uuid[])
		ORDER BY gm.group_id, a.name`,
		func(s sqlkit.Scanner) (string, GroupMember, error) {
			var groupID, visibility, ownerID string
			var member GroupMember
			if err := s.Scan(&groupID, &member.ID, &member.Name, &member.Enabled, &visibility, &ownerID); err != nil {
				return "", GroupMember{}, err
			}
			member.Available = groupMemberAvailable(workspaceID, viewerID, ownerID, visibility, member.Enabled)
			return groupID, member, nil
		}, workspaceID, groupIDs)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return members, nil
}
