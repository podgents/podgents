package alerting

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/mail"
	"github.com/podgents/podgents/server/internal/monitoring"
	"github.com/podgents/podgents/server/internal/notification"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/vault"
)

// AlertHook is invoked when an alert event fires or auto-resolves.
type AlertHook func(ctx context.Context, ev Event, rule Rule)

// Service manages alert rules, built-in rule provisioning, alert events, silences,
// subscriptions, notification channels, and live rule evaluation previews.
type Service struct {
	pool            *pgxpool.Pool
	store           *monitoring.PGStore
	notifier        *notification.Service
	vault           *vault.Vault
	channels        *ChannelRegistry
	logger          *slog.Logger
	now             func() time.Time
	bootstrapped    sync.Map
	inAppEnsured    sync.Map
	onAlertFiring   AlertHook
	onAlertResolved AlertHook
}

// New constructs an alerting Service.
func New(pool *pgxpool.Pool, monStore *monitoring.PGStore, notifier *notification.Service, secretVault *vault.Vault, logger *slog.Logger) *Service {
	if logger == nil {
		logger = slog.Default()
	}
	reg := NewChannelRegistry(notifier)
	if p, ok := reg.Get(ChannelTypeEmail); ok {
		if ep, ok := p.(*emailChannelProvider); ok {
			ep.pool = pool
		}
	}
	return &Service{
		pool:     pool,
		store:    monStore,
		notifier: notifier,
		vault:    secretVault,
		channels: reg,
		logger:   logger,
		now:      func() time.Time { return time.Now().UTC() },
	}
}

// SetClock overrides the service clock for deterministic testing.
func (s *Service) SetClock(fn func() time.Time) {
	if fn != nil {
		s.now = fn
	}
}

// SetPublicURL configures the public control-plane URL used for deep links inside external alert deliveries.
func (s *Service) SetPublicURL(publicURL string) {
	trimmed := strings.TrimRight(strings.TrimSpace(publicURL), "/")
	if p, ok := s.channels.Get(ChannelTypeFeishu); ok {
		if fp, ok := p.(*feishuChannelProvider); ok {
			fp.publicURL = trimmed
		}
	}
	if p, ok := s.channels.Get(ChannelTypeWeCom); ok {
		if wp, ok := p.(*wecomChannelProvider); ok {
			wp.publicURL = trimmed
		}
	}
	if p, ok := s.channels.Get(ChannelTypeWebhook); ok {
		if hp, ok := p.(*webhookChannelProvider); ok {
			hp.publicURL = trimmed
		}
	}
	if p, ok := s.channels.Get(ChannelTypeEmail); ok {
		if ep, ok := p.(*emailChannelProvider); ok {
			ep.publicURL = trimmed
		}
	}
}

// SetMailer injects the control-plane mail transport used by email alert channels.
func (s *Service) SetMailer(mailer mail.Sender) {
	if p, ok := s.channels.Get(ChannelTypeEmail); ok {
		if ep, ok := p.(*emailChannelProvider); ok {
			ep.mailer = mailer
		}
	}
}

// SetHTTPClient overrides the HTTP client used by external webhook-based alert channels in tests.
func (s *Service) SetHTTPClient(client *http.Client) {
	if p, ok := s.channels.Get(ChannelTypeFeishu); ok {
		if fp, ok := p.(*feishuChannelProvider); ok {
			fp.httpClient = client
		}
	}
	if p, ok := s.channels.Get(ChannelTypeWeCom); ok {
		if wp, ok := p.(*wecomChannelProvider); ok {
			wp.httpClient = client
		}
	}
	if p, ok := s.channels.Get(ChannelTypeWebhook); ok {
		if hp, ok := p.(*webhookChannelProvider); ok {
			hp.httpClient = client
		}
	}
}

// SetFeishuTransport overrides the HTTP client and base URL for Feishu alert delivery tests.
func (s *Service) SetFeishuTransport(client *http.Client, baseURL string) {
	if p, ok := s.channels.Get(ChannelTypeFeishu); ok {
		if fp, ok := p.(*feishuChannelProvider); ok {
			fp.httpClient = client
			fp.baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
		}
	}
}

// Channels returns the channel provider registry.
func (s *Service) Channels() *ChannelRegistry {
	return s.channels
}

// SetAlertHooks registers callbacks invoked when an unsilenced alert fires or auto-resolves.
func (s *Service) SetAlertHooks(onFiring, onResolved AlertHook) {
	s.onAlertFiring = onFiring
	s.onAlertResolved = onResolved
}

// loadTargetNames fetches display names for all machines, clusters, environments, and apps in one query.
func (s *Service) loadTargetNames(ctx context.Context, workspaceID string) map[string]string {
	names, err := sqlkit.QueryMap(ctx, s.pool, `
		SELECT 'machine:' || id::text, name FROM machines WHERE workspace_id = $1
		UNION ALL
		SELECT 'cluster:' || id::text, name FROM clusters WHERE workspace_id = $1
		UNION ALL
		SELECT 'environment:' || id::text, name FROM environments WHERE workspace_id = $1
		UNION ALL
		SELECT 'app:' || id::text, name FROM apps WHERE workspace_id = $1`,
		func(sc sqlkit.Scanner) (string, string, error) {
			var k, v string
			err := sc.Scan(&k, &v)
			return k, v, err
		}, workspaceID)
	if err != nil {
		return map[string]string{}
	}
	return names
}

// loadSingleTargetName looks up the display name for a single scoped target object.
func (s *Service) loadSingleTargetName(ctx context.Context, workspaceID, scopeKind, scopeID string) string {
	var query string
	switch scopeKind {
	case ScopeMachine:
		query = `SELECT name FROM machines WHERE workspace_id = $1 AND id = $2`
	case ScopeCluster:
		query = `SELECT name FROM clusters WHERE workspace_id = $1 AND id = $2`
	case ScopeEnvironment:
		query = `SELECT name FROM environments WHERE workspace_id = $1 AND id = $2`
	case ScopeApp:
		query = `SELECT name FROM apps WHERE workspace_id = $1 AND id = $2`
	default:
		return ""
	}
	name, _ := sqlkit.QueryScalar[string](ctx, s.pool, query, workspaceID, scopeID)
	return name
}

// objectDefaultRecipients resolves default owner/creator user IDs for a scoped target object.
// The second return value reports whether the target object exists.
func (s *Service) objectDefaultRecipients(ctx context.Context, workspaceID, scopeKind, scopeID string) ([]string, bool) {
	if scopeKind == ScopeSystem {
		if s.notifier == nil {
			return nil, true
		}
		admins, err := s.notifier.Admins(ctx, workspaceID)
		if err != nil {
			return nil, true
		}
		return admins, true
	}
	if _, err := uuid.Parse(scopeID); err != nil {
		return nil, false
	}

	var ids []string
	appendNonEmpty := func(v string) {
		if v = strings.TrimSpace(v); v != "" {
			ids = append(ids, v)
		}
	}
	switch scopeKind {
	case ScopeMachine:
		var ownerID, creatorID string
		err := s.pool.QueryRow(ctx, `
			SELECT coalesce(m.owner_user_id::text, ''),
			       coalesce((
			           SELECT t.created_by::text FROM machine_connect_tokens t
			           WHERE t.workspace_id = m.workspace_id AND t.machine_id = m.id
			           ORDER BY t.used_at DESC NULLS LAST, t.created_at DESC LIMIT 1
			       ), '')
			FROM machines m WHERE m.workspace_id = $1 AND m.id = $2`, workspaceID, scopeID).Scan(&ownerID, &creatorID)
		if err != nil {
			return nil, false
		}
		appendNonEmpty(ownerID)
		appendNonEmpty(creatorID)
		return ids, true
	case ScopeCluster:
		creatorID, err := sqlkit.QueryScalar[string](ctx, s.pool,
			`SELECT coalesce(created_by::text, '') FROM clusters WHERE workspace_id = $1 AND id = $2`, workspaceID, scopeID)
		if err != nil {
			return nil, false
		}
		appendNonEmpty(creatorID)
		return ids, true
	case ScopeEnvironment:
		creatorID, err := sqlkit.QueryScalar[string](ctx, s.pool,
			`SELECT coalesce(created_by::text, '') FROM environments WHERE workspace_id = $1 AND id = $2`, workspaceID, scopeID)
		if err != nil {
			return nil, false
		}
		appendNonEmpty(creatorID)
		return ids, true
	case ScopeApp:
		var ownerID, creatorID string
		err := s.pool.QueryRow(ctx,
			`SELECT coalesce(owner_id::text, ''), coalesce(created_by::text, '') FROM apps WHERE workspace_id = $1 AND id = $2`,
			workspaceID, scopeID).Scan(&ownerID, &creatorID)
		if err != nil {
			return nil, false
		}
		appendNonEmpty(ownerID)
		appendNonEmpty(creatorID)
		return ids, true
	default:
		return nil, false
	}
}

func (s *Service) loadUserSubscriptionIndex(ctx context.Context, workspaceID, userID string) (map[string]bool, map[string]bool, map[string]bool) {
	subRules := map[string]bool{}
	subObjects := map[string]bool{}
	subScopes := map[string]bool{}
	if _, err := uuid.Parse(userID); err != nil {
		return subRules, subObjects, subScopes
	}
	type subIdxRow struct{ targetType, scopeKind, scopeID, ruleID string }
	items, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT target_type, scope_kind, coalesce(scope_id::text, ''), coalesce(rule_id::text, '')
		FROM alert_subscriptions
		WHERE workspace_id = $1 AND user_id = $2 AND enabled = true`,
		func(sc sqlkit.Scanner) (subIdxRow, error) {
			var r subIdxRow
			err := sc.Scan(&r.targetType, &r.scopeKind, &r.scopeID, &r.ruleID)
			return r, err
		}, workspaceID, userID)
	if err != nil {
		return subRules, subObjects, subScopes
	}
	for _, r := range items {
		switch r.targetType {
		case SubTargetRule:
			subRules[r.ruleID] = true
		case SubTargetObject:
			subObjects[r.scopeKind+":"+r.scopeID] = true
		case SubTargetScope:
			subScopes[r.scopeKind] = true
		}
	}
	return subRules, subObjects, subScopes
}

func (s *Service) lookupUserName(ctx context.Context, userID string) string {
	if _, err := uuid.Parse(userID); err != nil {
		return ""
	}
	name, _ := sqlkit.QueryScalar[string](ctx, s.pool, `SELECT display_name FROM users WHERE id = $1`, userID)
	return name
}

func optionalUUID(raw string) any {
	if _, err := uuid.Parse(raw); err == nil {
		return raw
	}
	return nil
}

func mapAPIError(err error, fallbackCode v1.ErrorCode) error {
	if err == nil {
		return nil
	}
	var apiErr v1.APIError
	if errors.As(err, &apiErr) {
		return err
	}
	return v1.NewAPIError(fallbackCode, nil)
}

func (s *Service) withTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	ran := false
	err := sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		ran = true
		return fn(tx)
	})
	if err == nil {
		return nil
	}
	if ran {
		return mapAPIError(err, v1.ErrInternal)
	}
	return mapAPIError(err, v1.ErrUnavailable)
}

func withTxValue[T any](ctx context.Context, s *Service, fn func(tx pgx.Tx) (T, error)) (T, error) {
	ran := false
	val, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (T, error) {
		ran = true
		return fn(tx)
	})
	if err == nil {
		return val, nil
	}
	var zero T
	if ran {
		return zero, mapAPIError(err, v1.ErrInternal)
	}
	return zero, mapAPIError(err, v1.ErrUnavailable)
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return string([]rune(s)[:maxRunes])
}

func sanitizeMatchers(in []LabelMatcher) []LabelMatcher {
	out := make([]LabelMatcher, 0, len(in))
	for _, m := range in {
		k := strings.TrimSpace(m.Key)
		op := strings.TrimSpace(m.Op)
		if k == "" || !isValidMatcherOp(op) {
			continue
		}
		out = append(out, LabelMatcher{Key: k, Op: op, Value: m.Value})
	}
	return out
}

func alertFingerprint(ruleID, scopeKind, scopeID string, labels map[string]string) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s", ruleID, scopeKind, scopeID, labelSignature(labels))
	return hex.EncodeToString(h.Sum(nil))[:32]
}

func roundDisplay(v float64) float64 {
	return math.Round(v*1000) / 1000
}
