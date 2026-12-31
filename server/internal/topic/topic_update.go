package topic

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/modelcfg"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Update modifies a topic's metadata, visibility, participants, project, and custom fields.
func (s *Service) Update(ctx context.Context, workspaceID, topicID string, actor Actor, in UpdateInput, meta RequestMeta) (Topic, error) {
	actorUserID, err := s.authorizeActor(ctx, s.pool, workspaceID, actor, v1.PermTopicManage)
	if err != nil {
		return Topic{}, err
	}
	if err := normalizeUpdateInput(&in); err != nil {
		return Topic{}, err
	}

	var directModelCfg modelcfg.DirectModelConfig
	if in.DirectModel != nil {
		directModelCfg, err = s.prepareDirectModelUpdate(ctx, workspaceID, topicID, actor, actorUserID, in)
		if err != nil {
			return Topic{}, err
		}
	}

	type txOut struct {
		statusChanged  bool
		updatedVersion int
		notifyProjects []string
		scopedTopicID  string
	}
	committed, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (txOut, error) {
		item, err := s.loadTopic(ctx, tx, workspaceID, topicID, true)
		if err != nil {
			return txOut{}, err
		}
		if err := s.authorizeActorVisible(ctx, tx, item, actor, actorUserID); err != nil {
			return txOut{}, err
		}
		manage, err := s.canManage(ctx, tx, item, actor)
		if err != nil {
			return txOut{}, err
		}
		if !manage {
			return txOut{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_participant"})
		}
		if in.IfMatch != nil && *in.IfMatch != item.Version {
			return txOut{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"expected": *in.IfMatch, "actual": item.Version,
			})
		}

		effectiveVisibility := item.Visibility
		if in.Visibility != nil {
			effectiveVisibility = *in.Visibility
		}
		directModelAgentID := item.DirectModelAgentID
		directModelPresetID := item.DirectModelPresetID
		directModelAttached := false
		var resolvedDirectModel *modelcfg.ResolvedDirectModel
		if in.DirectModel != nil {
			if item.GroupID != "" {
				return txOut{}, invalid("direct_model", "conflicts_with_group")
			}
			resolved, err := s.resolveDirectModelUpdate(ctx, tx, workspaceID, item, directModelCfg, *in.DirectModel)
			if err != nil {
				return txOut{}, err
			}
			resolvedDirectModel = &resolved
			if directModelAgentID != "" {
				if _, err := s.directModels.UpdateDirectModelTx(ctx, tx, workspaceID, actorUserID,
					directModelAgentID, effectiveVisibility, resolved); err != nil {
					return txOut{}, err
				}
				directModelPresetID = resolved.PresetID
			} else {
				dmInfo, err := s.directModels.CreateDirectModelTx(ctx, tx, workspaceID, actorUserID,
					effectiveVisibility, resolved)
				if err != nil {
					return txOut{}, err
				}
				directModelAgentID = dmInfo.AgentID
				directModelPresetID = resolved.PresetID
				directModelAttached = true
			}
		} else if in.Visibility != nil && *in.Visibility != item.Visibility && directModelAgentID != "" && s.directModels != nil {
			if err := s.directModels.SyncDirectModelVisibilityTx(ctx, tx, workspaceID, directModelAgentID, effectiveVisibility); err != nil {
				return txOut{}, err
			}
		}

		owner := ParticipantInput{Kind: item.OwnerKind, ID: item.OwnerID}
		if in.Owner != nil {
			owner = *in.Owner
		}
		desired, err := s.resolveUpdatedParticipants(ctx, tx, workspaceID, topicID, actorUserID, owner, in, directModelAgentID, directModelAttached)
		if err != nil {
			return txOut{}, err
		}
		if in.Participants != nil && directModelAgentID != "" && !directModelAttached {
			kept := false
			for _, p := range desired {
				if p.Kind == "agent" && p.ID == directModelAgentID {
					kept = true
					break
				}
			}
			if !kept {
				directModelAgentID = ""
				directModelPresetID = ""
			}
		}

		visibilityChanged := false
		if in.Visibility != nil && *in.Visibility != item.Visibility {
			if err := s.updateVisibilityTree(ctx, tx, workspaceID, topicID, *in.Visibility); err != nil {
				return txOut{}, err
			}
			visibilityChanged = true
		}

		upd := sqlkit.NewUpdate("topics")
		if directModelAgentID != item.DirectModelAgentID {
			upd.SetExpr("direct_model_agent_id = NULLIF(?, '')::uuid", directModelAgentID)
		}
		if directModelPresetID != item.DirectModelPresetID {
			upd.Set("direct_model_preset_id", directModelPresetID)
		}
		if in.ProjectID != nil && *in.ProjectID != item.ProjectID {
			if err := s.authorizeProjectChange(ctx, tx, workspaceID, actor, actorUserID, item.ProjectID, *in.ProjectID); err != nil {
				return txOut{}, err
			}
			upd.SetExpr("project_id = NULLIF(?, '')::uuid", *in.ProjectID)
		}
		if len(desired) > 0 {
			if err := s.applyParticipants(ctx, tx, item, actorUserID, desired, owner); err != nil {
				return txOut{}, err
			}
		}
		if in.Title != nil {
			upd.Set("title", *in.Title)
		}
		statusChanged := false
		if in.Status != nil {
			upd.Set("status", *in.Status)
			statusChanged = *in.Status != item.Status
		}
		if in.Mode != nil {
			upd.Set("mode", *in.Mode)
		}
		if in.Owner != nil {
			upd.Set("owner_kind", owner.Kind).Set("owner_id", owner.ID)
		}
		if in.Pinned != nil {
			if *in.Pinned {
				upd.SetExpr("pinned_at = COALESCE(pinned_at, ?::timestamptz)", s.now())
			} else {
				upd.SetExpr("pinned_at = NULL")
			}
		}
		if in.Archived != nil {
			if *in.Archived {
				upd.SetExpr("archived_at = ?::timestamptz", s.now())
			} else {
				upd.SetExpr("archived_at = NULL")
			}
		}
		if len(in.Fields) > 0 {
			if err := s.fields.SetValues(ctx, tx, workspaceID, fieldKind(item), topicID, actorUserID, in.Fields); err != nil {
				return txOut{}, err
			}
		}
		upd.SetExpr("version = version + 1").SetExpr("updated_at = now()").
			WhereEq("workspace_id", workspaceID).WhereEq("id", topicID)
		query, args := upd.Build()
		if _, err := tx.Exec(ctx, query, args...); err != nil {
			return txOut{}, v1.NewAPIError(v1.ErrInternal, nil)
		}

		details := map[string]any{}
		if in.Status != nil {
			details["status"] = *in.Status
		}
		if in.Mode != nil {
			details["mode"] = *in.Mode
		}
		if visibilityChanged {
			details["visibility"] = *in.Visibility
		}
		if in.Owner != nil {
			details["owner_kind"] = owner.Kind
			details["owner_id"] = owner.ID
		}
		if in.Participants != nil {
			details["participants"] = len(desired)
		}
		if in.Pinned != nil {
			details["pinned"] = *in.Pinned
		}
		if in.Archived != nil {
			details["archived"] = *in.Archived
		}
		if resolvedDirectModel != nil {
			details["direct_model_updated"] = true
			details["direct_model_tool"] = resolvedDirectModel.Tool
			details["direct_model_model"] = resolvedDirectModel.Model
		}
		s.audit(ctx, tx, workspaceID, actor, "topic.updated", "topic", topicID, details, meta)
		var notifyProjects []string
		scopedTopicID := ""
		if item.Kind == KindStandard && !item.Hidden {
			projectChanged := in.ProjectID != nil && *in.ProjectID != item.ProjectID
			titleChanged := in.Title != nil && *in.Title != item.Title
			participantsChanged := in.Participants != nil || in.Owner != nil
			if projectChanged {
				if item.ProjectID != "" {
					notifyProjects = append(notifyProjects, item.ProjectID)
				}
				if *in.ProjectID != "" {
					notifyProjects = append(notifyProjects, *in.ProjectID)
				}
			} else if item.ProjectID != "" && (titleChanged || statusChanged || visibilityChanged || (effectiveVisibility == "private" && participantsChanged)) {
				notifyProjects = append(notifyProjects, item.ProjectID)
			}
			if len(notifyProjects) > 0 && item.Visibility == "private" && effectiveVisibility == "private" && !participantsChanged {
				scopedTopicID = topicID
			}
		}
		return txOut{
			statusChanged:  statusChanged,
			updatedVersion: item.Version + 1,
			notifyProjects: notifyProjects,
			scopedTopicID:  scopedTopicID,
		}, nil
	})
	if err != nil {
		return Topic{}, err
	}
	if committed.statusChanged {
		if err := s.NotifySubtopicStatus(ctx, workspaceID, topicID, *in.Status, committed.updatedVersion); err != nil {
			s.log.Error("subtopic_status_notice_failed", "error", err, "workspace_id", workspaceID, "topic_id", topicID)
		}
	}
	s.emitSilenceIfNeeded(ctx, workspaceID, topicID)
	if s.projects != nil {
		for _, projectID := range committed.notifyProjects {
			s.projects.emitProjectTopicChanged(ctx, workspaceID, actor, projectID, committed.scopedTopicID, meta)
		}
	}
	return s.Get(ctx, workspaceID, topicID, actorUserID)
}

func (s *Service) resolveUpdatedParticipants(ctx context.Context, tx pgx.Tx, workspaceID, topicID, actorUserID string,
	owner ParticipantInput, in UpdateInput, allowedDirectModelID string, directModelAttached bool) ([]ParticipantInput, error) {
	if in.Participants != nil {
		inputs := append([]ParticipantInput{}, *in.Participants...)
		if directModelAttached && allowedDirectModelID != "" {
			inputs = append(inputs, ParticipantInput{Kind: "agent", ID: allowedDirectModelID})
		}
		return s.normalizeParticipants(ctx, tx, workspaceID, actorUserID, owner, inputs, true, allowedDirectModelID)
	}
	if in.Owner == nil && !directModelAttached {
		return nil, nil
	}
	var extra []ParticipantInput
	if directModelAttached && allowedDirectModelID != "" {
		extra = []ParticipantInput{{Kind: "agent", ID: allowedDirectModelID}}
	}
	normalized, err := s.normalizeParticipants(ctx, tx, workspaceID, actorUserID, owner, extra, false, allowedDirectModelID)
	if err != nil {
		return nil, err
	}
	current, err := s.participants(ctx, tx, workspaceID, topicID)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(current)+len(normalized))
	desired := make([]ParticipantInput, 0, len(current)+len(normalized))
	for _, p := range current {
		seen[p.Kind+":"+p.ID] = true
		desired = append(desired, ParticipantInput{Kind: p.Kind, ID: p.ID})
	}
	for _, p := range normalized {
		if !seen[p.Kind+":"+p.ID] {
			seen[p.Kind+":"+p.ID] = true
			desired = append(desired, p)
		}
	}
	return desired, nil
}

func (s *Service) authorizeProjectChange(ctx context.Context, tx pgx.Tx, workspaceID string, actor Actor,
	actorUserID, currentProjectID, newProjectID string) error {
	if _, err := s.authorizeActor(ctx, tx, workspaceID, actor, v1.PermProjectManage); err != nil {
		return err
	}
	if newProjectID != "" {
		if err := s.requireManageableProject(ctx, tx, workspaceID, newProjectID, actorUserID, false); err != nil {
			return err
		}
	}
	if currentProjectID != "" {
		if err := s.requireManageableProject(ctx, tx, workspaceID, currentProjectID, actorUserID, true); err != nil {
			var apiErr v1.APIError
			if !(errors.As(err, &apiErr) && apiErr.Code == v1.ErrInvalidArgument) {
				return err
			}
		}
	}
	return nil
}

// updateVisibilityTree updates visibility for the entire topic subtree in one transaction.
func (s *Service) updateVisibilityTree(ctx context.Context, tx pgx.Tx, workspaceID, topicID, visibility string) error {
	affected, err := sqlkit.QueryScalar[int](ctx, tx, `
		WITH RECURSIVE tree AS (
			SELECT id FROM topics
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
			UNION ALL
			SELECT child.id FROM topics child
			JOIN tree ON child.parent_topic_id = tree.id
			WHERE child.workspace_id = $1 AND child.deleted_at IS NULL
		), updated AS (
			UPDATE topics SET visibility = $3,
			       version = version + CASE WHEN id = $2 THEN 0 ELSE 1 END,
			       updated_at = now()
			WHERE workspace_id = $1 AND id IN (SELECT id FROM tree)
			RETURNING id
		)
		SELECT count(*) FROM updated`, workspaceID, topicID, visibility)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if affected == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return nil
}

// requireManageableProject verifies that projectID exists, is active when allowArchived is false,
// and can be managed by actorUserID.
func (s *Service) requireManageableProject(ctx context.Context, q sqlkit.Querier, workspaceID, projectID, actorUserID string, allowArchived bool) error {
	if _, err := uuid.Parse(projectID); err != nil {
		return invalid("project_id", "invalid_uuid")
	}
	var createdBy, role string
	var archived bool
	err := q.QueryRow(ctx, `
		SELECT p.created_by::text, (p.archived_at IS NOT NULL), m.role
		FROM projects p
		JOIN workspace_members m ON m.workspace_id = p.workspace_id AND m.user_id = $3 AND m.removed_at IS NULL
		WHERE p.workspace_id = $1 AND p.id = $2 AND p.deleted_at IS NULL`,
		workspaceID, projectID, actorUserID).Scan(&createdBy, &archived, &role)
	if sqlkit.IsNotFound(err) {
		return invalid("project_id", "project_not_found")
	}
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if !allowArchived && archived {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived", "project_id": projectID})
	}
	if createdBy != actorUserID && role != "admin" && role != "superadmin" {
		return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager", "project_id": projectID})
	}
	return nil
}

// CanViewTopic reports whether userID can currently view the topic.
func (s *Service) CanViewTopic(ctx context.Context, workspaceID, topicID, userID string) (bool, error) {
	if userID == "" {
		return false, nil
	}
	item, err := s.loadTopic(ctx, s.pool, workspaceID, topicID, false)
	if err != nil {
		var apiErr v1.APIError
		if errors.As(err, &apiErr) && apiErr.Code == v1.ErrNotFound {
			return false, nil
		}
		return false, err
	}
	role, err := memberRole(ctx, s.pool, workspaceID, userID)
	if err != nil || role == "" {
		return false, err
	}
	if item.Visibility == "public" {
		return true, nil
	}
	return isParticipant(ctx, s.pool, workspaceID, topicID, "user", userID)
}

// CanAccessFile reports whether userID can download fileID subject to topic visibility.
func (s *Service) CanAccessFile(ctx context.Context, workspaceID, fileID, userID string) (bool, error) {
	role, err := memberRole(ctx, s.pool, workspaceID, userID)
	if err != nil || role == "" {
		return false, err
	}
	var total, visible int
	err = s.pool.QueryRow(ctx, `
		SELECT count(*), count(*) FILTER (WHERE
			t.visibility = 'public' OR EXISTS (
				SELECT 1 FROM topic_participants p
				WHERE p.workspace_id = t.workspace_id AND p.topic_id = t.id
				  AND p.participant_kind = 'user' AND p.participant_id = $3 AND p.removed_at IS NULL))
		FROM topic_message_attachments a
		JOIN topic_messages m ON m.id = a.message_id AND m.workspace_id = a.workspace_id
		JOIN topics t ON t.id = m.topic_id AND t.workspace_id = m.workspace_id AND t.deleted_at IS NULL
		WHERE a.workspace_id = $1 AND a.file_id = $2 AND a.status = 'attached'`,
		workspaceID, fileID, userID).Scan(&total, &visible)
	if err != nil {
		return false, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return total == 0 || visible > 0, nil
}

// RunTopicResolver resolves run-to-topic ownership from persistent run records.
type RunTopicResolver interface {
	TopicForRun(ctx context.Context, workspaceID, runID string) (topicID string, ok bool, err error)
}

// RunVisibility adapts topic visibility to single-run privilege checks.
type RunVisibility struct {
	service *Service
	runs    RunTopicResolver
}

// NewRunVisibility builds the run visibility adapter.
func (s *Service) NewRunVisibility(runs RunTopicResolver) *RunVisibility {
	return &RunVisibility{service: s, runs: runs}
}

// Visible reports whether userID may view runID based on its owning topic.
func (v *RunVisibility) Visible(ctx context.Context, workspaceID, runID, userID string) (bool, error) {
	if v == nil || v.service == nil || v.runs == nil {
		return false, nil
	}
	topicID, ok, err := v.runs.TopicForRun(ctx, workspaceID, runID)
	if err != nil || !ok || topicID == "" {
		return false, err
	}
	return v.service.CanViewTopic(ctx, workspaceID, topicID, userID)
}
