package integration

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const externalIdentityColumns = `
	id::text, workspace_id::text, user_id::text, provider,
	external_user_id, external_union_id, external_tenant_key,
	display_name, avatar_url, created_at, updated_at`

func scanExternalIdentity(sc sqlkit.Scanner) (ExternalIdentity, error) {
	var item ExternalIdentity
	err := sc.Scan(
		&item.ID, &item.WorkspaceID, &item.UserID, &item.Provider,
		&item.ExternalUserID, &item.ExternalUnionID, &item.ExternalTenantKey,
		&item.DisplayName, &item.AvatarURL, &item.CreatedAt, &item.UpdatedAt,
	)
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, err
}

// ListMyExternalIdentities returns external accounts (e.g. Feishu) bound to the caller in a workspace.
func (s *Service) ListMyExternalIdentities(ctx context.Context, workspaceID, userID string) ([]ExternalIdentity, error) {
	out, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+externalIdentityColumns+`
		FROM workspace_external_identities
		WHERE workspace_id = $1 AND user_id = $2
		ORDER BY created_at ASC`, scanExternalIdentity, workspaceID, userID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return out, nil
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
	if sqlkit.IsNotFound(err) {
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

	type completeResult struct {
		bound         ExternalIdentity
		provider      string
		integrationID string
		extChatID     string
	}
	res, err := withTxValue(ctx, s.pool, func(tx pgx.Tx) (completeResult, error) {
		var workspaceID, integrationID, provider, extUserID, extUnionID, extTenantKey, extChatID, displayName string
		var expiresAt time.Time
		var consumedAt *time.Time
		err := tx.QueryRow(ctx, `
			SELECT workspace_id::text, coalesce(integration_id::text, ''), provider,
			       external_user_id, external_union_id, external_tenant_key,
			       external_chat_id, display_name, expires_at, consumed_at
			FROM external_identity_bind_tokens
			WHERE token_hash = $1
			FOR UPDATE`, hash).Scan(
			&workspaceID, &integrationID, &provider,
			&extUserID, &extUnionID, &extTenantKey,
			&extChatID, &displayName, &expiresAt, &consumedAt)
		if sqlkit.IsNotFound(err) {
			return completeResult{}, v1.NewAPIError(v1.ErrNotFound, nil)
		}
		if err != nil {
			return completeResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if consumedAt != nil {
			return completeResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "bind_token_used"})
		}
		now := s.now().UTC()
		if !now.Before(expiresAt.UTC()) {
			return completeResult{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "bind_token_expired"})
		}

		isMember, err := sqlkit.QueryScalar[bool](ctx, tx, `
			SELECT EXISTS(SELECT 1 FROM workspace_members WHERE workspace_id = $1 AND user_id = $2 AND removed_at IS NULL)`,
			workspaceID, userID)
		if err != nil {
			return completeResult{}, v1.NewAPIError(v1.ErrUnavailable, nil)
		}
		if !isMember {
			return completeResult{}, v1.NewAPIError(v1.ErrWorkspaceScope, nil)
		}

		bound, err := sqlkit.QueryOne(ctx, tx, `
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
			RETURNING `+externalIdentityColumns,
			scanExternalIdentity, workspaceID, userID, provider, extUserID, extUnionID, extTenantKey, displayName, now)
		if err != nil {
			return completeResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}

		if _, err := tx.Exec(ctx, `
			UPDATE external_identity_bind_tokens SET consumed_at = $2, consumed_by = $3 WHERE token_hash = $1`,
			hash, now, userID); err != nil {
			return completeResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return completeResult{bound: bound, provider: provider, integrationID: integrationID, extChatID: extChatID}, nil
	})
	if err != nil {
		return ExternalIdentity{}, err
	}

	// Send best-effort confirmation back to the user's Feishu chat.
	if res.provider == ProviderFeishu && res.integrationID != "" && res.extChatID != "" {
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if row, secrets, err := s.loadIntegrationByID(bgCtx, res.integrationID); err == nil && row.Enabled {
				client := s.clientForRow(row, secrets)
				card := feishu.BuildNotificationCard("success", "飞书账号绑定成功", "已成功绑定你的 PodGents 账号，后续消息和审批将以你的身份执行。", s.resolveDeepLink("settings/notifications"), "管理通知设置")
				_, _ = client.SendMessage(bgCtx, "chat_id", res.extChatID, "interactive", feishu.CardJSON(card))
			}
		}()
	}

	return res.bound, nil
}

func (s *Service) sendBindPrompt(ctx context.Context, row integrationRow, client *feishu.Client, chatID, msgID, senderOpenID, senderUnionID, tenantKey string, replyInThread bool) error {
	displayName := ""
	if profile, err := client.GetUserProfile(ctx, senderOpenID); err == nil {
		displayName = profile.Name
		if senderUnionID == "" {
			senderUnionID = profile.UnionID
		}
	}
	rawToken, err := s.createBindToken(ctx, row.WorkspaceID, row.ID, ProviderFeishu, senderOpenID, senderUnionID, tenantKey, chatID, displayName)
	if err != nil {
		return err
	}
	workspaceName, _ := sqlkit.QueryScalar[string](ctx, s.pool, `SELECT name FROM workspaces WHERE id = $1`, row.WorkspaceID)
	if workspaceName == "" {
		workspaceName = "PodGents"
	}
	bindURL := ""
	if s.publicURL != "" {
		bindURL = s.publicURL + "/#/integrations/feishu/bind?token=" + rawToken
	}
	card := feishu.BuildBindPromptCard(row.AgentName, workspaceName, bindURL)
	if bindURL == "" {
		card = feishu.BuildNotificationCard("info", "绑定 PodGents 账号", "当前服务未配置公网地址 (`http.public_url`)，请先在管理员配置中设置公网访问地址，或在浏览器打开 `/#/integrations/feishu/bind?token="+rawToken+"` 完成绑定。", "", "")
	}
	_, err = client.ReplyMessage(ctx, msgID, "interactive", feishu.CardJSON(card), replyInThread)
	return err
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
	if extUserID == "" && extUnionID == "" {
		return "", false
	}
	userID, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT i.user_id::text
		FROM workspace_external_identities i
		JOIN workspace_members wm ON wm.workspace_id = i.workspace_id AND wm.user_id = i.user_id AND wm.removed_at IS NULL
		WHERE i.workspace_id = $1 AND i.provider = $2
		  AND (($3 <> '' AND i.external_user_id = $3) OR ($4 <> '' AND i.external_union_id = $4))
		ORDER BY ($3 <> '' AND i.external_user_id = $3) DESC
		LIMIT 1`, workspaceID, provider, extUserID, extUnionID)
	if err != nil || userID == "" {
		return "", false
	}
	return userID, true
}

func (s *Service) findExternalIdentityByUser(ctx context.Context, workspaceID, userID, provider string) (ExternalIdentity, bool) {
	item, err := sqlkit.QueryOne(ctx, s.pool, `
		SELECT `+externalIdentityColumns+`
		FROM workspace_external_identities
		WHERE workspace_id = $1 AND user_id = $2 AND provider = $3
		ORDER BY updated_at DESC LIMIT 1`, scanExternalIdentity, workspaceID, userID, provider)
	if err != nil {
		return ExternalIdentity{}, false
	}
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
