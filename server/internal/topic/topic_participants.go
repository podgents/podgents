package topic

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/routing"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const participantColumns = `
	p.participant_kind, p.participant_id::text, p.role,
	coalesce(u.display_name, a.name, ''),
	coalesce(u.avatar, a.avatar, ''),
	coalesce(ab.enabled, false),
	coalesce(a.kind = 'direct_model', false)`

const participantJoins = `
	FROM topic_participants p
	LEFT JOIN users u ON p.participant_kind = 'user' AND u.id = p.participant_id
	LEFT JOIN agents a ON p.participant_kind = 'agent' AND a.id = p.participant_id
	LEFT JOIN agent_bots ab
	  ON p.participant_kind = 'agent' AND ab.workspace_id = p.workspace_id
	 AND ab.agent_id = p.participant_id AND ab.enabled = true`

func (s *Service) participants(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string) ([]Participant, error) {
	out, err := sqlkit.QueryAll(ctx, q, `SELECT `+participantColumns+participantJoins+`
		WHERE p.workspace_id = $1 AND p.topic_id = $2 AND p.removed_at IS NULL
		ORDER BY (p.role = 'owner') DESC, p.added_at`,
		func(sc sqlkit.Scanner) (Participant, error) {
			var item Participant
			err := sc.Scan(&item.Kind, &item.ID, &item.Role, &item.Name, &item.Avatar, &item.IsBot, &item.IsDirectModel)
			return item, err
		}, workspaceID, topicID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

type participantAgent struct {
	ID        string
	Name      string
	CreatedBy string
}

func (s *Service) activeAgentParticipants(ctx context.Context, q sqlkit.Querier, workspaceID, topicID string) ([]participantAgent, error) {
	out, err := sqlkit.QueryAll(ctx, q, `
		SELECT a.id::text, a.name, a.created_by::text
		FROM topic_participants p
		JOIN agents a ON a.id = p.participant_id AND a.workspace_id = p.workspace_id
		WHERE p.workspace_id = $1 AND p.topic_id = $2
		  AND p.participant_kind = 'agent' AND p.removed_at IS NULL
		  AND a.deleted_at IS NULL
		ORDER BY p.added_at`,
		func(sc sqlkit.Scanner) (participantAgent, error) {
			var item participantAgent
			err := sc.Scan(&item.ID, &item.Name, &item.CreatedBy)
			return item, err
		}, workspaceID, topicID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// normalizeParticipants batch-validates and deduplicates participants, always including the owner.
func (s *Service) normalizeParticipants(ctx context.Context, tx pgx.Tx, workspaceID, actorUserID string,
	owner ParticipantInput, inputs []ParticipantInput, requireParticipants bool, allowedDirectModelID string) ([]ParticipantInput, error) {
	if len(inputs) > maxParticipants {
		return nil, invalid("participants", "too_many_participants")
	}
	if owner.Kind == "" || owner.ID == "" {
		return nil, invalid("owner", "owner_required")
	}
	if len(inputs) == 0 && requireParticipants {
		return nil, invalid("participants", "participants_required")
	}
	ordered := make([]ParticipantInput, 0, len(inputs)+2)
	ordered = append(ordered, owner)
	if owner.Kind == "agent" {
		if _, err := uuid.Parse(owner.ID); err != nil {
			return nil, invalid("participants", "invalid_participant_id")
		}
		brief, err := loadAgentBrief(ctx, tx, workspaceID, owner.ID)
		if err != nil {
			return nil, err
		}
		if role, err := memberRole(ctx, tx, workspaceID, brief.CreatedBy); err != nil {
			return nil, err
		} else if role != "" {
			ordered = append(ordered, ParticipantInput{Kind: "user", ID: brief.CreatedBy})
		}
	}
	ordered = append(ordered, inputs...)

	seen := make(map[string]bool, len(ordered))
	deduped := make([]ParticipantInput, 0, len(ordered))
	var userIDs, agentIDs []string
	for _, item := range ordered {
		kind := strings.TrimSpace(item.Kind)
		if !participantKinds[kind] {
			return nil, invalid("participants", "invalid_participant_kind")
		}
		if _, err := uuid.Parse(item.ID); err != nil {
			return nil, invalid("participants", "invalid_participant_id")
		}
		key := kind + ":" + item.ID
		if seen[key] {
			continue
		}
		seen[key] = true
		deduped = append(deduped, ParticipantInput{Kind: kind, ID: item.ID})
		if kind == "user" {
			userIDs = append(userIDs, item.ID)
		} else {
			agentIDs = append(agentIDs, item.ID)
		}
	}

	activeUsers, err := loadActiveMembers(ctx, tx, workspaceID, userIDs)
	if err != nil {
		return nil, err
	}
	briefs, err := loadAgentBriefs(ctx, tx, workspaceID, agentIDs)
	if err != nil {
		return nil, err
	}
	for _, item := range deduped {
		if item.Kind == "user" {
			if !activeUsers[item.ID] {
				return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
					"field": "participants", "reason": "user_not_member", "user_id": item.ID,
				})
			}
			continue
		}
		brief, ok := briefs[item.ID]
		if !ok || (brief.Kind == "direct_model" && item.ID != allowedDirectModelID) {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "agent_id", "reason": "agent_not_found", "agent_id": item.ID,
			})
		}
		if brief.Deleted {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "participants", "reason": "agent_deleted", "agent_id": item.ID,
			})
		}
		if !brief.Enabled {
			return nil, v1.NewAPIError(v1.ErrConflict, map[string]any{
				"reason": "agent_disabled", "agent_id": item.ID,
			})
		}
		usable, err := s.canUse(ctx, tx, workspaceID, item.ID, actorUserID, brief.CreatedBy == actorUserID)
		if err != nil {
			return nil, err
		}
		if !usable {
			return nil, v1.NewAPIError(v1.ErrAgentUsageDenied, map[string]any{"agent_id": item.ID})
		}
	}
	return deduped, nil
}

func participantRole(owner, item ParticipantInput) string {
	if owner.Kind == item.Kind && owner.ID == item.ID {
		return "owner"
	}
	return "member"
}

// applyParticipants replaces topic participants in a single batch and cancels pending work for removed agents.
func (s *Service) applyParticipants(ctx context.Context, tx pgx.Tx, topic topicRow, actorUserID string,
	desired []ParticipantInput, owner ParticipantInput) error {
	current, err := s.participants(ctx, tx, topic.WorkspaceID, topic.ID)
	if err != nil {
		return err
	}
	wanted := make(map[string]bool, len(desired))
	for _, item := range desired {
		wanted[item.Kind+":"+item.ID] = true
	}
	batch := &pgx.Batch{}
	var removedAgents []string
	for _, item := range current {
		if wanted[item.Kind+":"+item.ID] {
			continue
		}
		batch.Queue(`
			UPDATE topic_participants SET removed_at = now()
			WHERE workspace_id = $1 AND topic_id = $2 AND participant_kind = $3
			  AND participant_id = $4 AND removed_at IS NULL`,
			topic.WorkspaceID, topic.ID, item.Kind, item.ID)
		if item.Kind == "agent" {
			removedAgents = append(removedAgents, item.ID)
		}
	}
	if len(removedAgents) > 0 {
		batch.Queue(`
			UPDATE topic_work_items SET state = 'cancelled', completed_at = now()
			WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = ANY($3::uuid[]) AND state = 'pending'`,
			topic.WorkspaceID, topic.ID, removedAgents)
	}
	for _, item := range desired {
		batch.Queue(`
			INSERT INTO topic_participants (
				workspace_id, topic_id, participant_kind, participant_id, role, added_by, added_at, removed_at
			) VALUES ($1,$2,$3,$4,$5,$6,now(),NULL)
			ON CONFLICT (workspace_id, topic_id, participant_kind, participant_id) DO UPDATE
			SET role = EXCLUDED.role, removed_at = NULL`,
			topic.WorkspaceID, topic.ID, item.Kind, item.ID, participantRole(owner, item), actorUserID)
	}
	if err := sqlkit.ExecBatch(ctx, tx, batch); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// addPublicParticipant adds a user to a public topic's participants after their first message.
func (s *Service) addPublicParticipant(ctx context.Context, tx pgx.Tx, topic topicRow, userID string) error {
	if topic.Visibility != "public" {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO topic_participants (
			workspace_id, topic_id, participant_kind, participant_id, role, added_by, added_at, removed_at
		) VALUES ($1,$2,'user',$3,'member',$3,now(),NULL)
		ON CONFLICT (workspace_id, topic_id, participant_kind, participant_id) DO UPDATE
		SET removed_at = NULL`, topic.WorkspaceID, topic.ID, userID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// loadGroupSnapshot copies a work group's roster and routing rules, verifying agent usability in batch.
func (s *Service) loadGroupSnapshot(ctx context.Context, tx pgx.Tx, workspaceID, actorUserID, groupID string) (GroupSnapshot, error) {
	var snapshot GroupSnapshot
	var rulesRaw []byte
	var deleted bool
	err := tx.QueryRow(ctx, `
		SELECT id::text, name, group_prompt, coalesce(first_handler_agent_id::text, ''),
		       routing_rules, deleted_at IS NOT NULL
		FROM work_groups WHERE workspace_id = $1 AND id = $2`,
		workspaceID, groupID).Scan(&snapshot.GroupID, &snapshot.Name, &snapshot.Prompt,
		&snapshot.FirstHandlerAgentID, &rulesRaw, &deleted)
	if sqlkit.IsNotFound(err) || (err == nil && deleted) {
		return GroupSnapshot{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "group_id", "reason": "group_unavailable",
		})
	}
	if err != nil {
		return GroupSnapshot{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if len(rulesRaw) > 0 {
		if err := json.Unmarshal(rulesRaw, &snapshot.RoutingRules); err != nil {
			return GroupSnapshot{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}
	roster, err := sqlkit.QueryScalars[string](ctx, tx, `
		SELECT gm.agent_id::text
		FROM work_group_members gm
		JOIN agents a ON a.id = gm.agent_id AND a.workspace_id = gm.workspace_id AND a.deleted_at IS NULL
		WHERE gm.workspace_id = $1 AND gm.group_id = $2
		ORDER BY gm.added_at`, workspaceID, groupID)
	if err != nil {
		return GroupSnapshot{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if len(roster) == 0 {
		return GroupSnapshot{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "group_id", "reason": "group_has_no_agents",
		})
	}
	snapshot.Roster = roster

	briefs, err := loadAgentBriefs(ctx, tx, workspaceID, snapshot.Roster)
	if err != nil {
		return GroupSnapshot{}, err
	}
	for _, agentID := range snapshot.Roster {
		brief, ok := briefs[agentID]
		if !ok {
			return GroupSnapshot{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
				"field": "agent_id", "reason": "agent_not_found", "agent_id": agentID,
			})
		}
		usable, err := s.canUse(ctx, tx, workspaceID, agentID, actorUserID, brief.CreatedBy == actorUserID)
		if err != nil {
			return GroupSnapshot{}, err
		}
		if !usable {
			return GroupSnapshot{}, v1.NewAPIError(v1.ErrAgentUsageDenied, map[string]any{"agent_id": agentID})
		}
	}
	if snapshot.FirstHandlerAgentID != "" && !containsString(snapshot.Roster, snapshot.FirstHandlerAgentID) {
		return GroupSnapshot{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": "group_id", "reason": "first_handler_not_in_roster",
		})
	}
	if len(snapshot.RoutingRules) == 0 {
		snapshot.RoutingRules = routing.Default(snapshot.Roster)
	} else {
		normalized, err := routing.Normalize(snapshot.RoutingRules, snapshot.Roster)
		if err != nil {
			return GroupSnapshot{}, routing.APIError(err)
		}
		snapshot.RoutingRules = normalized
	}
	return snapshot, nil
}
