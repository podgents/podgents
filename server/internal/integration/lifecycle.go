package integration

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"hash/fnv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// integrationAppLockKey derives a deterministic PostgreSQL advisory lock key for one agent/provider/app tuple.
func integrationAppLockKey(workspaceID, agentID, provider, appID string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("agent_integration_app:"))
	_, _ = h.Write([]byte(workspaceID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(agentID))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(provider))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(appID))
	return int64(h.Sum64())
}

// lockAndCheckDuplicateAppTx acquires an advisory xact lock and rejects duplicate app_id registrations on the same agent.
func lockAndCheckDuplicateAppTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID, provider, appID, excludeID string) error {
	appID = strings.TrimSpace(appID)
	if appID == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, integrationAppLockKey(workspaceID, agentID, provider, appID)); err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	w := sqlkit.NewWhere().
		AndEq("workspace_id", workspaceID).
		AndEq("agent_id", agentID).
		AndEq("provider", provider).
		And("config->>'app_id' = ?", appID)
	if excludeID != "" {
		w.And("id <> ?::uuid", excludeID)
	}
	existingID, err := sqlkit.QueryScalar[string](ctx, tx,
		`SELECT id::text FROM agent_integrations `+w.Clause()+` ORDER BY created_at ASC, id ASC LIMIT 1`,
		w.Args()...)
	if err == nil {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{
			"field":          "app_id",
			"reason":         "integration_app_already_exists",
			"integration_id": existingID,
		})
	}
	if !sqlkit.IsNotFound(err) {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return nil
}

// Create registers a new external integration for an agent, encrypts its secrets, and verifies connectivity.
func (s *Service) Create(ctx context.Context, workspaceID, agentID string, actor Actor, in CreateInput, meta RequestMeta) (Integration, error) {
	if s.vault == nil {
		return Integration{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}
	item, err := s.requireAgentManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return Integration{}, err
	}
	provider := strings.ToLower(strings.TrimSpace(in.Provider))
	if provider != ProviderFeishu {
		return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "provider", "reason": "provider_unavailable"})
	}
	connMode, ok := normalizeEnum(in.ConnectionMode, ConnModeWebSocket, ConnModeWebSocket, ConnModeWebhook)
	if !ok {
		return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "connection_mode"})
	}

	cfg, err := normalizeFeishuConfig(in.Config)
	if err != nil {
		return Integration{}, err
	}
	secrets := cleanSecretMap(in.Secrets)
	if secrets["app_secret"] == "" {
		return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "app_secret", "reason": "required"})
	}

	delegatedBy := strings.TrimSpace(in.DelegatedBy)
	if delegatedBy == "" {
		delegatedBy = actor.UserID
	}
	if delegatedBy == "" {
		delegatedBy = item.CreatedBy
	}
	if _, err := uuid.Parse(delegatedBy); err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "delegated_by"})
	}
	if err := s.requireWorkspaceMember(ctx, workspaceID, delegatedBy); err != nil {
		return Integration{}, err
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	var botInfo feishu.BotInfo
	if !in.SkipVerify {
		info, verifyErr := s.verifyFeishuBot(ctx, cfg, secrets["app_secret"])
		if verifyErr != nil {
			return Integration{}, verifyErr
		}
		botInfo = info
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		if botInfo.AppName != "" {
			name = botInfo.AppName
		} else {
			name = "飞书"
		}
	}
	if utf8.RuneCountInString(name) > MaxIntegrationNameRunes {
		return Integration{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name", "reason": "too_long"})
	}

	pathToken, err := generatePathToken()
	if err != nil {
		return Integration{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	initialStatus := StatusDisconnected
	if enabled {
		if connMode == ConnModeWebSocket {
			initialStatus = StatusConnecting
		} else {
			initialStatus = StatusConnected
		}
	}

	createdID, err := withTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		if err := lockAndCheckDuplicateAppTx(ctx, tx, workspaceID, agentID, provider, stringVal(cfg, "app_id"), ""); err != nil {
			return "", err
		}
		count, err := sqlkit.QueryScalar[int](ctx, tx,
			`SELECT count(*) FROM agent_integrations WHERE workspace_id = $1 AND agent_id = $2`,
			workspaceID, agentID)
		if err != nil {
			return "", v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if count >= MaxIntegrationsPerAgent {
			return "", v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "integration_limit_reached", "limit": MaxIntegrationsPerAgent})
		}

		secretID, err := s.storeSecretMapTx(ctx, tx, workspaceID, "agent_integration", provider+":"+name, secrets, 1)
		if err != nil {
			return "", err
		}
		cfgJSON := sqlkit.MarshalJSONOr(cfg, []byte("{}"))
		now := s.now().UTC()
		var createdBy any
		if _, parseErr := uuid.Parse(actor.UserID); parseErr == nil {
			createdBy = actor.UserID
		}

		id, err := sqlkit.QueryScalar[string](ctx, tx, `
			INSERT INTO agent_integrations (
				workspace_id, agent_id, provider, name, enabled, connection_mode, path_token,
				config, secret_id, secret_version, delegated_by,
				external_id, external_name, external_avatar, status, created_by, version, created_at, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::uuid,1,$10::uuid,$11,$12,$13,$14,$15,1,$16,$16)
			RETURNING id::text`,
			workspaceID, agentID, provider, name, enabled, connMode, pathToken,
			cfgJSON, secretID, delegatedBy,
			botInfo.OpenID, botInfo.AppName, botInfo.AvatarURL, initialStatus, createdBy, now)
		if err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actor.Kind, ActorID: actor.ID,
			Action: "agent.integration.create", TargetKind: "agent", TargetID: agentID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"integration_id": id, "provider": provider, "connection_mode": connMode, "enabled": enabled},
		}); err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		return id, nil
	})
	if err != nil {
		return Integration{}, err
	}

	created, err := s.GetForAgent(ctx, workspaceID, agentID, createdID, actor)
	if err != nil {
		return Integration{}, err
	}
	s.emitUpdated(ctx, workspaceID, actorEventSource(actor), created, "created", meta)
	s.NotifyReconcile()
	return created, nil
}

// Delete removes an integration, clears its encrypted secret, and stops any live transport.
func (s *Service) Delete(ctx context.Context, workspaceID, agentID, integrationID string, actor Actor, meta RequestMeta) error {
	if _, err := s.requireAgentManager(ctx, workspaceID, agentID, actor); err != nil {
		return err
	}
	if _, err := uuid.Parse(integrationID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}

	provider, err := withTxValue(ctx, s.pool, func(tx pgx.Tx) (string, error) {
		var provider, secretID string
		err := tx.QueryRow(ctx, `
			DELETE FROM agent_integrations
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING provider, coalesce(secret_id::text, '')`,
			workspaceID, agentID, integrationID).Scan(&provider, &secretID)
		if sqlkit.IsNotFound(err) {
			return "", v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if err != nil {
			return "", v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		clearSecretTx(ctx, tx, workspaceID, secretID, s.now().UTC())
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actor.Kind, ActorID: actor.ID,
			Action: "agent.integration.delete", TargetKind: "agent", TargetID: agentID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"integration_id": integrationID, "provider": provider},
		}); err != nil {
			return "", v1.NewAPIError(v1.ErrInternal, nil)
		}
		return provider, nil
	})
	if err != nil {
		return err
	}

	s.dropCachedClient(integrationID)
	s.emitUpdated(ctx, workspaceID, actorEventSource(actor), Integration{
		ID: integrationID, WorkspaceID: workspaceID, AgentID: agentID, Provider: provider,
	}, "deleted", meta)
	s.NotifyReconcile()
	return nil
}

func (s *Service) verifyFeishuBot(ctx context.Context, cfg map[string]any, appSecret string) (feishu.BotInfo, error) {
	client := s.newFeishuClient(stringVal(cfg, "app_id"), appSecret, stringVal(cfg, "region"))
	info, err := client.GetBotInfo(ctx)
	if err != nil {
		return feishu.BotInfo{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field":  "app_secret",
			"reason": "feishu_credentials_invalid",
			"detail": err.Error(),
		})
	}
	return info, nil
}

func (s *Service) emitUpdated(ctx context.Context, workspaceID string, source v1.EventSource, item Integration, action string, meta RequestMeta) {
	if s.publisher == nil {
		return
	}
	payload, err := json.Marshal(v1.AgentIntegrationUpdatedPayload{
		IntegrationID: item.ID,
		Provider:      item.Provider,
		Action:        action,
		Status:        item.Status,
		Enabled:       item.Enabled,
		Version:       item.Version,
	})
	if err != nil {
		return
	}
	traceID := strings.TrimSpace(meta.TraceID)
	if traceID == "" {
		traceID = strings.TrimSpace(meta.RequestID)
	}
	if traceID == "" {
		traceID = uuid.NewString()
	}
	_, _ = s.publisher.Append(ctx, v1.EventEnvelope{
		EventID:       uuid.NewString(),
		Type:          v1.EventAgentIntegrationUpdated,
		SchemaVersion: v1.SchemaVersion,
		WorkspaceID:   workspaceID,
		OccurredAt:    s.now().UTC(),
		Source:        source,
		Subject:       v1.Subject{AgentID: item.AgentID},
		Causality:     v1.Causality{TraceID: traceID},
		Payload:       payload,
	})
}

func generatePathToken() (string, error) {
	buf := make([]byte, 24)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return PathTokenPrefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

func actorEventSource(a Actor) v1.EventSource {
	switch a.Kind {
	case "user":
		return v1.EventSource{Kind: v1.SourceKindUser, ID: a.ID}
	case "agent":
		return v1.EventSource{Kind: v1.SourceKindAgent, ID: a.ID}
	default:
		return v1.EventSource{Kind: v1.SourceKindSystem, ID: "integration"}
	}
}
