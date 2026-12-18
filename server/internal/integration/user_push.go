package integration

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// GetMyPushChannel returns the caller's personal push channel configuration (e.g. Feishu push)
// alongside their bound Feishu identity and available workspace Feishu bots for DM delivery.
func (s *Service) GetMyPushChannel(ctx context.Context, workspaceID, userID, provider string) (UserPushChannel, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider != ProviderFeishu {
		return UserPushChannel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "provider"})
	}
	out := UserPushChannel{
		WorkspaceID: workspaceID,
		UserID:      userID,
		Provider:    provider,
		Name:        "飞书推送",
		Enabled:     false,
		Mode:        PushModeWebhook,
		Config:      map[string]any{"categories": []string{}, "min_severity": "info"},
	}

	var rawCfg []byte
	var secretID string
	var secretVersion int
	var updatedAt time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, name, enabled, mode, config, coalesce(secret_id::text, ''),
		       secret_version, last_delivered_at, last_error, updated_at
		FROM user_notification_channels
		WHERE workspace_id = $1 AND user_id = $2 AND provider = $3`,
		workspaceID, userID, provider).Scan(
		&out.ID, &out.Name, &out.Enabled, &out.Mode, &rawCfg, &secretID,
		&secretVersion, &out.LastDeliveredAt, &out.LastError, &updatedAt)
	if err == nil {
		out.Config = decodeAnyMap(rawCfg)
		out.SecretConfigured = secretID != "" && secretVersion > 0
		out.LastDeliveredAt = utcPtr(out.LastDeliveredAt)
		u := updatedAt.UTC()
		out.UpdatedAt = &u
		if secretID != "" {
			if secrets, sErr := s.openSecretMap(ctx, s.pool, workspaceID, secretID, "user_notification_channel"); sErr == nil {
				out.SecretFields = sortedKeys(secrets)
			}
		}
	} else if !sqlkit.IsNotFound(err) {
		return UserPushChannel{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	if bound, ok := s.findExternalIdentityByUser(ctx, workspaceID, userID, provider); ok {
		out.BoundIdentity = &bound
	}
	out.AvailableIntegrations = s.listWorkspaceFeishuOptions(ctx, workspaceID)
	return out, nil
}

// SaveMyPushChannel creates or updates the caller's personal Feishu notification push settings.
func (s *Service) SaveMyPushChannel(ctx context.Context, workspaceID, userID, provider string, in UserPushChannelInput) (UserPushChannel, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider != ProviderFeishu {
		return UserPushChannel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "provider"})
	}
	mode, ok := normalizeEnum(in.Mode, PushModeWebhook, PushModeWebhook, PushModeDM)
	if !ok {
		return UserPushChannel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "mode"})
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "飞书推送"
	}

	err := s.withTx(ctx, func(tx pgx.Tx) error {
		var existingID, existingSecretID string
		var existingSecretVersion int
		var existingRawCfg []byte
		err := tx.QueryRow(ctx, `
			SELECT id::text, coalesce(secret_id::text, ''), secret_version, config
			FROM user_notification_channels
			WHERE workspace_id = $1 AND user_id = $2 AND provider = $3
			FOR UPDATE`, workspaceID, userID, provider).Scan(&existingID, &existingSecretID, &existingSecretVersion, &existingRawCfg)
		if err != nil && !sqlkit.IsNotFound(err) {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}

		cfg := decodeAnyMap(existingRawCfg)
		maps.Copy(cfg, in.Config)
		cleanCfg := map[string]any{
			"categories":     stringSliceVal(cfg, "categories"),
			"min_severity":   normalizeMinSeverity(stringVal(cfg, "min_severity")),
			"integration_id": strings.TrimSpace(stringVal(cfg, "integration_id")),
		}
		if intgID := stringVal(cleanCfg, "integration_id"); intgID != "" {
			if _, err := uuid.Parse(intgID); err != nil {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "integration_id"})
			}
		}

		secrets, err := s.openSecretMap(ctx, tx, workspaceID, existingSecretID, "user_notification_channel")
		if err != nil {
			secrets = map[string]string{}
		}
		secrets, secretsChanged := applySecretMutations(secrets, in.SecretOperation, in.ClearSecrets, in.Secrets)

		if in.Enabled {
			if mode == PushModeWebhook {
				if secrets["webhook_url"] == "" {
					return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "webhook_url", "reason": "required"})
				}
				if _, err := feishu.ValidateWebhookURL(secrets["webhook_url"]); err != nil {
					return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "webhook_url", "reason": err.Error()})
				}
			} else if _, bound := s.findExternalIdentityByUser(ctx, workspaceID, userID, provider); !bound {
				return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "feishu_account_not_bound"})
			}
		} else if secrets["webhook_url"] != "" {
			if _, err := feishu.ValidateWebhookURL(secrets["webhook_url"]); err != nil {
				return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "webhook_url", "reason": err.Error()})
			}
		}

		now := s.now().UTC()
		nextSecretID := existingSecretID
		nextSecretVersion := existingSecretVersion
		if secretsChanged {
			if len(secrets) == 0 {
				nextSecretID = ""
				nextSecretVersion = 0
			} else {
				nextSecretVersion = existingSecretVersion + 1
				newID, err := s.storeSecretMapTx(ctx, tx, workspaceID, "user_notification_channel", "feishu_push:"+userID, secrets, nextSecretVersion)
				if err != nil {
					return err
				}
				nextSecretID = newID
			}
			clearSecretTx(ctx, tx, workspaceID, existingSecretID, now)
		}

		cfgJSON := sqlkit.MarshalJSONOr(cleanCfg, []byte("{}"))
		_, err = tx.Exec(ctx, `
			INSERT INTO user_notification_channels (
				workspace_id, user_id, provider, name, enabled, mode, config,
				secret_id, secret_version, last_error, created_at, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::uuid,$9,'',$10,$10)
			ON CONFLICT (workspace_id, user_id, provider) DO UPDATE
			SET name = EXCLUDED.name, enabled = EXCLUDED.enabled, mode = EXCLUDED.mode,
			    config = EXCLUDED.config, secret_id = EXCLUDED.secret_id,
			    secret_version = EXCLUDED.secret_version, last_error = '', updated_at = EXCLUDED.updated_at`,
			workspaceID, userID, provider, name, in.Enabled, mode, cfgJSON,
			nextSecretID, nextSecretVersion, now)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	if err != nil {
		return UserPushChannel{}, err
	}
	return s.GetMyPushChannel(ctx, workspaceID, userID, provider)
}

// DeleteMyPushChannel removes the caller's personal push channel and clears stored secrets.
func (s *Service) DeleteMyPushChannel(ctx context.Context, workspaceID, userID, provider string) error {
	provider = strings.ToLower(strings.TrimSpace(provider))
	return s.withTx(ctx, func(tx pgx.Tx) error {
		secretID, err := sqlkit.QueryScalar[string](ctx, tx, `
			DELETE FROM user_notification_channels
			WHERE workspace_id = $1 AND user_id = $2 AND provider = $3
			RETURNING coalesce(secret_id::text, '')`, workspaceID, userID, provider)
		if sqlkit.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		clearSecretTx(ctx, tx, workspaceID, secretID, s.now().UTC())
		return nil
	})
}

// TestMyPushChannel sends a live test Feishu card using the caller's saved personal push channel.
func (s *Service) TestMyPushChannel(ctx context.Context, workspaceID, userID, provider string) error {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider != ProviderFeishu {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "provider"})
	}
	err := s.deliverUserNotificationSync(ctx, workspaceID, userID, notification.Item{
		Category: "system",
		Type:     "feishu.push_test",
		Severity: "info",
		Title:    "PodGents 飞书推送测试",
		Body:     "你的个人飞书消息推送配置已生效。后续开启的站内通知将自动以卡片形式送达。",
		Link:     "settings/notifications",
	}, true)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "feishu_delivery_failed", "detail": err.Error()})
	}
	return nil
}

// DeliverUserNotification implements notification.PushHook, forwarding persisted personal notifications to Feishu.
func (s *Service) DeliverUserNotification(ctx context.Context, workspaceID, userID string, item notification.Item) {
	if s == nil || s.pool == nil {
		return
	}
	_ = s.deliverUserNotificationSync(ctx, workspaceID, userID, item, false)
}

func (s *Service) deliverUserNotificationSync(ctx context.Context, workspaceID, userID string, item notification.Item, forceTest bool) error {
	var id, mode, secretID string
	var enabled bool
	var rawCfg []byte
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, enabled, mode, config, coalesce(secret_id::text, '')
		FROM user_notification_channels
		WHERE workspace_id = $1 AND user_id = $2 AND provider = 'feishu'`,
		workspaceID, userID).Scan(&id, &enabled, &mode, &rawCfg, &secretID)
	if sqlkit.IsNotFound(err) {
		if forceTest {
			return errors.New("feishu push channel is not configured")
		}
		return nil
	}
	if err != nil {
		return err
	}
	if !enabled && !forceTest {
		return nil
	}
	cfg := decodeAnyMap(rawCfg)
	if !forceTest {
		categories := stringSliceVal(cfg, "categories")
		if len(categories) > 0 && !slices.Contains(categories, item.Category) {
			return nil
		}
		if severityRank(item.Severity) < severityRank(stringVal(cfg, "min_severity")) {
			return nil
		}
	}

	linkURL := s.resolveDeepLink(item.Link)
	card := feishu.BuildNotificationCard(item.Severity, item.Title, item.Body, linkURL, "在 PodGents 中查看")

	var sendErr error
	switch mode {
	case PushModeDM:
		bound, ok := s.findExternalIdentityByUser(ctx, workspaceID, userID, ProviderFeishu)
		if !ok {
			sendErr = errors.New("feishu account is not bound")
			break
		}
		intgRow, intgSecrets, err := s.pickWorkspaceFeishuApp(ctx, workspaceID, stringVal(cfg, "integration_id"))
		if err != nil {
			sendErr = err
			break
		}
		client := s.clientForRow(intgRow, intgSecrets)
		_, sendErr = client.SendMessage(ctx, "open_id", bound.ExternalUserID, "interactive", feishu.CardJSON(card))
	default:
		secrets, err := s.openSecretMap(ctx, s.pool, workspaceID, secretID, "user_notification_channel")
		if err != nil {
			sendErr = err
			break
		}
		if secrets["webhook_url"] == "" {
			sendErr = errors.New("webhook_url is not configured")
			break
		}
		sendErr = feishu.SendWebhookCard(ctx, s.httpClient, secrets["webhook_url"], secrets["sign_secret"], card)
	}

	now := s.now().UTC()
	if sendErr != nil {
		_, _ = s.pool.Exec(ctx, `UPDATE user_notification_channels SET last_error = $2, updated_at = $3 WHERE id = $1`,
			id, truncateRunes(sendErr.Error(), 300), now)
		return sendErr
	}
	_, _ = s.pool.Exec(ctx, `UPDATE user_notification_channels SET last_delivered_at = $2, last_error = '', updated_at = $2 WHERE id = $1`,
		id, now)
	return nil
}

func (s *Service) listWorkspaceFeishuOptions(ctx context.Context, workspaceID string) []IntegrationOption {
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT i.id::text, i.agent_id::text, coalesce(a.name, ''), i.name, i.external_name, i.status
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id AND a.deleted_at IS NULL
		WHERE i.workspace_id = $1 AND i.provider = 'feishu' AND i.enabled = true
		ORDER BY (i.status = 'connected') DESC, i.created_at ASC`,
		func(sc sqlkit.Scanner) (IntegrationOption, error) {
			var opt IntegrationOption
			err := sc.Scan(&opt.ID, &opt.AgentID, &opt.AgentName, &opt.Name, &opt.ExternalName, &opt.Status)
			return opt, err
		}, workspaceID)
	if err != nil {
		return nil
	}
	return out
}

func (s *Service) pickWorkspaceFeishuApp(ctx context.Context, workspaceID, preferredIntegrationID string) (integrationRow, map[string]string, error) {
	if preferredIntegrationID != "" {
		row, secrets, err := s.loadIntegrationByID(ctx, preferredIntegrationID)
		if err == nil && row.WorkspaceID == workspaceID && row.Provider == ProviderFeishu && row.Enabled {
			return row, secrets, nil
		}
	}
	id, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT i.id::text
		FROM agent_integrations i
		JOIN agents a ON a.id = i.agent_id AND a.workspace_id = i.workspace_id AND a.deleted_at IS NULL
		WHERE i.workspace_id = $1 AND i.provider = 'feishu' AND i.enabled = true
		ORDER BY (i.status = 'connected') DESC, i.created_at ASC LIMIT 1`, workspaceID)
	if err != nil {
		return integrationRow{}, nil, errors.New("no enabled Feishu agent app available in this workspace")
	}
	return s.loadIntegrationByID(ctx, id)
}

func normalizeMinSeverity(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "warning", "warn":
		return "warning"
	case "critical", "error":
		return "critical"
	default:
		return "info"
	}
}

func severityRank(sev string) int {
	switch strings.ToLower(strings.TrimSpace(sev)) {
	case "error", "critical":
		return 3
	case "warning", "warn":
		return 2
	case "success":
		return 1
	default:
		return 0
	}
}
