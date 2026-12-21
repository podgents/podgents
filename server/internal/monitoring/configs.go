package monitoring

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const configColumns = `id::text, workspace_id::text, name, scope_kind, coalesce(scope_id::text, ''),
		       plugin, mode, enabled, interval_seconds, labels, form_values, raw_toml, has_secrets, revision,
		       created_at, updated_at`

// ListConfigs returns monitoring collection configs with secret values masked.
func (s *Service) ListConfigs(ctx context.Context, workspaceID, scopeKind, scopeID, plugin string) ([]Config, error) {
	w := sqlkit.NewWhere()
	w.AndEq("workspace_id", workspaceID)
	w.AndEqNonEmpty("scope_kind", scopeKind)
	if scopeID = strings.TrimSpace(scopeID); scopeID != "" {
		if _, err := uuid.Parse(scopeID); err != nil {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
		}
		w.AndEq("scope_id", scopeID)
	}
	w.AndEqNonEmpty("plugin", plugin)

	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+configColumns+`
		FROM monitoring_configs
		`+w.Clause()+`
		ORDER BY updated_at DESC, created_at DESC`, scanConfig, w.Args()...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
}

// GetConfig returns a single monitoring config with secret values masked.
func (s *Service) GetConfig(ctx context.Context, workspaceID, configID string) (Config, error) {
	if _, err := uuid.Parse(configID); err != nil {
		return Config{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config_id"})
	}
	item, err := sqlkit.QueryOne(ctx, s.pool, `
		SELECT `+configColumns+`
		FROM monitoring_configs
		WHERE workspace_id = $1 AND id = $2`, scanConfig, workspaceID, configID)
	if sqlkit.IsNotFound(err) {
		return Config{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Config{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return item, nil
}

// CreateConfig validates, encrypts sensitive credentials at rest, and persists a new collection config.
func (s *Service) CreateConfig(ctx context.Context, workspaceID, actorKind, actorID string, in ConfigInput, meta RequestMeta) (Config, error) {
	name, scopeKind, scopeIDPtr, mode, enabled, interval, labels, formValues, effectiveTOML, err := s.normalizeConfigInput(in)
	if err != nil {
		return Config{}, err
	}
	hasSecrets := configHasSecrets(in.Plugin, mode, formValues, effectiveTOML)
	ciphertext, maskedForm, redactedTOML, err := s.sealForStorage(in.Plugin, formValues, effectiveTOML, hasSecrets)
	if err != nil {
		return Config{}, err
	}
	labelsJSON, _ := json.Marshal(labels)
	formJSON, _ := json.Marshal(maskedForm)
	actorUUID := parseActorUUID(actorID)

	created, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (Config, error) {
		item, err := sqlkit.QueryOne(ctx, tx, `
			INSERT INTO monitoring_configs
				(workspace_id, name, scope_kind, scope_id, plugin, mode, enabled, interval_seconds,
				 labels, form_values, raw_toml, secret_ciphertext, has_secrets, revision, created_by, updated_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, 1, $14, $14)
			RETURNING `+configColumns,
			scanConfig, workspaceID, name, scopeKind, scopeIDPtr, in.Plugin, mode, enabled, interval,
			labelsJSON, formJSON, redactedTOML, ciphertext, hasSecrets, actorUUID)
		if err != nil {
			return Config{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "monitoring.config.create", TargetKind: "monitoring_config", TargetID: item.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"name": item.Name, "plugin": item.Plugin, "scope_kind": item.ScopeKind, "mode": item.Mode, "has_secrets": hasSecrets},
		}); err != nil {
			return Config{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return item, nil
	})
	if err != nil {
		return Config{}, mapTxError(err)
	}
	return created, nil
}

// UpdateConfig validates and updates an existing collection config, preserving encrypted secrets when masked placeholders are submitted.
func (s *Service) UpdateConfig(ctx context.Context, workspaceID, configID, actorKind, actorID string, in ConfigInput, meta RequestMeta) (Config, error) {
	if _, err := uuid.Parse(configID); err != nil {
		return Config{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config_id"})
	}
	updated, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (Config, error) {
		var existingCiphertext []byte
		var existingPlugin string
		var existingHasSecrets bool
		err := tx.QueryRow(ctx, `
			SELECT plugin, secret_ciphertext, has_secrets
			FROM monitoring_configs
			WHERE workspace_id = $1 AND id = $2
			FOR UPDATE`, workspaceID, configID).Scan(&existingPlugin, &existingCiphertext, &existingHasSecrets)
		if sqlkit.IsNotFound(err) {
			return Config{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if err != nil {
			return Config{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}

		// Restore preserved secrets when editing metadata or non-secret lines without re-entering credentials.
		if existingHasSecrets && len(existingCiphertext) > 0 && s.vault != nil && existingPlugin == in.Plugin {
			if existing, openErr := s.openSealedPayload(existingCiphertext); openErr == nil {
				var mergeErr error
				in, mergeErr = mergePreservedSecrets(in, existing)
				if mergeErr != nil {
					return Config{}, mergeErr
				}
			}
		}

		name, scopeKind, scopeIDPtr, mode, enabled, interval, labels, formValues, effectiveTOML, err := s.normalizeConfigInput(in)
		if err != nil {
			return Config{}, err
		}
		hasSecrets := configHasSecrets(in.Plugin, mode, formValues, effectiveTOML)
		ciphertext, maskedForm, redactedTOML, err := s.sealForStorage(in.Plugin, formValues, effectiveTOML, hasSecrets)
		if err != nil {
			return Config{}, err
		}
		labelsJSON, _ := json.Marshal(labels)
		formJSON, _ := json.Marshal(maskedForm)
		actorUUID := parseActorUUID(actorID)

		item, err := sqlkit.QueryOne(ctx, tx, `
			UPDATE monitoring_configs
			SET name = $3, scope_kind = $4, scope_id = $5, plugin = $6, mode = $7,
			    enabled = $8, interval_seconds = $9, labels = $10, form_values = $11,
			    raw_toml = $12, secret_ciphertext = $13, has_secrets = $14,
			    revision = revision + 1, updated_by = $15, updated_at = now()
			WHERE workspace_id = $1 AND id = $2
			RETURNING `+configColumns,
			scanConfig, workspaceID, configID, name, scopeKind, scopeIDPtr, in.Plugin, mode,
			enabled, interval, labelsJSON, formJSON, redactedTOML, ciphertext, hasSecrets, actorUUID)
		if sqlkit.IsNotFound(err) {
			return Config{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if err != nil {
			return Config{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "monitoring.config.update", TargetKind: "monitoring_config", TargetID: item.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"name": item.Name, "plugin": item.Plugin, "enabled": item.Enabled, "revision": item.Revision, "has_secrets": hasSecrets},
		}); err != nil {
			return Config{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return item, nil
	})
	if err != nil {
		return Config{}, mapTxError(err)
	}
	return updated, nil
}

// DeleteConfig removes a monitoring collection config.
func (s *Service) DeleteConfig(ctx context.Context, workspaceID, configID, actorKind, actorID string, meta RequestMeta) error {
	if _, err := uuid.Parse(configID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config_id"})
	}
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM monitoring_configs WHERE workspace_id = $1 AND id = $2`, workspaceID, configID)
		if err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		if tag.RowsAffected() == 0 {
			return v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "monitoring.config.delete", TargetKind: "monitoring_config", TargetID: configID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
		}); err != nil {
			return v1.NewAPIError(v1.ErrInternal, nil)
		}
		return nil
	})
	return mapTxError(err)
}

func configHasSecrets(plugin, mode string, formValues map[string]any, effectiveTOML string) bool {
	if mode == "form" && FormContainsSecrets(plugin, formValues) {
		return true
	}
	return TOMLContainsSecrets(plugin, effectiveTOML)
}

func (s *Service) sealForStorage(plugin string, formValues map[string]any, effectiveTOML string, hasSecrets bool) ([]byte, map[string]any, string, error) {
	if !hasSecrets {
		return nil, formValues, effectiveTOML, nil
	}
	if s.vault == nil {
		return nil, nil, "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}
	raw, err := json.Marshal(sealedConfigPayload{FormValues: formValues, RawTOML: effectiveTOML})
	if err != nil {
		return nil, nil, "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	sealed, err := s.vault.Seal(raw)
	if err != nil {
		return nil, nil, "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	return sealed, MaskFormValues(plugin, formValues), RedactTOML(plugin, effectiveTOML), nil
}

func (s *Service) openSealedPayload(ciphertext []byte) (sealedConfigPayload, error) {
	plain, err := s.vault.Open(ciphertext)
	if err != nil {
		return sealedConfigPayload{}, err
	}
	var payload sealedConfigPayload
	if err := json.Unmarshal(plain, &payload); err != nil {
		return sealedConfigPayload{}, err
	}
	return payload, nil
}

func mergePreservedSecrets(in ConfigInput, existing sealedConfigPayload) (ConfigInput, error) {
	mode := strings.TrimSpace(in.Mode)
	if mode == "" {
		mode = "form"
	}
	if mode == "form" && existing.FormValues != nil {
		if in.FormValues == nil {
			in.FormValues = map[string]any{}
		}
		for k := range SecretFieldKeys(in.Plugin) {
			cur, present := in.FormValues[k]
			curStr := strings.TrimSpace(fmt.Sprint(cur))
			if !present || cur == nil || curStr == "" || curStr == SecretMask {
				if prev, ok := existing.FormValues[k]; ok {
					in.FormValues[k] = prev
				}
			}
		}
	}
	if mode == "raw" {
		restored, err := RestoreMaskedTOMLSecrets(in.Plugin, in.RawTOML, existing.RawTOML)
		if err != nil {
			return in, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "raw_toml", "reason": "masked_secret_placeholder"})
		}
		in.RawTOML = restored
	}
	return in, nil
}

func (s *Service) normalizeConfigInput(in ConfigInput) (
	name, scopeKind string, scopeIDPtr *string, mode string, enabled bool,
	interval int, labels map[string]string, formValues map[string]any, effectiveTOML string, err error,
) {
	name = strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		err = v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
		return
	}
	scopeKind = strings.TrimSpace(in.ScopeKind)
	if scopeKind == "" {
		scopeKind = "workspace"
	}
	switch scopeKind {
	case "workspace":
		scopeIDPtr = nil
	case "machine", "cluster", "app":
		sid := strings.TrimSpace(in.ScopeID)
		if _, parseErr := uuid.Parse(sid); parseErr != nil {
			err = v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
			return
		}
		scopeIDPtr = &sid
	default:
		err = v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_kind"})
		return
	}

	mode = strings.TrimSpace(in.Mode)
	if mode == "" {
		mode = "form"
	}
	enabled = true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	interval = in.IntervalSeconds
	if interval == 0 {
		interval = 15
	}
	labels = sanitizeLabels(in.Labels)
	formValues = in.FormValues
	if formValues == nil {
		formValues = map[string]any{}
	}
	effectiveTOML, valErr := ValidateConfig(in.Plugin, mode, interval, labels, formValues, in.RawTOML)
	if valErr != nil {
		err = v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config", "reason": valErr.Error()})
		return
	}
	if ContainsUnresolvedSecretMask(in.Plugin, mode, formValues, effectiveTOML) {
		err = v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "config", "reason": "masked_secret_placeholder"})
		return
	}
	return
}

func scanConfig(row sqlkit.Scanner) (Config, error) {
	var item Config
	var rawLabels, rawForm []byte
	if err := row.Scan(
		&item.ID, &item.WorkspaceID, &item.Name, &item.ScopeKind, &item.ScopeID,
		&item.Plugin, &item.Mode, &item.Enabled, &item.IntervalSeconds,
		&rawLabels, &rawForm, &item.RawTOML, &item.HasSecrets, &item.Revision,
		&item.CreatedAt, &item.UpdatedAt,
	); err != nil {
		return Config{}, err
	}
	item.Labels = sqlkit.UnmarshalJSONOr(rawLabels, map[string]string{})
	item.FormValues = sqlkit.UnmarshalJSONOr(rawForm, map[string]any{})
	// Apply defensive redaction on read so legacy rows never expose plaintext credentials.
	if !item.HasSecrets && (FormContainsSecrets(item.Plugin, item.FormValues) || TOMLContainsSecrets(item.Plugin, item.RawTOML)) {
		item.HasSecrets = true
	}
	item.FormValues = MaskFormValues(item.Plugin, item.FormValues)
	item.RawTOML = RedactTOML(item.Plugin, item.RawTOML)
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}
