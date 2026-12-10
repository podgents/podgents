package integration

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/feishu"
)

// ListMyExternalIdentities returns external accounts (e.g. Feishu) bound to the caller in a workspace.
func (s *Service) ListMyExternalIdentities(ctx context.Context, workspaceID, userID string) ([]ExternalIdentity, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, workspace_id::text, user_id::text, provider,
		       external_user_id, external_union_id, external_tenant_key,
		       display_name, avatar_url, created_at, updated_at
		FROM workspace_external_identities
		WHERE workspace_id = $1 AND user_id = $2
		ORDER BY created_at ASC`, workspaceID, userID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()
	out := make([]ExternalIdentity, 0)
	for rows.Next() {
		var item ExternalIdentity
		if err := rows.Scan(
			&item.ID, &item.WorkspaceID, &item.UserID, &item.Provider,
			&item.ExternalUserID, &item.ExternalUnionID, &item.ExternalTenantKey,
			&item.DisplayName, &item.AvatarURL, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.UpdatedAt = item.UpdatedAt.UTC()
		out = append(out, item)
	}
	return out, rows.Err()
}

// DeleteMyExternalIdentity unlinks one external account binding owned by the caller.
func (s *Service) DeleteMyExternalIdentity(ctx context.Context, workspaceID, userID, identityID string) error {
	if _, err := uuid.Parse(identityID); err != nil {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM workspace_external_identities
		WHERE workspace_id = $1 AND user_id = $2 AND id = $3`, workspaceID, userID, identityID)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return nil
}

// PreviewBindToken inspects a one-time external-account binding token without consuming it.
func (s *Service) PreviewBindToken(ctx context.Context, rawToken string) (BindTokenPreview, error) {
	hash := hashBindToken(rawToken)
	if len(hash) == 0 {
		return BindTokenPreview{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	var out BindTokenPreview
	var consumedAt *time.Time
	err := s.pool.QueryRow(ctx, `
		SELECT bt.provider, bt.workspace_id::text, coalesce(w.name, ''),
		       coalesce(a.name, ''), bt.external_user_id, bt.display_name,
		       bt.expires_at, bt.consumed_at
		FROM external_identity_bind_tokens bt
		JOIN workspaces w ON w.id = bt.workspace_id AND w.deleted_at IS NULL
		LEFT JOIN agent_integrations i ON i.id = bt.integration_id
		LEFT JOIN agents a ON a.id = i.agent_id
		WHERE bt.token_hash = $1`, hash).Scan(
		&out.Provider, &out.WorkspaceID, &out.WorkspaceName,
		&out.AgentName, &out.ExternalUserID, &out.DisplayName,
		&out.ExpiresAt, &consumedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return BindTokenPreview{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return BindTokenPreview{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if consumedAt != nil {
		return BindTokenPreview{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "bind_token_used"})
	}
	if !s.now().UTC().Before(out.ExpiresAt.UTC()) {
		return BindTokenPreview{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "bind_token_expired"})
	}
	out.ExpiresAt = out.ExpiresAt.UTC()
	return out, nil
}

// CompleteBindToken atomically consumes a one-time binding token and binds the Feishu identity
// to the signed-in workspace member.
func (s *Service) CompleteBindToken(ctx context.Context, userID, rawToken string) (ExternalIdentity, error) {
	hash := hashBindToken(rawToken)
	if len(hash) == 0 {
		return ExternalIdentity{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "token"})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ExternalIdentity{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var workspaceID, integrationID, provider, extUserID, extUnionID, extTenantKey, extChatID, displayName string
	var expiresAt time.Time
	var consumedAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT workspace_id::text, coalesce(integration_id::text, ''), provider,
		       external_user_id, external_union_id, external_tenant_key,
		       external_chat_id, display_name, expires_at, consumed_at
		FROM external_identity_bind_tokens
		WHERE token_hash = $1
		FOR UPDATE`, hash).Scan(
		&workspaceID, &integrationID, &provider,
		&extUserID, &extUnionID, &extTenantKey,
		&extChatID, &displayName, &expiresAt, &consumedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ExternalIdentity{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return ExternalIdentity{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if consumedAt != nil {
		return ExternalIdentity{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "bind_token_used"})
	}
	now := s.now().UTC()
	if !now.Before(expiresAt.UTC()) {
		return ExternalIdentity{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "bind_token_expired"})
	}

	var isMember bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM workspace_members WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL)`,
		workspaceID, userID).Scan(&isMember); err != nil {
		return ExternalIdentity{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if !isMember {
		return ExternalIdentity{}, v1.NewAPIError(v1.ErrWorkspaceScope, nil)
	}

	var bound ExternalIdentity
	err = tx.QueryRow(ctx, `
		INSERT INTO workspace_external_identities (
			workspace_id, user_id, provider, external_user_id,
			external_union_id, external_tenant_key, display_name, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (workspace_id, provider, external_user_id) DO UPDATE
		SET user_id = EXCLUDED.user_id,
		    external_union_id = CASE WHEN EXCLUDED.external_union_id <> '' THEN EXCLUDED.external_union_id ELSE workspace_external_identities.external_union_id END,
		    external_tenant_key = CASE WHEN EXCLUDED.external_tenant_key <> '' THEN EXCLUDED.external_tenant_key ELSE workspace_external_identities.external_tenant_key END,
		    display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE workspace_external_identities.display_name END,
		    updated_at = EXCLUDED.updated_at
		RETURNING id::text, workspace_id::text, user_id::text, provider,
		          external_user_id, external_union_id, external_tenant_key,
		          display_name, avatar_url, created_at, updated_at`,
		workspaceID, userID, provider, extUserID, extUnionID, extTenantKey, displayName, now).Scan(
		&bound.ID, &bound.WorkspaceID, &bound.UserID, &bound.Provider,
		&bound.ExternalUserID, &bound.ExternalUnionID, &bound.ExternalTenantKey,
		&bound.DisplayName, &bound.AvatarURL, &bound.CreatedAt, &bound.UpdatedAt)
	if err != nil {
		return ExternalIdentity{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE external_identity_bind_tokens SET consumed_at = $2, consumed_by = $3 WHERE token_hash = $1`,
		hash, now, userID); err != nil {
		return ExternalIdentity{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return ExternalIdentity{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	bound.CreatedAt = bound.CreatedAt.UTC()
	bound.UpdatedAt = bound.UpdatedAt.UTC()

	// Send best-effort confirmation back to the user's Feishu chat.
	if provider == ProviderFeishu && integrationID != "" && extChatID != "" {
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if row, secrets, err := s.loadIntegrationByID(bgCtx, integrationID); err == nil && row.Enabled {
				client := s.clientForRow(row, secrets)
				card := feishu.BuildNotificationCard("success", "飞书账号绑定成功", "已成功绑定你的 PodGents 账号，后续消息和审批将以你的身份执行。", s.resolveDeepLink("settings/notifications"), "管理通知设置")
				_, _ = client.SendMessage(bgCtx, "chat_id", extChatID, "interactive", feishu.CardJSON(card))
			}
		}()
	}

	return bound, nil
}

func (s *Service) createBindToken(ctx context.Context, workspaceID, integrationID, provider, extUserID, extUnionID, extTenantKey, extChatID, displayName string) (string, error) {
	rawBytes := make([]byte, 24)
	if _, err := rand.Read(rawBytes); err != nil {
		return "", err
	}
	rawToken := base64.RawURLEncoding.EncodeToString(rawBytes)
	hash := hashBindToken(rawToken)
	expires := s.now().UTC().Add(BindTokenTTL)
	var intgUUID any
	if _, err := uuid.Parse(integrationID); err == nil {
		intgUUID = integrationID
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO external_identity_bind_tokens (
			token_hash, workspace_id, integration_id, provider,
			external_user_id, external_union_id, external_tenant_key,
			external_chat_id, display_name, expires_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		hash, workspaceID, intgUUID, provider, extUserID, extUnionID, extTenantKey, extChatID, displayName, expires)
	if err != nil {
		return "", err
	}
	return rawToken, nil
}

func (s *Service) upsertExternalIdentity(ctx context.Context, workspaceID, userID, provider, extUserID, extUnionID, extTenantKey, displayName, avatarURL string) error {
	if workspaceID == "" || userID == "" || extUserID == "" {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO workspace_external_identities (
			workspace_id, user_id, provider, external_user_id,
			external_union_id, external_tenant_key, display_name, avatar_url, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,now())
		ON CONFLICT (workspace_id, provider, external_user_id) DO UPDATE
		SET user_id = EXCLUDED.user_id,
		    external_union_id = CASE WHEN EXCLUDED.external_union_id <> '' THEN EXCLUDED.external_union_id ELSE workspace_external_identities.external_union_id END,
		    display_name = CASE WHEN EXCLUDED.display_name <> '' THEN EXCLUDED.display_name ELSE workspace_external_identities.display_name END,
		    avatar_url = CASE WHEN EXCLUDED.avatar_url <> '' THEN EXCLUDED.avatar_url ELSE workspace_external_identities.avatar_url END,
		    updated_at = now()`,
		workspaceID, userID, provider, extUserID, extUnionID, extTenantKey, displayName, avatarURL)
	return err
}

func (s *Service) findBoundUserID(ctx context.Context, workspaceID, provider, extUserID, extUnionID string) (string, bool) {
	var userID string
	if extUserID != "" {
		err := s.pool.QueryRow(ctx, `
			SELECT i.user_id::text
			FROM workspace_external_identities i
			JOIN workspace_members wm ON wm.workspace_id = i.workspace_id AND wm.user_id = i.user_id AND wm.removed_at IS NULL
			WHERE i.workspace_id = $1 AND i.provider = $2 AND i.external_user_id = $3`,
			workspaceID, provider, extUserID).Scan(&userID)
		if err == nil && userID != "" {
			return userID, true
		}
	}
	if extUnionID != "" {
		err := s.pool.QueryRow(ctx, `
			SELECT i.user_id::text
			FROM workspace_external_identities i
			JOIN workspace_members wm ON wm.workspace_id = i.workspace_id AND wm.user_id = i.user_id AND wm.removed_at IS NULL
			WHERE i.workspace_id = $1 AND i.provider = $2 AND i.external_union_id = $3
			LIMIT 1`,
			workspaceID, provider, extUnionID).Scan(&userID)
		if err == nil && userID != "" {
			return userID, true
		}
	}
	return "", false
}

func (s *Service) findExternalIdentityByUser(ctx context.Context, workspaceID, userID, provider string) (ExternalIdentity, bool) {
	var item ExternalIdentity
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, workspace_id::text, user_id::text, provider,
		       external_user_id, external_union_id, external_tenant_key,
		       display_name, avatar_url, created_at, updated_at
		FROM workspace_external_identities
		WHERE workspace_id = $1 AND user_id = $2 AND provider = $3
		ORDER BY updated_at DESC LIMIT 1`, workspaceID, userID, provider).Scan(
		&item.ID, &item.WorkspaceID, &item.UserID, &item.Provider,
		&item.ExternalUserID, &item.ExternalUnionID, &item.ExternalTenantKey,
		&item.DisplayName, &item.AvatarURL, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return ExternalIdentity{}, false
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, true
}

func hashBindToken(raw string) []byte {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 256 {
		return nil
	}
	sum := sha256.Sum256([]byte(trimmed))
	return sum[:]
}
