package bot

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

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
		return "", internalErr()
	}
	hint := "bot_webhook:" + truncateRunes(strings.TrimSpace(name), 96)
	secretID, err := sqlkit.QueryScalar[string](ctx, tx, `
		INSERT INTO secrets (workspace_id, purpose, key_hint, ciphertext, key_version, secret_version)
		VALUES ($1, 'bot_webhook', $2, $3, $4, $5)
		RETURNING id::text`,
		workspaceID, hint, sealed, s.vault.Version(), secretVersion)
	if err != nil {
		return "", internalErr()
	}
	return secretID, nil
}

func (s *Service) openWebhookSecret(ctx context.Context, q sqlkit.Querier, workspaceID, secretID string) (string, error) {
	if s.vault == nil {
		return "", unavailable()
	}
	ciphertext, err := sqlkit.QueryScalar[[]byte](ctx, q, `
		SELECT ciphertext FROM secrets
		WHERE workspace_id = $1 AND id = $2 AND purpose = 'bot_webhook' AND cleared_at IS NULL`,
		workspaceID, secretID)
	if err != nil {
		return "", unavailable()
	}
	plain, err := s.vault.Open(ciphertext)
	if err != nil {
		return "", unavailable()
	}
	return string(plain), nil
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
		return WebhookWithSecret{}, internalErr()
	}
	now := s.now().UTC()
	updated, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (webhookRow, error) {
		current, err := sqlkit.QueryOneOrNotFound(ctx, tx, notFound("webhook"), `
			SELECT `+webhookColumns+`
			FROM agent_bot_webhooks
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			FOR UPDATE`, scanWebhookRow, workspaceID, agentID, webhookID)
		if err != nil {
			return webhookRow{}, mapAPITxErr(err, false)
		}

		nextSecretVersion := current.SecretVersion + 1
		newSecretID, err := s.storeWebhookSecretTx(ctx, tx, workspaceID, current.Name, plaintextSecret, nextSecretVersion)
		if err != nil {
			return webhookRow{}, err
		}
		row, err := sqlkit.QueryOne(ctx, tx, `
			UPDATE agent_bot_webhooks
			SET secret_id = $4::uuid, secret_version = $5, version = version + 1, updated_at = $6
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+webhookColumns,
			scanWebhookRow, workspaceID, agentID, webhookID, newSecretID, nextSecretVersion, now)
		if err != nil {
			return webhookRow{}, internalErr()
		}
		if _, err := tx.Exec(ctx, `
			UPDATE secrets SET cleared_at = $3, updated_at = $3
			WHERE workspace_id = $1 AND id = $2 AND cleared_at IS NULL`,
			workspaceID, current.SecretID, now); err != nil {
			return webhookRow{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.webhook.secret_rotated", map[string]any{
			"webhook_id":     row.ID,
			"secret_version": row.SecretVersion,
		}, meta); err != nil {
			return webhookRow{}, err
		}
		return row, nil
	})
	if err != nil {
		return WebhookWithSecret{}, err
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
	if err := s.withAPITx(ctx, func(tx pgx.Tx) error {
		secretID, err := sqlkit.QueryScalar[string](ctx, tx, `
			DELETE FROM agent_bot_webhooks
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING secret_id::text`, workspaceID, agentID, webhookID)
		if sqlkit.IsNotFound(err) {
			return notFound("webhook")
		}
		if err != nil {
			return unavailable()
		}
		if _, err := tx.Exec(ctx, `
			UPDATE secrets SET cleared_at = $3, updated_at = $3
			WHERE workspace_id = $1 AND id = $2 AND cleared_at IS NULL`,
			workspaceID, secretID, now); err != nil {
			return internalErr()
		}
		return writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.webhook.deleted", map[string]any{
			"webhook_id": webhookID,
		}, meta)
	}); err != nil {
		return err
	}

	s.emitWebhookUpdated(ctx, workspaceID, actor.eventSource(), Webhook{
		ID: webhookID, WorkspaceID: workspaceID, AgentID: agentID,
	}, "deleted", meta)
	return nil
}
