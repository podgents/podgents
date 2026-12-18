package alerting

import (
	"context"
	"encoding/json"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const channelSelectColumns = `id::text, workspace_id::text, name, channel_type, enabled, is_default, config, secret_ciphertext, has_secrets, created_at, updated_at`

// ListChannels ensures the built-in in-app channel exists and returns all workspace channels without secrets.
func (s *Service) ListChannels(ctx context.Context, workspaceID string) ([]Channel, error) {
	return s.listChannels(ctx, workspaceID, false)
}

// listChannelsWithSecrets loads workspace channels with decrypted secret maps for server-side dispatch.
func (s *Service) listChannelsWithSecrets(ctx context.Context, workspaceID string) ([]Channel, error) {
	return s.listChannels(ctx, workspaceID, true)
}

func (s *Service) listChannels(ctx context.Context, workspaceID string, includePlaintext bool) ([]Channel, error) {
	s.ensureDefaultInAppChannel(ctx, workspaceID)
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+channelSelectColumns+`
		FROM alert_channels
		WHERE workspace_id = $1
		ORDER BY is_default DESC, created_at ASC`,
		func(sc sqlkit.Scanner) (Channel, error) {
			return s.scanChannel(sc, includePlaintext)
		}, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return items, nil
}

func (s *Service) scanChannel(row sqlkit.Scanner, includePlaintext bool) (Channel, error) {
	var ch Channel
	var rawCfg, ciphertext []byte
	if err := row.Scan(&ch.ID, &ch.WorkspaceID, &ch.Name, &ch.ChannelType, &ch.Enabled, &ch.IsDefault, &rawCfg, &ciphertext, &ch.HasSecrets, &ch.CreatedAt, &ch.UpdatedAt); err != nil {
		return Channel{}, err
	}
	ch.Config = sqlkit.UnmarshalJSONOr(rawCfg, map[string]any{})
	ch.CreatedAt = ch.CreatedAt.UTC()
	ch.UpdatedAt = ch.UpdatedAt.UTC()
	if len(ciphertext) > 0 && s.vault != nil {
		if plain, err := s.openChannelSecrets(ciphertext); err == nil {
			ch.SecretFields = sortedSecretKeys(plain)
			if includePlaintext {
				ch.secretPlaintext = plain
			}
		}
	}
	return ch, nil
}

func (s *Service) sealChannelSecrets(secrets map[string]string) ([]byte, bool, error) {
	clean := make(map[string]string, len(secrets))
	for k, v := range secrets {
		if tk, tv := strings.TrimSpace(k), strings.TrimSpace(v); tk != "" && tv != "" {
			clean[tk] = tv
		}
	}
	if len(clean) == 0 {
		return nil, false, nil
	}
	if s.vault == nil {
		return nil, false, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}
	raw, err := json.Marshal(clean)
	if err != nil {
		return nil, false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	sealed, err := s.vault.Seal(raw)
	if err != nil {
		return nil, false, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return sealed, true, nil
}

func (s *Service) openChannelSecrets(ciphertext []byte) (map[string]string, error) {
	if len(ciphertext) == 0 || s.vault == nil {
		return map[string]string{}, nil
	}
	raw, err := s.vault.Open(ciphertext)
	if err != nil {
		return nil, err
	}
	var out map[string]string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = map[string]string{}
	}
	return out, nil
}

func sortedSecretKeys(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k, v := range m {
		if strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

func sanitizeChannelConfig(cfg map[string]any, provider ChannelProvider) map[string]any {
	secretKeys := map[string]bool{
		"webhook_url": true,
		"sign_secret": true,
		"app_secret":  true,
		"api_key":     true,
		"secret":      true,
	}
	if provider != nil {
		for _, f := range provider.Descriptor().Fields {
			if f.Type == "secret" {
				secretKeys[strings.ToLower(strings.TrimSpace(f.Key))] = true
			}
		}
	}
	out := make(map[string]any, len(cfg))
	for k, v := range cfg {
		if secretKeys[strings.ToLower(strings.TrimSpace(k))] {
			// Secret fields are stored only in encrypted ciphertext, never in plaintext config jsonb.
			continue
		}
		out[k] = v
	}
	return out
}

func validateChannelProvider(provider ChannelProvider, cfg map[string]any, secrets map[string]string) error {
	if validator, ok := provider.(ChannelSecretValidator); ok {
		if err := validator.ValidateWithSecrets(cfg, secrets); err != nil {
			if err.Error() == "email_not_configured" {
				return v1.NewAPIError(v1.ErrUnsupported, map[string]any{"reason": "email_not_configured"})
			}
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": err.Error()})
		}
		return nil
	}
	if err := provider.ValidateConfig(cfg); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": err.Error()})
	}
	return nil
}

// CreateChannel creates a new external alert notification channel with encrypted write-only secrets.
func (s *Service) CreateChannel(ctx context.Context, workspaceID, actorKind, actorID string, in ChannelInput, meta RequestMeta) (Channel, error) {
	channelType := strings.ToLower(strings.TrimSpace(in.ChannelType))
	if channelType == "" || channelType == ChannelTypeInApp {
		return Channel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "channel_type"})
	}
	provider, ok := s.channels.Get(channelType)
	if !ok || !provider.Descriptor().Available {
		return Channel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "channel_type", "reason": "channel_type_unavailable"})
	}
	name := strings.TrimSpace(in.Name)
	if name == "" || len([]rune(name)) > 80 {
		return Channel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	cfg := sanitizeChannelConfig(in.Config, provider)
	secrets := make(map[string]string, len(in.Secrets))
	for k, v := range in.Secrets {
		if tv := strings.TrimSpace(v); tv != "" {
			secrets[strings.TrimSpace(k)] = tv
		}
	}
	if err := validateChannelProvider(provider, cfg, secrets); err != nil {
		return Channel{}, err
	}

	ciphertext, hasSecrets, err := s.sealChannelSecrets(secrets)
	if err != nil {
		return Channel{}, err
	}
	cfgJSON := sqlkit.MarshalJSONOr(cfg, []byte("{}"))

	ch, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (Channel, error) {
		created, err := s.scanChannel(tx.QueryRow(ctx, `
			INSERT INTO alert_channels (workspace_id, name, channel_type, enabled, is_default, config, secret_ciphertext, has_secrets, created_by)
			VALUES ($1, $2, $3, $4, false, $5, $6, $7, $8)
			RETURNING `+channelSelectColumns,
			workspaceID, name, channelType, enabled, cfgJSON, ciphertext, hasSecrets, optionalUUID(actorID)), false)
		if err != nil {
			return Channel{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "alerting.channel.create", TargetKind: "alert_channel", TargetID: created.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"channel_type": created.ChannelType, "name": created.Name, "enabled": created.Enabled, "has_secrets": created.HasSecrets},
		}); err != nil {
			return Channel{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return created, nil
	})
	return ch, mapAPIError(err, v1.ErrInternal)
}

// UpdateChannel updates an alert notification channel's name, enabled flag, configuration, and encrypted secrets.
func (s *Service) UpdateChannel(ctx context.Context, workspaceID, channelID, actorKind, actorID string, in ChannelInput, meta RequestMeta) (Channel, error) {
	if _, err := uuid.Parse(channelID); err != nil {
		return Channel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "channel_id"})
	}
	ch, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (Channel, error) {
		var existingType, existingName string
		var existingEnabled bool
		var existingRawCfg, existingCipher []byte
		err := tx.QueryRow(ctx, `
			SELECT channel_type, name, enabled, config, secret_ciphertext
			FROM alert_channels
			WHERE workspace_id = $1 AND id = $2
			FOR UPDATE`, workspaceID, channelID).Scan(
			&existingType, &existingName, &existingEnabled, &existingRawCfg, &existingCipher)
		if err != nil {
			return Channel{}, mapAPIError(sqlkit.MapNotFound(err, v1.NewAPIError(v1.ErrNotFound, nil)), v1.ErrUnavailable)
		}
		provider, hasProvider := s.channels.Get(existingType)
		enabled := existingEnabled
		if in.Enabled != nil {
			enabled = *in.Enabled
		}
		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = existingName
		}
		if len([]rune(name)) > 80 {
			return Channel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
		}
		cfg := sqlkit.UnmarshalJSONOr(existingRawCfg, map[string]any{})
		if in.Config != nil {
			cfg = sanitizeChannelConfig(in.Config, provider)
		}

		secretOp := strings.ToLower(strings.TrimSpace(in.SecretOperation))
		var mergedSecrets map[string]string
		if secretOp == "clear" {
			mergedSecrets = map[string]string{}
		} else {
			var openErr error
			mergedSecrets, openErr = s.openChannelSecrets(existingCipher)
			if openErr != nil {
				return Channel{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_decrypt_failed"})
			}
			for _, key := range in.ClearSecrets {
				delete(mergedSecrets, strings.TrimSpace(key))
			}
			for k, v := range in.Secrets {
				if tk, tv := strings.TrimSpace(k), strings.TrimSpace(v); tk != "" && tv != "" {
					mergedSecrets[tk] = tv
				}
			}
		}

		if hasProvider {
			if err := validateChannelProvider(provider, cfg, mergedSecrets); err != nil {
				return Channel{}, err
			}
		}
		ciphertext, hasSecrets, err := s.sealChannelSecrets(mergedSecrets)
		if err != nil {
			return Channel{}, err
		}
		cfgJSON := sqlkit.MarshalJSONOr(cfg, []byte("{}"))
		updated, err := s.scanChannel(tx.QueryRow(ctx, `
			UPDATE alert_channels
			SET name = $3, enabled = $4, config = $5, secret_ciphertext = $6, has_secrets = $7, updated_at = now()
			WHERE workspace_id = $1 AND id = $2
			RETURNING `+channelSelectColumns,
			workspaceID, channelID, name, enabled, cfgJSON, ciphertext, hasSecrets), false)
		if err != nil {
			return Channel{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		secretsUpdated := secretOp == "clear" || len(in.ClearSecrets) > 0 || len(in.Secrets) > 0
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "alerting.channel.update", TargetKind: "alert_channel", TargetID: updated.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{
				"channel_type":    updated.ChannelType,
				"name":            updated.Name,
				"enabled":         updated.Enabled,
				"has_secrets":     updated.HasSecrets,
				"secrets_updated": secretsUpdated,
			},
		}); err != nil {
			return Channel{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return updated, nil
	})
	return ch, mapAPIError(err, v1.ErrInternal)
}

// DeleteChannel removes a non-built-in alert notification channel.
func (s *Service) DeleteChannel(ctx context.Context, workspaceID, channelID, actorKind, actorID string, meta RequestMeta) error {
	if _, err := uuid.Parse(channelID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "channel_id"})
	}
	return mapAPIError(sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		var channelType string
		var isDefault bool
		err := tx.QueryRow(ctx, `
			SELECT channel_type, is_default FROM alert_channels WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
			workspaceID, channelID).Scan(&channelType, &isDefault)
		if err != nil {
			return mapAPIError(sqlkit.MapNotFound(err, v1.NewAPIError(v1.ErrNotFound, nil)), v1.ErrUnavailable)
		}
		if isDefault || channelType == ChannelTypeInApp {
			return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "builtin_channel_protected"})
		}
		if _, err := tx.Exec(ctx, `DELETE FROM alert_channels WHERE workspace_id = $1 AND id = $2`, workspaceID, channelID); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "alerting.channel.delete", TargetKind: "alert_channel", TargetID: channelID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"channel_type": channelType},
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	}), v1.ErrInternal)
}

// TestChannel delivers a synthetic test notification through a configured alert channel.
func (s *Service) TestChannel(ctx context.Context, workspaceID, channelID, recipientUserID string) error {
	if _, err := uuid.Parse(channelID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "channel_id"})
	}
	ch, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil), `
		SELECT `+channelSelectColumns+`
		FROM alert_channels
		WHERE workspace_id = $1 AND id = $2`,
		func(sc sqlkit.Scanner) (Channel, error) {
			return s.scanChannel(sc, true)
		}, workspaceID, channelID)
	if err != nil {
		return mapAPIError(err, v1.ErrUnavailable)
	}
	provider, ok := s.channels.Get(ch.ChannelType)
	if !ok || !provider.Descriptor().Available {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "channel_type_unavailable"})
	}
	recipients := []string{}
	if strings.TrimSpace(recipientUserID) != "" {
		recipients = append(recipients, recipientUserID)
	}
	if err := provider.Send(ctx, ch, DispatchPayload{
		WorkspaceID: workspaceID,
		Event: Event{
			ID:         uuid.NewString(),
			RuleName:   "PodGents Test Alert",
			ScopeKind:  ScopeSystem,
			TargetName: "PodGents",
			Severity:   SeverityInfo,
			MetricName: "alerting.test",
		},
		Resolved:   false,
		Recipients: recipients,
		Summary:    "这是一条来自 PodGents 的测试告警推送，验证通道配置是否正常。",
		ValueText:  "OK",
		Link:       "monitoring/alerts",
	}); err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "channel_delivery_failed", "detail": err.Error()})
	}
	return nil
}
