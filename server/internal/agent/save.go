package agent

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/avatar"
	"github.com/podgents/podgents/server/internal/naming"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Create creates an agent and writes config version 1.
func (s *Service) Create(ctx context.Context, workspaceID, actorID string, in Write, meta RequestMeta) (Agent, error) {
	return s.save(ctx, workspaceID, actorID, "", in, nil, meta)
}

// Update fully replaces the agent config and produces a new version.
func (s *Service) Update(ctx context.Context, workspaceID, actorID, agentID string, in Write, ifMatch *int, meta RequestMeta) (Agent, error) {
	return s.save(ctx, workspaceID, actorID, agentID, in, ifMatch, meta)
}

// SetArchived archives an agent or restores it, assigning a unique name on restore if needed.
func (s *Service) SetArchived(ctx context.Context, workspaceID, actorID, agentID string, archived bool, meta RequestMeta) (Agent, error) {
	if _, err := uuid.Parse(agentID); err != nil {
		return Agent{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var name string
		var storedArchivedAt *time.Time
		err := tx.QueryRow(ctx, `
			SELECT name, archived_at FROM agents
			WHERE workspace_id = $1 AND id = $2 AND kind = 'standard' AND deleted_at IS NULL
			FOR UPDATE`, workspaceID, agentID).Scan(&name, &storedArchivedAt)
		if err != nil {
			if sqlkit.IsNotFound(err) {
				return v1.NewAPIError(v1.ErrNotFound, nil)
			}
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}

		restoredName := name
		if !archived && storedArchivedAt != nil {
			taken, err := s.liveNameTaken(ctx, tx, workspaceID, agentID)
			if err != nil {
				return err
			}
			if taken(name) {
				candidate, ok := naming.Copy(name, 80, taken)
				if !ok {
					return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_name_exists"})
				}
				restoredName = candidate
			}
		}

		var archivedAt any
		if archived {
			archivedAt = s.now()
		}
		tag, err := tx.Exec(ctx, `
			UPDATE agents
			SET name = $5,
			    archived_at = CASE WHEN $3::boolean THEN COALESCE(archived_at, $4::timestamptz) ELSE NULL END,
			    updated_at = now()
			WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
			workspaceID, agentID, archived, archivedAt, restoredName)
		if err != nil {
			if sqlkit.IsUniqueViolation(err) {
				return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_name_exists"})
			}
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if tag.RowsAffected() == 0 {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		action := "agent.archive"
		if !archived {
			action = "agent.unarchive"
		}
		details := map[string]any{"archived": archived}
		if restoredName != name {
			details["renamed_to"] = restoredName
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: action, TargetKind: "agent", TargetID: agentID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: details,
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	if err != nil {
		return Agent{}, err
	}
	return s.Get(ctx, workspaceID, agentID, actorID, true)
}

// saveIntent records why a save happened so historical restores emit distinct audit metadata.
type saveIntent struct {
	restoreFrom *int
}

func (s *Service) save(ctx context.Context, workspaceID, actorID, agentID string, in Write, ifMatch *int, meta RequestMeta) (Agent, error) {
	return s.saveWith(ctx, workspaceID, actorID, agentID, in, ifMatch, meta, saveIntent{})
}

func (s *Service) saveWith(ctx context.Context, workspaceID, actorID, agentID string, in Write, ifMatch *int,
	meta RequestMeta, intent saveIntent) (Agent, error) {
	// Provision the platform host before opening the transaction so validation can resolve it.
	if err := s.provisionOfficialForWorkspace(ctx, workspaceID, in); err != nil {
		return Agent{}, err
	}

	var savedID string
	var voided []operationRef
	err := s.withTx(ctx, func(tx pgx.Tx) error {
		isCreate := agentID == ""
		var row agentRow
		var previous *storedConfig
		if !isCreate {
			err := tx.QueryRow(ctx, `
				SELECT id, workspace_id, name, description, visibility, machine_id::text, tool, enabled, avatar,
				       config_version, created_by, created_at, updated_at
				FROM agents
				WHERE workspace_id = $1 AND id = $2 AND kind = 'standard' AND deleted_at IS NULL
				FOR UPDATE`, workspaceID, agentID,
			).Scan(&row.ID, &row.WorkspaceID, &row.Name, &row.Description, &row.Visibility, &row.MachineID, &row.Tool,
				&row.Enabled, &row.Avatar, &row.ConfigVersion, &row.CreatedBy, &row.CreatedAt, &row.UpdatedAt)
			if err != nil {
				if sqlkit.IsNotFound(err) {
					return v1.NewAPIError(v1.ErrNotFound, nil)
				}
				return v1.NewAPIError(v1.ErrUnavailable, nil)
			}
			if ifMatch != nil && *ifMatch != row.ConfigVersion {
				return v1.NewAPIError(v1.ErrPrecondition, map[string]any{
					"expected": row.ConfigVersion, "actual": *ifMatch,
				})
			}
			cfg, err := loadConfigTx(ctx, tx, row.ID, row.ConfigVersion)
			if err != nil {
				return err
			}
			previous = &cfg
		} else if ifMatch != nil {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "If-Match"})
		}

		ownerID := actorID
		if !isCreate {
			ownerID = row.CreatedBy
		}
		cfg, err := s.validateConfig(ctx, tx, workspaceID, actorID, ownerID, agentID, in, previous)
		if err != nil {
			return err
		}
		avatarValue, err := avatar.Resolve(ctx, tx, workspaceID, avatar.KindAgent, in.Avatar)
		if err != nil {
			return err
		}
		avatarRaw := avatarValue.String()
		description, err := normalizeDescription(in.Description)
		if err != nil {
			return err
		}
		skillsJSON, _ := json.Marshal(cfg.Skills)
		runtimeSkillsJSON, _ := json.Marshal(cfg.RuntimeSkills)
		mcpJSON, _ := json.Marshal(cfg.McpServers)
		variablesJSON, _ := json.Marshal(cfg.Variables)
		launchArgsJSON, _ := json.Marshal(cfg.LaunchArgs)
		runtimePoolJSON, _ := json.Marshal(cfg.RuntimePool)

		var machineID any
		if cfg.MachineID != nil {
			machineID = *cfg.MachineID
		}
		currentID := agentID
		if isCreate {
			err := tx.QueryRow(ctx, `
				INSERT INTO agents (workspace_id, name, description, visibility, runtime_kind, machine_id, tool, enabled, avatar, runtime_pool, config_version, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, 1, $11) RETURNING id`,
				workspaceID, cfg.Name, description, cfg.Visibility, cfg.RuntimeKind, machineID, cfg.Tool, cfg.Enabled, avatarRaw, runtimePoolJSON, actorID,
			).Scan(&currentID)
			if err != nil {
				if sqlkit.IsUniqueViolation(err) {
					return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_name_exists"})
				}
				return v1.NewAPIError(v1.ErrInternal, nil)
			}
			cfg.Version = 1
		} else {
			cfg.Version = row.ConfigVersion + 1
			_, err := tx.Exec(ctx, `
				UPDATE agents SET name = $2, description = $3, visibility = $4, runtime_kind = $5, machine_id = $6, tool = $7,
				       enabled = $8, avatar = $9, runtime_pool = $10, config_version = $11, updated_at = now()
				WHERE id = $1`, currentID, cfg.Name, description, cfg.Visibility, cfg.RuntimeKind, machineID, cfg.Tool, cfg.Enabled,
				avatarRaw, runtimePoolJSON, cfg.Version)
			if err != nil {
				if sqlkit.IsUniqueViolation(err) {
					return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "agent_name_exists"})
				}
				return v1.NewAPIError(v1.ErrInternal, nil)
			}
			if cfg.Visibility != row.Visibility {
				if err := syncBotHomeVisibility(ctx, tx, workspaceID, currentID, cfg.Visibility, row.CreatedBy, actorID); err != nil {
					return err
				}
			}
			if err := s.clearReplacedSecrets(ctx, tx, workspaceID, previous, cfg.Variables); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, `
			INSERT INTO agent_config_versions (
				workspace_id, agent_id, version, name, runtime_kind, visibility, machine_id, tool, model,
				thinking_level, fast_mode, launch_args, runtime_pool, role_prompt, work_dir, enabled,
				skills, runtime_skills, mcp_servers, variables, created_by,
				restored_from_version
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20,$21,$22)`,
			workspaceID, currentID, cfg.Version, cfg.Name, cfg.RuntimeKind, cfg.Visibility, machineID, cfg.Tool, cfg.Model,
			cfg.ThinkingLevel, cfg.FastMode, launchArgsJSON, runtimePoolJSON, cfg.RolePrompt, cfg.WorkDir, cfg.Enabled,
			skillsJSON, runtimeSkillsJSON, mcpJSON, variablesJSON, actorID,
			intent.restoreFrom); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}

		action := "agent.update"
		if isCreate {
			action = "agent.create"
		}
		if intent.restoreFrom != nil {
			action = "agent.restore"
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: "user", ActorID: actorID,
			Action: action, TargetKind: "agent", TargetID: currentID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{
				"config_version": cfg.Version, "visibility": cfg.Visibility, "tool": cfg.Tool,
				"avatar_source": string(avatarValue.Source), "has_description": description != "",
				"enabled": cfg.Enabled,
				"skills":  len(cfg.Skills), "runtime_skills": len(cfg.RuntimeSkills),
				"mcp_servers": len(cfg.McpServers), "variables": len(cfg.Variables),
				"launch_args": len(cfg.LaunchArgs), "restored_from": intent.restoreFrom,
			},
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}

		// Disabling voids unexecuted elevation requests immediately so late approvals cannot revive them.
		voided, err = voidRevokedOperations(ctx, tx, workspaceID, currentID, "", nil, cfg.Enabled)
		if err != nil {
			return err
		}
		savedID = currentID
		return nil
	})
	if err != nil {
		return Agent{}, err
	}
	s.emitVoided(ctx, workspaceID, voided, "permission_revoked", meta)
	return s.Get(ctx, workspaceID, savedID, actorID, true)
}

// syncBotHomeVisibility aligns the bot's persistent home topic subtree with a visibility change.
func syncBotHomeVisibility(ctx context.Context, tx pgx.Tx, workspaceID, agentID, visibility, ownerID, actorID string) error {
	if _, err := tx.Exec(ctx, `
		WITH RECURSIVE tree AS (
			SELECT home_topic_id AS id FROM agent_bots
			WHERE workspace_id = $1 AND agent_id = $2 AND home_topic_id IS NOT NULL
			UNION ALL
			SELECT child.id FROM topics child
			JOIN tree ON child.parent_topic_id = tree.id
			WHERE child.workspace_id = $1 AND child.deleted_at IS NULL
		)
		UPDATE topics SET visibility = $3, version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND id IN (SELECT id FROM tree)`,
		workspaceID, agentID, visibility); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if visibility != "private" {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE agent_bots SET delegated_by = $3, version = version + 1, updated_at = now()
		WHERE workspace_id = $1 AND agent_id = $2 AND delegated_by <> $3`,
		workspaceID, agentID, ownerID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		WITH RECURSIVE tree AS (
			SELECT home_topic_id AS id FROM agent_bots
			WHERE workspace_id = $1 AND agent_id = $2 AND home_topic_id IS NOT NULL
			UNION ALL
			SELECT child.id FROM topics child
			JOIN tree ON child.parent_topic_id = tree.id
			WHERE child.workspace_id = $1 AND child.deleted_at IS NULL
		)
		UPDATE topic_participants
		SET removed_at = now()
		WHERE workspace_id = $1 AND topic_id IN (SELECT id FROM tree)
		  AND participant_kind = 'user' AND participant_id <> $3 AND removed_at IS NULL`,
		workspaceID, agentID, ownerID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO topic_participants (
			workspace_id, topic_id, participant_kind, participant_id, role, added_by, added_at, removed_at
		)
		SELECT $1, ab.home_topic_id, 'user', $3, 'member', $4, now(), NULL
		FROM agent_bots ab
		JOIN workspace_members wm
		  ON wm.workspace_id = $1 AND wm.user_id = $3 AND wm.removed_at IS NULL
		WHERE ab.workspace_id = $1 AND ab.agent_id = $2 AND ab.home_topic_id IS NOT NULL
		ON CONFLICT (workspace_id, topic_id, participant_kind, participant_id) DO UPDATE
		SET removed_at = NULL`,
		workspaceID, agentID, ownerID, actorID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// clearReplacedSecrets clears ciphertext for sensitive variables replaced or removed by this save.
func (s *Service) clearReplacedSecrets(ctx context.Context, tx pgx.Tx, workspaceID string,
	previous *storedConfig, next []variableEntry) error {
	if previous == nil {
		return nil
	}
	keep := make(map[string]struct{}, len(next))
	for _, entry := range next {
		if entry.Secret && entry.SecretID != "" {
			keep[entry.SecretID] = struct{}{}
		}
	}
	drop := make([]string, 0)
	for _, entry := range previous.Variables {
		if entry.Secret && entry.SecretID != "" {
			if _, ok := keep[entry.SecretID]; !ok {
				drop = append(drop, entry.SecretID)
			}
		}
	}
	if len(drop) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx,
		`UPDATE secrets SET cleared_at = now(), updated_at = now()
		 WHERE workspace_id = $1 AND id = ANY($2::uuid[]) AND cleared_at IS NULL`,
		workspaceID, drop); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

func (s *Service) storeVariableSecret(ctx context.Context, tx pgx.Tx, workspaceID, agentID, key, value string,
	version int) (string, error) {
	ciphertext, err := s.vault.Seal([]byte(value))
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, map[string]any{"reason": "secret_encryption_failed"})
	}
	id, err := sqlkit.QueryScalar[string](ctx, tx, `
		INSERT INTO secrets (workspace_id, purpose, key_hint, ciphertext, key_version, secret_version)
		VALUES ($1, 'agent_variable', $2, $3, $4, $5) RETURNING id`,
		workspaceID, "agent:"+agentID+":"+key, ciphertext, s.vault.Version(), version)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	return id, nil
}
