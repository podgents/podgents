package integration

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/feishu"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) withTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	if err := sqlkit.WithTx(ctx, s.pool, fn); err != nil {
		return mapQueryError(err)
	}
	return nil
}

func withTxValue[T any](ctx context.Context, pool *pgxpool.Pool, fn func(tx pgx.Tx) (T, error)) (T, error) {
	val, err := sqlkit.WithTxValue(ctx, pool, fn)
	if err != nil {
		var zero T
		return zero, mapQueryError(err)
	}
	return val, nil
}

func mapQueryError(err error) error {
	var apiErr *v1.APIError
	if errors.As(err, &apiErr) {
		return err
	}
	return v1.NewAPIError(v1.ErrUnavailable, nil)
}

func (s *Service) storeSecretMapTx(ctx context.Context, tx pgx.Tx, workspaceID, purpose, hint string, secrets map[string]string, secretVersion int) (string, error) {
	if s.vault == nil {
		return "", v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_key_not_configured"})
	}
	raw, err := json.Marshal(secrets)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	sealed, err := s.vault.Seal(raw)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	secretID, err := sqlkit.QueryScalar[string](ctx, tx, `
		INSERT INTO secrets (workspace_id, purpose, key_hint, ciphertext, key_version, secret_version)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id::text`,
		workspaceID, purpose, truncateRunes(hint, 96), sealed, s.vault.Version(), secretVersion)
	if err != nil {
		return "", v1.NewAPIError(v1.ErrInternal, nil)
	}
	return secretID, nil
}

func clearSecretTx(ctx context.Context, tx pgx.Tx, workspaceID, secretID string, now time.Time) {
	if secretID == "" {
		return
	}
	_, _ = tx.Exec(ctx, `UPDATE secrets SET cleared_at = $3, updated_at = $3 WHERE workspace_id = $1 AND id = $2 AND cleared_at IS NULL`,
		workspaceID, secretID, now)
}

func (s *Service) openSecretMap(ctx context.Context, q sqlkit.Querier, workspaceID, secretID, purpose string) (map[string]string, error) {
	if secretID == "" || s.vault == nil {
		return map[string]string{}, nil
	}
	ciphertext, err := sqlkit.QueryScalar[[]byte](ctx, q, `
		SELECT ciphertext FROM secrets
		WHERE workspace_id = $1 AND id = $2 AND purpose = $3 AND cleared_at IS NULL`,
		workspaceID, secretID, purpose)
	if sqlkit.IsNotFound(err) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return s.unsealSecretMap(ciphertext)
}

type sealedSecret struct {
	workspaceID string
	ciphertext  []byte
}

func (s *Service) loadSealedSecretsByIDs(ctx context.Context, secretIDs []string, purpose string) map[string]sealedSecret {
	ids := sqlkit.UniqueNonEmpty(secretIDs)
	if len(ids) == 0 || s.vault == nil {
		return nil
	}
	out, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT id::text, workspace_id::text, ciphertext FROM secrets
		WHERE id = ANY($1::uuid[]) AND purpose = $2 AND cleared_at IS NULL`,
		func(sc sqlkit.Scanner) (string, sealedSecret, error) {
			var id string
			var item sealedSecret
			err := sc.Scan(&id, &item.workspaceID, &item.ciphertext)
			return id, item, err
		}, ids, purpose)
	if err != nil {
		return nil
	}
	return out
}

func (s *Service) unsealRowSecret(workspaceID, secretID string, sealed map[string]sealedSecret) (map[string]string, error) {
	if secretID == "" || s.vault == nil {
		return map[string]string{}, nil
	}
	entry, ok := sealed[secretID]
	if !ok || entry.workspaceID != workspaceID {
		return map[string]string{}, nil
	}
	return s.unsealSecretMap(entry.ciphertext)
}

func (s *Service) unsealSecretMap(ciphertext []byte) (map[string]string, error) {
	plain, err := s.vault.Open(ciphertext)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	var out map[string]string
	if err := json.Unmarshal(plain, &out); err != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if out == nil {
		out = map[string]string{}
	}
	return out, nil
}

// applySecretMutations applies clear/delete/upsert changes to a secret map and reports whether any value changed.
func applySecretMutations(existing map[string]string, op string, clearKeys []string, updates map[string]string) (map[string]string, bool) {
	if existing == nil {
		existing = map[string]string{}
	}
	if strings.EqualFold(strings.TrimSpace(op), "clear") {
		return map[string]string{}, true
	}
	changed := false
	for _, k := range clearKeys {
		tk := strings.TrimSpace(k)
		if _, ok := existing[tk]; ok {
			delete(existing, tk)
			changed = true
		}
	}
	for k, v := range cleanSecretMap(updates) {
		if existing[k] != v {
			existing[k] = v
			changed = true
		}
	}
	return existing, changed
}

func (s *Service) topicURL(topicID string) string {
	if s.publicURL == "" || strings.TrimSpace(topicID) == "" {
		return ""
	}
	return s.publicURL + "/#/topics/" + strings.TrimSpace(topicID)
}

func (s *Service) resolveDeepLink(link string) string {
	trimmed := strings.TrimSpace(link)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "https://") || strings.HasPrefix(trimmed, "http://") {
		return trimmed
	}
	if s.publicURL == "" {
		return ""
	}
	rel := strings.TrimLeft(trimmed, "/")
	rel = strings.TrimPrefix(rel, "#/")
	rel = strings.TrimPrefix(rel, "#")
	rel = strings.TrimLeft(rel, "/")
	if rel == "" {
		return s.publicURL
	}
	return s.publicURL + "/#/" + rel
}

func normalizeFeishuConfig(raw map[string]any) (map[string]any, error) {
	appID := strings.TrimSpace(stringVal(raw, "app_id"))
	if appID == "" || len(appID) > 128 {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "app_id", "reason": "required"})
	}
	region := feishu.NormalizeRegion(stringVal(raw, "region"))

	sessionMode, ok := normalizeEnum(stringVal(raw, "session_mode"), SessionModePerChat, SessionModePerChat, SessionModeBotHome)
	if !ok {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "session_mode"})
	}
	groupPolicy, ok := normalizeEnum(stringVal(raw, "group_policy"), GroupPolicyMentionOnly, GroupPolicyMentionOnly, GroupPolicyAll)
	if !ok {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "group_policy"})
	}
	replyFormat, ok := normalizeEnum(stringVal(raw, "reply_format"), ReplyFormatCard, ReplyFormatCard, ReplyFormatText)
	if !ok {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "reply_format"})
	}
	identityMode, ok := normalizeEnum(stringVal(raw, "identity_mode"), IdentityModeDelegatedFallback, IdentityModeDelegatedFallback, IdentityModeBoundOnly)
	if !ok {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "identity_mode"})
	}

	return map[string]any{
		"region":                region,
		"app_id":                appID,
		"session_mode":          sessionMode,
		"group_policy":          groupPolicy,
		"reply_format":          replyFormat,
		"reply_in_thread":       boolVal(raw, "reply_in_thread", true),
		"identity_mode":         identityMode,
		"interactive_approvals": boolVal(raw, "interactive_approvals", true),
		"reaction_ack":          boolVal(raw, "reaction_ack", true),
		"allowed_chat_ids":      stringSliceVal(raw, "allowed_chat_ids"),
	}, nil
}

func normalizeEnum(raw, fallback string, allowed ...string) (string, bool) {
	val := strings.ToLower(strings.TrimSpace(raw))
	if val == "" {
		return fallback, true
	}
	for _, a := range allowed {
		if val == a {
			return val, true
		}
	}
	return "", false
}

func cleanSecretMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		tk := strings.TrimSpace(k)
		tv := strings.TrimSpace(v)
		if tk != "" && tv != "" {
			out[tk] = tv
		}
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k, v := range m {
		if strings.TrimSpace(v) != "" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func decodeAnyMap(raw []byte) map[string]any {
	if out := sqlkit.UnmarshalJSONOr[map[string]any](raw, nil); out != nil {
		return out
	}
	return map[string]any{}
}

func stringVal(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if s, ok := m[key].(string); ok {
		return s
	}
	return ""
}

func boolVal(m map[string]any, key string, fallback bool) bool {
	if m == nil {
		return fallback
	}
	if b, ok := m[key].(bool); ok {
		return b
	}
	return fallback
}

func stringSliceVal(m map[string]any, key string) []string {
	if m == nil {
		return []string{}
	}
	raw, ok := m[key]
	if !ok || raw == nil {
		return []string{}
	}
	switch list := raw.(type) {
	case []string:
		if out := sqlkit.UniqueNonEmpty(list); len(out) > 0 {
			return out
		}
		return []string{}
	case []any:
		strs := make([]string, 0, len(list))
		for _, item := range list {
			if s, ok := item.(string); ok {
				strs = append(strs, s)
			}
		}
		if out := sqlkit.UniqueNonEmpty(strs); len(out) > 0 {
			return out
		}
		return []string{}
	default:
		return []string{}
	}
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func truncateRunes(s string, max int) string {
	if max <= 0 || len(s) <= max {
		return s
	}
	count := 0
	for i := range s {
		if count == max {
			return s[:i]
		}
		count++
	}
	return s
}
