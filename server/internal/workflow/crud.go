package workflow

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// List returns workspace recipes, optionally narrowed to one work group. Archived recipes are
// one list of their own: the default list only carries recipes in use.
func (s *Service) List(ctx context.Context, workspaceID, viewerID, groupID string, archived bool) ([]Workflow, error) {
	return s.ListFiltered(ctx, workspaceID, viewerID, groupID, "", archived)
}

// ListFiltered returns workspace recipes narrowed by optional work group and bot agent filters.
func (s *Service) ListFiltered(ctx context.Context, workspaceID, viewerID, groupID, botAgentID string, archived bool) ([]Workflow, error) {
	if err := s.requireMember(ctx, workspaceID, viewerID); err != nil {
		return nil, err
	}
	w := sqlkit.NewWhere(workspaceID)
	if groupID != "" {
		if _, err := uuid.Parse(groupID); err != nil {
			return nil, invalid("work_group_id", "invalid_uuid")
		}
		w.AndEq("w.work_group_id", groupID)
	}
	if botAgentID != "" {
		if _, err := uuid.Parse(botAgentID); err != nil {
			return nil, invalid("bot_agent_id", "invalid_uuid")
		}
		w.AndEq("w.bot_agent_id", botAgentID)
	}
	if archived {
		w.And("w.archived_at IS NOT NULL")
	} else {
		w.And("w.archived_at IS NULL")
	}
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+workflowSummaryColumns+workflowSummaryFrom+`
		WHERE w.workspace_id = $1 AND w.deleted_at IS NULL AND `+w.Conds()+`
		ORDER BY w.created_at DESC`, scanWorkflowWithStatus, w.Args()...)
	if err != nil {
		return nil, unavailable()
	}
	return items, nil
}

// Get returns one recipe visible to the workspace member.
func (s *Service) Get(ctx context.Context, workspaceID, workflowID, viewerID string) (Workflow, error) {
	if err := s.requireMember(ctx, workspaceID, viewerID); err != nil {
		return Workflow{}, err
	}
	if _, err := uuid.Parse(workflowID); err != nil {
		return Workflow{}, notFound()
	}
	item, err := sqlkit.QueryOne(ctx, s.pool, `
		SELECT `+workflowSummaryColumns+workflowSummaryFrom+`
		WHERE w.workspace_id = $1 AND w.id = $2 AND w.deleted_at IS NULL`,
		scanWorkflowWithStatus, workspaceID, workflowID)
	if sqlkit.IsNotFound(err) {
		return Workflow{}, notFound()
	}
	if err != nil {
		return Workflow{}, unavailable()
	}
	return item, nil
}

// Create stores a recipe and computes its first scheduled occurrence.
func (s *Service) Create(ctx context.Context, workspaceID, userID string, in Write) (Workflow, error) {
	if err := s.requireMember(ctx, workspaceID, userID); err != nil {
		return Workflow{}, err
	}
	if err := s.validateGroupAccess(ctx, workspaceID, userID, &in); err != nil {
		return Workflow{}, err
	}
	prepared, err := s.prepareWritePayload(ctx, workspaceID, userID, &in)
	if err != nil {
		return Workflow{}, err
	}
	id, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		INSERT INTO workflows (
			workspace_id, work_group_id, bot_agent_id, target_topic_id, silent_on_no_reply, slot_id,
			name, description, icon, color, enabled, hide_topic, trigger, steps,
			next_run_at, created_by
		) VALUES (
			$1, NULLIF($2,'')::uuid, NULLIF($3,'')::uuid, NULLIF($4,'')::uuid, $5, $6,
			$7, $8, $9, $10, $11, $12, $13, $14, $15, $16
		)
		RETURNING id::text`,
		workspaceID, in.WorkGroupID, in.BotAgentID, in.TargetTopicID, prepared.silentOnNoReply, in.SlotID,
		in.Name, in.Description, in.Icon, in.Color, in.Enabled, in.HideTopic,
		prepared.triggerRaw, prepared.stepsRaw, prepared.nextRunAt, userID)
	if sqlkit.IsUniqueViolation(err) {
		return Workflow{}, conflict("workflow_name_exists")
	}
	if err != nil {
		return Workflow{}, unavailable()
	}
	return s.Get(ctx, workspaceID, id, userID)
}

// Update fully replaces a recipe, its schedule and its steps.
func (s *Service) Update(ctx context.Context, workspaceID, workflowID, userID string, in Write, ifMatch *int) (Workflow, error) {
	if err := s.requireMember(ctx, workspaceID, userID); err != nil {
		return Workflow{}, err
	}
	manage, err := s.canManage(ctx, workspaceID, workflowID, userID)
	if err != nil {
		return Workflow{}, err
	}
	if !manage {
		return Workflow{}, forbidden("not_workflow_manager")
	}
	if err := s.validateGroupAccess(ctx, workspaceID, userID, &in); err != nil {
		return Workflow{}, err
	}
	err = sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		current, err := sqlkit.QueryScalar[int](ctx, tx, `SELECT version FROM workflows
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL FOR UPDATE`,
			workspaceID, workflowID)
		if err != nil {
			return notFound()
		}
		if ifMatch != nil && *ifMatch != current {
			return v1.NewAPIError(v1.ErrPrecondition, map[string]any{"expected": *ifMatch, "actual": current})
		}
		prepared, err := s.prepareWritePayload(ctx, workspaceID, userID, &in)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			UPDATE workflows SET
				work_group_id = NULLIF($3,'')::uuid,
				bot_agent_id = NULLIF($4,'')::uuid,
				target_topic_id = NULLIF($5,'')::uuid,
				silent_on_no_reply = $6,
				slot_id = $7,
				name = $8, description = $9, icon = $10,
				color = $11, enabled = $12, hide_topic = $13, trigger = $14, steps = $15, next_run_at = $16,
				version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, workflowID, in.WorkGroupID, in.BotAgentID, in.TargetTopicID, prepared.silentOnNoReply, in.SlotID,
			in.Name, in.Description, in.Icon,
			in.Color, in.Enabled, in.HideTopic, prepared.triggerRaw, prepared.stepsRaw, prepared.nextRunAt)
		if sqlkit.IsUniqueViolation(err) {
			return conflict("workflow_name_exists")
		}
		return err
	})
	if err != nil {
		return Workflow{}, mapUnavailable(err)
	}
	return s.Get(ctx, workspaceID, workflowID, userID)
}

// Delete soft-deletes a recipe and cancels its queued or running executions.
func (s *Service) Delete(ctx context.Context, workspaceID, workflowID, userID string) error {
	if err := s.requireMember(ctx, workspaceID, userID); err != nil {
		return err
	}
	manage, err := s.canManage(ctx, workspaceID, workflowID, userID)
	if err != nil {
		return err
	}
	if !manage {
		return forbidden("not_workflow_manager")
	}
	err = sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE workflows
			SET deleted_at = now(), enabled = false, next_run_at = NULL, version = version + 1
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`, workspaceID, workflowID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE workflow_runs
			SET status = 'cancelled', finished_at = now(), lease_owner = '', lease_expires_at = NULL
			WHERE workspace_id = $1 AND workflow_id = $2 AND status IN ('queued', 'running')`,
			workspaceID, workflowID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE workflow_run_steps g
			SET status = CASE WHEN g.status = 'running' THEN 'skipped' ELSE g.status END,
			    output = CASE WHEN g.status = 'running' THEN '' ELSE g.output END,
			    finished_at = r.finished_at
			FROM workflow_runs r WHERE g.run_id = r.id AND r.workspace_id = $1 AND r.workflow_id = $2
			  AND r.status = 'cancelled' AND g.finished_at IS NULL AND g.kind = 'human_gate'`, workspaceID, workflowID); err != nil {
			return err
		}
		// Cancel queued work so deleted automations do not start later when capacity frees up.
		_, err := s.topics.CancelWorkflowWorkTx(ctx, tx, workspaceID, workflowID)
		return err
	})
	return mapUnavailable(err)
}

// SetArchived archives a recipe or restores it. Archiving stops the schedule and cancels work the
// recipe already queued but never started; restoring keeps the recipe disabled until re-enabled.
func (s *Service) SetArchived(ctx context.Context, workspaceID, workflowID, userID string, archived bool) (Workflow, error) {
	if err := s.requireMember(ctx, workspaceID, userID); err != nil {
		return Workflow{}, err
	}
	manage, err := s.canManage(ctx, workspaceID, workflowID, userID)
	if err != nil {
		return Workflow{}, err
	}
	if !manage {
		return Workflow{}, forbidden("not_workflow_manager")
	}
	err = sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var archivedAt any
		if archived {
			archivedAt = s.now()
		}
		tag, err := tx.Exec(ctx, `
			UPDATE workflows
			SET archived_at = CASE WHEN $3::boolean THEN COALESCE(archived_at, $4::timestamptz) ELSE NULL END,
			    enabled = CASE WHEN $3::boolean THEN false ELSE enabled END,
			    next_run_at = CASE WHEN $3::boolean THEN NULL ELSE next_run_at END,
			    version = version + 1,
			    updated_at = now()
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
			workspaceID, workflowID, archived, archivedAt)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return notFound()
		}
		if archived {
			_, err = s.topics.CancelWorkflowWorkTx(ctx, tx, workspaceID, workflowID)
			return err
		}
		return nil
	})
	if err != nil {
		return Workflow{}, mapUnavailable(err)
	}
	return s.Get(ctx, workspaceID, workflowID, userID)
}

type preparedWrite struct {
	silentOnNoReply bool
	nextRunAt       *time.Time
	triggerRaw      []byte
	stepsRaw        []byte
}

func (s *Service) validateGroupAccess(ctx context.Context, workspaceID, userID string, in *Write) error {
	in.WorkGroupID = strings.TrimSpace(in.WorkGroupID)
	if in.WorkGroupID != "" {
		if _, err := uuid.Parse(in.WorkGroupID); err != nil {
			return invalid("work_group_id", "invalid_uuid")
		}
		if err := s.canManageGroup(ctx, workspaceID, in.WorkGroupID, userID); err != nil {
			return err
		}
	}
	if in.Trigger.Kind == TriggerEvent && in.WorkGroupID == "" {
		return invalid("work_group_id", "event_requires_group")
	}
	return nil
}

func (s *Service) prepareWritePayload(ctx context.Context, workspaceID, userID string, in *Write) (preparedWrite, error) {
	silentOnNoReply, err := s.validateBotAndTarget(ctx, workspaceID, userID, in)
	if err != nil {
		return preparedWrite{}, err
	}
	fillBotStepAgents(in.Steps, in.BotAgentID)
	next, err := normalizeWrite(in, s.now(), in.WorkGroupID != "")
	if err != nil {
		return preparedWrite{}, err
	}
	if err := s.validateAgents(ctx, workspaceID, userID, in.Steps); err != nil {
		return preparedWrite{}, err
	}
	if in.WorkGroupID != "" {
		if err := s.validateGroupTargets(ctx, workspaceID, in.WorkGroupID, in.Steps); err != nil {
			return preparedWrite{}, err
		}
	}
	triggerRaw, _ := json.Marshal(in.Trigger)
	stepsRaw, _ := json.Marshal(in.Steps)
	return preparedWrite{
		silentOnNoReply: silentOnNoReply,
		nextRunAt:       next,
		triggerRaw:      triggerRaw,
		stepsRaw:        stepsRaw,
	}, nil
}
