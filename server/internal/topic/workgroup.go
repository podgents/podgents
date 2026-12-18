package topic

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/avatar"
	"github.com/podgents/podgents/server/internal/routing"
	"github.com/podgents/podgents/server/internal/sqlkit"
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

// Group is a work group configuration: roster, group prompt, first handler, and ordered routing rules.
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
	ArchivedAt          *time.Time     `json:"archived_at,omitempty"`
	SkippedRules        int            `json:"skipped_rules,omitempty"`
}

// GroupWrite is the input for creating or fully replacing a work group.
type GroupWrite struct {
	Name                string         `json:"name"`
	Description         string         `json:"description"`
	GroupPrompt         string         `json:"group_prompt"`
	Members             []string       `json:"members"`
	FirstHandlerAgentID string         `json:"first_handler_agent_id"`
	RoutingRules        []routing.Rule `json:"routing_rules"`
	Avatar              string         `json:"avatar"`
}

// GroupService manages work groups. Existing topics retain their creation-time snapshot.
type GroupService struct {
	deps
}

const groupSelectColumns = `
	id::text, name, description, group_prompt, coalesce(first_handler_agent_id::text, ''),
	routing_rules, avatar, created_by::text,
	created_at, updated_at, version, archived_at`

func (s *GroupService) loadGroup(ctx context.Context, q sqlkit.Querier, workspaceID, groupID, viewerID string) (Group, error) {
	if _, err := uuid.Parse(groupID); err != nil {
		return Group{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	item, err := sqlkit.QueryOneOrNotFound(ctx, q, v1.NewAPIError(v1.ErrNotFound, nil),
		`SELECT `+groupSelectColumns+` FROM work_groups WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		scanGroupRow, workspaceID, groupID)
	if err != nil {
		return Group{}, mapDBErr(err, v1.ErrUnavailable)
	}
	membersByGroup, err := loadGroupMembers(ctx, q, workspaceID, []string{groupID}, viewerID)
	if err != nil {
		return Group{}, err
	}
	item.Members = membersByGroup[groupID]
	if item.Members == nil {
		item.Members = []GroupMember{}
	}
	return item, nil
}

// List returns workspace work groups with viewer-scoped member availability in two batch queries.
func (s *GroupService) List(ctx context.Context, workspaceID, viewerID string, archived bool) ([]Group, error) {
	if err := requireMember(ctx, s.pool, workspaceID, viewerID); err != nil {
		return nil, err
	}
	archivedFilter := ` AND archived_at IS NULL`
	if archived {
		archivedFilter = ` AND archived_at IS NOT NULL`
	}
	groups, err := sqlkit.QueryAll(ctx, s.pool,
		`SELECT `+groupSelectColumns+` FROM work_groups WHERE workspace_id = $1 AND deleted_at IS NULL`+archivedFilter+` ORDER BY created_at DESC`,
		scanGroupRow, workspaceID)
	if err != nil {
		return nil, mapDBErr(err, v1.ErrUnavailable)
	}
	if len(groups) == 0 {
		return groups, nil
	}
	ids := make([]string, len(groups))
	for i := range groups {
		ids[i] = groups[i].ID
	}
	membersByGroup, err := loadGroupMembers(ctx, s.pool, workspaceID, ids, viewerID)
	if err != nil {
		return nil, err
	}
	for i := range groups {
		members := membersByGroup[groups[i].ID]
		if members == nil {
			members = []GroupMember{}
		}
		groups[i].Members = members
	}
	return groups, nil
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
	groupID, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (string, error) {
		if err := s.validateGroupAgents(ctx, tx, workspaceID, actorUserID, in); err != nil {
			return "", err
		}
		avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindGroup, in.Avatar)
		if err != nil {
			return "", err
		}
		rulesRaw, err := json.Marshal(in.RoutingRules)
		if err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		id, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO work_groups (
				workspace_id, name, description, group_prompt, first_handler_agent_id, routing_rules,
				avatar, created_by
			) VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8)
			RETURNING id::text`,
			workspaceID, in.Name, in.Description, in.GroupPrompt, in.FirstHandlerAgentID,
			rulesRaw, avatarValue.String(), actorUserID)
		if sqlkit.IsUniqueViolation(err) {
			return "", v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "work_group_name_exists"})
		}
		if err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := s.validateGroupAutomations(ctx, tx, workspaceID, id, actorUserID, in.RoutingRules); err != nil {
			return "", err
		}
		if err := insertGroupMembersTx(ctx, tx, workspaceID, id, in.Members); err != nil {
			return "", err
		}
		s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "work_group.created", "work_group", id,
			map[string]any{"members": len(in.Members)}, meta)
		return id, nil
	})
	if err != nil {
		return Group{}, err
	}
	return s.loadGroup(ctx, s.pool, workspaceID, groupID, actorUserID)
}

func (s *GroupService) canManage(ctx context.Context, q sqlkit.Querier, workspaceID, groupID, actorUserID string) (bool, error) {
	var createdBy, role string
	err := q.QueryRow(ctx, `
		SELECT g.created_by::text, m.role
		FROM work_groups g
		JOIN workspace_members m ON m.workspace_id = g.workspace_id AND m.user_id = $3 AND m.removed_at IS NULL
		WHERE g.workspace_id = $1 AND g.id = $2 AND g.deleted_at IS NULL`,
		workspaceID, groupID, actorUserID).Scan(&createdBy, &role)
	if sqlkit.IsNotFound(err) {
		return false, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return createdBy == actorUserID || role == "admin" || role == "superadmin", nil
}

// Update fully replaces the work group configuration; existing topic snapshots are unaffected.
func (s *GroupService) Update(ctx context.Context, workspaceID, groupID, actorUserID string, in GroupWrite, ifMatch *int, meta RequestMeta) (Group, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Group{}, err
	}
	if err := normalizeGroupWrite(&in); err != nil {
		return Group{}, err
	}
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		manage, err := s.canManage(ctx, tx, workspaceID, groupID, actorUserID)
		if err != nil {
			return err
		}
		if !manage {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_group_manager"})
		}
		current, err := sqlkit.QueryScalar[int](ctx, tx,
			`SELECT version FROM work_groups WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
			workspaceID, groupID)
		if err != nil {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if ifMatch != nil && *ifMatch != current {
			return v1.NewAPIError(v1.ErrPrecondition, map[string]any{"expected": *ifMatch, "actual": current})
		}
		if err := s.validateGroupAgents(ctx, tx, workspaceID, actorUserID, in); err != nil {
			return err
		}
		if err := s.validateGroupAutomations(ctx, tx, workspaceID, groupID, actorUserID, in.RoutingRules); err != nil {
			return err
		}
		avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindGroup, in.Avatar)
		if err != nil {
			return err
		}
		rulesRaw, err := json.Marshal(in.RoutingRules)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		_, err = tx.Exec(ctx, `
			UPDATE work_groups SET name = $3, description = $4, group_prompt = $5,
			       first_handler_agent_id = NULLIF($6,'')::uuid, routing_rules = $7,
			       avatar = $8, version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, groupID, in.Name, in.Description, in.GroupPrompt, in.FirstHandlerAgentID,
			rulesRaw, avatarValue.String())
		if sqlkit.IsUniqueViolation(err) {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "work_group_name_exists"})
		}
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM work_group_members WHERE workspace_id = $1 AND group_id = $2`,
			workspaceID, groupID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := insertGroupMembersTx(ctx, tx, workspaceID, groupID, in.Members); err != nil {
			return err
		}
		s.audit(ctx, tx, workspaceID, UserActor(actorUserID), "work_group.updated", "work_group", groupID,
			map[string]any{"members": len(in.Members)}, meta)
		return nil
	})
	if err != nil {
		return Group{}, err
	}
	return s.loadGroup(ctx, s.pool, workspaceID, groupID, actorUserID)
}

// SetArchived archives or restores a work group without modifying its roster, rules, or existing topics.
func (s *GroupService) SetArchived(ctx context.Context, workspaceID, groupID, actorUserID string, archived bool, meta RequestMeta) (Group, error) {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Group{}, err
	}
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		manage, err := s.canManage(ctx, tx, workspaceID, groupID, actorUserID)
		if err != nil {
			return err
		}
		if !manage {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_group_manager"})
		}
		var archivedAt any
		if archived {
			archivedAt = s.now()
		}
		tag, err := tx.Exec(ctx, `
			UPDATE work_groups
			SET archived_at = CASE WHEN $3::boolean THEN COALESCE(archived_at, $4::timestamptz) ELSE NULL END,
			    version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
			workspaceID, groupID, archived, archivedAt)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if tag.RowsAffected() == 0 {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		action := "work_group.archive"
		if !archived {
			action = "work_group.unarchive"
		}
		s.audit(ctx, tx, workspaceID, UserActor(actorUserID), action, "work_group", groupID,
			map[string]any{"archived": archived}, meta)
		return nil
	})
	if err != nil {
		return Group{}, err
	}
	return s.loadGroup(ctx, s.pool, workspaceID, groupID, actorUserID)
}

// Delete soft-deletes a work group without affecting existing topic snapshots or participants.
func (s *GroupService) Delete(ctx context.Context, workspaceID, groupID, actorUserID string, meta RequestMeta) error {
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return err
	}
	return s.withTx(ctx, func(tx pgx.Tx) error {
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
		return nil
	})
}

func insertGroupMembersTx(ctx context.Context, tx pgx.Tx, workspaceID, groupID string, members []string) error {
	if len(members) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO work_group_members (workspace_id, group_id, agent_id)
		SELECT $1, $2, unnest($3::uuid[])
		ON CONFLICT DO NOTHING`, workspaceID, groupID, members); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}
