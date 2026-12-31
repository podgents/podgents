package topic

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type leadAgentRecord struct {
	ID         string
	Name       string
	Kind       string
	Visibility string
	CreatedBy  string
	Enabled    bool
	Archived   bool
	Deleted    bool
}

func (s *ProjectService) validateLeadAgentTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID, actorUserID string) (leadAgentRecord, error) {
	if _, err := uuid.Parse(agentID); err != nil {
		return leadAgentRecord{}, invalid("lead_agent_id", "invalid_uuid")
	}
	rec, err := sqlkit.QueryOne(ctx, tx, `
		SELECT id::text, name, kind, visibility, created_by::text, enabled,
		       archived_at IS NOT NULL, deleted_at IS NOT NULL
		FROM agents WHERE workspace_id = $1 AND id = $2`,
		func(sc sqlkit.Scanner) (leadAgentRecord, error) {
			var r leadAgentRecord
			err := sc.Scan(&r.ID, &r.Name, &r.Kind, &r.Visibility, &r.CreatedBy, &r.Enabled, &r.Archived, &r.Deleted)
			return r, err
		}, workspaceID, agentID)
	if sqlkit.IsNotFound(err) || rec.Deleted {
		return leadAgentRecord{}, invalid("lead_agent_id", "agent_not_found")
	}
	if err != nil {
		return leadAgentRecord{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if rec.Kind != "standard" {
		return leadAgentRecord{}, invalid("lead_agent_id", "agent_not_standard")
	}
	if rec.Archived {
		return leadAgentRecord{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_archived"})
	}
	if !rec.Enabled {
		return leadAgentRecord{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_disabled"})
	}
	allowed, err := s.canUse(ctx, tx, workspaceID, rec.ID, actorUserID, rec.CreatedBy == actorUserID)
	if err != nil {
		return leadAgentRecord{}, err
	}
	if !allowed {
		return leadAgentRecord{}, v1.NewAPIError(v1.ErrAgentUsageDenied, map[string]any{"agent_id": rec.ID})
	}
	return rec, nil
}

// ensureProjectLeadTopicTx provisions or updates the dedicated project_lead command room topic.
func (s *ProjectService) ensureProjectLeadTopicTx(ctx context.Context, tx pgx.Tx, workspaceID, projectID, projectName, existingTopicID string,
	lead leadAgentRecord, delegatedBy string) (string, error) {
	title := strings.TrimSpace(projectName)
	if title == "" {
		title = lead.Name
	}
	if runes := []rune(title); len(runes) > maxTitleRunes {
		title = string(runes[:maxTitleRunes])
	}
	visibility := lead.Visibility
	if !visibilityValues[visibility] {
		visibility = "private"
	}

	if existingTopicID != "" {
		var existingVis, existingOwner string
		err := tx.QueryRow(ctx, `
			SELECT visibility, coalesce(owner_id::text, '')
			FROM topics
			WHERE workspace_id = $1 AND id = $2 AND kind = 'project_lead' AND deleted_at IS NULL`,
			workspaceID, existingTopicID).Scan(&existingVis, &existingOwner)
		if sqlkit.IsNotFound(err) {
			existingTopicID = ""
		} else if err != nil {
			return "", v1.NewAPIError(v1.ErrUnavailable, nil)
		} else if existingVis != visibility || (existingVis == "private" && existingOwner != lead.ID) {
			// Retire the old room instead of widening visibility or sharing private history across Leads.
			if err := s.retireProjectLeadTopicTx(ctx, tx, workspaceID, existingTopicID, delegatedBy); err != nil {
				return "", err
			}
			existingTopicID = ""
		}
	}

	if existingTopicID == "" {
		topicID, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO topics (
				workspace_id, kind, title, visibility, mode, owner_kind, owner_id,
				project_id, created_by, hidden, started_at, started_by, creator_kind, creator_id
			) VALUES ($1, 'project_lead', $2, $3, 'directed', 'agent', $4,
				$5, $6, false, now(), $6, 'user', $6)
			RETURNING id::text`,
			workspaceID, title, visibility, lead.ID, projectID, delegatedBy)
		if err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := s.syncLeadTopicParticipantsTx(ctx, tx, workspaceID, topicID, lead, delegatedBy); err != nil {
			return "", err
		}
		return topicID, nil
	}

	if _, err := tx.Exec(ctx, `
		UPDATE topics
		SET title = $3, owner_kind = 'agent', owner_id = $4,
		    version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, existingTopicID, title, lead.ID); err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := s.syncLeadTopicParticipantsTx(ctx, tx, workspaceID, existingTopicID, lead, delegatedBy); err != nil {
		return "", err
	}
	return existingTopicID, nil
}

// retireProjectLeadTopicTx closes a detached Lead room and removes its agent owner without widening visibility.
func (s *ProjectService) retireProjectLeadTopicTx(ctx context.Context, tx pgx.Tx, workspaceID, topicID, actorUserID string) error {
	if topicID == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topics
		SET status = 'done', owner_kind = 'user', owner_id = $3, hidden = true,
		    version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id = $2 AND kind = 'project_lead' AND deleted_at IS NULL`,
		workspaceID, topicID, actorUserID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topic_participants
		SET role = 'member', removed_at = now()
		WHERE workspace_id = $1 AND topic_id = $2 AND participant_kind = 'agent' AND removed_at IS NULL`,
		workspaceID, topicID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'cancelled', completed_at = now()
		WHERE workspace_id = $1 AND topic_id = $2 AND state = 'pending'`,
		workspaceID, topicID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

func (s *ProjectService) syncLeadTopicParticipantsTx(ctx context.Context, tx pgx.Tx, workspaceID, topicID string,
	lead leadAgentRecord, delegatedBy string) error {
	if _, err := tx.Exec(ctx, `
		UPDATE topic_participants
		SET role = 'member', removed_at = now()
		WHERE workspace_id = $1 AND topic_id = $2 AND participant_kind = 'agent'
		  AND participant_id <> $3 AND removed_at IS NULL`,
		workspaceID, topicID, lead.ID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topic_work_items SET state = 'cancelled', completed_at = now()
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id <> $3 AND state = 'pending'`,
		workspaceID, topicID, lead.ID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE topic_participants SET role = 'member'
		WHERE workspace_id = $1 AND topic_id = $2 AND role = 'owner'
		  AND NOT (participant_kind = 'agent' AND participant_id = $3)`,
		workspaceID, topicID, lead.ID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	upsert := func(kind, id, role string) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO topic_participants (
				workspace_id, topic_id, participant_kind, participant_id, role, added_by, added_at, removed_at
			) VALUES ($1, $2, $3, $4, $5, $6, now(), NULL)
			ON CONFLICT (workspace_id, topic_id, participant_kind, participant_id) DO UPDATE
			SET role = EXCLUDED.role, removed_at = NULL`,
			workspaceID, topicID, kind, id, role, delegatedBy)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	}
	if err := upsert("agent", lead.ID, "owner"); err != nil {
		return err
	}
	if err := upsert("user", delegatedBy, "member"); err != nil {
		return err
	}
	if lead.CreatedBy != "" && lead.CreatedBy != delegatedBy {
		role, err := memberRole(ctx, tx, workspaceID, lead.CreatedBy)
		if err != nil {
			return err
		}
		if role != "" {
			if err := upsert("user", lead.CreatedBy, "member"); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *ProjectService) reconcileProjectMembersTx(ctx context.Context, tx pgx.Tx, workspaceID, projectID string,
	members []ProjectMemberInput) error {
	if len(members) > 0 {
		ids := make([]string, len(members))
		for i, m := range members {
			ids[i] = m.AgentID
		}
		validCount, err := sqlkit.QueryScalar[int](ctx, tx, `
			SELECT count(*) FROM agents
			WHERE workspace_id = $1 AND id = ANY($2::uuid[])
			  AND kind = 'standard' AND deleted_at IS NULL AND archived_at IS NULL`,
			workspaceID, ids)
		if err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if validCount != len(ids) {
			return invalid("members", "agent_not_found")
		}
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM project_members WHERE workspace_id = $1 AND project_id = $2`,
		workspaceID, projectID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if len(members) == 0 {
		return nil
	}
	batch := &pgx.Batch{}
	for _, m := range members {
		batch.Queue(`
			INSERT INTO project_members (workspace_id, project_id, agent_id, role)
			VALUES ($1, $2, $3, $4)`,
			workspaceID, projectID, m.AgentID, m.Role)
	}
	if err := sqlkit.ExecBatch(ctx, tx, batch); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

func loadProjectMembers(ctx context.Context, q sqlkit.Querier, workspaceID string, projectIDs []string) (map[string][]ProjectMember, error) {
	if len(projectIDs) == 0 {
		return map[string][]ProjectMember{}, nil
	}
	grouped, err := sqlkit.QueryGrouped(ctx, q, `
		SELECT pm.project_id::text, pm.agent_id::text, coalesce(a.name, ''), coalesce(a.avatar, ''),
		       coalesce(a.description, ''), pm.role, coalesce(a.enabled, false)
		FROM project_members pm
		JOIN agents a ON a.workspace_id = pm.workspace_id AND a.id = pm.agent_id
		  AND a.deleted_at IS NULL AND a.archived_at IS NULL
		WHERE pm.workspace_id = $1 AND pm.project_id = ANY($2::uuid[])
		ORDER BY pm.created_at, a.name`,
		func(sc sqlkit.Scanner) (string, ProjectMember, error) {
			var projectID string
			var m ProjectMember
			err := sc.Scan(&projectID, &m.AgentID, &m.Name, &m.Avatar, &m.Description, &m.Role, &m.Enabled)
			return projectID, m, err
		}, workspaceID, projectIDs)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return grouped, nil
}

func loadProjectTaskCounts(ctx context.Context, q sqlkit.Querier, workspaceID string, projectIDs []string) (map[string]ProjectTaskCounts, error) {
	if len(projectIDs) == 0 {
		return map[string]ProjectTaskCounts{}, nil
	}
	out, err := sqlkit.QueryMap(ctx, q, `
		SELECT pt.project_id::text,
		       count(*)::int,
		       count(*) FILTER (WHERE pt.status = 'backlog')::int,
		       count(*) FILTER (WHERE pt.status = 'todo')::int,
		       count(*) FILTER (WHERE pt.status = 'in_progress')::int,
		       count(*) FILTER (WHERE pt.status = 'in_review')::int,
		       count(*) FILTER (WHERE pt.status = 'blocked')::int,
		       count(*) FILTER (WHERE pt.status = 'done')::int,
		       count(*) FILTER (WHERE pt.status = 'cancelled')::int,
		       count(*) FILTER (WHERE pt.topic_id IS NOT NULL AND EXISTS (
		           SELECT 1 FROM runs r
		           WHERE r.workspace_id = pt.workspace_id AND r.topic_id = pt.topic_id
		             AND r.state IN ('leased', 'running')
		       ))::int
		FROM project_tasks pt
		WHERE pt.workspace_id = $1 AND pt.project_id = ANY($2::uuid[]) AND pt.deleted_at IS NULL
		GROUP BY pt.project_id`,
		func(sc sqlkit.Scanner) (string, ProjectTaskCounts, error) {
			var projectID string
			var c ProjectTaskCounts
			err := sc.Scan(&projectID, &c.Total, &c.Backlog, &c.Todo, &c.InProgress,
				&c.InReview, &c.Blocked, &c.Done, &c.Cancelled, &c.Running)
			return projectID, c, err
		}, workspaceID, projectIDs)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

func encodeRepositories(repos []ProjectRepository) ([]byte, error) {
	if repos == nil {
		repos = []ProjectRepository{}
	}
	return json.Marshal(repos)
}

func decodeRepositories(raw []byte) []ProjectRepository {
	out := sqlkit.UnmarshalJSONOr[[]ProjectRepository](raw, nil)
	if out == nil {
		return []ProjectRepository{}
	}
	return out
}

func (s *ProjectService) emitProjectUpdated(ctx context.Context, workspaceID string, actor Actor, item Project, meta RequestMeta) {
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventProjectUpdated,
		Source:      sourceFor(actor),
		Subject:     v1.Subject{ProjectID: item.ID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID)},
		Payload: mustPayload(v1.ProjectUpdatedPayload{
			ProjectID:    item.ID,
			Status:       item.Status,
			LeadAgentID:  item.LeadAgentID,
			LeadTopicID:  item.LeadTopicID,
			DispatchMode: item.DispatchMode,
			Version:      item.Version,
		}),
	})
}

// emitProjectTopicChanged emits a project.updated event when a project-linked standard topic changes.
// For private topics that stay private without participant changes, scopedTopicID limits delivery
// to topic participants via workspace event visibility checks.
func (s *ProjectService) emitProjectTopicChanged(ctx context.Context, workspaceID string, actor Actor, projectID, scopedTopicID string, meta RequestMeta) {
	if projectID == "" {
		return
	}
	s.emit(ctx, v1.EventEnvelope{
		WorkspaceID: workspaceID,
		Type:        v1.EventProjectUpdated,
		Source:      sourceFor(actor),
		Subject:     v1.Subject{ProjectID: projectID, TopicID: scopedTopicID},
		Causality:   v1.Causality{TraceID: traceOr(meta.TraceID, meta.RequestID)},
		Payload: mustPayload(v1.ProjectUpdatedPayload{
			ProjectID: projectID,
		}),
	})
}
