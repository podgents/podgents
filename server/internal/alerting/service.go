package alerting

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/mail"
	"github.com/podgents/podgents/server/internal/monitoring"
	"github.com/podgents/podgents/server/internal/notification"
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

// defaultMachineRulesOS is the only platform that receives built-in machine alert rules.
const defaultMachineRulesOS = "linux"

// defaultMachineRulesScopeSQL selects server machine rows that receive built-in alert rules.
const defaultMachineRulesScopeSQL = "m.revoked_at IS NULL AND m.kind = 'user' AND lower(coalesce(m.os, '')) = '" + defaultMachineRulesOS + "'"

// machineSupportsDefaultRules reports whether built-in machine rules apply to a machine kind and OS.
func machineSupportsDefaultRules(kind, osName string) bool {
	return strings.ToLower(strings.TrimSpace(kind)) == "user" &&
		strings.ToLower(strings.TrimSpace(osName)) == defaultMachineRulesOS
}

// presetRepeatInterval returns the configured repeat interval or falls back to 30m.
func presetRepeatInterval(tpl RulePreset) int {
	if tpl.RepeatIntervalSeconds > 0 {
		return tpl.RepeatIntervalSeconds
	}
	return 1800
}

// ProvisionTarget creates default built-in alert rules for a newly created machine, cluster, environment, app, or workspace.
// Existing built-in rules are preserved without overwriting user overrides.
func (s *Service) ProvisionTarget(ctx context.Context, workspaceID, scopeKind, scopeID, targetName, creatorID string) error {
	if s == nil || s.pool == nil || !isValidScopeKind(scopeKind) {
		return nil
	}
	if scopeKind == ScopeMachine && strings.TrimSpace(scopeID) != "" {
		var kind, osName string
		if err := s.pool.QueryRow(ctx, `
			SELECT kind, os
			FROM machines
			WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`,
			workspaceID, scopeID).Scan(&kind, &osName); err != nil || !machineSupportsDefaultRules(kind, osName) {
			return nil
		}
	}
	templates := BuiltinTemplatesForScope(scopeKind)
	if len(templates) == 0 {
		return nil
	}
	var scopeUUID any
	if scopeKind != ScopeSystem && strings.TrimSpace(scopeID) != "" {
		if _, err := uuid.Parse(scopeID); err != nil {
			return nil
		}
		scopeUUID = scopeID
	}
	var actorUUID any
	if _, err := uuid.Parse(creatorID); err == nil {
		actorUUID = creatorID
	}

	for _, tpl := range templates {
		name := tpl.Name["zh-CN"]
		if name == "" {
			name = tpl.Name["en"]
		}
		summary := tpl.Summary["zh-CN"]
		if summary == "" {
			summary = tpl.Summary["en"]
		}
		matchersJSON, _ := json.Marshal(tpl.LabelMatchers)
		if len(tpl.LabelMatchers) == 0 {
			matchersJSON = []byte("[]")
		}
		annotationsJSON, _ := json.Marshal(map[string]string{
			"summary":    summary,
			"summary_en": tpl.Summary["en"],
			"name_en":    tpl.Name["en"],
		})
		noData := tpl.NoData
		if noData == "" {
			noData = NoDataIgnore
		}
		enabled := !tpl.DefaultDisabled
		repeatInterval := presetRepeatInterval(tpl)
		_, err := s.pool.Exec(ctx, `
			INSERT INTO alert_rules (
				workspace_id, name, description, scope_kind, scope_id, is_builtin, builtin_key, preset_id,
				enabled, severity, query_mode, metric_name, aggregation, window_seconds, label_matchers,
				operator, threshold, no_data_behavior, promql_expr, eval_interval_seconds, for_seconds,
				repeat_interval_seconds, notify_on_resolve, labels, annotations, created_by, updated_by
			) VALUES (
				$1, $2, $3, $4, $5, true, $6, $7,
				$8, $9, $10, $11, $12, $13, $14,
				$15, $16, $17, $18, 30, $19,
				$20, true, '{}'::jsonb, $21, $22, $22
			)
			ON CONFLICT (workspace_id, scope_kind, coalesce(scope_id, '00000000-0000-0000-0000-000000000000'::uuid), builtin_key)
			WHERE is_builtin = true DO NOTHING`,
			workspaceID, name, summary, scopeKind, scopeUUID, tpl.BuiltinKey, tpl.ID,
			enabled, tpl.Severity, tpl.QueryMode, tpl.MetricName, tpl.Aggregation, tpl.WindowSeconds, matchersJSON,
			tpl.Operator, tpl.Threshold, noData, tpl.PromQLExpr, tpl.ForSeconds, repeatInterval, annotationsJSON, actorUUID)
		if err != nil {
			s.logger.Debug("alert_provision_builtin_failed", "workspace_id", workspaceID, "scope_kind", scopeKind, "scope_id", scopeID, "builtin_key", tpl.BuiltinKey, "error", err)
		}
	}
	return nil
}

// ensureDefaultInAppChannel creates the built-in in-app alert channel for a workspace if missing.
func (s *Service) ensureDefaultInAppChannel(ctx context.Context, workspaceID string) {
	if s == nil || s.pool == nil || workspaceID == "" {
		return
	}
	if _, ok := s.inAppEnsured.Load(workspaceID); ok {
		return
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO alert_channels (workspace_id, name, channel_type, enabled, is_default, config)
		SELECT $1, '站内信', 'in_app', true, true, '{}'::jsonb
		WHERE NOT EXISTS (
			SELECT 1 FROM alert_channels WHERE workspace_id = $1 AND channel_type = 'in_app'
		)`, workspaceID)
	if err == nil {
		s.inAppEnsured.Store(workspaceID, struct{}{})
	}
}

// EnsureWorkspaceDefaults guarantees the default in-app channel and built-in rules exist for every active workspace object.
func (s *Service) EnsureWorkspaceDefaults(ctx context.Context, workspaceID string) error {
	if s == nil || s.pool == nil || workspaceID == "" {
		return nil
	}
	s.ensureDefaultInAppChannel(ctx, workspaceID)

	// Provision system-level built-in rules for the workspace.
	_ = s.ProvisionTarget(ctx, workspaceID, ScopeSystem, "", "", "")

	// Provision built-in rules for active machines, clusters, environments, and apps.
	if rows, err := s.pool.Query(ctx, `
		SELECT m.id::text, m.name, coalesce(m.owner_user_id::text, '')
		FROM machines m
		WHERE m.workspace_id = $1 AND m.kind <> 'official' AND `+defaultMachineRulesScopeSQL, workspaceID); err == nil {
		type item struct{ id, name, owner string }
		var list []item
		for rows.Next() {
			var it item
			if rows.Scan(&it.id, &it.name, &it.owner) == nil {
				list = append(list, it)
			}
		}
		rows.Close()
		for _, it := range list {
			_ = s.ProvisionTarget(ctx, workspaceID, ScopeMachine, it.id, it.name, it.owner)
		}
	}

	if rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, created_by::text
		FROM clusters
		WHERE workspace_id = $1 AND detached_at IS NULL AND destroyed_at IS NULL`, workspaceID); err == nil {
		type item struct{ id, name, owner string }
		var list []item
		for rows.Next() {
			var it item
			if rows.Scan(&it.id, &it.name, &it.owner) == nil {
				list = append(list, it)
			}
		}
		rows.Close()
		for _, it := range list {
			_ = s.ProvisionTarget(ctx, workspaceID, ScopeCluster, it.id, it.name, it.owner)
		}
	}

	if rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, created_by::text
		FROM environments
		WHERE workspace_id = $1`, workspaceID); err == nil {
		type item struct{ id, name, owner string }
		var list []item
		for rows.Next() {
			var it item
			if rows.Scan(&it.id, &it.name, &it.owner) == nil {
				list = append(list, it)
			}
		}
		rows.Close()
		for _, it := range list {
			_ = s.ProvisionTarget(ctx, workspaceID, ScopeEnvironment, it.id, it.name, it.owner)
		}
	}

	if rows, err := s.pool.Query(ctx, `
		SELECT id::text, name, owner_id::text
		FROM apps
		WHERE workspace_id = $1 AND deleted_at IS NULL`, workspaceID); err == nil {
		type item struct{ id, name, owner string }
		var list []item
		for rows.Next() {
			var it item
			if rows.Scan(&it.id, &it.name, &it.owner) == nil {
				list = append(list, it)
			}
		}
		rows.Close()
		for _, it := range list {
			_ = s.ProvisionTarget(ctx, workspaceID, ScopeApp, it.id, it.name, it.owner)
		}
	}

	// Resolve active alerts before cleaning up orphaned built-in rules whose target objects were deleted, detached, or revoked.
	if orphanIDs, err := s.orphanedBuiltinRuleIDs(ctx, workspaceID); err == nil && len(orphanIDs) > 0 {
		if tx, txErr := s.pool.Begin(ctx); txErr == nil {
			failed := false
			for _, rid := range orphanIDs {
				if s.resolveRuleActiveEventsTx(ctx, tx, workspaceID, rid, "system", "", "target_removed") != nil {
					failed = true
					break
				}
			}
			if failed {
				_ = tx.Rollback(ctx)
			} else {
				_, _ = tx.Exec(ctx, `DELETE FROM alert_rules WHERE workspace_id = $1 AND id = ANY($2::uuid[])`, workspaceID, orphanIDs)
				_ = tx.Commit(ctx)
			}
		}
	}

	// A machine re-imaged with another platform or reclassified away from server kind keeps
	// rules the user tuned, while untouched defaults are removed and their open alerts resolved.
	if staleIDs, err := s.untouchedExcludedMachineRuleIDs(ctx, workspaceID); err == nil && len(staleIDs) > 0 {
		if tx, txErr := s.pool.Begin(ctx); txErr == nil {
			failed := false
			for _, rid := range staleIDs {
				if s.resolveRuleActiveEventsTx(ctx, tx, workspaceID, rid, "system", "", "platform_excluded") != nil {
					failed = true
					break
				}
			}
			if failed {
				_ = tx.Rollback(ctx)
			} else {
				_, _ = tx.Exec(ctx, `DELETE FROM alert_rules WHERE workspace_id = $1 AND id = ANY($2::uuid[])`, workspaceID, staleIDs)
				_ = tx.Commit(ctx)
			}
		}
	}

	return nil
}

// orphanedBuiltinRuleIDs lists built-in rules whose target object was deleted, detached, or revoked.
func (s *Service) orphanedBuiltinRuleIDs(ctx context.Context, workspaceID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.id::text
		FROM alert_rules r
		WHERE r.workspace_id = $1 AND r.is_builtin = true AND r.scope_id IS NOT NULL AND (
			(r.scope_kind = 'machine' AND NOT EXISTS (SELECT 1 FROM machines m WHERE m.id = r.scope_id AND m.revoked_at IS NULL)) OR
			(r.scope_kind = 'cluster' AND NOT EXISTS (SELECT 1 FROM clusters c WHERE c.id = r.scope_id AND c.detached_at IS NULL AND c.destroyed_at IS NULL)) OR
			(r.scope_kind = 'environment' AND NOT EXISTS (SELECT 1 FROM environments e WHERE e.id = r.scope_id)) OR
			(r.scope_kind = 'app' AND NOT EXISTS (SELECT 1 FROM apps a WHERE a.id = r.scope_id AND a.deleted_at IS NULL))
		)`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// untouchedExcludedMachineRuleIDs lists untouched built-in machine rules on hosts excluded by kind or OS.
func (s *Service) untouchedExcludedMachineRuleIDs(ctx context.Context, workspaceID string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT r.id::text
		FROM alert_rules r
		JOIN machines m ON m.id = r.scope_id
		WHERE r.workspace_id = $1 AND r.is_builtin = true AND r.scope_kind = 'machine'
		  AND m.revoked_at IS NULL AND NOT (`+defaultMachineRulesScopeSQL+`)
		  AND r.updated_at = r.created_at`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err == nil {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// Summary returns live alert counts grouped by severity, state, and scope level.
func (s *Service) Summary(ctx context.Context, workspaceID string) (Summary, error) {
	out := Summary{
		ByScope: map[string]int{
			ScopeMachine:     0,
			ScopeCluster:     0,
			ScopeEnvironment: 0,
			ScopeApp:         0,
			ScopeSystem:      0,
		},
	}
	now := s.now()
	cutoff24h := now.Add(-24 * time.Hour)

	_ = s.pool.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE state = 'firing')::int,
		       count(*) FILTER (WHERE state = 'firing' AND severity = 'critical')::int,
		       count(*) FILTER (WHERE state = 'firing' AND severity = 'warning')::int,
		       count(*) FILTER (WHERE state = 'firing' AND severity = 'info')::int,
		       count(*) FILTER (WHERE state = 'acknowledged')::int,
		       count(*) FILTER (WHERE state IN ('resolved', 'closed') AND resolved_at >= $2)::int
		FROM alert_events
		WHERE workspace_id = $1`, workspaceID, cutoff24h).Scan(
		&out.FiringTotal, &out.FiringCritical, &out.FiringWarning, &out.FiringInfo, &out.Acknowledged, &out.Resolved24h)

	if rows, err := s.pool.Query(ctx, `
		SELECT scope_kind, count(*)::int
		FROM alert_events
		WHERE workspace_id = $1 AND state IN ('firing', 'acknowledged')
		GROUP BY scope_kind`, workspaceID); err == nil {
		defer rows.Close()
		for rows.Next() {
			var kind string
			var cnt int
			if rows.Scan(&kind, &cnt) == nil {
				out.ByScope[kind] = cnt
			}
		}
	}

	_ = s.pool.QueryRow(ctx, `
		SELECT count(*)::int FROM alert_silences
		WHERE workspace_id = $1 AND expired_early_at IS NULL AND starts_at <= $2 AND ends_at > $2`,
		workspaceID, now).Scan(&out.ActiveSilences)

	_ = s.pool.QueryRow(ctx, `
		SELECT count(*)::int, count(*) FILTER (WHERE enabled)::int
		FROM alert_rules
		WHERE workspace_id = $1`, workspaceID).Scan(&out.TotalRules, &out.EnabledRules)

	return out, nil
}

// ensureWorkspaceBootstrapped runs one-time cold bootstrap for workspaces that have not yet been initialized
// by the background engine, keeping steady-state ListRules strictly read-only.
func (s *Service) ensureWorkspaceBootstrapped(ctx context.Context, workspaceID string) {
	if s == nil || s.pool == nil || workspaceID == "" {
		return
	}
	if _, ok := s.bootstrapped.Load(workspaceID); ok {
		return
	}
	var hasSystem bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS(
			SELECT 1 FROM alert_rules
			WHERE workspace_id = $1 AND scope_kind = 'system' AND is_builtin = true
		)`, workspaceID).Scan(&hasSystem); err == nil && !hasSystem {
		_ = s.EnsureWorkspaceDefaults(ctx, workspaceID)
	}
	s.bootstrapped.Store(workspaceID, true)
}

// ListRules returns matching alert rules with target names and subscription flags.
func (s *Service) ListRules(ctx context.Context, workspaceID string, filter RuleFilter) ([]Rule, error) {
	s.ensureWorkspaceBootstrapped(ctx, workspaceID)

	args := []any{workspaceID}
	conds := []string{"r.workspace_id = $1"}
	if sk := strings.TrimSpace(filter.ScopeKind); sk != "" && sk != "all" {
		args = append(args, sk)
		conds = append(conds, fmt.Sprintf("r.scope_kind = $%d", len(args)))
	}
	if sid := strings.TrimSpace(filter.ScopeID); sid != "" {
		if _, err := uuid.Parse(sid); err != nil {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
		}
		args = append(args, sid)
		conds = append(conds, fmt.Sprintf("r.scope_id = $%d", len(args)))
	}
	switch strings.TrimSpace(filter.Builtin) {
	case "builtin":
		conds = append(conds, "r.is_builtin = true")
	case "custom":
		conds = append(conds, "r.is_builtin = false")
	}
	if sev := strings.TrimSpace(filter.Severity); sev != "" && sev != "all" {
		args = append(args, sev)
		conds = append(conds, fmt.Sprintf("r.severity = $%d", len(args)))
	}
	switch strings.TrimSpace(filter.Enabled) {
	case "true":
		conds = append(conds, "r.enabled = true")
	case "false":
		conds = append(conds, "r.enabled = false")
	}
	if kw := strings.TrimSpace(filter.Query); kw != "" {
		args = append(args, "%"+kw+"%")
		conds = append(conds, fmt.Sprintf("(r.name ILIKE $%d OR r.metric_name ILIKE $%d OR r.promql_expr ILIKE $%d)", len(args), len(args), len(args)))
	}
	if len(filter.AllowedAppIDs) > 0 {
		args = append(args, filter.AllowedAppIDs)
		conds = append(conds, fmt.Sprintf("(r.scope_kind = 'app' AND r.scope_id::text = ANY($%d::text[]))", len(args)))
	}

	rows, err := s.pool.Query(ctx, `
		SELECT r.id::text, r.workspace_id::text, r.name, r.description, r.scope_kind, coalesce(r.scope_id::text, ''),
		       r.is_builtin, r.builtin_key, r.preset_id, r.enabled, r.severity, r.query_mode, r.metric_name,
		       r.aggregation, r.window_seconds, r.label_matchers, r.operator, r.threshold, r.no_data_behavior,
		       r.promql_expr, r.eval_interval_seconds, r.for_seconds, r.repeat_interval_seconds, r.notify_on_resolve,
		       r.labels, r.annotations, r.last_eval_at, r.last_eval_error, coalesce(r.created_by::text, ''),
		       r.created_at, r.updated_at,
		       coalesce((SELECT count(*)::int FROM alert_events e WHERE e.rule_id = r.id AND e.state IN ('firing', 'acknowledged')), 0)
		FROM alert_rules r
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY r.is_builtin ASC, r.scope_kind ASC, r.severity ASC, r.updated_at DESC`, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	targetNames := s.loadTargetNames(ctx, workspaceID)
	subRules, subObjects, subScopes := s.loadUserSubscriptionIndex(ctx, workspaceID, filter.UserID)

	out := make([]Rule, 0)
	for rows.Next() {
		item, scanErr := scanRule(rows)
		if scanErr != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if item.ScopeID != "" {
			item.TargetName = targetNames[item.ScopeKind+":"+item.ScopeID]
		}
		item.Subscribed = subRules[item.ID] ||
			(item.ScopeID != "" && subObjects[item.ScopeKind+":"+item.ScopeID]) ||
			subScopes[item.ScopeKind]
		out = append(out, item)
	}
	return out, rows.Err()
}

// GetRule returns a single alert rule by ID.
func (s *Service) GetRule(ctx context.Context, workspaceID, ruleID string) (Rule, error) {
	if _, err := uuid.Parse(ruleID); err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "rule_id"})
	}
	row := s.pool.QueryRow(ctx, `
		SELECT r.id::text, r.workspace_id::text, r.name, r.description, r.scope_kind, coalesce(r.scope_id::text, ''),
		       r.is_builtin, r.builtin_key, r.preset_id, r.enabled, r.severity, r.query_mode, r.metric_name,
		       r.aggregation, r.window_seconds, r.label_matchers, r.operator, r.threshold, r.no_data_behavior,
		       r.promql_expr, r.eval_interval_seconds, r.for_seconds, r.repeat_interval_seconds, r.notify_on_resolve,
		       r.labels, r.annotations, r.last_eval_at, r.last_eval_error, coalesce(r.created_by::text, ''),
		       r.created_at, r.updated_at,
		       coalesce((SELECT count(*)::int FROM alert_events e WHERE e.rule_id = r.id AND e.state IN ('firing', 'acknowledged')), 0)
		FROM alert_rules r
		WHERE r.workspace_id = $1 AND r.id = $2`, workspaceID, ruleID)
	item, err := scanRule(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Rule{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if item.ScopeID != "" {
		names := s.loadTargetNames(ctx, workspaceID)
		item.TargetName = names[item.ScopeKind+":"+item.ScopeID]
	}
	return item, nil
}

// CreateRule validates and persists a custom alert rule.
func (s *Service) CreateRule(ctx context.Context, workspaceID, actorKind, actorID string, in RuleInput, meta RequestMeta) (Rule, error) {
	norm, err := normalizeRuleInput(in)
	if err != nil {
		return Rule{}, err
	}
	var scopeUUID any
	if norm.ScopeID != "" {
		scopeUUID = norm.ScopeID
	}
	var actorUUID any
	if _, err := uuid.Parse(actorID); err == nil {
		actorUUID = actorID
	}
	matchersJSON, _ := json.Marshal(norm.LabelMatchers)
	labelsJSON, _ := json.Marshal(norm.Labels)
	annJSON, _ := json.Marshal(norm.Annotations)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	row := tx.QueryRow(ctx, `
		INSERT INTO alert_rules (
			workspace_id, name, description, scope_kind, scope_id, is_builtin, builtin_key, preset_id,
			enabled, severity, query_mode, metric_name, aggregation, window_seconds, label_matchers,
			operator, threshold, no_data_behavior, promql_expr, eval_interval_seconds, for_seconds,
			repeat_interval_seconds, notify_on_resolve, labels, annotations, created_by, updated_by
		) VALUES (
			$1, $2, $3, $4, $5, false, '', $6,
			$7, $8, $9, $10, $11, $12, $13,
			$14, $15, $16, $17, $18, $19,
			$20, $21, $22, $23, $24, $24
		)
		RETURNING id::text, workspace_id::text, name, description, scope_kind, coalesce(scope_id::text, ''),
		          is_builtin, builtin_key, preset_id, enabled, severity, query_mode, metric_name,
		          aggregation, window_seconds, label_matchers, operator, threshold, no_data_behavior,
		          promql_expr, eval_interval_seconds, for_seconds, repeat_interval_seconds, notify_on_resolve,
		          labels, annotations, last_eval_at, last_eval_error, coalesce(created_by::text, ''),
		          created_at, updated_at, 0`,
		workspaceID, norm.Name, norm.Description, norm.ScopeKind, scopeUUID, norm.PresetID,
		*norm.Enabled, norm.Severity, norm.QueryMode, norm.MetricName, norm.Aggregation, norm.WindowSeconds, matchersJSON,
		norm.Operator, norm.Threshold, norm.NoDataBehavior, norm.PromQLExpr, norm.EvalIntervalSeconds, norm.ForSeconds,
		norm.RepeatIntervalSeconds, *norm.NotifyOnResolve, labelsJSON, annJSON, actorUUID)
	created, err := scanRule(row)
	if err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "alerting.rule.create", TargetKind: "alert_rule", TargetID: created.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"name": created.Name, "scope_kind": created.ScopeKind, "severity": created.Severity, "query_mode": created.QueryMode},
	}); err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return created, nil
}

// UpdateRule updates an existing custom or built-in alert rule. Built-in rules keep their scope binding and built-in status.
func (s *Service) UpdateRule(ctx context.Context, workspaceID, ruleID, actorKind, actorID string, in RuleInput, meta RequestMeta) (Rule, error) {
	if _, err := uuid.Parse(ruleID); err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "rule_id"})
	}
	existing, err := s.GetRule(ctx, workspaceID, ruleID)
	if err != nil {
		return Rule{}, err
	}
	if existing.IsBuiltin {
		in.ScopeKind = existing.ScopeKind
		in.ScopeID = existing.ScopeID
	}
	norm, err := normalizeRuleInput(in)
	if err != nil {
		return Rule{}, err
	}
	var scopeUUID any
	if norm.ScopeID != "" {
		scopeUUID = norm.ScopeID
	}
	var actorUUID any
	if _, err := uuid.Parse(actorID); err == nil {
		actorUUID = actorID
	}
	matchersJSON, _ := json.Marshal(norm.LabelMatchers)
	labelsJSON, _ := json.Marshal(norm.Labels)
	annJSON, _ := json.Marshal(norm.Annotations)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	row := tx.QueryRow(ctx, `
		UPDATE alert_rules
		SET name = $3, description = $4, scope_kind = $5, scope_id = $6,
		    enabled = $7, severity = $8, query_mode = $9, metric_name = $10,
		    aggregation = $11, window_seconds = $12, label_matchers = $13,
		    operator = $14, threshold = $15, no_data_behavior = $16, promql_expr = $17,
		    eval_interval_seconds = $18, for_seconds = $19, repeat_interval_seconds = $20,
		    notify_on_resolve = $21, labels = $22, annotations = $23,
		    updated_by = $24, updated_at = now()
		WHERE workspace_id = $1 AND id = $2
		RETURNING id::text, workspace_id::text, name, description, scope_kind, coalesce(scope_id::text, ''),
		          is_builtin, builtin_key, preset_id, enabled, severity, query_mode, metric_name,
		          aggregation, window_seconds, label_matchers, operator, threshold, no_data_behavior,
		          promql_expr, eval_interval_seconds, for_seconds, repeat_interval_seconds, notify_on_resolve,
		          labels, annotations, last_eval_at, last_eval_error, coalesce(created_by::text, ''),
		          created_at, updated_at,
		          coalesce((SELECT count(*)::int FROM alert_events e WHERE e.rule_id = alert_rules.id AND e.state IN ('firing', 'acknowledged')), 0)`,
		workspaceID, ruleID, norm.Name, norm.Description, norm.ScopeKind, scopeUUID,
		*norm.Enabled, norm.Severity, norm.QueryMode, norm.MetricName,
		norm.Aggregation, norm.WindowSeconds, matchersJSON,
		norm.Operator, norm.Threshold, norm.NoDataBehavior, norm.PromQLExpr,
		norm.EvalIntervalSeconds, norm.ForSeconds, norm.RepeatIntervalSeconds,
		*norm.NotifyOnResolve, labelsJSON, annJSON, actorUUID)
	updated, err := scanRule(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Rule{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if !updated.Enabled {
		if err := s.resolveRuleActiveEventsTx(ctx, tx, workspaceID, ruleID, actorKind, actorID, "rule_disabled"); err != nil {
			return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		updated.ActiveAlertCount = 0
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "alerting.rule.update", TargetKind: "alert_rule", TargetID: updated.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"name": updated.Name, "enabled": updated.Enabled, "severity": updated.Severity},
	}); err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return updated, nil
}

// ToggleRule enables or disables a rule without rewriting other fields.
func (s *Service) ToggleRule(ctx context.Context, workspaceID, ruleID, actorKind, actorID string, enabled bool, meta RequestMeta) (Rule, error) {
	if _, err := uuid.Parse(ruleID); err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "rule_id"})
	}
	var actorUUID any
	if _, err := uuid.Parse(actorID); err == nil {
		actorUUID = actorID
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	row := tx.QueryRow(ctx, `
		UPDATE alert_rules
		SET enabled = $3, updated_by = $4, updated_at = now()
		WHERE workspace_id = $1 AND id = $2
		RETURNING id::text, workspace_id::text, name, description, scope_kind, coalesce(scope_id::text, ''),
		          is_builtin, builtin_key, preset_id, enabled, severity, query_mode, metric_name,
		          aggregation, window_seconds, label_matchers, operator, threshold, no_data_behavior,
		          promql_expr, eval_interval_seconds, for_seconds, repeat_interval_seconds, notify_on_resolve,
		          labels, annotations, last_eval_at, last_eval_error, coalesce(created_by::text, ''),
		          created_at, updated_at,
		          coalesce((SELECT count(*)::int FROM alert_events e WHERE e.rule_id = alert_rules.id AND e.state IN ('firing', 'acknowledged')), 0)`,
		workspaceID, ruleID, enabled, actorUUID)
	updated, err := scanRule(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return Rule{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if !enabled {
		if err := s.resolveRuleActiveEventsTx(ctx, tx, workspaceID, ruleID, actorKind, actorID, "rule_disabled"); err != nil {
			return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		updated.ActiveAlertCount = 0
	}
	_ = audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "alerting.rule.toggle", TargetKind: "alert_rule", TargetID: updated.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"enabled": enabled},
	})
	if err := tx.Commit(ctx); err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return updated, nil
}

// ResetBuiltinRule restores a built-in rule's threshold, severity, and evaluation parameters to its catalog defaults.
func (s *Service) ResetBuiltinRule(ctx context.Context, workspaceID, ruleID, actorKind, actorID string, meta RequestMeta) (Rule, error) {
	existing, err := s.GetRule(ctx, workspaceID, ruleID)
	if err != nil {
		return Rule{}, err
	}
	if !existing.IsBuiltin {
		return Rule{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": "not_builtin_rule"})
	}
	tpl, ok := BuiltinTemplateByKey(existing.BuiltinKey)
	if !ok {
		return Rule{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	enabled := !tpl.DefaultDisabled
	notify := true
	return s.UpdateRule(ctx, workspaceID, ruleID, actorKind, actorID, RuleInput{
		Name:                  tpl.Name["zh-CN"],
		Description:           tpl.Summary["zh-CN"],
		ScopeKind:             existing.ScopeKind,
		ScopeID:               existing.ScopeID,
		Enabled:               &enabled,
		Severity:              tpl.Severity,
		QueryMode:             tpl.QueryMode,
		MetricName:            tpl.MetricName,
		Aggregation:           tpl.Aggregation,
		WindowSeconds:         tpl.WindowSeconds,
		LabelMatchers:         tpl.LabelMatchers,
		Operator:              tpl.Operator,
		Threshold:             tpl.Threshold,
		NoDataBehavior:        tpl.NoData,
		PromQLExpr:            tpl.PromQLExpr,
		EvalIntervalSeconds:   30,
		ForSeconds:            tpl.ForSeconds,
		RepeatIntervalSeconds: presetRepeatInterval(tpl),
		NotifyOnResolve:       &notify,
		Annotations: map[string]string{
			"summary":    tpl.Summary["zh-CN"],
			"summary_en": tpl.Summary["en"],
			"name_en":    tpl.Name["en"],
		},
	}, meta)
}

// DeleteRule deletes a custom alert rule. Built-in rules cannot be deleted.
func (s *Service) DeleteRule(ctx context.Context, workspaceID, ruleID, actorKind, actorID string, meta RequestMeta) error {
	if _, err := uuid.Parse(ruleID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "rule_id"})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var isBuiltin bool
	err = tx.QueryRow(ctx, `SELECT is_builtin FROM alert_rules WHERE workspace_id = $1 AND id = $2 FOR UPDATE`, workspaceID, ruleID).Scan(&isBuiltin)
	if errors.Is(err, pgx.ErrNoRows) {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	if isBuiltin {
		return v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "builtin_rule_cannot_delete"})
	}
	if err := s.resolveRuleActiveEventsTx(ctx, tx, workspaceID, ruleID, actorKind, actorID, "rule_deleted"); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM alert_rules WHERE workspace_id = $1 AND id = $2`, workspaceID, ruleID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "alerting.rule.delete", TargetKind: "alert_rule", TargetID: ruleID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	}); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// resolveRuleActiveEventsTx resolves any active alert events and clears pending states when a rule is disabled or deleted.
func (s *Service) resolveRuleActiveEventsTx(ctx context.Context, tx pgx.Tx, workspaceID, ruleID, actorKind, actorID, reason string) error {
	now := s.now()
	var actorUUID any
	if _, err := uuid.Parse(actorID); err == nil {
		actorUUID = actorID
	}
	if actorKind == "" {
		actorKind = "system"
	}
	if _, err := tx.Exec(ctx, `DELETE FROM alert_rule_states WHERE rule_id = $1`, ruleID); err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `
		UPDATE alert_events
		SET state = 'resolved', resolved_at = $3, resolved_by = $4, resolve_reason = $5, updated_at = $3
		WHERE workspace_id = $1 AND rule_id = $2 AND state IN ('firing', 'acknowledged')
		RETURNING id::text`,
		workspaceID, ruleID, now, actorUUID, reason)
	if err != nil {
		return err
	}
	var resolvedIDs []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			resolvedIDs = append(resolvedIDs, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	actorIDClean := strings.TrimSpace(actorID)
	actorName := s.lookupUserName(ctx, actorIDClean)
	for _, evID := range resolvedIDs {
		if _, err := tx.Exec(ctx, `
			INSERT INTO alert_event_activities (workspace_id, event_id, action, actor_kind, actor_id, actor_name, message, created_at)
			VALUES ($1, $2, 'resolved', $3, $4, $5, $6, $7)`,
			workspaceID, evID, actorKind, actorIDClean, actorName, reason, now); err != nil {
			return err
		}
	}
	return nil
}

// PreviewRule validates and evaluates a visual or PromQL rule expression against live metrics without persisting it.
func (s *Service) PreviewRule(ctx context.Context, workspaceID string, in RuleInput) RulePreviewResult {
	mode := strings.ToLower(strings.TrimSpace(in.QueryMode))
	if mode == "" {
		mode = QueryModeVisual
	}
	scopeKind := strings.ToLower(strings.TrimSpace(in.ScopeKind))
	if !isValidScopeKind(scopeKind) {
		scopeKind = ScopeMachine
	}
	scopeID := strings.TrimSpace(in.ScopeID)
	if scopeKind == ScopeSystem {
		scopeID = ""
	}
	now := s.now()

	if mode == QueryModeVisual {
		metric := strings.TrimSpace(in.MetricName)
		if metric == "" {
			return RulePreviewResult{Valid: false, Error: "metric_name is required"}
		}
		agg := strings.ToLower(strings.TrimSpace(in.Aggregation))
		if !isValidAggregation(agg) {
			agg = "avg"
		}
		win := in.WindowSeconds
		if win < 15 {
			win = 300
		}
		op := strings.TrimSpace(in.Operator)
		if !isValidOperator(op) {
			op = ">"
		}
		compiled := CompileVisualPromQL(metric, agg, win, in.LabelMatchers, op, in.Threshold)
		samples, err := EvalVisualSeries(ctx, s.store, workspaceID, scopeKind, scopeID, metric, agg, win, in.LabelMatchers, now)
		if err != nil {
			return RulePreviewResult{Valid: false, CompiledPromQL: compiled, Error: err.Error()}
		}
		out := make([]PreviewSeries, 0, len(samples))
		firing := 0
		for _, smp := range samples {
			isFire := CompareFloat(smp.Value, op, in.Threshold)
			if isFire {
				firing++
			}
			out = append(out, PreviewSeries{
				TargetKind: smp.TargetKind,
				TargetID:   smp.TargetID,
				Labels:     smp.Labels,
				Value:      roundDisplay(smp.Value),
				Firing:     isFire,
			})
		}
		return RulePreviewResult{
			Valid:          true,
			CompiledPromQL: compiled,
			SeriesCount:    len(out),
			FiringCount:    firing,
			Series:         out,
		}
	}

	expr := strings.TrimSpace(in.PromQLExpr)
	if expr == "" {
		return RulePreviewResult{Valid: false, Error: "promql_expr is required"}
	}
	if err := ValidatePromQL(expr); err != nil {
		return RulePreviewResult{Valid: false, CompiledPromQL: expr, Error: err.Error()}
	}
	samples, filtered, err := EvalRuleExpression(ctx, s.store, workspaceID, scopeKind, scopeID, expr, now)
	if err != nil {
		return RulePreviewResult{Valid: false, CompiledPromQL: expr, Error: err.Error()}
	}
	out := make([]PreviewSeries, 0, len(samples))
	firing := 0
	for _, smp := range samples {
		isFire := filtered || smp.Value != 0
		if isFire {
			firing++
		}
		out = append(out, PreviewSeries{
			TargetKind: smp.TargetKind,
			TargetID:   smp.TargetID,
			Labels:     smp.Labels,
			Value:      roundDisplay(smp.Value),
			Firing:     isFire,
		})
	}
	return RulePreviewResult{
		Valid:          true,
		CompiledPromQL: expr,
		SeriesCount:    len(out),
		FiringCount:    firing,
		Series:         out,
	}
}

const maxTriageAlertLimit = 1000

const activeSilencePredicate = `(e.silenced_by_id IS NOT NULL AND EXISTS (
	SELECT 1 FROM alert_silences sl
	WHERE sl.id = e.silenced_by_id AND sl.expired_early_at IS NULL AND sl.starts_at <= $2 AND sl.ends_at > $2
))`

func buildEventFilterConditions(workspaceID string, now time.Time, filter EventFilter) ([]string, []any, error) {
	args := []any{workspaceID, now}
	conds := []string{"e.workspace_id = $1"}

	switch strings.ToLower(strings.TrimSpace(filter.Status)) {
	case "", "active":
		conds = append(conds, "e.state IN ('firing', 'acknowledged')")
	case "history":
		conds = append(conds, "e.state IN ('resolved', 'closed')")
	case "firing", "acknowledged", "resolved", "closed":
		args = append(args, strings.ToLower(strings.TrimSpace(filter.Status)))
		conds = append(conds, fmt.Sprintf("e.state = $%d", len(args)))
	case "all":
	}
	if sev := strings.TrimSpace(filter.Severity); sev != "" && sev != "all" {
		args = append(args, sev)
		conds = append(conds, fmt.Sprintf("e.severity = $%d", len(args)))
	}
	if sk := strings.TrimSpace(filter.ScopeKind); sk != "" && sk != "all" {
		args = append(args, sk)
		conds = append(conds, fmt.Sprintf("e.scope_kind = $%d", len(args)))
	}
	if sid := strings.TrimSpace(filter.ScopeID); sid != "" {
		if _, err := uuid.Parse(sid); err != nil {
			return nil, nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
		}
		args = append(args, sid)
		conds = append(conds, fmt.Sprintf("e.scope_id = $%d", len(args)))
	}
	if rid := strings.TrimSpace(filter.RuleID); rid != "" {
		if _, err := uuid.Parse(rid); err != nil {
			return nil, nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "rule_id"})
		}
		args = append(args, rid)
		conds = append(conds, fmt.Sprintf("e.rule_id = $%d", len(args)))
	}
	if len(filter.AllowedAppIDs) > 0 {
		args = append(args, filter.AllowedAppIDs)
		conds = append(conds, fmt.Sprintf("(e.scope_kind = 'app' AND e.scope_id::text = ANY($%d::text[]))", len(args)))
	}
	if filter.ExcludeSilenced {
		conds = append(conds, "NOT "+activeSilencePredicate)
	}
	for _, token := range strings.Fields(filter.Query) {
		args = append(args, "%"+token+"%")
		idx := len(args)
		conds = append(conds, fmt.Sprintf("(e.rule_name ILIKE $%d OR e.target_name ILIKE $%d OR e.metric_name ILIKE $%d OR e.id::text ILIKE $%d)", idx, idx, idx, idx))
	}
	return conds, args, nil
}

// ListEvents returns alert events filtered by state, severity, scope, rule, or keyword.
func (s *Service) ListEvents(ctx context.Context, workspaceID string, filter EventFilter) ([]Event, error) {
	now := s.now()
	conds, args, err := buildEventFilterConditions(workspaceID, now, filter)
	if err != nil {
		return nil, err
	}
	limit := filter.Limit
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	return s.queryEvents(ctx, conds, args, limit)
}

// ListTriageEvents returns unsilenced firing alert events matching filter along with the exact
// post-filter count before applying limit. Passing filter.Limit <= 0 returns only the exact count.
func (s *Service) ListTriageEvents(ctx context.Context, workspaceID string, filter EventFilter) ([]Event, int, error) {
	now := s.now()
	filter.Status = StateFiring
	filter.ExcludeSilenced = true
	conds, args, err := buildEventFilterConditions(workspaceID, now, filter)
	if err != nil {
		return nil, 0, err
	}

	limit := filter.Limit
	if limit > maxTriageAlertLimit {
		limit = maxTriageAlertLimit
	}
	if limit <= 0 {
		total, countErr := s.countEvents(ctx, conds, args)
		return nil, total, countErr
	}

	events, queryErr := s.queryEvents(ctx, conds, args, limit)
	if queryErr != nil {
		return nil, 0, queryErr
	}
	if len(events) < limit {
		return events, len(events), nil
	}
	total, countErr := s.countEvents(ctx, conds, args)
	if countErr != nil {
		return nil, 0, countErr
	}
	return events, total, nil
}

func (s *Service) countEvents(ctx context.Context, conds []string, args []any) (int, error) {
	var total int
	if err := s.pool.QueryRow(ctx, `SELECT COUNT(*)::int FROM alert_events e WHERE `+strings.Join(conds, " AND "), args...).Scan(&total); err != nil {
		return 0, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	return total, nil
}

func (s *Service) queryEvents(ctx context.Context, conds []string, baseArgs []any, limit int) ([]Event, error) {
	args := make([]any, len(baseArgs), len(baseArgs)+1)
	copy(args, baseArgs)
	args = append(args, limit)

	rows, err := s.pool.Query(ctx, `
		SELECT e.id::text, e.workspace_id::text, coalesce(e.rule_id::text, ''), e.fingerprint,
		       e.rule_name, e.scope_kind, coalesce(e.scope_id::text, ''), e.target_name,
		       e.severity, e.state, e.metric_name, e.trigger_expr, e.trigger_value, e.threshold, e.operator,
		       e.labels, e.annotations, e.started_at, e.last_eval_at,
		       e.acked_at, coalesce(e.acked_by::text, ''), coalesce(ua.display_name, ''), e.ack_note,
		       e.resolved_at, coalesce(e.resolved_by::text, ''), coalesce(ur.display_name, ''), e.resolve_reason,
		       e.closed_at, coalesce(e.closed_by::text, ''), coalesce(uc.display_name, ''), e.close_note,
		       e.last_notified_at, e.notify_count, coalesce(e.silenced_by_id::text, ''),
		       `+activeSilencePredicate+`,
		       e.created_at, e.updated_at
		FROM alert_events e
		LEFT JOIN users ua ON ua.id = e.acked_by
		LEFT JOIN users ur ON ur.id = e.resolved_by
		LEFT JOIN users uc ON uc.id = e.closed_by
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY CASE e.state WHEN 'firing' THEN 0 WHEN 'acknowledged' THEN 1 WHEN 'resolved' THEN 2 ELSE 3 END,
		         CASE e.severity WHEN 'critical' THEN 0 WHEN 'info' THEN 2 ELSE 1 END,
		         e.started_at DESC,
		         e.id::text ASC
		LIMIT $`+fmt.Sprintf("%d", len(args)), args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	out := make([]Event, 0)
	for rows.Next() {
		ev, scanErr := scanEvent(rows)
		if scanErr != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// GetEventDetail returns one alert event along with its activity timeline and notification deliveries.
func (s *Service) GetEventDetail(ctx context.Context, workspaceID, eventID string) (EventDetail, error) {
	if _, err := uuid.Parse(eventID); err != nil {
		return EventDetail{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "event_id"})
	}
	now := s.now()
	row := s.pool.QueryRow(ctx, `
		SELECT e.id::text, e.workspace_id::text, coalesce(e.rule_id::text, ''), e.fingerprint,
		       e.rule_name, e.scope_kind, coalesce(e.scope_id::text, ''), e.target_name,
		       e.severity, e.state, e.metric_name, e.trigger_expr, e.trigger_value, e.threshold, e.operator,
		       e.labels, e.annotations, e.started_at, e.last_eval_at,
		       e.acked_at, coalesce(e.acked_by::text, ''), coalesce(ua.display_name, ''), e.ack_note,
		       e.resolved_at, coalesce(e.resolved_by::text, ''), coalesce(ur.display_name, ''), e.resolve_reason,
		       e.closed_at, coalesce(e.closed_by::text, ''), coalesce(uc.display_name, ''), e.close_note,
		       e.last_notified_at, e.notify_count, coalesce(e.silenced_by_id::text, ''),
		       (e.silenced_by_id IS NOT NULL AND EXISTS (
		           SELECT 1 FROM alert_silences sl
		           WHERE sl.id = e.silenced_by_id AND sl.expired_early_at IS NULL AND sl.starts_at <= $3 AND sl.ends_at > $3
		       )),
		       e.created_at, e.updated_at
		FROM alert_events e
		LEFT JOIN users ua ON ua.id = e.acked_by
		LEFT JOIN users ur ON ur.id = e.resolved_by
		LEFT JOIN users uc ON uc.id = e.closed_by
		WHERE e.workspace_id = $1 AND e.id = $2`, workspaceID, eventID, now)
	ev, err := scanEvent(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return EventDetail{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return EventDetail{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	activities := make([]EventActivity, 0)
	if aRows, aErr := s.pool.Query(ctx, `
		SELECT id::text, event_id::text, action, actor_kind, actor_id, actor_name, message, metadata, created_at
		FROM alert_event_activities
		WHERE workspace_id = $1 AND event_id = $2
		ORDER BY created_at ASC`, workspaceID, eventID); aErr == nil {
		defer aRows.Close()
		for aRows.Next() {
			var a EventActivity
			var rawMeta []byte
			if aRows.Scan(&a.ID, &a.EventID, &a.Action, &a.ActorKind, &a.ActorID, &a.ActorName, &a.Message, &rawMeta, &a.CreatedAt) == nil {
				a.Metadata = unmarshalAnyMap(rawMeta)
				a.CreatedAt = a.CreatedAt.UTC()
				activities = append(activities, a)
			}
		}
	}

	deliveries := make([]Delivery, 0)
	if dRows, dErr := s.pool.Query(ctx, `
		SELECT d.id::text, d.event_id::text, coalesce(d.channel_id::text, ''), d.channel_type,
		       coalesce(d.recipient_user_id::text, ''), coalesce(u.display_name, ''), d.status, d.error_message, d.sent_at
		FROM alert_deliveries d
		LEFT JOIN users u ON u.id = d.recipient_user_id
		WHERE d.workspace_id = $1 AND d.event_id = $2
		ORDER BY d.sent_at DESC
		LIMIT 50`, workspaceID, eventID); dErr == nil {
		defer dRows.Close()
		for dRows.Next() {
			var d Delivery
			if dRows.Scan(&d.ID, &d.EventID, &d.ChannelID, &d.ChannelType, &d.RecipientUserID, &d.RecipientName, &d.Status, &d.ErrorMessage, &d.SentAt) == nil {
				d.SentAt = d.SentAt.UTC()
				deliveries = append(deliveries, d)
			}
		}
	}

	return EventDetail{Event: ev, Activities: activities, Deliveries: deliveries}, nil
}

// EventDrilldownMetrics queries time-series telemetry around an alert event's time window for root-cause inspection.
type DrilldownResponse struct {
	EventID    string                   `json:"event_id"`
	From       time.Time                `json:"from"`
	To         time.Time                `json:"to"`
	Primary    *monitoring.QueryResult  `json:"primary,omitempty"`
	Companions []monitoring.QueryResult `json:"companions"`
}

func (s *Service) EventDrilldownMetrics(ctx context.Context, workspaceID, eventID string, padMinutes int) (DrilldownResponse, error) {
	detail, err := s.GetEventDetail(ctx, workspaceID, eventID)
	if err != nil {
		return DrilldownResponse{}, err
	}
	ev := detail.Event
	if padMinutes <= 0 {
		padMinutes = 30
	}
	if padMinutes > 720 {
		padMinutes = 720
	}
	pad := time.Duration(padMinutes) * time.Minute
	from := ev.StartedAt.Add(-pad)
	endAnchor := s.now()
	if ev.ResolvedAt != nil {
		endAnchor = ev.ResolvedAt.Add(15 * time.Minute)
		if endAnchor.After(s.now()) {
			endAnchor = s.now()
		}
	}
	to := endAnchor

	resp := DrilldownResponse{
		EventID:    ev.ID,
		From:       from.UTC(),
		To:         to.UTC(),
		Companions: make([]monitoring.QueryResult, 0),
	}
	if s.store == nil {
		return resp, nil
	}

	targetKind := ev.ScopeKind
	targetID := ev.ScopeID
	if targetKind == ScopeSystem && targetID == "" {
		targetID = workspaceID
	}

	primaryMetric := strings.TrimSpace(ev.MetricName)
	if primaryMetric == "" {
		primaryMetric = ExtractPrimaryMetric(ev.TriggerExpr)
	}
	if primaryMetric != "" {
		if qRes, qErr := s.store.QueryRange(ctx, monitoring.QueryRequest{
			WorkspaceID: workspaceID,
			MetricName:  primaryMetric,
			TargetKind:  targetKind,
			TargetID:    targetID,
			From:        from,
			To:          to,
		}); qErr == nil {
			resp.Primary = &qRes
		}
	}

	// Fetch scope-appropriate companion metrics so operators can correlate CPU/memory/readiness around the incident.
	companions := companionMetricsForScope(ev.ScopeKind)
	for _, m := range companions {
		if m == primaryMetric {
			continue
		}
		qRes, qErr := s.store.QueryRange(ctx, monitoring.QueryRequest{
			WorkspaceID: workspaceID,
			MetricName:  m,
			TargetKind:  targetKind,
			TargetID:    targetID,
			From:        from,
			To:          to,
		})
		if qErr == nil && len(qRes.Series) > 0 {
			resp.Companions = append(resp.Companions, qRes)
		}
	}
	return resp, nil
}

func companionMetricsForScope(scopeKind string) []string {
	switch scopeKind {
	case ScopeMachine:
		return []string{"cpu_usage_active", "mem_used_percent", "disk_used_percent", "system_load_norm_5"}
	case ScopeCluster:
		return []string{"cluster_cpu_utilization_percent", "cluster_memory_utilization_percent", "cluster_nodes_not_ready", "cluster_reachable"}
	case ScopeEnvironment:
		return []string{"env_pod_readiness_percent", "env_clusters_unhealthy", "env_container_restarts_15m", "env_cert_min_expiry_days"}
	case ScopeApp:
		return []string{"app_pods_ready", "app_container_restarts_15m", "app_cpu_millicores", "app_memory_bytes"}
	case ScopeSystem:
		return []string{"podgents_runs_error_rate_percent", "podgents_machines_offline", "podgents_builds_failed_15m", "podgents_releases_failed_15m"}
	default:
		return nil
	}
}

// TransitionEvent advances an alert event through acknowledge, unacknowledge, resolve, close, or comment actions.
func (s *Service) TransitionEvent(ctx context.Context, workspaceID, eventID, action, note, actorKind, actorID string, meta RequestMeta) (EventDetail, error) {
	if _, err := uuid.Parse(eventID); err != nil {
		return EventDetail{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "event_id"})
	}
	note = truncateRunes(strings.TrimSpace(note), 1000)
	var actorUUID any
	if _, err := uuid.Parse(actorID); err == nil {
		actorUUID = actorID
	}
	actorName := s.lookupUserName(ctx, actorID)
	now := s.now()

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return EventDetail{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var currentState, ruleID, fingerprint string
	err = tx.QueryRow(ctx, `
		SELECT state, coalesce(rule_id::text, ''), fingerprint
		FROM alert_events
		WHERE workspace_id = $1 AND id = $2
		FOR UPDATE`, workspaceID, eventID).Scan(&currentState, &ruleID, &fingerprint)
	if errors.Is(err, pgx.ErrNoRows) {
		return EventDetail{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return EventDetail{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	var activityAction string
	switch action {
	case "ack":
		if currentState != StateFiring {
			return EventDetail{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "event_not_firing"})
		}
		_, err = tx.Exec(ctx, `
			UPDATE alert_events
			SET state = 'acknowledged', acked_at = $3, acked_by = $4, ack_note = $5, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, eventID, now, actorUUID, note)
		activityAction = "acknowledged"
	case "unack":
		if currentState != StateAcknowledged {
			return EventDetail{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "event_not_acknowledged"})
		}
		_, err = tx.Exec(ctx, `
			UPDATE alert_events
			SET state = 'firing', acked_at = NULL, acked_by = NULL, ack_note = '', updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, eventID, now)
		activityAction = "unacknowledged"
	case "resolve":
		if currentState != StateFiring && currentState != StateAcknowledged {
			return EventDetail{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "event_already_resolved"})
		}
		reason := note
		if reason == "" {
			reason = "manual"
		}
		_, err = tx.Exec(ctx, `
			UPDATE alert_events
			SET state = 'resolved', resolved_at = $3, resolved_by = $4, resolve_reason = $5, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, eventID, now, actorUUID, reason)
		if ruleID != "" {
			_, _ = tx.Exec(ctx, `DELETE FROM alert_rule_states WHERE rule_id = $1 AND fingerprint = $2`, ruleID, fingerprint)
		}
		activityAction = "resolved"
	case "close":
		if currentState == StateClosed {
			return EventDetail{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "event_already_closed"})
		}
		_, err = tx.Exec(ctx, `
			UPDATE alert_events
			SET state = 'closed',
			    resolved_at = coalesce(resolved_at, $3),
			    resolved_by = coalesce(resolved_by, $4),
			    closed_at = $3, closed_by = $4, close_note = $5, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, workspaceID, eventID, now, actorUUID, note)
		if ruleID != "" {
			_, _ = tx.Exec(ctx, `DELETE FROM alert_rule_states WHERE rule_id = $1 AND fingerprint = $2`, ruleID, fingerprint)
		}
		activityAction = "closed"
	case "comment":
		if note == "" {
			return EventDetail{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "note"})
		}
		activityAction = "commented"
	default:
		return EventDetail{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "action"})
	}
	if err != nil {
		return EventDetail{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	_, err = tx.Exec(ctx, `
		INSERT INTO alert_event_activities (workspace_id, event_id, action, actor_kind, actor_id, actor_name, message, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		workspaceID, eventID, activityAction, actorKind, actorID, actorName, note, now)
	if err != nil {
		return EventDetail{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	_ = audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "alerting.event." + activityAction, TargetKind: "alert_event", TargetID: eventID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	})
	if err := tx.Commit(ctx); err != nil {
		return EventDetail{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return s.GetEventDetail(ctx, workspaceID, eventID)
}

// ListSilences returns workspace silences ordered with active ones first.
func (s *Service) ListSilences(ctx context.Context, workspaceID string, activeOnly bool) ([]Silence, error) {
	now := s.now()
	cond := "sl.workspace_id = $1"
	args := []any{workspaceID, now}
	if activeOnly {
		cond += " AND sl.expired_early_at IS NULL AND sl.starts_at <= $2 AND sl.ends_at > $2"
	}
	rows, err := s.pool.Query(ctx, `
		SELECT sl.id::text, sl.workspace_id::text, sl.name, sl.comment,
		       sl.scope_kind, coalesce(sl.scope_id::text, ''), coalesce(sl.rule_id::text, ''),
		       coalesce(r.name, ''), sl.severity, sl.matchers, sl.starts_at, sl.ends_at,
		       sl.expired_early_at, coalesce(sl.created_by::text, ''), coalesce(u.display_name, ''), sl.created_at
		FROM alert_silences sl
		LEFT JOIN alert_rules r ON r.id = sl.rule_id
		LEFT JOIN users u ON u.id = sl.created_by
		WHERE `+cond+`
		ORDER BY (sl.expired_early_at IS NULL AND sl.starts_at <= $2 AND sl.ends_at > $2) DESC, sl.created_at DESC
		LIMIT 200`, args...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	targetNames := s.loadTargetNames(ctx, workspaceID)
	out := make([]Silence, 0)
	for rows.Next() {
		var item Silence
		var rawMatchers []byte
		if err := rows.Scan(
			&item.ID, &item.WorkspaceID, &item.Name, &item.Comment,
			&item.ScopeKind, &item.ScopeID, &item.RuleID, &item.RuleName,
			&item.Severity, &rawMatchers, &item.StartsAt, &item.EndsAt,
			&item.ExpiredEarlyAt, &item.CreatedBy, &item.CreatedByName, &item.CreatedAt,
		); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		item.Matchers = unmarshalMatchers(rawMatchers)
		item.StartsAt = item.StartsAt.UTC()
		item.EndsAt = item.EndsAt.UTC()
		item.CreatedAt = item.CreatedAt.UTC()
		if item.ExpiredEarlyAt != nil {
			u := item.ExpiredEarlyAt.UTC()
			item.ExpiredEarlyAt = &u
		}
		item.Status = silenceStatus(item, now)
		if item.ScopeKind != "" && item.ScopeID != "" {
			item.TargetName = targetNames[item.ScopeKind+":"+item.ScopeID]
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// listActiveSilencesRaw loads active silences for evaluation without extra target name joins.
func (s *Service) listActiveSilencesRaw(ctx context.Context, workspaceID string, now time.Time) ([]Silence, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, workspace_id::text, scope_kind, coalesce(scope_id::text, ''), coalesce(rule_id::text, ''),
		       severity, matchers, starts_at, ends_at, expired_early_at
		FROM alert_silences
		WHERE workspace_id = $1 AND expired_early_at IS NULL AND starts_at <= $2 AND ends_at > $2`,
		workspaceID, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Silence, 0)
	for rows.Next() {
		var item Silence
		var rawMatchers []byte
		if err := rows.Scan(
			&item.ID, &item.WorkspaceID, &item.ScopeKind, &item.ScopeID, &item.RuleID,
			&item.Severity, &rawMatchers, &item.StartsAt, &item.EndsAt, &item.ExpiredEarlyAt,
		); err != nil {
			return nil, err
		}
		item.Matchers = unmarshalMatchers(rawMatchers)
		item.StartsAt = item.StartsAt.UTC()
		item.EndsAt = item.EndsAt.UTC()
		out = append(out, item)
	}
	return out, rows.Err()
}

// CreateSilence persists a temporary mute window and links any currently matching active alerts.
func (s *Service) CreateSilence(ctx context.Context, workspaceID, actorKind, actorID string, in SilenceInput, meta RequestMeta) (Silence, error) {
	now := s.now()
	// When created directly from an alert event, inherit scope/rule/target from that event.
	if evID := strings.TrimSpace(in.EventID); evID != "" {
		if detail, err := s.GetEventDetail(ctx, workspaceID, evID); err == nil {
			if in.ScopeKind == "" {
				in.ScopeKind = detail.Event.ScopeKind
			}
			if in.ScopeID == "" {
				in.ScopeID = detail.Event.ScopeID
			}
			if in.RuleID == "" {
				in.RuleID = detail.Event.RuleID
			}
			if strings.TrimSpace(in.Name) == "" {
				in.Name = detail.Event.RuleName
				if detail.Event.TargetName != "" {
					in.Name += " · " + detail.Event.TargetName
				}
			}
		}
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = "临时屏蔽"
	}
	name = truncateRunes(name, 120)
	comment := truncateRunes(strings.TrimSpace(in.Comment), 500)
	scopeKind := strings.TrimSpace(in.ScopeKind)
	if scopeKind != "" && !isValidScopeKind(scopeKind) {
		return Silence{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_kind"})
	}
	var scopeUUID any
	if sid := strings.TrimSpace(in.ScopeID); sid != "" {
		if _, err := uuid.Parse(sid); err != nil {
			return Silence{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
		}
		scopeUUID = sid
	}
	var ruleUUID any
	if rid := strings.TrimSpace(in.RuleID); rid != "" {
		if _, err := uuid.Parse(rid); err != nil {
			return Silence{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "rule_id"})
		}
		ruleUUID = rid
	}
	severity := strings.TrimSpace(in.Severity)
	if severity != "" && !isValidSeverity(severity) {
		return Silence{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "severity"})
	}

	startsAt := now
	if in.StartsAt != nil && !in.StartsAt.IsZero() {
		startsAt = in.StartsAt.UTC()
	}
	var endsAt time.Time
	if in.EndsAt != nil && !in.EndsAt.IsZero() {
		endsAt = in.EndsAt.UTC()
	} else {
		mins := in.DurationMinutes
		if mins <= 0 {
			mins = 60
		}
		if mins > 43200 {
			mins = 43200
		}
		endsAt = startsAt.Add(time.Duration(mins) * time.Minute)
	}
	if !endsAt.After(startsAt) || !endsAt.After(now) {
		return Silence{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "ends_at"})
	}
	matchers := sanitizeMatchers(in.Matchers)
	matchersJSON, _ := json.Marshal(matchers)
	var actorUUID any
	if _, err := uuid.Parse(actorID); err == nil {
		actorUUID = actorID
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Silence{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var created Silence
	var rawM []byte
	err = tx.QueryRow(ctx, `
		INSERT INTO alert_silences (
			workspace_id, name, comment, scope_kind, scope_id, rule_id, severity, matchers, starts_at, ends_at, created_by
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)
		RETURNING id::text, workspace_id::text, name, comment, scope_kind, coalesce(scope_id::text, ''),
		          coalesce(rule_id::text, ''), severity, matchers, starts_at, ends_at, created_at`,
		workspaceID, name, comment, scopeKind, scopeUUID, ruleUUID, severity, matchersJSON, startsAt, endsAt, actorUUID).Scan(
		&created.ID, &created.WorkspaceID, &created.Name, &created.Comment, &created.ScopeKind,
		&created.ScopeID, &created.RuleID, &created.Severity, &rawM, &created.StartsAt, &created.EndsAt, &created.CreatedAt)
	if err != nil {
		return Silence{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	created.Matchers = unmarshalMatchers(rawM)
	created.StartsAt = created.StartsAt.UTC()
	created.EndsAt = created.EndsAt.UTC()
	created.CreatedAt = created.CreatedAt.UTC()
	created.Status = silenceStatus(created, now)

	// Only attach the silence to active events when the silence window is active at creation time.
	if evID := strings.TrimSpace(in.EventID); evID != "" && created.Status == "active" {
		actorName := s.lookupUserName(ctx, actorID)
		tag, _ := tx.Exec(ctx, `
			UPDATE alert_events
			SET silenced_by_id = $3, updated_at = $4
			WHERE workspace_id = $1 AND id = $2 AND state IN ('firing', 'acknowledged')`,
			workspaceID, evID, created.ID, now)
		if tag.RowsAffected() > 0 {
			_, _ = tx.Exec(ctx, `
				INSERT INTO alert_event_activities (workspace_id, event_id, action, actor_kind, actor_id, actor_name, message, created_at)
				VALUES ($1, $2, 'silenced', $3, $4, $5, $6, $7)`,
				workspaceID, evID, actorKind, strings.TrimSpace(actorID), actorName, comment, now)
		}
	}
	_ = audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "alerting.silence.create", TargetKind: "alert_silence", TargetID: created.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	})
	if err := tx.Commit(ctx); err != nil {
		return Silence{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return created, nil
}

// ExpireSilence immediately ends an active silence.
func (s *Service) ExpireSilence(ctx context.Context, workspaceID, silenceID, actorKind, actorID string, meta RequestMeta) error {
	if _, err := uuid.Parse(silenceID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "silence_id"})
	}
	now := s.now()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		UPDATE alert_silences SET expired_early_at = coalesce(expired_early_at, $3), updated_at = $3
		WHERE workspace_id = $1 AND id = $2`, workspaceID, silenceID, now)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	_ = audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "alerting.silence.expire", TargetKind: "alert_silence", TargetID: silenceID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
	})
	return tx.Commit(ctx)
}

// ListSubscriptions returns the current user's alert subscriptions in a workspace.
func (s *Service) ListSubscriptions(ctx context.Context, workspaceID, userID string) ([]Subscription, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT sub.id::text, sub.workspace_id::text, sub.user_id::text, sub.target_type,
		       sub.scope_kind, coalesce(sub.scope_id::text, ''), coalesce(sub.rule_id::text, ''),
		       coalesce(r.name, ''), sub.severities, coalesce(sub.channel_ids::text[], ARRAY[]::text[]),
		       sub.enabled, sub.created_at, sub.updated_at
		FROM alert_subscriptions sub
		LEFT JOIN alert_rules r ON r.id = sub.rule_id
		WHERE sub.workspace_id = $1 AND sub.user_id = $2
		ORDER BY sub.target_type ASC, sub.created_at DESC`, workspaceID, userID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	targetNames := s.loadTargetNames(ctx, workspaceID)
	out := make([]Subscription, 0)
	for rows.Next() {
		var item Subscription
		if err := rows.Scan(
			&item.ID, &item.WorkspaceID, &item.UserID, &item.TargetType,
			&item.ScopeKind, &item.ScopeID, &item.RuleID, &item.RuleName,
			&item.Severities, &item.ChannelIDs, &item.Enabled, &item.CreatedAt, &item.UpdatedAt,
		); err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if item.ScopeKind != "" && item.ScopeID != "" {
			item.TargetName = targetNames[item.ScopeKind+":"+item.ScopeID]
		}
		item.CreatedAt = item.CreatedAt.UTC()
		item.UpdatedAt = item.UpdatedAt.UTC()
		out = append(out, item)
	}
	return out, rows.Err()
}

// UpsertSubscription creates or updates one subscription for a user.
func (s *Service) UpsertSubscription(ctx context.Context, workspaceID, userID string, in SubscriptionInput) (Subscription, error) {
	if _, err := uuid.Parse(userID); err != nil {
		return Subscription{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "user_id"})
	}
	targetType := strings.ToLower(strings.TrimSpace(in.TargetType))
	scopeKind := strings.ToLower(strings.TrimSpace(in.ScopeKind))
	var scopeUUID, ruleUUID any

	switch targetType {
	case SubTargetRule:
		if _, err := uuid.Parse(in.RuleID); err != nil {
			return Subscription{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "rule_id"})
		}
		ruleUUID = in.RuleID
		if scopeKind == "" {
			_ = s.pool.QueryRow(ctx, `SELECT scope_kind FROM alert_rules WHERE workspace_id = $1 AND id = $2`, workspaceID, in.RuleID).Scan(&scopeKind)
		}
	case SubTargetObject:
		if !isValidScopeKind(scopeKind) || scopeKind == ScopeSystem {
			return Subscription{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_kind"})
		}
		if _, err := uuid.Parse(in.ScopeID); err != nil {
			return Subscription{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
		}
		scopeUUID = in.ScopeID
	case SubTargetScope:
		if !isValidScopeKind(scopeKind) {
			return Subscription{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_kind"})
		}
	default:
		return Subscription{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "target_type"})
	}

	sevs := normalizeSeverities(in.Severities)
	chIDs := make([]string, 0, len(in.ChannelIDs))
	for _, cid := range in.ChannelIDs {
		if _, err := uuid.Parse(cid); err == nil {
			chIDs = append(chIDs, cid)
		}
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	var item Subscription
	err := s.pool.QueryRow(ctx, `
		INSERT INTO alert_subscriptions (workspace_id, user_id, target_type, scope_kind, scope_id, rule_id, severities, channel_ids, enabled)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::uuid[], $9)
		ON CONFLICT (
			workspace_id, user_id, target_type, scope_kind,
			coalesce(scope_id, '00000000-0000-0000-0000-000000000000'::uuid),
			coalesce(rule_id, '00000000-0000-0000-0000-000000000000'::uuid)
		)
		DO UPDATE SET severities = EXCLUDED.severities, channel_ids = EXCLUDED.channel_ids, enabled = EXCLUDED.enabled, updated_at = now()
		RETURNING id::text, workspace_id::text, user_id::text, target_type, scope_kind,
		          coalesce(scope_id::text, ''), coalesce(rule_id::text, ''), severities,
		          coalesce(channel_ids::text[], ARRAY[]::text[]), enabled, created_at, updated_at`,
		workspaceID, userID, targetType, scopeKind, scopeUUID, ruleUUID, sevs, chIDs, enabled).Scan(
		&item.ID, &item.WorkspaceID, &item.UserID, &item.TargetType, &item.ScopeKind,
		&item.ScopeID, &item.RuleID, &item.Severities, &item.ChannelIDs, &item.Enabled, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return Subscription{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	item.CreatedAt = item.CreatedAt.UTC()
	item.UpdatedAt = item.UpdatedAt.UTC()
	return item, nil
}

// BatchSubscriptions subscribes or unsubscribes multiple rules, objects, or scope layers for a user.
func (s *Service) BatchSubscriptions(ctx context.Context, workspaceID, userID string, in BatchSubscriptionInput) (int, error) {
	action := strings.ToLower(strings.TrimSpace(in.Action))
	if action == "" {
		action = "subscribe"
	}
	if action != "subscribe" && action != "unsubscribe" {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "action"})
	}
	if len(in.Items) == 0 || len(in.Items) > 200 {
		return 0, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "items"})
	}

	affected := 0
	for _, item := range in.Items {
		if action == "subscribe" {
			if _, err := s.UpsertSubscription(ctx, workspaceID, userID, item); err == nil {
				affected++
			}
			continue
		}
		// Unsubscribe matching target; persist an explicit enabled=false opt-out when the user is a default recipient.
		if s.isDefaultRecipientForTarget(ctx, workspaceID, userID, item) {
			disabled := false
			optOut := item
			optOut.Enabled = &disabled
			if _, err := s.UpsertSubscription(ctx, workspaceID, userID, optOut); err == nil {
				affected++
			}
			continue
		}
		switch strings.ToLower(strings.TrimSpace(item.TargetType)) {
		case SubTargetRule:
			if _, err := uuid.Parse(item.RuleID); err == nil {
				tag, _ := s.pool.Exec(ctx, `
					DELETE FROM alert_subscriptions
					WHERE workspace_id = $1 AND user_id = $2 AND target_type = 'rule' AND rule_id = $3`,
					workspaceID, userID, item.RuleID)
				affected += int(tag.RowsAffected())
			}
		case SubTargetObject:
			if isValidScopeKind(item.ScopeKind) && item.ScopeID != "" {
				tag, _ := s.pool.Exec(ctx, `
					DELETE FROM alert_subscriptions
					WHERE workspace_id = $1 AND user_id = $2 AND target_type = 'object' AND scope_kind = $3 AND scope_id = $4`,
					workspaceID, userID, item.ScopeKind, item.ScopeID)
				affected += int(tag.RowsAffected())
			}
		case SubTargetScope:
			if isValidScopeKind(item.ScopeKind) {
				tag, _ := s.pool.Exec(ctx, `
					DELETE FROM alert_subscriptions
					WHERE workspace_id = $1 AND user_id = $2 AND target_type = 'scope' AND scope_kind = $3`,
					workspaceID, userID, item.ScopeKind)
				affected += int(tag.RowsAffected())
			}
		}
	}
	return affected, nil
}

// isDefaultRecipientForTarget reports whether userID receives alerts by default for the given subscription target.
func (s *Service) isDefaultRecipientForTarget(ctx context.Context, workspaceID, userID string, item SubscriptionInput) bool {
	if _, err := uuid.Parse(userID); err != nil {
		return false
	}
	isAdmin := func() bool {
		if s.notifier == nil {
			return false
		}
		admins, err := s.notifier.Admins(ctx, workspaceID)
		if err != nil {
			return false
		}
		for _, a := range admins {
			if a == userID {
				return true
			}
		}
		return false
	}
	isObjectOwner := func(scopeKind, scopeID string) bool {
		if scopeKind == ScopeSystem {
			return isAdmin()
		}
		if _, err := uuid.Parse(scopeID); err != nil {
			return false
		}
		switch scopeKind {
		case ScopeMachine:
			var ownerID, creatorID string
			if s.pool.QueryRow(ctx, `
				SELECT coalesce(m.owner_user_id::text, ''),
				       coalesce((
				           SELECT t.created_by::text FROM machine_connect_tokens t
				           WHERE t.workspace_id = m.workspace_id AND t.machine_id = m.id
				           ORDER BY t.used_at DESC NULLS LAST, t.created_at DESC LIMIT 1
				       ), '')
				FROM machines m WHERE m.workspace_id = $1 AND m.id = $2`, workspaceID, scopeID).Scan(&ownerID, &creatorID) == nil {
				if ownerID == userID || creatorID == userID {
					return true
				}
				if ownerID == "" && creatorID == "" {
					return isAdmin()
				}
			}
		case ScopeCluster:
			var creatorID string
			if s.pool.QueryRow(ctx, `SELECT coalesce(created_by::text, '') FROM clusters WHERE workspace_id = $1 AND id = $2`, workspaceID, scopeID).Scan(&creatorID) == nil {
				return creatorID == userID || (creatorID == "" && isAdmin())
			}
		case ScopeEnvironment:
			var creatorID string
			if s.pool.QueryRow(ctx, `SELECT coalesce(created_by::text, '') FROM environments WHERE workspace_id = $1 AND id = $2`, workspaceID, scopeID).Scan(&creatorID) == nil {
				return creatorID == userID || (creatorID == "" && isAdmin())
			}
		case ScopeApp:
			var ownerID, creatorID string
			if s.pool.QueryRow(ctx, `SELECT coalesce(owner_id::text, ''), coalesce(created_by::text, '') FROM apps WHERE workspace_id = $1 AND id = $2`, workspaceID, scopeID).Scan(&ownerID, &creatorID) == nil {
				if ownerID == userID || creatorID == userID {
					return true
				}
				if ownerID == "" && creatorID == "" {
					return isAdmin()
				}
			}
		}
		return false
	}

	switch strings.ToLower(strings.TrimSpace(item.TargetType)) {
	case SubTargetRule:
		if _, err := uuid.Parse(item.RuleID); err != nil {
			return false
		}
		var scopeKind, scopeID, createdBy string
		var isBuiltin bool
		if err := s.pool.QueryRow(ctx, `
			SELECT scope_kind, coalesce(scope_id::text, ''), is_builtin, coalesce(created_by::text, '')
			FROM alert_rules WHERE workspace_id = $1 AND id = $2`, workspaceID, item.RuleID).Scan(&scopeKind, &scopeID, &isBuiltin, &createdBy); err != nil {
			return false
		}
		if !isBuiltin && createdBy == userID {
			return true
		}
		if scopeID != "" || scopeKind == ScopeSystem {
			return isObjectOwner(scopeKind, scopeID)
		}
		if isAdmin() {
			return true
		}
		return s.ownsAnyObjectInScope(ctx, workspaceID, userID, scopeKind)
	case SubTargetObject:
		return isObjectOwner(strings.ToLower(strings.TrimSpace(item.ScopeKind)), strings.TrimSpace(item.ScopeID))
	case SubTargetScope:
		return isAdmin()
	default:
		return false
	}
}

// ownsAnyObjectInScope reports whether userID owns or created any active resource of scopeKind
// in the workspace so workspace-wide rule opt-outs persist enabled=false overrides.
func (s *Service) ownsAnyObjectInScope(ctx context.Context, workspaceID, userID, scopeKind string) bool {
	var exists bool
	switch scopeKind {
	case ScopeMachine:
		_ = s.pool.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM machines m
				WHERE m.workspace_id = $1 AND m.revoked_at IS NULL
				  AND (m.owner_user_id = $2 OR EXISTS (
				      SELECT 1 FROM machine_connect_tokens t
				      WHERE t.workspace_id = m.workspace_id AND t.machine_id = m.id AND t.created_by = $2
				  ))
			)`, workspaceID, userID).Scan(&exists)
	case ScopeCluster:
		_ = s.pool.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM clusters
				WHERE workspace_id = $1 AND detached_at IS NULL AND destroyed_at IS NULL AND created_by = $2
			)`, workspaceID, userID).Scan(&exists)
	case ScopeEnvironment:
		_ = s.pool.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM environments
				WHERE workspace_id = $1 AND created_by = $2
			)`, workspaceID, userID).Scan(&exists)
	case ScopeApp:
		_ = s.pool.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM apps
				WHERE workspace_id = $1 AND deleted_at IS NULL AND (owner_id = $2 OR created_by = $2)
			)`, workspaceID, userID).Scan(&exists)
	}
	return exists
}

// DeleteSubscription removes one subscription belonging to the user.
func (s *Service) DeleteSubscription(ctx context.Context, workspaceID, userID, subID string) error {
	if _, err := uuid.Parse(subID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "subscription_id"})
	}
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM alert_subscriptions WHERE workspace_id = $1 AND user_id = $2 AND id = $3`,
		workspaceID, userID, subID)
	if err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if tag.RowsAffected() == 0 {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	return nil
}

// ListChannels ensures the built-in in-app channel exists and returns all workspace channels without secrets.
func (s *Service) ListChannels(ctx context.Context, workspaceID string) ([]Channel, error) {
	s.ensureDefaultInAppChannel(ctx, workspaceID)
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, workspace_id::text, name, channel_type, enabled, is_default, config, secret_ciphertext, has_secrets, created_at, updated_at
		FROM alert_channels
		WHERE workspace_id = $1
		ORDER BY is_default DESC, created_at ASC`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	out := make([]Channel, 0)
	for rows.Next() {
		ch, err := s.scanChannel(rows, false)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

// listChannelsWithSecrets loads workspace channels with decrypted secret maps for server-side dispatch.
func (s *Service) listChannelsWithSecrets(ctx context.Context, workspaceID string) ([]Channel, error) {
	s.ensureDefaultInAppChannel(ctx, workspaceID)
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, workspace_id::text, name, channel_type, enabled, is_default, config, secret_ciphertext, has_secrets, created_at, updated_at
		FROM alert_channels
		WHERE workspace_id = $1
		ORDER BY is_default DESC, created_at ASC`, workspaceID)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer rows.Close()

	out := make([]Channel, 0)
	for rows.Next() {
		ch, err := s.scanChannel(rows, true)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, ch)
	}
	return out, rows.Err()
}

func (s *Service) scanChannel(row rowScanner, includePlaintext bool) (Channel, error) {
	var ch Channel
	var rawCfg []byte
	var ciphertext []byte
	if err := row.Scan(&ch.ID, &ch.WorkspaceID, &ch.Name, &ch.ChannelType, &ch.Enabled, &ch.IsDefault, &rawCfg, &ciphertext, &ch.HasSecrets, &ch.CreatedAt, &ch.UpdatedAt); err != nil {
		return Channel{}, err
	}
	ch.Config = unmarshalAnyMap(rawCfg)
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
		tk := strings.TrimSpace(k)
		tv := strings.TrimSpace(v)
		if tk != "" && tv != "" {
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
	if validator, ok := provider.(ChannelSecretValidator); ok {
		if err := validator.ValidateWithSecrets(cfg, secrets); err != nil {
			if err.Error() == "email_not_configured" {
				return Channel{}, v1.NewAPIError(v1.ErrUnsupported, map[string]any{"reason": "email_not_configured"})
			}
			return Channel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": err.Error()})
		}
	} else if err := provider.ValidateConfig(cfg); err != nil {
		return Channel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": err.Error()})
	}

	ciphertext, hasSecrets, err := s.sealChannelSecrets(secrets)
	if err != nil {
		return Channel{}, err
	}
	cfgJSON, _ := json.Marshal(cfg)
	var actorUUID any
	if _, parseErr := uuid.Parse(actorID); parseErr == nil {
		actorUUID = actorID
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Channel{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ch, err := s.scanChannel(tx.QueryRow(ctx, `
		INSERT INTO alert_channels (workspace_id, name, channel_type, enabled, is_default, config, secret_ciphertext, has_secrets, created_by)
		VALUES ($1, $2, $3, $4, false, $5, $6, $7, $8)
		RETURNING id::text, workspace_id::text, name, channel_type, enabled, is_default, config, secret_ciphertext, has_secrets, created_at, updated_at`,
		workspaceID, name, channelType, enabled, cfgJSON, ciphertext, hasSecrets, actorUUID), false)
	if err != nil {
		return Channel{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "alerting.channel.create", TargetKind: "alert_channel", TargetID: ch.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{"channel_type": ch.ChannelType, "name": ch.Name, "enabled": ch.Enabled, "has_secrets": ch.HasSecrets},
	}); err != nil {
		return Channel{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Channel{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return ch, nil
}

// UpdateChannel updates an alert notification channel's name, enabled flag, configuration, and encrypted secrets.
func (s *Service) UpdateChannel(ctx context.Context, workspaceID, channelID, actorKind, actorID string, in ChannelInput, meta RequestMeta) (Channel, error) {
	if _, err := uuid.Parse(channelID); err != nil {
		return Channel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "channel_id"})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Channel{}, v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var existingType string
	var existingName string
	var existingEnabled bool
	var existingRawCfg []byte
	var existingCipher []byte
	err = tx.QueryRow(ctx, `
		SELECT channel_type, name, enabled, config, secret_ciphertext
		FROM alert_channels
		WHERE workspace_id = $1 AND id = $2
		FOR UPDATE`, workspaceID, channelID).Scan(
		&existingType, &existingName, &existingEnabled, &existingRawCfg, &existingCipher)
	if errors.Is(err, pgx.ErrNoRows) {
		return Channel{}, v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return Channel{}, v1.NewAPIError(v1.ErrUnavailable, nil)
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
	cfg := unmarshalAnyMap(existingRawCfg)
	if in.Config != nil {
		cfg = sanitizeChannelConfig(in.Config, provider)
	}

	secretOp := strings.ToLower(strings.TrimSpace(in.SecretOperation))
	var mergedSecrets map[string]string
	switch secretOp {
	case "clear":
		mergedSecrets = map[string]string{}
	default:
		var openErr error
		mergedSecrets, openErr = s.openChannelSecrets(existingCipher)
		if openErr != nil {
			return Channel{}, v1.NewAPIError(v1.ErrUnavailable, map[string]any{"reason": "secret_decrypt_failed"})
		}
		for _, key := range in.ClearSecrets {
			delete(mergedSecrets, strings.TrimSpace(key))
		}
		for k, v := range in.Secrets {
			tk := strings.TrimSpace(k)
			tv := strings.TrimSpace(v)
			if tk != "" && tv != "" {
				mergedSecrets[tk] = tv
			}
		}
	}

	if hasProvider {
		if validator, ok := provider.(ChannelSecretValidator); ok {
			if err := validator.ValidateWithSecrets(cfg, mergedSecrets); err != nil {
				if err.Error() == "email_not_configured" {
					return Channel{}, v1.NewAPIError(v1.ErrUnsupported, map[string]any{"reason": "email_not_configured"})
				}
				return Channel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": err.Error()})
			}
		} else if err := provider.ValidateConfig(cfg); err != nil {
			return Channel{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"reason": err.Error()})
		}
	}

	ciphertext, hasSecrets, err := s.sealChannelSecrets(mergedSecrets)
	if err != nil {
		return Channel{}, err
	}
	cfgJSON, _ := json.Marshal(cfg)
	ch, err := s.scanChannel(tx.QueryRow(ctx, `
		UPDATE alert_channels
		SET name = $3, enabled = $4, config = $5, secret_ciphertext = $6, has_secrets = $7, updated_at = now()
		WHERE workspace_id = $1 AND id = $2
		RETURNING id::text, workspace_id::text, name, channel_type, enabled, is_default, config, secret_ciphertext, has_secrets, created_at, updated_at`,
		workspaceID, channelID, name, enabled, cfgJSON, ciphertext, hasSecrets), false)
	if err != nil {
		return Channel{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	secretsUpdated := secretOp == "clear" || len(in.ClearSecrets) > 0 || len(in.Secrets) > 0
	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
		Action: "alerting.channel.update", TargetKind: "alert_channel", TargetID: ch.ID,
		RequestID: meta.RequestID, TraceID: meta.TraceID,
		Details: map[string]any{
			"channel_type":    ch.ChannelType,
			"name":            ch.Name,
			"enabled":         ch.Enabled,
			"has_secrets":     ch.HasSecrets,
			"secrets_updated": secretsUpdated,
		},
	}); err != nil {
		return Channel{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Channel{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return ch, nil
}

// DeleteChannel removes a non-built-in alert notification channel.
func (s *Service) DeleteChannel(ctx context.Context, workspaceID, channelID, actorKind, actorID string, meta RequestMeta) error {
	if _, err := uuid.Parse(channelID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "channel_id"})
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var channelType string
	var isDefault bool
	err = tx.QueryRow(ctx, `
		SELECT channel_type, is_default FROM alert_channels WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
		workspaceID, channelID).Scan(&channelType, &isDefault)
	if errors.Is(err, pgx.ErrNoRows) {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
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
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	return nil
}

// TestChannel delivers a synthetic test notification through a configured alert channel.
func (s *Service) TestChannel(ctx context.Context, workspaceID, channelID, recipientUserID string) error {
	if _, err := uuid.Parse(channelID); err != nil {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "channel_id"})
	}
	ch, err := s.scanChannel(s.pool.QueryRow(ctx, `
		SELECT id::text, workspace_id::text, name, channel_type, enabled, is_default, config, secret_ciphertext, has_secrets, created_at, updated_at
		FROM alert_channels
		WHERE workspace_id = $1 AND id = $2`, workspaceID, channelID), true)
	if errors.Is(err, pgx.ErrNoRows) {
		return v1.NewAPIError(v1.ErrNotFound, nil)
	}
	if err != nil {
		return v1.NewAPIError(v1.ErrUnavailable, nil)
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

// --- Helpers ---

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

func normalizeRuleInput(in RuleInput) (RuleInput, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
	}
	desc := truncateRunes(strings.TrimSpace(in.Description), 500)
	scopeKind := strings.ToLower(strings.TrimSpace(in.ScopeKind))
	if !isValidScopeKind(scopeKind) {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_kind"})
	}
	scopeID := strings.TrimSpace(in.ScopeID)
	if scopeKind == ScopeSystem {
		scopeID = ""
	} else if scopeID != "" {
		if _, err := uuid.Parse(scopeID); err != nil {
			return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
		}
	}
	severity := strings.ToLower(strings.TrimSpace(in.Severity))
	if severity == "" {
		severity = SeverityWarning
	}
	if !isValidSeverity(severity) {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "severity"})
	}
	mode := strings.ToLower(strings.TrimSpace(in.QueryMode))
	if mode == "" {
		mode = QueryModeVisual
	}
	if mode != QueryModeVisual && mode != QueryModePromQL {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "query_mode"})
	}

	metricName := strings.TrimSpace(in.MetricName)
	agg := strings.ToLower(strings.TrimSpace(in.Aggregation))
	if agg == "" {
		agg = "avg"
	}
	if !isValidAggregation(agg) {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "aggregation"})
	}
	win := in.WindowSeconds
	if win == 0 {
		win = 300
	}
	if win < 15 || win > 86400 {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "window_seconds"})
	}
	op := strings.TrimSpace(in.Operator)
	if op == "" {
		op = ">"
	}
	if !isValidOperator(op) {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "operator"})
	}
	if math.IsNaN(in.Threshold) || math.IsInf(in.Threshold, 0) {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "threshold"})
	}
	noData := strings.ToLower(strings.TrimSpace(in.NoDataBehavior))
	if noData == "" {
		noData = NoDataIgnore
	}
	if noData != NoDataIgnore && noData != NoDataAlert {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "no_data_behavior"})
	}
	matchers := sanitizeMatchers(in.LabelMatchers)
	promqlExpr := strings.TrimSpace(in.PromQLExpr)

	if mode == QueryModeVisual {
		if metricName == "" || len(metricName) > 160 {
			return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "metric_name"})
		}
	} else {
		if promqlExpr == "" || len(promqlExpr) > 2000 {
			return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "promql_expr"})
		}
		if err := ValidatePromQL(promqlExpr); err != nil {
			return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "promql_expr", "reason": err.Error()})
		}
		if metricName == "" {
			metricName = ExtractPrimaryMetric(promqlExpr)
		}
	}

	evalInterval := in.EvalIntervalSeconds
	if evalInterval == 0 {
		evalInterval = 30
	}
	if evalInterval < 15 || evalInterval > 3600 {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "eval_interval_seconds"})
	}
	forSecs := in.ForSeconds
	if forSecs < 0 || forSecs > 86400 {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "for_seconds"})
	}
	repeatSecs := in.RepeatIntervalSeconds
	if repeatSecs < 0 || repeatSecs > 604800 {
		return RuleInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "repeat_interval_seconds"})
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	notifyResolve := true
	if in.NotifyOnResolve != nil {
		notifyResolve = *in.NotifyOnResolve
	}
	labels := map[string]string{}
	for k, v := range in.Labels {
		if tk, tv := strings.TrimSpace(k), strings.TrimSpace(v); tk != "" && tv != "" {
			labels[tk] = tv
		}
	}
	anns := map[string]string{}
	for k, v := range in.Annotations {
		if tk, tv := strings.TrimSpace(k), strings.TrimSpace(v); tk != "" && tv != "" {
			anns[tk] = tv
		}
	}
	if desc != "" && anns["summary"] == "" {
		anns["summary"] = desc
	}

	return RuleInput{
		Name:                  name,
		Description:           desc,
		ScopeKind:             scopeKind,
		ScopeID:               scopeID,
		PresetID:              strings.TrimSpace(in.PresetID),
		Enabled:               &enabled,
		Severity:              severity,
		QueryMode:             mode,
		MetricName:            metricName,
		Aggregation:           agg,
		WindowSeconds:         win,
		LabelMatchers:         matchers,
		Operator:              op,
		Threshold:             in.Threshold,
		NoDataBehavior:        noData,
		PromQLExpr:            promqlExpr,
		EvalIntervalSeconds:   evalInterval,
		ForSeconds:            forSecs,
		RepeatIntervalSeconds: repeatSecs,
		NotifyOnResolve:       &notifyResolve,
		Labels:                labels,
		Annotations:           anns,
	}, nil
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

func silenceStatus(sl Silence, now time.Time) string {
	if sl.ExpiredEarlyAt != nil || !now.Before(sl.EndsAt) {
		return "expired"
	}
	if now.Before(sl.StartsAt) {
		return "pending"
	}
	return "active"
}

func alertFingerprint(ruleID, scopeKind, scopeID string, labels map[string]string) string {
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s", ruleID, scopeKind, scopeID, labelSignature(labels))
	return hex.EncodeToString(h.Sum(nil))[:32]
}

func roundDisplay(v float64) float64 {
	return math.Round(v*1000) / 1000
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanRule(row rowScanner) (Rule, error) {
	var r Rule
	var rawMatchers, rawLabels, rawAnns []byte
	err := row.Scan(
		&r.ID, &r.WorkspaceID, &r.Name, &r.Description, &r.ScopeKind, &r.ScopeID,
		&r.IsBuiltin, &r.BuiltinKey, &r.PresetID, &r.Enabled, &r.Severity, &r.QueryMode, &r.MetricName,
		&r.Aggregation, &r.WindowSeconds, &rawMatchers, &r.Operator, &r.Threshold, &r.NoDataBehavior,
		&r.PromQLExpr, &r.EvalIntervalSeconds, &r.ForSeconds, &r.RepeatIntervalSeconds, &r.NotifyOnResolve,
		&rawLabels, &rawAnns, &r.LastEvalAt, &r.LastEvalError, &r.CreatedBy,
		&r.CreatedAt, &r.UpdatedAt, &r.ActiveAlertCount,
	)
	if err != nil {
		return Rule{}, err
	}
	r.LabelMatchers = unmarshalMatchers(rawMatchers)
	r.Labels = unmarshalStringMap(rawLabels)
	r.Annotations = unmarshalStringMap(rawAnns)
	if r.QueryMode == QueryModePromQL {
		r.CompiledPromQL = r.PromQLExpr
	} else {
		r.CompiledPromQL = CompileVisualPromQL(r.MetricName, r.Aggregation, r.WindowSeconds, r.LabelMatchers, r.Operator, r.Threshold)
	}
	r.CreatedAt = r.CreatedAt.UTC()
	r.UpdatedAt = r.UpdatedAt.UTC()
	if r.LastEvalAt != nil {
		u := r.LastEvalAt.UTC()
		r.LastEvalAt = &u
	}
	return r, nil
}

func scanEvent(row rowScanner) (Event, error) {
	var e Event
	var rawLabels, rawAnns []byte
	err := row.Scan(
		&e.ID, &e.WorkspaceID, &e.RuleID, &e.Fingerprint,
		&e.RuleName, &e.ScopeKind, &e.ScopeID, &e.TargetName,
		&e.Severity, &e.State, &e.MetricName, &e.TriggerExpr, &e.TriggerValue, &e.Threshold, &e.Operator,
		&rawLabels, &rawAnns, &e.StartedAt, &e.LastEvalAt,
		&e.AckedAt, &e.AckedBy, &e.AckedByName, &e.AckNote,
		&e.ResolvedAt, &e.ResolvedBy, &e.ResolvedByName, &e.ResolveReason,
		&e.ClosedAt, &e.ClosedBy, &e.ClosedByName, &e.CloseNote,
		&e.LastNotifiedAt, &e.NotifyCount, &e.SilencedByID, &e.Silenced,
		&e.CreatedAt, &e.UpdatedAt,
	)
	if err != nil {
		return Event{}, err
	}
	if !e.Silenced {
		e.SilencedByID = ""
	}
	e.Labels = unmarshalStringMap(rawLabels)
	e.Annotations = unmarshalStringMap(rawAnns)
	e.StartedAt = e.StartedAt.UTC()
	e.LastEvalAt = e.LastEvalAt.UTC()
	e.CreatedAt = e.CreatedAt.UTC()
	e.UpdatedAt = e.UpdatedAt.UTC()
	for _, ptr := range []*time.Time{e.AckedAt, e.ResolvedAt, e.ClosedAt, e.LastNotifiedAt} {
		if ptr != nil {
			*ptr = ptr.UTC()
		}
	}
	return e, nil
}

func (s *Service) loadTargetNames(ctx context.Context, workspaceID string) map[string]string {
	names := map[string]string{}
	queries := []struct {
		kind string
		sql  string
	}{
		{ScopeMachine, `SELECT id::text, name FROM machines WHERE workspace_id = $1`},
		{ScopeCluster, `SELECT id::text, name FROM clusters WHERE workspace_id = $1`},
		{ScopeEnvironment, `SELECT id::text, name FROM environments WHERE workspace_id = $1`},
		{ScopeApp, `SELECT id::text, name FROM apps WHERE workspace_id = $1`},
	}
	for _, q := range queries {
		rows, err := s.pool.Query(ctx, q.sql, workspaceID)
		if err != nil {
			continue
		}
		for rows.Next() {
			var id, name string
			if rows.Scan(&id, &name) == nil {
				names[q.kind+":"+id] = name
			}
		}
		rows.Close()
	}
	return names
}

func (s *Service) loadUserSubscriptionIndex(ctx context.Context, workspaceID, userID string) (map[string]bool, map[string]bool, map[string]bool) {
	subRules := map[string]bool{}
	subObjects := map[string]bool{}
	subScopes := map[string]bool{}
	if _, err := uuid.Parse(userID); err != nil {
		return subRules, subObjects, subScopes
	}
	rows, err := s.pool.Query(ctx, `
		SELECT target_type, scope_kind, coalesce(scope_id::text, ''), coalesce(rule_id::text, '')
		FROM alert_subscriptions
		WHERE workspace_id = $1 AND user_id = $2 AND enabled = true`, workspaceID, userID)
	if err != nil {
		return subRules, subObjects, subScopes
	}
	defer rows.Close()
	for rows.Next() {
		var tt, sk, sid, rid string
		if rows.Scan(&tt, &sk, &sid, &rid) != nil {
			continue
		}
		switch tt {
		case SubTargetRule:
			subRules[rid] = true
		case SubTargetObject:
			subObjects[sk+":"+sid] = true
		case SubTargetScope:
			subScopes[sk] = true
		}
	}
	return subRules, subObjects, subScopes
}

func (s *Service) lookupUserName(ctx context.Context, userID string) string {
	if _, err := uuid.Parse(userID); err != nil {
		return ""
	}
	var name string
	_ = s.pool.QueryRow(ctx, `SELECT display_name FROM users WHERE id = $1`, userID).Scan(&name)
	return name
}
