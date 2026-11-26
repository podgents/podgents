package topic

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/contracts/go/v1/authz"
	"github.com/podgents/podgents/server/internal/avatar"
	"github.com/podgents/podgents/server/internal/routing"
)

const (
	maxGroupName   = 80
	maxGroupPrompt = 20000
	maxGroupAgents = 100
)

// GroupMember is an agent in the work group roster; Available reports whether the viewer can use it.
type GroupMember struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Enabled   bool   `json:"enabled"`
	Available bool   `json:"available"`
}

// Group is a work group config: roster, group prompt, first handler, and ordered routing rules (GR-01).
type Group struct {
	ID                  string         `json:"id"`
	Name                string         `json:"name"`
	Description         string         `json:"description"`
	Prompt              string         `json:"group_prompt"`
	Members             []GroupMember  `json:"members"`
	FirstHandlerAgentID string         `json:"first_handler_agent_id,omitempty"`
	RoutingRules        []routing.Rule `json:"routing_rules"`
	Avatar              string         `json:"avatar"`
	CreatedBy           string         `json:"created_by"`
	CreatedAt           time.Time      `json:"created_at"`
	UpdatedAt           time.Time      `json:"updated_at"`
	Version             int            `json:"version"`
	// ArchivedAt is set when the group is set aside; roster, rules and existing topics stay.
	ArchivedAt *time.Time `json:"archived_at,omitempty"`
	// SkippedRules reports automation rules left out by a duplicate because their automation
	// cannot run under the new group; it is only set on the duplicate response.
	SkippedRules int `json:"skipped_rules,omitempty"`
}

// GroupWrite is the input for creating or fully replacing a work group.
type GroupWrite struct {
	Name                string         `json:"name"`
	Description         string         `json:"description"`
	GroupPrompt         string         `json:"group_prompt"`
	Members             []string       `json:"members"`
	FirstHandlerAgentID string         `json:"first_handler_agent_id"`
	RoutingRules        []routing.Rule `json:"routing_rules"`
	// Avatar is the avatar value (see internal/avatar); an empty string means unset.
	Avatar string `json:"avatar"`
}

// GroupService manages work groups. Existing topics use the snapshot taken at creation, so edits do not affect old topics (GR-03).
type GroupService struct {
	deps
}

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
	all := append([]string{}, in.Members...)
	if in.FirstHandlerAgentID != "" {
		all = append(all, in.FirstHandlerAgentID)
	}
	for _, agentID := range all {
		if _, err := uuid.Parse(agentID); err != nil {
			return invalid("members", "invalid_agent_id")
		}
	}
	value, err := avatar.Parse(avatar.KindGroup, in.Avatar)
	if err != nil {
		return err
	}
	in.Avatar = value.String()
	return nil
}

// validateGroupAgents checks the roster: same workspace, enabled, and usable by the actor; the first handler and routing targets must be members (GR-01, GR-02).
func (s *GroupService) validateGroupAgents(ctx context.Context, tx pgx.Tx, workspaceID, actorUserID string, in GroupWrite) error {
	member := map[string]bool{}
	for _, agentID := range in.Members {
		brief, err := loadAgentBrief(ctx, tx, workspaceID, agentID)
		if err != nil {
			return err
		}
		if brief.Deleted {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "members", "reason": "agent_deleted", "agent_id": agentID,
			})
		}
		if !brief.Enabled {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_disabled", "agent_id": agentID})
		}
		usable, err := s.canUse(ctx, workspaceID, agentID, actorUserID, brief.CreatedBy == actorUserID)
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

// validateGroupAutomations keeps automation rule actions inside the workspace and,
// when the workflow is group-scoped, inside this group.
func (s *GroupService) validateGroupAutomations(ctx context.Context, tx pgx.Tx, workspaceID, groupID, actorUserID string, rules []routing.Rule) error {
	for _, rule := range rules {
		if rule.Then.Action != routing.ActionAutomation {
			continue
		}
		var ok bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM workflows w
				WHERE w.workspace_id = $1 AND w.id = $2 AND w.deleted_at IS NULL AND w.enabled
				  AND (w.work_group_id IS NULL OR w.work_group_id = $3::uuid)
				  AND (w.created_by = $4 OR EXISTS (
				      SELECT 1 FROM workspace_members m
				      WHERE m.workspace_id = w.workspace_id AND m.user_id = $4
				        AND m.role IN ('admin', 'superadmin') AND m.removed_at IS NULL))
			)`, workspaceID, rule.Then.AutomationID, groupID, actorUserID).Scan(&ok); err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if !ok {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "routing_rules", "reason": "automation_unavailable",
				"automation_id": rule.Then.AutomationID,
			})
		}
	}
	return nil
}

// groupMemberAvailable reports whether the viewer may use the agent in a topic; it mirrors canUseAgent.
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

type groupQuerier interface {
	rowQuerier
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func (s *GroupService) loadGroup(ctx context.Context, q groupQuerier, workspaceID, groupID, viewerID string) (Group, error) {
	if _, err := uuid.Parse(groupID); err != nil {
		return Group{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	var item Group
	var rulesRaw []byte
	var deleted bool
	err := q.QueryRow(ctx, `
		SELECT id::text, name, description, group_prompt, coalesce(first_handler_agent_id::text, ''),
		       routing_rules, avatar, created_by::text,
		       created_at, updated_at, version, archived_at, deleted_at IS NOT NULL
		FROM work_groups WHERE workspace_id = $1 AND id = $2`,
		workspaceID, groupID).Scan(&item.ID, &item.Name, &item.Description, &item.Prompt,
		&item.FirstHandlerAgentID, &rulesRaw, &item.Avatar, &item.CreatedBy,
		&item.CreatedAt, &item.UpdatedAt, &item.Version, &item.ArchivedAt, &deleted)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && deleted) {
		return Group{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Group{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	if item.ArchivedAt != nil {
		archived := item.ArchivedAt.UTC()
		item.ArchivedAt = &archived
	}
	rows, err := q.Query(ctx, `
		SELECT a.id::text, a.name, a.enabled, a.visibility, a.created_by::text
		FROM work_group_members gm
		JOIN agents a ON a.id = gm.agent_id AND a.workspace_id = gm.workspace_id AND a.deleted_at IS NULL
		WHERE gm.workspace_id = $1 AND gm.group_id = $2
		ORDER BY a.name`, workspaceID, groupID)
	if err != nil {
		return Group{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	item.Members = make([]GroupMember, 0)
	for rows.Next() {
		var member GroupMember
		var visibility, ownerID string
		if err := rows.Scan(&member.ID, &member.Name, &member.Enabled, &visibility, &ownerID); err != nil {
			return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		member.Available = groupMemberAvailable(workspaceID, viewerID, ownerID, visibility, member.Enabled)
		item.Members = append(item.Members, member)
	}
	if err := rows.Err(); err != nil {
		return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if len(rulesRaw) > 0 {
		if err := json.Unmarshal(rulesRaw, &item.RoutingRules); err != nil {
			return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	if item.RoutingRules == nil {
		item.RoutingRules = []routing.Rule{}
	}
	return item, nil
}

// List returns the workspace work groups; member availability is computed for the viewer.
// Archived groups are one list of their own: the default list only carries groups in use.
func (s *GroupService) List(ctx context.Context, workspaceID, viewerID string, archived bool) ([]Group, error) {
	if err := requireMember(ctx, s.pool, workspaceID, viewerID); err != nil {
		return nil, err
	}
	archivedFilter := ` AND archived_at IS NULL`
	if archived {
		archivedFilter = ` AND archived_at IS NOT NULL`
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text FROM work_groups
		WHERE workspace_id = $1 AND deleted_at IS NULL`+archivedFilter+`
		ORDER BY created_at DESC`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	ids := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	out := make([]Group, 0, len(ids))
	for _, id := range ids {
		item, err := s.loadGroup(ctx, s.pool, workspaceID, id, viewerID)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, nil
}

// Get returns a work group.
func (s *GroupService) Get(ctx context.Context, workspaceID, groupID, viewerID string) (Group, error) {
	if err := requireMember(ctx, s.pool, workspaceID, viewerID); err != nil {
		return Group{}, err
	}
	return s.loadGroup(ctx, s.pool, workspaceID, groupID, viewerID)
}

// Create creates a work group.
func (s *GroupService) Create(ctx context.Context, workspaceID, actorUserID string, in GroupWrite, meta RequestMeta) (Group, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Group{}, err
	}
	if err := normalizeGroupWrite(&in); err != nil {
		return Group{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Group{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := s.validateGroupAgents(ctx, tx, workspaceID, actorUserID, in); err != nil {
		return Group{}, err
	}
	avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindGroup, in.Avatar)
	if err != nil {
		return Group{}, err
	}
	rulesRaw, err := json.Marshal(in.RoutingRules)
	if err != nil {
		return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	var groupID string
	err = tx.QueryRow(ctx, `
		INSERT INTO work_groups (
			workspace_id, name, description, group_prompt, first_handler_agent_id, routing_rules,
			avatar, created_by
		) VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8)
		RETURNING id::text`,
		workspaceID, in.Name, in.Description, in.GroupPrompt, in.FirstHandlerAgentID,
		rulesRaw, avatarValue.String(), actorUserID).Scan(&groupID)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return Group{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "work_group_name_exists"})
	}
	if err != nil {
		return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := s.validateGroupAutomations(ctx, tx, workspaceID, groupID, actorUserID, in.RoutingRules); err != nil {
		return Group{}, err
	}
	for _, agentID := range in.Members {
		if _, err := tx.Exec(ctx, `
			INSERT INTO work_group_members (workspace_id, group_id, agent_id) VALUES ($1,$2,$3)
			ON CONFLICT DO NOTHING`, workspaceID, groupID, agentID); err != nil {
			return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "work_group.created", "work_group", groupID,
		map[string]any{"members": len(in.Members)}, meta)
	if err := tx.Commit(ctx); err != nil {
		return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.loadGroup(ctx, s.pool, workspaceID, groupID, actorUserID)
}

func (s *GroupService) canManage(ctx context.Context, q rowQuerier, workspaceID, groupID, actorUserID string) (bool, error) {
	var createdBy, role string
	err := q.QueryRow(ctx, `
		SELECT g.created_by::text, m.role
		FROM work_groups g
		JOIN workspace_members m ON m.workspace_id = g.workspace_id AND m.user_id = $3 AND m.removed_at IS NULL
		WHERE g.workspace_id = $1 AND g.id = $2 AND g.deleted_at IS NULL`,
		workspaceID, groupID, actorUserID).Scan(&createdBy, &role)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return createdBy == actorUserID || role == "admin" || role == "superadmin", nil
}

// Update fully replaces the work group config; existing topics keep their creation-time snapshot and are never silently rewritten (GR-03).
func (s *GroupService) Update(ctx context.Context, workspaceID, groupID, actorUserID string, in GroupWrite, ifMatch *int, meta RequestMeta) (Group, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Group{}, err
	}
	if err := normalizeGroupWrite(&in); err != nil {
		return Group{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Group{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	manage, err := s.canManage(ctx, tx, workspaceID, groupID, actorUserID)
	if err != nil {
		return Group{}, err
	}
	if !manage {
		return Group{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_group_manager"})
	}
	var current int
	if err := tx.QueryRow(ctx, `SELECT version FROM work_groups WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		workspaceID, groupID).Scan(&current); err != nil {
		return Group{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if ifMatch != nil && *ifMatch != current {
		return Group{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{"expected": *ifMatch, "actual": current})
	}
	if err := s.validateGroupAgents(ctx, tx, workspaceID, actorUserID, in); err != nil {
		return Group{}, err
	}
	if err := s.validateGroupAutomations(ctx, tx, workspaceID, groupID, actorUserID, in.RoutingRules); err != nil {
		return Group{}, err
	}
	avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindGroup, in.Avatar)
	if err != nil {
		return Group{}, err
	}
	rulesRaw, err := json.Marshal(in.RoutingRules)
	if err != nil {
		return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	_, err = tx.Exec(ctx, `
		UPDATE work_groups SET name = $3, description = $4, group_prompt = $5,
		       first_handler_agent_id = NULLIF($6,'')::uuid, routing_rules = $7,
		       avatar = $8, version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, groupID, in.Name, in.Description, in.GroupPrompt, in.FirstHandlerAgentID,
		rulesRaw, avatarValue.String())
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return Group{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "work_group_name_exists"})
		}
		return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM work_group_members WHERE workspace_id = $1 AND group_id = $2`,
		workspaceID, groupID); err != nil {
		return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	for _, agentID := range in.Members {
		if _, err := tx.Exec(ctx, `
			INSERT INTO work_group_members (workspace_id, group_id, agent_id) VALUES ($1,$2,$3)`,
			workspaceID, groupID, agentID); err != nil {
			return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "work_group.updated", "work_group", groupID,
		map[string]any{"members": len(in.Members)}, meta)
	if err := tx.Commit(ctx); err != nil {
		return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.loadGroup(ctx, s.pool, workspaceID, groupID, actorUserID)
}

// SetArchived archives a work group or restores it. Archiving only records the marker: the roster,
// rules and existing topics stay, so a restore brings the same group back.
func (s *GroupService) SetArchived(ctx context.Context, workspaceID, groupID, actorUserID string, archived bool, meta RequestMeta) (Group, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Group{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Group{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	manage, err := s.canManage(ctx, tx, workspaceID, groupID, actorUserID)
	if err != nil {
		return Group{}, err
	}
	if !manage {
		return Group{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_group_manager"})
	}
	var archivedAt any
	if archived {
		archivedAt = s.now()
	}
	tag, err := tx.Exec(ctx, `
		UPDATE work_groups
		SET archived_at = CASE WHEN $3::boolean THEN COALESCE(archived_at, $4::timestamptz) ELSE NULL END,
		    version = version + 1,
		    updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, groupID, archived, archivedAt)
	if err != nil {
		return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if tag.RowsAffected() == 0 {
		return Group{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	action := "work_group.archive"
	if !archived {
		action = "work_group.unarchive"
	}
	s.audit(ctx, tx, workspaceID, UserActor(actorUserID), action, "work_group", groupID,
		map[string]any{"archived": archived}, meta)
	if err := tx.Commit(ctx); err != nil {
		return Group{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.loadGroup(ctx, s.pool, workspaceID, groupID, actorUserID)
}

// Delete soft-deletes a work group; existing topic snapshots and participants are unaffected.
func (s *GroupService) Delete(ctx context.Context, workspaceID, groupID, actorUserID string, meta RequestMeta) error {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	manage, err := s.canManage(ctx, tx, workspaceID, groupID, actorUserID)
	if err != nil {
		return err
	}
	if !manage {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_group_manager"})
	}
	if _, err := tx.Exec(ctx, `
		UPDATE work_groups SET deleted_at = now(), version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, groupID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "work_group.deleted", "work_group", groupID, nil, meta)
	return tx.Commit(ctx)
}
