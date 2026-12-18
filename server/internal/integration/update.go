package integration

import (
	"context"
	"maps"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// Update partially updates an existing integration with optimistic concurrency checks.
func (s *Service) Update(ctx context.Context, workspaceID, agentID, integrationID string, actor Actor, in UpdateInput, meta RequestMeta) (Integration, error) {
	if _, err := s.requireAgentManager(ctx, workspaceID, agentID, actor); err != nil {
		return Integration{}, err
	}
	if _, err := uuid.Parse(integrationID); err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}

	err := s.withTx(ctx, func(tx pgx.Tx) error {
		current, err := sqlkit.QueryOneOrNotFound(ctx, tx, v1.NewAPIError(v1.ErrNotFound, nil), `
			SELECT `+integrationRuntimeColumns+`
			FROM agent_integrations i
			JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id
			WHERE i.workspace_id = $1 AND i.agent_id = $2 AND i.id = $3
			FOR UPDATE OF i`, scanIntegrationRow, workspaceID, agentID, integrationID)
		if err != nil {
			return mapQueryError(err)
		}
		if in.IfMatch != nil && *in.IfMatch != current.Version {
			return v1.NewAPIError(v1.ErrPrecondition, map[string]any{
				"expected": current.Version, "actual": *in.IfMatch,
			})
		}

		nextName := current.Name
		if in.Name != nil {
			trimmed := strings.TrimSpace(*in.Name)
			if trimmed == "" || utf8.RuneCountInString(trimmed) > MaxIntegrationNameRunes {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
			}
			nextName = trimmed
		}
		nextEnabled := current.Enabled
		if in.Enabled != nil {
			nextEnabled = *in.Enabled
		}
		nextConnMode := current.ConnectionMode
		if in.ConnectionMode != nil {
			m, ok := normalizeEnum(*in.ConnectionMode, "", ConnModeWebSocket, ConnModeWebhook)
			if !ok || m == "" {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "connection_mode"})
			}
			nextConnMode = m
		}
		nextDelegatedBy := current.DelegatedBy
		if in.DelegatedBy != nil && strings.TrimSpace(*in.DelegatedBy) != "" {
			d := strings.TrimSpace(*in.DelegatedBy)
			if _, err := uuid.Parse(d); err != nil {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "delegated_by"})
			}
			if err := s.requireWorkspaceMember(ctx, workspaceID, d); err != nil {
				return err
			}
			nextDelegatedBy = d
		}

		mergedCfg := maps.Clone(current.Config)
		if mergedCfg == nil {
			mergedCfg = map[string]any{}
		}
		maps.Copy(mergedCfg, in.Config)
		nextCfg, err := normalizeFeishuConfig(mergedCfg)
		if err != nil {
			return err
		}

		if nextAppID := strings.TrimSpace(stringVal(nextCfg, "app_id")); nextAppID != "" && nextAppID != strings.TrimSpace(stringVal(current.Config, "app_id")) {
			if err := lockAndCheckDuplicateAppTx(ctx, tx, workspaceID, agentID, current.Provider, nextAppID, integrationID); err != nil {
				return err
			}
		}

		existingSecrets, err := s.openSecretMap(ctx, tx, workspaceID, current.SecretID, "agent_integration")
		if err != nil {
			existingSecrets = map[string]string{}
		}
		existingSecrets, secretsChanged := applySecretMutations(existingSecrets, in.SecretOperation, in.ClearSecrets, in.Secrets)
		if existingSecrets["app_secret"] == "" {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "app_secret", "reason": "required"})
		}

		extID, extName, extAvatar := current.ExternalID, current.ExternalName, current.ExternalAvatar
		credsChanged := secretsChanged || stringVal(nextCfg, "app_id") != stringVal(current.Config, "app_id") || stringVal(nextCfg, "region") != stringVal(current.Config, "region")
		if credsChanged && !in.SkipVerify {
			info, verifyErr := s.verifyFeishuBot(ctx, nextCfg, existingSecrets["app_secret"])
			if verifyErr != nil {
				return verifyErr
			}
			extID, extName, extAvatar = info.OpenID, info.AppName, info.AvatarURL
		}

		nextSecretID := current.SecretID
		nextSecretVersion := current.SecretVersion
		now := s.now().UTC()
		if secretsChanged {
			nextSecretVersion = current.SecretVersion + 1
			newID, err := s.storeSecretMapTx(ctx, tx, workspaceID, "agent_integration", current.Provider+":"+nextName, existingSecrets, nextSecretVersion)
			if err != nil {
				return err
			}
			clearSecretTx(ctx, tx, workspaceID, current.SecretID, now)
			nextSecretID = newID
		}

		nextStatus := current.Status
		nextStatusMsg := current.StatusMessage
		if !nextEnabled {
			nextStatus = StatusDisconnected
			nextStatusMsg = ""
		} else if nextConnMode == ConnModeWebhook {
			nextStatus = StatusConnected
			nextStatusMsg = ""
		} else if !current.Enabled || current.ConnectionMode != ConnModeWebSocket || credsChanged {
			nextStatus = StatusConnecting
			nextStatusMsg = ""
		}

		cfgJSON := sqlkit.MarshalJSONOr(nextCfg, []byte("{}"))
		if _, err := tx.Exec(ctx, `
			UPDATE agent_integrations
			SET name = $4, enabled = $5, connection_mode = $6, config = $7,
			    secret_id = NULLIF($8,'')::uuid, secret_version = $9,
			    delegated_by = NULLIF($10,'')::uuid,
			    external_id = $11, external_name = $12, external_avatar = $13,
			    status = $14, status_message = $15,
			    version = version + 1, updated_at = $16
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
			workspaceID, agentID, integrationID,
			nextName, nextEnabled, nextConnMode, cfgJSON,
			nextSecretID, nextSecretVersion, nextDelegatedBy,
			extID, extName, extAvatar, nextStatus, nextStatusMsg, now); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}

		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actor.Kind, ActorID: actor.ID,
			Action: "agent.integration.update", TargetKind: "agent", TargetID: agentID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"integration_id": integrationID, "enabled": nextEnabled, "connection_mode": nextConnMode},
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	if err != nil {
		return Integration{}, err
	}

	s.dropCachedClient(integrationID)
	updated, err := s.GetForAgent(ctx, workspaceID, agentID, integrationID, actor)
	if err != nil {
		return Integration{}, err
	}
	s.emitUpdated(ctx, workspaceID, actorEventSource(actor), updated, "updated", meta)
	s.NotifyReconcile()
	return updated, nil
}

// TestConnection verifies credentials against Feishu and optionally delivers a test card.
func (s *Service) TestConnection(ctx context.Context, workspaceID, agentID, integrationID string, actor Actor, in TestInput) (TestResult, error) {
	if _, err := s.requireAgentManager(ctx, workspaceID, agentID, actor); err != nil {
		return TestResult{}, err
	}
	row, secrets, err := s.loadIntegrationWithSecrets(ctx, workspaceID, agentID, integrationID)
	if err != nil {
		return TestResult{}, err
	}
	if row.Provider != ProviderFeishu {
		return TestResult{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "provider_unavailable"})
	}
	client := s.newFeishuClient(stringVal(row.Config, "app_id"), secrets["app_secret"], stringVal(row.Config, "region"))
	info, err := client.GetBotInfo(ctx)
	if err != nil {
		return TestResult{OK: false, Detail: err.Error()}, nil
	}
	// Refresh bot identity metadata on successful test.
	_, _ = s.pool.Exec(ctx, `
		UPDATE agent_integrations
		SET external_id = $3, external_name = $4, external_avatar = $5, updated_at = now()
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, integrationID, info.OpenID, info.AppName, info.AvatarURL)

	res := TestResult{
		OK:             true,
		ExternalID:     info.OpenID,
		ExternalName:   info.AppName,
		ExternalAvatar: info.AvatarURL,
	}

	receiveID := strings.TrimSpace(in.ReceiveID)
	receiveType := strings.TrimSpace(in.ReceiveIDType)
	if receiveID == "" && actor.UserID != "" && strings.TrimSpace(in.Text) != "" {
		if bound, ok := s.findExternalIdentityByUser(ctx, workspaceID, actor.UserID, ProviderFeishu); ok {
			receiveID = bound.ExternalUserID
			receiveType = "open_id"
		}
	}
	if receiveID != "" {
		if receiveType == "" {
			receiveType = "chat_id"
		}
		text := strings.TrimSpace(in.Text)
		if text == "" {
			text = "PodGents 连接测试成功，智能体 **" + row.AgentName + "** 已就绪。"
		}
		card := feishu.BuildAgentReplyCard(row.AgentName, text, "")
		msgID, sendErr := client.SendMessage(ctx, receiveType, receiveID, "interactive", feishu.CardJSON(card))
		if sendErr != nil {
			res.OK = false
			res.Detail = sendErr.Error()
			return res, nil
		}
		res.MessageID = msgID
	}
	return res, nil
}

// Reconnect forces the WebSocket manager to re-establish the integration's long connection.
func (s *Service) Reconnect(ctx context.Context, workspaceID, agentID, integrationID string, actor Actor) error {
	if _, err := s.requireAgentManager(ctx, workspaceID, agentID, actor); err != nil {
		return err
	}
	if _, err := uuid.Parse(integrationID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE agent_integrations
		SET version = version + 1, status = CASE WHEN enabled AND connection_mode = 'websocket' THEN 'connecting' ELSE status END, status_message = '', updated_at = now()
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`, workspaceID, agentID, integrationID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	s.dropCachedClient(integrationID)
	s.NotifyReconcile()
	return nil
}
