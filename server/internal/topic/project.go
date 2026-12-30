package topic

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/avatar"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	maxProjectName    = 80
	maxProjectDesc    = 2000
	maxProjectLinks   = 10
	maxProjectLinkLen = 2048
)

// AppDirectory confirms the app exists and the current user may link it.
type AppDirectory interface {
	CanAssociate(ctx context.Context, workspaceID, appID, userID string) (bool, error)
}

// ProjectTopic is a topic summary in the project overview.
type ProjectTopic struct {
	ID         string    `json:"id"`
	Title      string    `json:"title"`
	Visibility string    `json:"visibility"`
	Status     string    `json:"status"`
	CreatedAt  time.Time `json:"created_at"`
}

// Project groups topics, linked apps, repositories, and optional Lead Agent development state.
type Project struct {
	ID               string              `json:"id"`
	Key              string              `json:"key,omitempty"`
	Name             string              `json:"name"`
	Description      string              `json:"description"`
	Status           string              `json:"status"`
	LeadAgentID      string              `json:"lead_agent_id,omitempty"`
	LeadAgentName    string              `json:"lead_agent_name,omitempty"`
	LeadAgentAvatar  string              `json:"lead_agent_avatar,omitempty"`
	LeadTopicID      string              `json:"lead_topic_id,omitempty"`
	LeadDelegatedBy  string              `json:"lead_delegated_by,omitempty"`
	DispatchMode     string              `json:"dispatch_mode"`
	Brief            string              `json:"brief,omitempty"`
	Repositories     []ProjectRepository `json:"repositories"`
	Members          []ProjectMember     `json:"members"`
	MaxParallelTasks int                 `json:"max_parallel_tasks"`
	TaskCounts       *ProjectTaskCounts  `json:"task_counts,omitempty"`
	Links            []string            `json:"links"`
	Apps             []string            `json:"apps"`
	Topics           []ProjectTopic      `json:"topics"`
	Avatar           string              `json:"avatar"`
	CreatedBy        string              `json:"created_by"`
	CreatedAt        time.Time           `json:"created_at"`
	UpdatedAt        time.Time           `json:"updated_at"`
	Version          int                 `json:"version"`
	ArchivedAt       *time.Time          `json:"archived_at,omitempty"`
}

// ProjectWrite is the input for creating or updating a project.
type ProjectWrite struct {
	Name             string                `json:"name"`
	Key              *string               `json:"key,omitempty"`
	Description      string                `json:"description"`
	Status           *string               `json:"status,omitempty"`
	LeadAgentID      *string               `json:"lead_agent_id,omitempty"`
	DispatchMode     *string               `json:"dispatch_mode,omitempty"`
	Brief            *string               `json:"brief,omitempty"`
	Repositories     *[]ProjectRepository  `json:"repositories,omitempty"`
	Members          *[]ProjectMemberInput `json:"members,omitempty"`
	MaxParallelTasks *int                  `json:"max_parallel_tasks,omitempty"`
	Avatar           string                `json:"avatar"`
	Links            []string              `json:"links"`
	Apps             *[]string             `json:"apps,omitempty"`
}

// ProjectService manages projects, lead rooms, project tasks, and project-app links.
type ProjectService struct {
	deps
	topics    *Service
	directory AppDirectory
}

// SetAppDirectory injects the app directory at assembly time.
func (s *ProjectService) SetAppDirectory(directory AppDirectory) { s.directory = directory }

// List returns workspace projects with linked apps, members, task counts, and visible topics in batch queries.
func (s *ProjectService) List(ctx context.Context, workspaceID, viewerID string, archived bool) ([]Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, viewerID); err != nil {
		return nil, err
	}
	archivedFilter := ` AND p.archived_at IS NULL`
	if archived {
		archivedFilter = ` AND p.archived_at IS NOT NULL`
	}
	out, err := sqlkit.QueryAll(ctx, s.pool,
		`SELECT `+projectSelectColumns+projectFromClause+
			` WHERE p.workspace_id = $1 AND p.deleted_at IS NULL`+archivedFilter+` ORDER BY p.created_at DESC`,
		scanProjectRow, workspaceID)
	if err != nil {
		return nil, mapDBErr(err, v1.ErrUnavailable)
	}
	if err := s.hydrateProjects(ctx, workspaceID, viewerID, out); err != nil {
		return nil, err
	}
	return out, nil
}

// Get returns project details including linked apps, members, task counts, and visible topics.
func (s *ProjectService) Get(ctx context.Context, workspaceID, projectID, viewerID string) (Project, error) {
	if err := requireMember(ctx, s.pool, workspaceID, viewerID); err != nil {
		return Project{}, err
	}
	item, err := s.loadProject(ctx, s.pool, workspaceID, projectID)
	if err != nil {
		return Project{}, err
	}
	items := []Project{item}
	if err := s.hydrateProjects(ctx, workspaceID, viewerID, items); err != nil {
		return Project{}, err
	}
	return items[0], nil
}

// Create creates a project as a user actor.
func (s *ProjectService) Create(ctx context.Context, workspaceID, actorUserID string, in ProjectWrite, meta RequestMeta) (Project, error) {
	return s.CreateWithActor(ctx, workspaceID, UserActor(actorUserID), in, meta)
}

// CreateWithActor creates a project, optionally provisions its Lead Room, and links apps/members atomically.
func (s *ProjectService) CreateWithActor(ctx context.Context, workspaceID string, actor Actor, in ProjectWrite, meta RequestMeta) (Project, error) {
	actorUserID := actor.UserID
	if actor.Kind == "user" {
		actorUserID = actor.ID
	}
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Project{}, err
	}
	if err := normalizeProjectWrite(&in); err != nil {
		return Project{}, err
	}
	var desiredApps []string
	if in.Apps != nil {
		desiredApps = normalizeProjectApps(*in.Apps)
		if err := s.authorizeProjectApps(ctx, workspaceID, actorUserID, desiredApps); err != nil {
			return Project{}, err
		}
	}

	key := ""
	if in.Key != nil {
		key = *in.Key
	}
	status := ProjectStatusActive
	if in.Status != nil {
		status = *in.Status
	}
	dispatchMode := ProjectDispatchReview
	if in.DispatchMode != nil {
		if actor.Kind == "agent" && *in.DispatchMode == ProjectDispatchAutonomous {
			return Project{}, v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_cannot_change_dispatch_mode"})
		}
		dispatchMode = *in.DispatchMode
	}
	brief := ""
	if in.Brief != nil {
		brief = *in.Brief
	}
	maxParallel := defaultMaxParallelTask
	if in.MaxParallelTasks != nil {
		maxParallel = *in.MaxParallelTasks
	}
	repos := []ProjectRepository{}
	if in.Repositories != nil {
		repos = *in.Repositories
	}

	projectID, err := withTxValue(ctx, s.deps, func(tx pgx.Tx) (string, error) {
		avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindProject, in.Avatar)
		if err != nil {
			return "", err
		}
		linksJSON, err := encodeLinks(in.Links)
		if err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		reposJSON, err := encodeRepositories(repos)
		if err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}

		var leadRec *leadAgentRecord
		leadID := ""
		delegatedBy := ""
		if in.LeadAgentID != nil && *in.LeadAgentID != "" {
			if actor.Kind == "agent" {
				return "", v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_cannot_set_lead"})
			}
			rec, err := s.validateLeadAgentTx(ctx, tx, workspaceID, *in.LeadAgentID, actorUserID)
			if err != nil {
				return "", err
			}
			leadRec = &rec
			leadID = rec.ID
			delegatedBy = actorUserID
		}

		id, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO projects (
				workspace_id, key, name, description, status, lead_agent_id, lead_delegated_by,
				dispatch_mode, brief, repositories, max_parallel_tasks, avatar, links, created_by
			) VALUES (
				$1, $2, $3, $4, $5, NULLIF($6,'')::uuid, NULLIF($7,'')::uuid,
				$8, $9, $10, $11, $12, $13, $14
			) RETURNING id::text`,
			workspaceID, key, in.Name, in.Description, status, leadID, delegatedBy,
			dispatchMode, brief, reposJSON, maxParallel, avatarValue.String(), linksJSON, actorUserID)
		if sqlkit.IsUniqueViolation(err) {
			return "", mapProjectUniqueConflict(err)
		}
		if err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		if leadRec != nil {
			leadTopicID, err := s.ensureProjectLeadTopicTx(ctx, tx, workspaceID, id, in.Name, "", *leadRec, delegatedBy)
			if err != nil {
				return "", err
			}
			if _, err := tx.Exec(ctx, `
				UPDATE projects SET lead_topic_id = $3 WHERE workspace_id = $1 AND id = $2`,
				workspaceID, id, leadTopicID); err != nil {
				return "", v1.NewAPIError(v1.ErrInternal, nil)
			}
		}
		if in.Members != nil {
			if err := s.reconcileProjectMembersTx(ctx, tx, workspaceID, id, *in.Members); err != nil {
				return "", err
			}
		}
		if err := upsertProjectAppsTx(ctx, tx, workspaceID, id, actorUserID, desiredApps); err != nil {
			return "", err
		}
		if err := rememberLinks(ctx, tx, workspaceID, actorUserID, in.Links); err != nil {
			return "", err
		}
		details := map[string]any{"status": status}
		if len(desiredApps) > 0 {
			details["apps"] = desiredApps
		}
		if leadID != "" {
			details["lead_agent_id"] = leadID
		}
		s.audit(ctx, tx, workspaceID, actor, "project.created", "project", id, details, meta)
		return id, nil
	})
	if err != nil {
		return Project{}, err
	}
	created, err := s.Get(ctx, workspaceID, projectID, actorUserID)
	if err != nil {
		return Project{}, err
	}
	s.emitProjectUpdated(ctx, workspaceID, actor, created, meta)
	return created, nil
}

// Update modifies project properties as a user actor.
func (s *ProjectService) Update(ctx context.Context, workspaceID, projectID, actorUserID string, in ProjectWrite, ifMatch *int, meta RequestMeta) (Project, error) {
	return s.UpdateWithActor(ctx, workspaceID, projectID, UserActor(actorUserID), in, ifMatch, meta)
}

// UpdateWithActor modifies project properties, lead configuration, team roster, and apps atomically.
func (s *ProjectService) UpdateWithActor(ctx context.Context, workspaceID, projectID string, actor Actor, in ProjectWrite, ifMatch *int, meta RequestMeta) (Project, error) {
	actorUserID := actor.UserID
	if actor.Kind == "user" {
		actorUserID = actor.ID
	}
	if err := requireMember(ctx, s.pool, workspaceID, actorUserID); err != nil {
		return Project{}, err
	}
	if err := normalizeProjectWrite(&in); err != nil {
		return Project{}, err
	}
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		manage, archived, err := s.projectAccess(ctx, tx, workspaceID, projectID, actorUserID)
		if err != nil {
			return err
		}
		if !manage {
			return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "not_project_manager"})
		}
		if archived {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "project_archived"})
		}
		var (
			currentVersion                               int
			curKey, curStatus, curLeadID, curLeadTopicID string
			curDelegatedBy, curDispatchMode, curBrief    string
			curMaxParallel                               int
			curLinks, curRepos                           []byte
		)
		if err := tx.QueryRow(ctx, `
			SELECT version, key, status, coalesce(lead_agent_id::text, ''), coalesce(lead_topic_id::text, ''),
			       coalesce(lead_delegated_by::text, ''), dispatch_mode, brief, repositories, max_parallel_tasks, links
			FROM projects WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
			workspaceID, projectID).Scan(
			&currentVersion, &curKey, &curStatus, &curLeadID, &curLeadTopicID,
			&curDelegatedBy, &curDispatchMode, &curBrief, &curRepos, &curMaxParallel, &curLinks,
		); err != nil {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if ifMatch != nil && *ifMatch != currentVersion {
			return v1.NewAPIError(v1.ErrPrecondition, map[string]any{"expected": *ifMatch, "actual": currentVersion})
		}
		if in.Links == nil {
			in.Links = decodeLinks(curLinks)
		}
		linksJSON, err := encodeLinks(in.Links)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		nextKey, nextStatus, nextDispatchMode, nextBrief := curKey, curStatus, curDispatchMode, curBrief
		nextMaxParallel := curMaxParallel
		reposJSON := curRepos
		if in.Key != nil {
			nextKey = *in.Key
		}
		if in.Status != nil {
			nextStatus = *in.Status
		}
		if in.DispatchMode != nil {
			if *in.DispatchMode != curDispatchMode && actor.Kind == "agent" {
				return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_cannot_change_dispatch_mode"})
			}
			nextDispatchMode = *in.DispatchMode
		}
		if in.Brief != nil {
			nextBrief = *in.Brief
		}
		if in.MaxParallelTasks != nil {
			nextMaxParallel = *in.MaxParallelTasks
		}
		if in.Repositories != nil {
			reposJSON, err = encodeRepositories(*in.Repositories)
			if err != nil {
				return v1.NewAPIError(v1.ErrInternal, nil)
			}
		}

		nextLeadID, nextLeadTopicID, nextDelegatedBy := curLeadID, curLeadTopicID, curDelegatedBy
		if in.LeadAgentID != nil {
			if *in.LeadAgentID != curLeadID && actor.Kind == "agent" {
				return v1.NewAPIError(v1.ErrForbidden, map[string]any{"reason": "agent_cannot_change_lead"})
			}
			if *in.LeadAgentID == "" {
				if curLeadTopicID != "" {
					if err := s.retireProjectLeadTopicTx(ctx, tx, workspaceID, curLeadTopicID, actorUserID); err != nil {
						return err
					}
				}
				nextLeadID = ""
				nextLeadTopicID = ""
				nextDelegatedBy = ""
			} else if *in.LeadAgentID != curLeadID || nextLeadTopicID == "" {
				rec, err := s.validateLeadAgentTx(ctx, tx, workspaceID, *in.LeadAgentID, actorUserID)
				if err != nil {
					return err
				}
				nextLeadID = rec.ID
				nextDelegatedBy = actorUserID
				nextLeadTopicID, err = s.ensureProjectLeadTopicTx(ctx, tx, workspaceID, projectID, in.Name, curLeadTopicID, rec, nextDelegatedBy)
				if err != nil {
					return err
				}
			}
		} else if nextLeadTopicID != "" {
			if _, err := tx.Exec(ctx, `
				UPDATE topics SET title = $3, updated_at = now()
				WHERE workspace_id = $1 AND id = $2 AND kind = 'project_lead' AND title <> $3`,
				workspaceID, nextLeadTopicID, in.Name); err != nil {
				return v1.NewAPIError(v1.ErrInternal, nil)
			}
		}

		avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindProject, in.Avatar)
		if err != nil {
			return err
		}
		var addedApps, removedApps []string
		if in.Apps != nil {
			addedApps, removedApps, err = s.diffAndAuthorizeProjectApps(ctx, tx, workspaceID, projectID, actorUserID, *in.Apps)
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `
			UPDATE projects
			SET key = $3, name = $4, description = $5, status = $6,
			    lead_agent_id = NULLIF($7,'')::uuid, lead_topic_id = NULLIF($8,'')::uuid,
			    lead_delegated_by = NULLIF($9,'')::uuid, dispatch_mode = $10,
			    brief = $11, repositories = $12, max_parallel_tasks = $13,
			    avatar = $14, links = $15, version = version + 1, updated_at = now()
			WHERE workspace_id = $1 AND id = $2`,
			workspaceID, projectID, nextKey, in.Name, in.Description, nextStatus,
			nextLeadID, nextLeadTopicID, nextDelegatedBy, nextDispatchMode,
			nextBrief, reposJSON, nextMaxParallel, avatarValue.String(), linksJSON)
		if sqlkit.IsUniqueViolation(err) {
			return mapProjectUniqueConflict(err)
		}
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if in.Members != nil {
			if err := s.reconcileProjectMembersTx(ctx, tx, workspaceID, projectID, *in.Members); err != nil {
				return err
			}
		}
		if err := deleteProjectAppsTx(ctx, tx, workspaceID, projectID, removedApps); err != nil {
			return err
		}
		if err := upsertProjectAppsTx(ctx, tx, workspaceID, projectID, actorUserID, addedApps); err != nil {
			return err
		}
		if err := rememberLinks(ctx, tx, workspaceID, actorUserID, in.Links); err != nil {
			return err
		}
		details := map[string]any{"status": nextStatus}
		if len(addedApps) > 0 || len(removedApps) > 0 {
			details["added_apps"] = addedApps
			details["removed_apps"] = removedApps
		}
		if nextLeadID != curLeadID {
			details["lead_agent_id"] = nextLeadID
		}
		s.audit(ctx, tx, workspaceID, actor, "project.updated", "project", projectID, details, meta)
		return nil
	})
	if err != nil {
		return Project{}, err
	}
	updated, err := s.Get(ctx, workspaceID, projectID, actorUserID)
	if err != nil {
		return Project{}, err
	}
	s.emitProjectUpdated(ctx, workspaceID, actor, updated, meta)
	return updated, nil
}
