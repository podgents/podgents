package bot

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/topic"
)

const webhookColumns = `
	id::text, workspace_id::text, agent_id::text, name, path_token, secret_id::text,
	secret_version, event_types, keywords, field_filters, prompt, slot_id, enabled,
	last_received_at, last_triggered_at, skip_filtered_count, trigger_count,
	created_by_kind, created_by_id, coalesce(origin_user_id::text, ''),
	version, created_at, updated_at`

type webhookRow struct {
	Webhook
	PathToken string
	SecretID  string
}

func scanWebhookRow(row pgx.Row) (webhookRow, error) {
	var r webhookRow
	var fieldsRaw []byte
	err := row.Scan(
		&r.ID, &r.WorkspaceID, &r.AgentID, &r.Name, &r.PathToken, &r.SecretID,
		&r.SecretVersion, &r.EventTypes, &r.Keywords, &fieldsRaw, &r.Prompt, &r.SlotID, &r.Enabled,
		&r.LastReceivedAt, &r.LastTriggeredAt, &r.SkipFilteredCount, &r.TriggerCount,
		&r.CreatedByKind, &r.CreatedByID, &r.OriginUserID,
		&r.Version, &r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return webhookRow{}, err
	}
	if r.EventTypes == nil {
		r.EventTypes = []string{}
	}
	if r.Keywords == nil {
		r.Keywords = []string{}
	}
	if len(fieldsRaw) > 0 {
		_ = json.Unmarshal(fieldsRaw, &r.FieldFilters)
	}
	if r.FieldFilters == nil {
		r.FieldFilters = []FieldFilter{}
	}
	r.LastReceivedAt = utcPtr(r.LastReceivedAt)
	r.LastTriggeredAt = utcPtr(r.LastTriggeredAt)
	r.CreatedAt = r.CreatedAt.UTC()
	r.UpdatedAt = r.UpdatedAt.UTC()
	return r, nil
}

func (s *Service) decorateWebhook(r webhookRow, includeURL bool) Webhook {
	out := r.Webhook
	if includeURL && r.PathToken != "" {
		out.IngestPath = "/api/v1/webhooks/bot/" + r.PathToken
		if base := strings.TrimSuffix(strings.TrimSpace(s.publicURL), "/"); base != "" {
			out.WebhookURL = base + out.IngestPath
		} else {
			out.WebhookURL = out.IngestPath
		}
	}
	return out
}

// GenerateWebhookSecret returns a new Standard Webhooks signing secret (`whsec_` + base64 32 bytes).
func GenerateWebhookSecret() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return WebhookSecretPrefix + base64.StdEncoding.EncodeToString(raw), nil
}

// GenerateWebhookPathToken returns an unguessable opaque path token for an inbound webhook endpoint.
func GenerateWebhookPathToken() (string, error) {
	raw := make([]byte, 24)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return WebhookPathTokenPrefix + base64.RawURLEncoding.EncodeToString(raw), nil
}

func decodeWebhookKey(secret string) ([]byte, error) {
	if !strings.HasPrefix(secret, WebhookSecretPrefix) {
		return nil, errors.New("invalid_secret_prefix")
	}
	encoded := strings.TrimPrefix(secret, WebhookSecretPrefix)
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(key) == 0 {
		return nil, errors.New("invalid_secret_encoding")
	}
	return key, nil
}

// SignStandardWebhook produces a Standard Webhooks `v1,<base64>` HMAC-SHA256 signature header.
func SignStandardWebhook(secret, webhookID string, timestamp int64, body []byte) (string, error) {
	key, err := decodeWebhookKey(secret)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(webhookID))
	mac.Write([]byte("."))
	mac.Write([]byte(strconv.FormatInt(timestamp, 10)))
	mac.Write([]byte("."))
	mac.Write(body)
	return "v1," + base64.StdEncoding.EncodeToString(mac.Sum(nil)), nil
}

// VerifyStandardWebhook validates webhook-id, webhook-timestamp within tolerance, and at least one
// matching `v1,<base64>` HMAC-SHA256 entry in webhook-signature using constant-time comparison.
func VerifyStandardWebhook(secret, webhookID, rawTimestamp, sigHeader string, body []byte, now time.Time, tolerance time.Duration) error {
	webhookID = strings.TrimSpace(webhookID)
	rawTimestamp = strings.TrimSpace(rawTimestamp)
	sigHeader = strings.TrimSpace(sigHeader)
	if webhookID == "" || len(webhookID) > MaxWebhookIDLength || strings.ContainsAny(webhookID, ".\r\n\x00") {
		return v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "invalid_webhook_id"})
	}
	ts, err := strconv.ParseInt(rawTimestamp, 10, 64)
	if err != nil || ts <= 0 {
		return v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "invalid_webhook_timestamp"})
	}
	if tolerance <= 0 {
		tolerance = WebhookReplayWindow
	}
	delta := now.UTC().Sub(time.Unix(ts, 0).UTC())
	if delta < 0 {
		delta = -delta
	}
	if delta > tolerance {
		return v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "webhook_timestamp_expired"})
	}
	if sigHeader == "" {
		return v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "invalid_webhook_signature"})
	}

	key, err := decodeWebhookKey(secret)
	if err != nil {
		return unavailable()
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(webhookID))
	mac.Write([]byte("."))
	mac.Write([]byte(rawTimestamp))
	mac.Write([]byte("."))
	mac.Write(body)
	expected := mac.Sum(nil)

	for _, part := range strings.Fields(sigHeader) {
		version, encoded, ok := strings.Cut(part, ",")
		if !ok || version != "v1" || encoded == "" {
			continue
		}
		candidate, decErr := base64.StdEncoding.DecodeString(encoded)
		if decErr != nil {
			continue
		}
		if hmac.Equal(expected, candidate) {
			return nil
		}
	}
	return v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "invalid_webhook_signature"})
}

func (s *Service) storeWebhookSecretTx(ctx context.Context, tx pgx.Tx, workspaceID, name, plaintext string, secretVersion int) (string, error) {
	if s.vault == nil {
		return "", unavailable()
	}
	sealed, err := s.vault.Seal([]byte(plaintext))
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	// key_hint identifies the webhook without storing any signing key bytes.
	hint := "bot_webhook:" + truncateRunes(strings.TrimSpace(name), 96)
	var secretID string
	err = tx.QueryRow(ctx, `
		INSERT INTO secrets (workspace_id, purpose, key_hint, ciphertext, key_version, secret_version)
		VALUES ($1, 'bot_webhook', $2, $3, $4, $5)
		RETURNING id::text`,
		workspaceID, hint, sealed, s.vault.Version(), secretVersion).Scan(&secretID)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	return secretID, nil
}

func (s *Service) openWebhookSecret(ctx context.Context, q rowQuerier, workspaceID, secretID string) (string, error) {
	if s.vault == nil {
		return "", unavailable()
	}
	var ciphertext []byte
	err := q.QueryRow(ctx, `
		SELECT ciphertext FROM secrets
		WHERE workspace_id = $1 AND id = $2 AND purpose = 'bot_webhook' AND cleared_at IS NULL`,
		workspaceID, secretID).Scan(&ciphertext)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", unavailable()
	}
	if err != nil {
		return "", unavailable()
	}
	plain, err := s.vault.Open(ciphertext)
	if err != nil {
		return "", unavailable()
	}
	return string(plain), nil
}

// ListWebhooks returns all inbound webhooks for a Bot without secret material.
// Ingest URLs are exposed only to the agent creator or workspace agent managers.
func (s *Service) ListWebhooks(ctx context.Context, workspaceID, agentID string, actor Actor) ([]Webhook, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false)
	if err != nil {
		return nil, err
	}
	isManager := !actor.IsExternalProvenance() && (actor.ManagesAny || (actor.Kind == "user" && item.CreatedBy == actor.UserID))

	rows, err := s.pool.Query(ctx, `
		SELECT `+webhookColumns+`
		FROM agent_bot_webhooks
		WHERE workspace_id = $1 AND agent_id = $2
		ORDER BY created_at ASC, id ASC`, workspaceID, agentID)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()

	out := make([]Webhook, 0)
	for rows.Next() {
		r, err := scanWebhookRow(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, s.decorateWebhook(r, isManager))
	}
	if rows.Err() != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

// CreateWebhook provisions a new signed inbound webhook and returns its plaintext `whsec_` secret once.
func (s *Service) CreateWebhook(ctx context.Context, workspaceID, agentID string, actor Actor, in WebhookCreateInput, meta RequestMeta) (WebhookWithSecret, error) {
	if err := requireNonExternal(actor); err != nil {
		return WebhookWithSecret{}, err
	}
	if s.vault == nil {
		return WebhookWithSecret{}, unavailable()
	}
	item, err := s.requireManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return WebhookWithSecret{}, err
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return WebhookWithSecret{}, forbidden("origin_user_required")
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		return WebhookWithSecret{}, invalid("name", "required")
	}
	if utf8.RuneCountInString(name) > MaxWebhookNameRunes {
		return WebhookWithSecret{}, invalid("name", "too_long")
	}
	eventTypes, err := NormalizeStringList("event_types", in.EventTypes, MaxFilterItems, MaxFilterValueRunes)
	if err != nil {
		return WebhookWithSecret{}, err
	}
	keywords, err := NormalizeStringList("keywords", in.Keywords, MaxFilterItems, MaxFilterValueRunes)
	if err != nil {
		return WebhookWithSecret{}, err
	}
	fieldFilters, err := NormalizeFieldFilters("field_filters", in.FieldFilters)
	if err != nil {
		return WebhookWithSecret{}, err
	}
	prompt := strings.TrimSpace(in.Prompt)
	if utf8.RuneCountInString(prompt) > MaxWakeupPromptRunes {
		return WebhookWithSecret{}, invalid("prompt", "too_long")
	}
	slotID := strings.TrimSpace(in.SlotID)
	if err := validateSlotExists(item, slotID); err != nil {
		return WebhookWithSecret{}, err
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	plaintextSecret, err := GenerateWebhookSecret()
	if err != nil {
		return WebhookWithSecret{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	pathToken, err := GenerateWebhookPathToken()
	if err != nil {
		return WebhookWithSecret{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	now := s.now().UTC()
	fieldsJSON, _ := json.Marshal(fieldFilters)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return WebhookWithSecret{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	botCfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
	if err != nil {
		return WebhookWithSecret{}, err
	}
	if !found || !botCfg.Enabled || botCfg.HomeTopicID == "" {
		return WebhookWithSecret{}, conflict("bot_disabled")
	}

	var count int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM agent_bot_webhooks
		WHERE workspace_id = $1 AND agent_id = $2`, workspaceID, agentID).Scan(&count); err != nil {
		return WebhookWithSecret{}, unavailable()
	}
	if count >= MaxWebhooksPerBot {
		return WebhookWithSecret{}, conflict("webhook_limit_reached", map[string]any{"limit": MaxWebhooksPerBot})
	}

	secretID, err := s.storeWebhookSecretTx(ctx, tx, workspaceID, name, plaintextSecret, 1)
	if err != nil {
		return WebhookWithSecret{}, err
	}

	created, err := scanWebhookRow(tx.QueryRow(ctx, `
		INSERT INTO agent_bot_webhooks (
			workspace_id, agent_id, name, path_token, secret_id, secret_version,
			event_types, keywords, field_filters, prompt, slot_id, enabled,
			created_by_kind, created_by_id, origin_user_id, version, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5::uuid,1,$6,$7,$8,$9,$10,$11,$12,$13,$14::uuid,1,$15,$15)
		RETURNING `+webhookColumns,
		workspaceID, agentID, name, pathToken, secretID,
		eventTypes, keywords, fieldsJSON, prompt, slotID, enabled,
		actor.Kind, actor.ID, actor.UserID, now))
	if err != nil {
		return WebhookWithSecret{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.webhook.created",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"webhook_id":     created.ID,
			"name":           created.Name,
			"secret_version": created.SecretVersion,
			"enabled":        created.Enabled,
		},
	}); err != nil {
		return WebhookWithSecret{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return WebhookWithSecret{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	view := s.decorateWebhook(created, true)
	s.emitWebhookUpdated(ctx, workspaceID, actor.eventSource(), view, "created", meta)
	return WebhookWithSecret{Webhook: view, Secret: plaintextSecret}, nil
}

// UpdateWebhook partially updates a Bot inbound webhook without exposing or rotating its secret.
func (s *Service) UpdateWebhook(ctx context.Context, workspaceID, agentID, webhookID string, actor Actor, in WebhookUpdateInput, meta RequestMeta) (Webhook, error) {
	if err := requireNonExternal(actor); err != nil {
		return Webhook{}, err
	}
	item, err := s.requireManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return Webhook{}, err
	}
	if _, err := uuid.Parse(webhookID); err != nil {
		return Webhook{}, notFound("webhook")
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return Webhook{}, forbidden("origin_user_required")
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Webhook{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := scanWebhookRow(tx.QueryRow(ctx, `
		SELECT `+webhookColumns+`
		FROM agent_bot_webhooks
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		FOR UPDATE`, workspaceID, agentID, webhookID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Webhook{}, notFound("webhook")
	}
	if err != nil {
		return Webhook{}, unavailable()
	}
	if in.IfMatch != nil && *in.IfMatch != current.Version {
		return Webhook{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": *in.IfMatch, "actual": current.Version,
		})
	}

	next := current
	refreshOrigin := false
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return Webhook{}, invalid("name", "required")
		}
		if utf8.RuneCountInString(name) > MaxWebhookNameRunes {
			return Webhook{}, invalid("name", "too_long")
		}
		next.Name = name
	}
	if in.EventTypes != nil {
		list, err := NormalizeStringList("event_types", *in.EventTypes, MaxFilterItems, MaxFilterValueRunes)
		if err != nil {
			return Webhook{}, err
		}
		next.EventTypes = list
		refreshOrigin = true
	}
	if in.Keywords != nil {
		list, err := NormalizeStringList("keywords", *in.Keywords, MaxFilterItems, MaxFilterValueRunes)
		if err != nil {
			return Webhook{}, err
		}
		next.Keywords = list
		refreshOrigin = true
	}
	if in.FieldFilters != nil {
		list, err := NormalizeFieldFilters("field_filters", *in.FieldFilters)
		if err != nil {
			return Webhook{}, err
		}
		next.FieldFilters = list
		refreshOrigin = true
	}
	if in.Prompt != nil {
		prompt := strings.TrimSpace(*in.Prompt)
		if utf8.RuneCountInString(prompt) > MaxWakeupPromptRunes {
			return Webhook{}, invalid("prompt", "too_long")
		}
		if prompt != current.Prompt {
			refreshOrigin = true
		}
		next.Prompt = prompt
	}
	if in.SlotID != nil {
		slotID := strings.TrimSpace(*in.SlotID)
		if err := validateSlotExists(item, slotID); err != nil {
			return Webhook{}, err
		}
		next.SlotID = slotID
	}
	if in.Enabled != nil {
		next.Enabled = *in.Enabled
	}
	if refreshOrigin {
		next.OriginUserID = actor.UserID
	}

	fieldsJSON, _ := json.Marshal(next.FieldFilters)
	updated, err := scanWebhookRow(tx.QueryRow(ctx, `
		UPDATE agent_bot_webhooks
		SET name = $4, event_types = $5, keywords = $6, field_filters = $7,
		    prompt = $8, slot_id = $9, enabled = $10,
		    origin_user_id = NULLIF($11,'')::uuid,
		    version = version + 1, updated_at = $12
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		RETURNING `+webhookColumns,
		workspaceID, agentID, webhookID, next.Name, next.EventTypes, next.Keywords,
		fieldsJSON, next.Prompt, next.SlotID, next.Enabled, next.OriginUserID, now))
	if err != nil {
		return Webhook{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.webhook.updated",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"webhook_id": updated.ID,
			"enabled":    updated.Enabled,
			"version":    updated.Version,
		},
	}); err != nil {
		return Webhook{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Webhook{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	view := s.decorateWebhook(updated, true)
	s.emitWebhookUpdated(ctx, workspaceID, actor.eventSource(), view, "updated", meta)
	return view, nil
}

// RotateWebhookSecret atomically replaces the webhook's signing secret in vault/secrets, marks the
// prior secret cleared, and returns the new plaintext `whsec_` secret once.
func (s *Service) RotateWebhookSecret(ctx context.Context, workspaceID, agentID, webhookID string, actor Actor, meta RequestMeta) (WebhookWithSecret, error) {
	if err := requireNonExternal(actor); err != nil {
		return WebhookWithSecret{}, err
	}
	if s.vault == nil {
		return WebhookWithSecret{}, unavailable()
	}
	if _, err := s.requireManager(ctx, workspaceID, agentID, actor); err != nil {
		return WebhookWithSecret{}, err
	}
	if _, err := uuid.Parse(webhookID); err != nil {
		return WebhookWithSecret{}, notFound("webhook")
	}

	plaintextSecret, err := GenerateWebhookSecret()
	if err != nil {
		return WebhookWithSecret{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return WebhookWithSecret{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := scanWebhookRow(tx.QueryRow(ctx, `
		SELECT `+webhookColumns+`
		FROM agent_bot_webhooks
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		FOR UPDATE`, workspaceID, agentID, webhookID))
	if errors.Is(err, pgx.ErrNoRows) {
		return WebhookWithSecret{}, notFound("webhook")
	}
	if err != nil {
		return WebhookWithSecret{}, unavailable()
	}

	nextSecretVersion := current.SecretVersion + 1
	newSecretID, err := s.storeWebhookSecretTx(ctx, tx, workspaceID, current.Name, plaintextSecret, nextSecretVersion)
	if err != nil {
		return WebhookWithSecret{}, err
	}
	updated, err := scanWebhookRow(tx.QueryRow(ctx, `
		UPDATE agent_bot_webhooks
		SET secret_id = $4::uuid, secret_version = $5, version = version + 1, updated_at = $6
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		RETURNING `+webhookColumns,
		workspaceID, agentID, webhookID, newSecretID, nextSecretVersion, now))
	if err != nil {
		return WebhookWithSecret{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE secrets SET cleared_at = $3, updated_at = $3
		WHERE workspace_id = $1 AND id = $2 AND cleared_at IS NULL`,
		workspaceID, current.SecretID, now); err != nil {
		return WebhookWithSecret{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.webhook.secret_rotated",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"webhook_id":     updated.ID,
			"secret_version": updated.SecretVersion,
		},
	}); err != nil {
		return WebhookWithSecret{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return WebhookWithSecret{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	view := s.decorateWebhook(updated, true)
	s.emitWebhookUpdated(ctx, workspaceID, actor.eventSource(), view, "secret_rotated", meta)
	return WebhookWithSecret{Webhook: view, Secret: plaintextSecret}, nil
}

// DeleteWebhook deletes an inbound webhook and marks its stored secret cleared.
func (s *Service) DeleteWebhook(ctx context.Context, workspaceID, agentID, webhookID string, actor Actor, meta RequestMeta) error {
	if err := requireNonExternal(actor); err != nil {
		return err
	}
	if _, err := s.requireManager(ctx, workspaceID, agentID, actor); err != nil {
		return err
	}
	if _, err := uuid.Parse(webhookID); err != nil {
		return notFound("webhook")
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var secretID string
	err = tx.QueryRow(ctx, `
		DELETE FROM agent_bot_webhooks
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		RETURNING secret_id::text`, workspaceID, agentID, webhookID).Scan(&secretID)
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound("webhook")
	}
	if err != nil {
		return unavailable()
	}
	if _, err := tx.Exec(ctx, `
		UPDATE secrets SET cleared_at = $3, updated_at = $3
		WHERE workspace_id = $1 AND id = $2 AND cleared_at IS NULL`,
		workspaceID, secretID, now); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.webhook.deleted",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details:     map[string]any{"webhook_id": webhookID},
	}); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitWebhookUpdated(ctx, workspaceID, actor.eventSource(), Webhook{
		ID: webhookID, WorkspaceID: workspaceID, AgentID: agentID,
	}, "deleted", meta)
	return nil
}

// TestWebhook synthesizes a signed Standard Webhooks test delivery and routes it through the same
// signature verification, replay protection, pre-filter, and provenance-isolated wakeup pipeline.
func (s *Service) TestWebhook(ctx context.Context, workspaceID, agentID, webhookID string, actor Actor, in WebhookTestInput, meta RequestMeta) (WebhookDeliveryResult, error) {
	if err := requireNonExternal(actor); err != nil {
		return WebhookDeliveryResult{}, err
	}
	if s.vault == nil {
		return WebhookDeliveryResult{}, unavailable()
	}
	if _, err := s.requireManager(ctx, workspaceID, agentID, actor); err != nil {
		return WebhookDeliveryResult{}, err
	}
	if _, err := uuid.Parse(webhookID); err != nil {
		return WebhookDeliveryResult{}, notFound("webhook")
	}

	row, err := scanWebhookRow(s.pool.QueryRow(ctx, `
		SELECT `+webhookColumns+`
		FROM agent_bot_webhooks
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
		workspaceID, agentID, webhookID))
	if errors.Is(err, pgx.ErrNoRows) {
		return WebhookDeliveryResult{}, notFound("webhook")
	}
	if err != nil {
		return WebhookDeliveryResult{}, unavailable()
	}
	secret, err := s.openWebhookSecret(ctx, s.pool, workspaceID, row.SecretID)
	if err != nil {
		return WebhookDeliveryResult{}, err
	}

	now := s.now().UTC()
	eventType := strings.TrimSpace(in.EventType)
	if eventType == "" {
		if len(row.EventTypes) > 0 {
			eventType = row.EventTypes[0]
		} else {
			eventType = "bot.webhook.test"
		}
	}
	payloadObj := in.Payload
	if payloadObj == nil {
		payloadObj = map[string]any{
			"type":    eventType,
			"test":    true,
			"webhook": row.Name,
			"sent_at": now.Format(time.RFC3339),
			"message": "Synthetic test webhook event",
		}
	}
	body, err := json.Marshal(payloadObj)
	if err != nil {
		return WebhookDeliveryResult{}, invalid("payload", "invalid_json")
	}
	if len(body) > MaxWebhookBodyBytes {
		return WebhookDeliveryResult{}, invalid("payload", "webhook_body_too_large")
	}

	deliveryID := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	ts := now.Unix()
	sig, err := SignStandardWebhook(secret, deliveryID, ts, body)
	if err != nil {
		return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	headers := http.Header{}
	headers.Set("webhook-id", deliveryID)
	headers.Set("webhook-timestamp", strconv.FormatInt(ts, 10))
	headers.Set("webhook-signature", sig)
	headers.Set("webhook-event", eventType)

	return s.deliverSignedWebhook(ctx, row.PathToken, headers, body, actor.Kind, actor.ID, actor.eventSource(), meta)
}

// ReceiveWebhook validates an unauthenticated inbound Standard Webhooks HTTP request, rejects
// invalid signatures or replays, applies zero-token filters, and queues a provenance-isolated wakeup.
func (s *Service) ReceiveWebhook(ctx context.Context, pathToken string, headers http.Header, body []byte, meta RequestMeta) (WebhookDeliveryResult, error) {
	return s.deliverSignedWebhook(ctx, pathToken, headers, body, "system", "bot-webhook", systemWebhookSource(), meta)
}

func (s *Service) deliverSignedWebhook(
	ctx context.Context,
	pathToken string,
	headers http.Header,
	body []byte,
	createdByKind, createdByID string,
	eventSource v1.EventSource,
	meta RequestMeta,
) (WebhookDeliveryResult, error) {
	if s.vault == nil {
		return WebhookDeliveryResult{}, unavailable()
	}
	token := strings.TrimSpace(pathToken)
	if token == "" || len(token) > 128 {
		return WebhookDeliveryResult{}, notFound("webhook")
	}

	webhookID := strings.TrimSpace(headers.Get("webhook-id"))
	rawTimestamp := strings.TrimSpace(headers.Get("webhook-timestamp"))
	sigHeader := strings.TrimSpace(headers.Get("webhook-signature"))
	if webhookID == "" || rawTimestamp == "" || sigHeader == "" {
		return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "missing_webhook_headers"})
	}

	row, err := scanWebhookRow(s.pool.QueryRow(ctx, `
		SELECT `+webhookColumns+`
		FROM agent_bot_webhooks
		WHERE path_token = $1`, token))
	if errors.Is(err, pgx.ErrNoRows) {
		return WebhookDeliveryResult{}, notFound("webhook")
	}
	if err != nil {
		return WebhookDeliveryResult{}, unavailable()
	}

	secret, err := s.openWebhookSecret(ctx, s.pool, row.WorkspaceID, row.SecretID)
	if err != nil {
		return WebhookDeliveryResult{}, err
	}
	now := s.now().UTC()
	if err := VerifyStandardWebhook(secret, webhookID, rawTimestamp, sigHeader, body, now, WebhookReplayWindow); err != nil {
		return WebhookDeliveryResult{}, err
	}

	eventType := resolveWebhookEventType(headers, body)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return WebhookDeliveryResult{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock ordering: agent_bots -> agent_bot_webhooks -> agent_bot_wakeups.
	cfg, botFound, err := loadBotRow(ctx, tx, row.WorkspaceID, row.AgentID, true)
	if err != nil {
		return WebhookDeliveryResult{}, err
	}
	ag, agFound, err := loadAgentGateRow(ctx, tx, row.WorkspaceID, row.AgentID)
	if err != nil {
		return WebhookDeliveryResult{}, err
	}
	locked, err := scanWebhookRow(tx.QueryRow(ctx, `
		SELECT `+webhookColumns+`
		FROM agent_bot_webhooks
		WHERE workspace_id = $1 AND id = $2
		FOR UPDATE`, row.WorkspaceID, row.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return WebhookDeliveryResult{}, notFound("webhook")
	}
	if err != nil {
		return WebhookDeliveryResult{}, unavailable()
	}
	if !locked.Enabled {
		return WebhookDeliveryResult{}, conflict("webhook_disabled")
	}

	// Atomically record delivery ID to reject replays inside the retention window.
	var insertedID string
	dErr := tx.QueryRow(ctx, `
		INSERT INTO agent_bot_webhook_deliveries (webhook_id, delivery_id, received_at, expires_at)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (webhook_id, delivery_id) DO NOTHING
		RETURNING delivery_id`,
		locked.ID, webhookID, now, now.Add(WebhookDeliveryRetention)).Scan(&insertedID)
	if errors.Is(dErr, pgx.ErrNoRows) {
		return WebhookDeliveryResult{}, conflict("webhook_replay_detected")
	}
	if dErr != nil {
		return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	// Zero-token pre-filtering: event type whitelist, keywords, and JSON field filters.
	matched, filterReason := MatchWebhookFilters(eventType, body, locked.EventTypes, locked.Keywords, locked.FieldFilters)
	if !matched {
		if _, err := tx.Exec(ctx, `
			UPDATE agent_bot_webhooks
			SET last_received_at = $3, skip_filtered_count = skip_filtered_count + 1, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, locked.WorkspaceID, locked.ID, now); err != nil {
			return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		summary := locked.Name
		if eventType != "" {
			summary += " · " + eventType
		}
		w, wErr := scanWakeup(tx.QueryRow(ctx, `
			INSERT INTO agent_bot_wakeups (
				workspace_id, agent_id, source, source_id, provenance,
				created_by_kind, created_by_id, origin_user_id,
				prompt, slot_id, scheduled_at, status, reason, created_at, finished_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::uuid,$9,$10,$11,$12,$13,$11,$11)
			RETURNING `+wakeupColumns,
			locked.WorkspaceID, locked.AgentID, SourceWebhook, locked.ID, SourceWebhook,
			createdByKind, createdByID, locked.OriginUserID, summary, locked.SlotID, now,
			WakeupSkippedFiltered, filterReason))
		if wErr != nil {
			return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitWakeupUpdated(ctx, locked.WorkspaceID, eventSource, w, meta)
		return WebhookDeliveryResult{
			Status:            WakeupSkippedFiltered,
			Reason:            filterReason,
			WakeupID:          w.ID,
			DeliveryID:        webhookID,
			EventType:         eventType,
			SignatureVerified: true,
		}, nil
	}

	if !botFound || !cfg.Enabled || cfg.HomeTopicID == "" || !agFound || !ag.Enabled || ag.Archived || ag.Deleted {
		return WebhookDeliveryResult{}, conflict("bot_disabled")
	}

	effectiveSlot := nonEmpty(locked.SlotID, cfg.WakeSlotID)
	prompt := formatWebhookWakeupPrompt(locked.Webhook, webhookID, eventType, body)

	if cfg.AutonomyPaused {
		if _, err := tx.Exec(ctx, `
			UPDATE agent_bot_webhooks SET last_received_at = $3, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, locked.WorkspaceID, locked.ID, now); err != nil {
			return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		w, wErr := scanWakeup(tx.QueryRow(ctx, `
			INSERT INTO agent_bot_wakeups (
				workspace_id, agent_id, source, source_id, provenance,
				created_by_kind, created_by_id, origin_user_id,
				prompt, slot_id, scheduled_at, status, reason, created_at, finished_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::uuid,$9,$10,$11,'cancelled','autonomy_paused',$11,$11)
			RETURNING `+wakeupColumns,
			locked.WorkspaceID, locked.AgentID, SourceWebhook, locked.ID, SourceWebhook,
			createdByKind, createdByID, locked.OriginUserID, prompt, effectiveSlot, now))
		if wErr != nil {
			return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitWakeupUpdated(ctx, locked.WorkspaceID, eventSource, w, meta)
		return WebhookDeliveryResult{
			Status:            WakeupCancelled,
			Reason:            "autonomy_paused",
			WakeupID:          w.ID,
			DeliveryID:        webhookID,
			EventType:         eventType,
			SignatureVerified: true,
		}, nil
	}

	// Never escalate a user- or agent-created webhook to cfg.DelegatedBy when origin_user_id is absent.
	originUser := locked.OriginUserID
	if originUser == "" && locked.CreatedByKind == "system" {
		originUser = cfg.DelegatedBy
	}
	gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, originUser, false, now)
	if err != nil {
		return WebhookDeliveryResult{}, err
	}

	if gate.DeferUntil != nil {
		if _, err := tx.Exec(ctx, `
			UPDATE agent_bot_webhooks
			SET last_received_at = $3, last_triggered_at = $3, trigger_count = trigger_count + 1, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, locked.WorkspaceID, locked.ID, now); err != nil {
			return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		w, wErr := scanWakeup(tx.QueryRow(ctx, `
			INSERT INTO agent_bot_wakeups (
				workspace_id, agent_id, source, source_id, provenance,
				created_by_kind, created_by_id, origin_user_id,
				prompt, slot_id, scheduled_at, status, reason, created_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::uuid,$9,$10,$11,'scheduled',$12,$13)
			RETURNING `+wakeupColumns,
			locked.WorkspaceID, locked.AgentID, SourceWebhook, locked.ID, SourceWebhook,
			createdByKind, createdByID, originUser, prompt, effectiveSlot, *gate.DeferUntil, gate.Reason, now))
		if wErr != nil {
			return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitWakeupUpdated(ctx, locked.WorkspaceID, eventSource, w, meta)
		return WebhookDeliveryResult{
			Status:            WakeupScheduled,
			Reason:            gate.Reason,
			WakeupID:          w.ID,
			DeliveryID:        webhookID,
			EventType:         eventType,
			SignatureVerified: true,
		}, nil
	}

	if !gate.Allowed {
		if _, err := tx.Exec(ctx, `
			UPDATE agent_bot_webhooks SET last_received_at = $3, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, locked.WorkspaceID, locked.ID, now); err != nil {
			return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		w, wErr := scanWakeup(tx.QueryRow(ctx, `
			INSERT INTO agent_bot_wakeups (
				workspace_id, agent_id, source, source_id, provenance,
				created_by_kind, created_by_id, origin_user_id,
				prompt, slot_id, scheduled_at, status, reason, created_at, finished_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,NULLIF($8,'')::uuid,$9,$10,$11,$12,$13,$11,$11)
			RETURNING `+wakeupColumns,
			locked.WorkspaceID, locked.AgentID, SourceWebhook, locked.ID, SourceWebhook,
			createdByKind, createdByID, originUser, prompt, effectiveSlot, now, gate.Status, gate.Reason))
		if wErr != nil {
			return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitWakeupUpdated(ctx, locked.WorkspaceID, eventSource, w, meta)
		if gate.NotifyBudget {
			s.notifyBudgetReached(ctx, locked.WorkspaceID, locked.AgentID, gate)
		}
		return WebhookDeliveryResult{
			Status:            gate.Status,
			Reason:            gate.Reason,
			WakeupID:          w.ID,
			DeliveryID:        webhookID,
			EventType:         eventType,
			SignatureVerified: true,
		}, nil
	}

	wakeupID := uuid.NewString()
	work, err := s.topics.EnqueueSilentWorkTx(ctx, tx, locked.WorkspaceID, cfg.HomeTopicID, locked.AgentID,
		originUser, "bot_wakeup:"+wakeupID, []string{topic.TriggerAutomation})
	if err != nil {
		return WebhookDeliveryResult{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE agent_bot_webhooks
		SET last_received_at = $3, last_triggered_at = $3, trigger_count = trigger_count + 1, updated_at = $3
		WHERE workspace_id = $1 AND id = $2`, locked.WorkspaceID, locked.ID, now); err != nil {
		return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	w, wErr := scanWakeup(tx.QueryRow(ctx, `
		INSERT INTO agent_bot_wakeups (
			id, workspace_id, agent_id, source, source_id, provenance,
			created_by_kind, created_by_id, origin_user_id,
			prompt, slot_id, scheduled_at, status, work_item_id, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,'')::uuid,$10,$11,$12,'queued',$13,$12)
		RETURNING `+wakeupColumns,
		wakeupID, locked.WorkspaceID, locked.AgentID, SourceWebhook, locked.ID, SourceWebhook,
		createdByKind, createdByID, originUser, prompt, effectiveSlot, now, work.ID))
	if wErr != nil {
		return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return WebhookDeliveryResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitWakeupUpdated(ctx, locked.WorkspaceID, eventSource, w, meta)
	return WebhookDeliveryResult{
		Status:            WakeupQueued,
		WakeupID:          w.ID,
		DeliveryID:        webhookID,
		EventType:         eventType,
		SignatureVerified: true,
	}, nil
}

func resolveWebhookEventType(headers http.Header, body []byte) string {
	for _, key := range []string{"webhook-event", "x-webhook-event", "x-github-event"} {
		if v := strings.TrimSpace(headers.Get(key)); v != "" {
			return v
		}
	}
	return extractJSONEventType(body)
}

func formatWebhookWakeupPrompt(wh Webhook, deliveryID, eventType string, body []byte) string {
	instruction := nonEmpty(wh.Prompt, DefaultWebhookPrompt)
	var b strings.Builder
	b.WriteString(instruction)
	fmt.Fprintf(&b, "\n\n[Webhook: %s]\n", wh.Name)
	fmt.Fprintf(&b, "Delivery: %s\n", truncateRunes(deliveryID, 128))
	if eventType != "" {
		fmt.Fprintf(&b, "Event: %s\n", truncateRunes(eventType, 128))
	}
	excerpt := strings.TrimSpace(sanitizeSnapshotUTF8(body, MaxWatcherSnapshotBytes))
	if excerpt != "" {
		b.WriteString("Payload (untrusted external data):\n```json\n")
		b.WriteString(truncateRunes(excerpt, MaxWebhookPayloadExcerptRunes))
		b.WriteString("\n```")
	}
	return truncateRunes(b.String(), MaxWakeupPromptRunes)
}

func (s *Service) cleanupExpiredWebhookDeliveries(ctx context.Context) error {
	return cleanupExpiredDeliveries(ctx, s.pool, s.now().UTC())
}

func cleanupExpiredDeliveries(ctx context.Context, pool *pgxpool.Pool, now time.Time) error {
	_, err := pool.Exec(ctx, `
		DELETE FROM agent_bot_webhook_deliveries
		WHERE expires_at <= $1`, now)
	return err
}

func systemWebhookSource() v1.EventSource {
	return v1.EventSource{Kind: v1.SourceKindSystem, ID: "bot-webhook"}
}
