package alerting

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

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
	var batch pgx.Batch
	s.queueBuiltinRuleInserts(&batch, workspaceID, scopeKind, scopeID, creatorID)
	s.execProvisionBatch(ctx, &batch, workspaceID, scopeKind, scopeID)
	return nil
}

func (s *Service) queueBuiltinRuleInserts(batch *pgx.Batch, workspaceID, scopeKind, scopeID, creatorID string) {
	templates := BuiltinTemplatesForScope(scopeKind)
	if len(templates) == 0 {
		return
	}
	var scopeUUID any
	if scopeKind != ScopeSystem && strings.TrimSpace(scopeID) != "" {
		if _, err := uuid.Parse(scopeID); err != nil {
			return
		}
		scopeUUID = scopeID
	}
	actorUUID := optionalUUID(creatorID)

	for _, tpl := range templates {
		name := tpl.Name["zh-CN"]
		if name == "" {
			name = tpl.Name["en"]
		}
		summary := tpl.Summary["zh-CN"]
		if summary == "" {
			summary = tpl.Summary["en"]
		}
		matchersJSON := []byte("[]")
		if len(tpl.LabelMatchers) > 0 {
			matchersJSON = sqlkit.MarshalJSONOr(tpl.LabelMatchers, []byte("[]"))
		}
		annotationsJSON := sqlkit.MarshalJSONOr(map[string]string{
			"summary":    summary,
			"summary_en": tpl.Summary["en"],
			"name_en":    tpl.Name["en"],
		}, []byte("{}"))
		noData := tpl.NoData
		if noData == "" {
			noData = NoDataIgnore
		}
		batch.Queue(`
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
			!tpl.DefaultDisabled, tpl.Severity, tpl.QueryMode, tpl.MetricName, tpl.Aggregation, tpl.WindowSeconds, matchersJSON,
			tpl.Operator, tpl.Threshold, noData, tpl.PromQLExpr, tpl.ForSeconds, presetRepeatInterval(tpl), annotationsJSON, actorUUID)
	}
}

func (s *Service) execProvisionBatch(ctx context.Context, batch *pgx.Batch, workspaceID, scopeKind, scopeID string) {
	if batch.Len() == 0 {
		return
	}
	br := s.pool.SendBatch(ctx, batch)
	defer func() { _ = br.Close() }()
	for range batch.Len() {
		if _, err := br.Exec(); err != nil {
			s.logger.Debug("alert_provision_builtin_failed", "workspace_id", workspaceID, "scope_kind", scopeKind, "scope_id", scopeID, "error", err)
		}
	}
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

	var batch pgx.Batch
	s.queueBuiltinRuleInserts(&batch, workspaceID, ScopeSystem, "", "")

	type targetRow struct{ scopeKind, id, owner string }
	targets, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT 'machine', m.id::text, coalesce(m.owner_user_id::text, '')
		FROM machines m
		WHERE m.workspace_id = $1 AND m.kind <> 'official' AND `+defaultMachineRulesScopeSQL+`
		UNION ALL
		SELECT 'cluster', id::text, coalesce(created_by::text, '')
		FROM clusters
		WHERE workspace_id = $1 AND detached_at IS NULL AND destroyed_at IS NULL
		UNION ALL
		SELECT 'environment', id::text, coalesce(created_by::text, '')
		FROM environments
		WHERE workspace_id = $1
		UNION ALL
		SELECT 'app', id::text, coalesce(owner_id::text, '')
		FROM apps
		WHERE workspace_id = $1 AND deleted_at IS NULL`,
		func(sc sqlkit.Scanner) (targetRow, error) {
			var r targetRow
			err := sc.Scan(&r.scopeKind, &r.id, &r.owner)
			return r, err
		}, workspaceID)
	if err == nil {
		for _, t := range targets {
			s.queueBuiltinRuleInserts(&batch, workspaceID, t.scopeKind, t.id, t.owner)
		}
	}
	s.execProvisionBatch(ctx, &batch, workspaceID, "workspace", "")

	// Resolve active alerts before cleaning up orphaned built-in rules whose target objects were removed.
	if orphanIDs, err := s.orphanedBuiltinRuleIDs(ctx, workspaceID); err == nil && len(orphanIDs) > 0 {
		s.cleanupBuiltinRules(ctx, workspaceID, orphanIDs, "target_removed")
	}

	// Untouched defaults on hosts excluded by kind or OS are removed while user-tuned rules stay intact.
	if staleIDs, err := s.untouchedExcludedMachineRuleIDs(ctx, workspaceID); err == nil && len(staleIDs) > 0 {
		s.cleanupBuiltinRules(ctx, workspaceID, staleIDs, "platform_excluded")
	}

	return nil
}

func (s *Service) cleanupBuiltinRules(ctx context.Context, workspaceID string, ruleIDs []string, reason string) {
	_ = sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		for _, rid := range ruleIDs {
			if err := s.resolveRuleActiveEventsTx(ctx, tx, workspaceID, rid, "system", "", reason); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `DELETE FROM alert_rules WHERE workspace_id = $1 AND id = ANY($2::uuid[])`, workspaceID, ruleIDs)
		return err
	})
}

// orphanedBuiltinRuleIDs lists built-in rules whose target object was deleted, detached, or revoked.
func (s *Service) orphanedBuiltinRuleIDs(ctx context.Context, workspaceID string) ([]string, error) {
	return sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT r.id::text
		FROM alert_rules r
		WHERE r.workspace_id = $1 AND r.is_builtin = true AND r.scope_id IS NOT NULL AND (
			(r.scope_kind = 'machine' AND NOT EXISTS (SELECT 1 FROM machines m WHERE m.id = r.scope_id AND m.revoked_at IS NULL)) OR
			(r.scope_kind = 'cluster' AND NOT EXISTS (SELECT 1 FROM clusters c WHERE c.id = r.scope_id AND c.detached_at IS NULL AND c.destroyed_at IS NULL)) OR
			(r.scope_kind = 'environment' AND NOT EXISTS (SELECT 1 FROM environments e WHERE e.id = r.scope_id)) OR
			(r.scope_kind = 'app' AND NOT EXISTS (SELECT 1 FROM apps a WHERE a.id = r.scope_id AND a.deleted_at IS NULL))
		)`, workspaceID)
}

// untouchedExcludedMachineRuleIDs lists untouched built-in machine rules on hosts excluded by kind or OS.
func (s *Service) untouchedExcludedMachineRuleIDs(ctx context.Context, workspaceID string) ([]string, error) {
	return sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT r.id::text
		FROM alert_rules r
		JOIN machines m ON m.id = r.scope_id
		WHERE r.workspace_id = $1 AND r.is_builtin = true AND r.scope_kind = 'machine'
		  AND m.revoked_at IS NULL AND NOT (`+defaultMachineRulesScopeSQL+`)
		  AND r.updated_at = r.created_at`, workspaceID)
}

// ensureWorkspaceBootstrapped runs one-time cold bootstrap for workspaces not yet initialized by the background engine.
func (s *Service) ensureWorkspaceBootstrapped(ctx context.Context, workspaceID string) {
	if s == nil || s.pool == nil || workspaceID == "" {
		return
	}
	if _, ok := s.bootstrapped.Load(workspaceID); ok {
		return
	}
	if hasSystem, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
		SELECT EXISTS(
			SELECT 1 FROM alert_rules
			WHERE workspace_id = $1 AND scope_kind = 'system' AND is_builtin = true
		)`, workspaceID); err == nil && !hasSystem {
		_ = s.EnsureWorkspaceDefaults(ctx, workspaceID)
	}
	s.bootstrapped.Store(workspaceID, true)
}
