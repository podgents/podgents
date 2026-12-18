package alerting

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const ruleSelectColumns = `
	r.id::text, r.workspace_id::text, r.name, r.description, r.scope_kind, coalesce(r.scope_id::text, ''),
	r.is_builtin, r.builtin_key, r.preset_id, r.enabled, r.severity, r.query_mode, r.metric_name,
	r.aggregation, r.window_seconds, r.label_matchers, r.operator, r.threshold, r.no_data_behavior,
	r.promql_expr, r.eval_interval_seconds, r.for_seconds, r.repeat_interval_seconds, r.notify_on_resolve,
	r.labels, r.annotations, r.last_eval_at, r.last_eval_error, coalesce(r.created_by::text, ''),
	r.created_at, r.updated_at`

const ruleReturningColumns = `
	id::text, workspace_id::text, name, description, scope_kind, coalesce(scope_id::text, ''),
	is_builtin, builtin_key, preset_id, enabled, severity, query_mode, metric_name,
	aggregation, window_seconds, label_matchers, operator, threshold, no_data_behavior,
	promql_expr, eval_interval_seconds, for_seconds, repeat_interval_seconds, notify_on_resolve,
	labels, annotations, last_eval_at, last_eval_error, coalesce(created_by::text, ''),
	created_at, updated_at`

const ruleActiveAlertsSubquery = `coalesce((SELECT count(*)::int FROM alert_events e WHERE e.rule_id = %s.id AND e.state IN ('firing', 'acknowledged')), 0)`

// ListRules returns matching alert rules with target names and subscription flags.
func (s *Service) ListRules(ctx context.Context, workspaceID string, filter RuleFilter) ([]Rule, error) {
	s.ensureWorkspaceBootstrapped(ctx, workspaceID)

	w := sqlkit.NewWhere()
	w.AndEq("r.workspace_id", workspaceID)
	if sk := strings.TrimSpace(filter.ScopeKind); sk != "" && sk != "all" {
		w.AndEq("r.scope_kind", sk)
	}
	if sid := strings.TrimSpace(filter.ScopeID); sid != "" {
		if _, err := uuid.Parse(sid); err != nil {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "scope_id"})
		}
		w.AndEq("r.scope_id", sid)
	}
	switch strings.TrimSpace(filter.Builtin) {
	case "builtin":
		w.And("r.is_builtin = true")
	case "custom":
		w.And("r.is_builtin = false")
	}
	if sev := strings.TrimSpace(filter.Severity); sev != "" && sev != "all" {
		w.AndEq("r.severity", sev)
	}
	switch strings.TrimSpace(filter.Enabled) {
	case "true":
		w.And("r.enabled = true")
	case "false":
		w.And("r.enabled = false")
	}
	if kw := strings.TrimSpace(filter.Query); kw != "" {
		p := w.AddArg("%" + kw + "%")
		w.And(fmt.Sprintf("(r.name ILIKE %s OR r.metric_name ILIKE %s OR r.promql_expr ILIKE %s)", p, p, p))
	}
	if len(filter.AllowedAppIDs) > 0 {
		w.And("(r.scope_kind = 'app' AND r.scope_id::text = ANY(?::text[]))", filter.AllowedAppIDs)
	}

	rules, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+ruleSelectColumns+`,
		       `+fmt.Sprintf(ruleActiveAlertsSubquery, "r")+`
		FROM alert_rules r
		`+w.Clause()+`
		ORDER BY r.is_builtin ASC, r.scope_kind ASC, r.severity ASC, r.updated_at DESC`,
		scanRule, w.Args()...)
	if err != nil {
		return nil, v1.NewAPIError(v1.ErrUnavailable, nil)
	}

	targetNames := s.loadTargetNames(ctx, workspaceID)
	subRules, subObjects, subScopes := s.loadUserSubscriptionIndex(ctx, workspaceID, filter.UserID)
	for i := range rules {
		if rules[i].ScopeID != "" {
			rules[i].TargetName = targetNames[rules[i].ScopeKind+":"+rules[i].ScopeID]
		}
		rules[i].Subscribed = subRules[rules[i].ID] ||
			(rules[i].ScopeID != "" && subObjects[rules[i].ScopeKind+":"+rules[i].ScopeID]) ||
			subScopes[rules[i].ScopeKind]
	}
	return rules, nil
}

// GetRule returns a single alert rule by ID.
func (s *Service) GetRule(ctx context.Context, workspaceID, ruleID string) (Rule, error) {
	if _, err := uuid.Parse(ruleID); err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "rule_id"})
	}
	item, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, v1.NewAPIError(v1.ErrNotFound, nil), `
		SELECT `+ruleSelectColumns+`,
		       `+fmt.Sprintf(ruleActiveAlertsSubquery, "r")+`
		FROM alert_rules r
		WHERE r.workspace_id = $1 AND r.id = $2`,
		scanRule, workspaceID, ruleID)
	if err != nil {
		return Rule{}, mapAPIError(err, v1.ErrUnavailable)
	}
	if item.ScopeID != "" {
		item.TargetName = s.loadSingleTargetName(ctx, workspaceID, item.ScopeKind, item.ScopeID)
	}
	return item, nil
}

// CreateRule validates and persists a custom alert rule.
func (s *Service) CreateRule(ctx context.Context, workspaceID, actorKind, actorID string, in RuleInput, meta RequestMeta) (Rule, error) {
	norm, err := normalizeRuleInput(in)
	if err != nil {
		return Rule{}, err
	}
	matchersJSON := sqlkit.MarshalJSONOr(norm.LabelMatchers, []byte("[]"))
	labelsJSON := sqlkit.MarshalJSONOr(norm.Labels, []byte("{}"))
	annJSON := sqlkit.MarshalJSONOr(norm.Annotations, []byte("{}"))

	created, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (Rule, error) {
		r, err := sqlkit.QueryOne(ctx, tx, `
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
			RETURNING `+ruleReturningColumns+`, 0`,
			scanRule,
			workspaceID, norm.Name, norm.Description, norm.ScopeKind, sqlkit.NullString(norm.ScopeID), norm.PresetID,
			*norm.Enabled, norm.Severity, norm.QueryMode, norm.MetricName, norm.Aggregation, norm.WindowSeconds, matchersJSON,
			norm.Operator, norm.Threshold, norm.NoDataBehavior, norm.PromQLExpr, norm.EvalIntervalSeconds, norm.ForSeconds,
			norm.RepeatIntervalSeconds, *norm.NotifyOnResolve, labelsJSON, annJSON, optionalUUID(actorID))
		if err != nil {
			return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "alerting.rule.create", TargetKind: "alert_rule", TargetID: r.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"name": r.Name, "scope_kind": r.ScopeKind, "severity": r.Severity, "query_mode": r.QueryMode},
		}); err != nil {
			return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return r, nil
	})
	return created, mapAPIError(err, v1.ErrInternal)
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
	matchersJSON := sqlkit.MarshalJSONOr(norm.LabelMatchers, []byte("[]"))
	labelsJSON := sqlkit.MarshalJSONOr(norm.Labels, []byte("{}"))
	annJSON := sqlkit.MarshalJSONOr(norm.Annotations, []byte("{}"))

	updated, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (Rule, error) {
		r, err := sqlkit.QueryOneOrNotFound(ctx, tx, v1.NewAPIError(v1.ErrNotFound, nil), `
			UPDATE alert_rules
			SET name = $3, description = $4, scope_kind = $5, scope_id = $6,
			    enabled = $7, severity = $8, query_mode = $9, metric_name = $10,
			    aggregation = $11, window_seconds = $12, label_matchers = $13,
			    operator = $14, threshold = $15, no_data_behavior = $16, promql_expr = $17,
			    eval_interval_seconds = $18, for_seconds = $19, repeat_interval_seconds = $20,
			    notify_on_resolve = $21, labels = $22, annotations = $23,
			    updated_by = $24, updated_at = now()
			WHERE workspace_id = $1 AND id = $2
			RETURNING `+ruleReturningColumns+`,
			          `+fmt.Sprintf(ruleActiveAlertsSubquery, "alert_rules"),
			scanRule,
			workspaceID, ruleID, norm.Name, norm.Description, norm.ScopeKind, sqlkit.NullString(norm.ScopeID),
			*norm.Enabled, norm.Severity, norm.QueryMode, norm.MetricName,
			norm.Aggregation, norm.WindowSeconds, matchersJSON,
			norm.Operator, norm.Threshold, norm.NoDataBehavior, norm.PromQLExpr,
			norm.EvalIntervalSeconds, norm.ForSeconds, norm.RepeatIntervalSeconds,
			*norm.NotifyOnResolve, labelsJSON, annJSON, optionalUUID(actorID))
		if err != nil {
			return Rule{}, mapAPIError(err, v1.ErrInternal)
		}
		if !r.Enabled {
			if err := s.resolveRuleActiveEventsTx(ctx, tx, workspaceID, ruleID, actorKind, actorID, "rule_disabled"); err != nil {
				return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			r.ActiveAlertCount = 0
		}
		if err := audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "alerting.rule.update", TargetKind: "alert_rule", TargetID: r.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"name": r.Name, "enabled": r.Enabled, "severity": r.Severity},
		}); err != nil {
			return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		return r, nil
	})
	return updated, mapAPIError(err, v1.ErrInternal)
}

// ToggleRule enables or disables a rule without rewriting other fields.
func (s *Service) ToggleRule(ctx context.Context, workspaceID, ruleID, actorKind, actorID string, enabled bool, meta RequestMeta) (Rule, error) {
	if _, err := uuid.Parse(ruleID); err != nil {
		return Rule{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "rule_id"})
	}
	updated, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (Rule, error) {
		r, err := sqlkit.QueryOneOrNotFound(ctx, tx, v1.NewAPIError(v1.ErrNotFound, nil), `
			UPDATE alert_rules
			SET enabled = $3, updated_by = $4, updated_at = now()
			WHERE workspace_id = $1 AND id = $2
			RETURNING `+ruleReturningColumns+`,
			          `+fmt.Sprintf(ruleActiveAlertsSubquery, "alert_rules"),
			scanRule, workspaceID, ruleID, enabled, optionalUUID(actorID))
		if err != nil {
			return Rule{}, mapAPIError(err, v1.ErrInternal)
		}
		if !enabled {
			if err := s.resolveRuleActiveEventsTx(ctx, tx, workspaceID, ruleID, actorKind, actorID, "rule_disabled"); err != nil {
				return Rule{}, v1.NewAPIError(v1.ErrInternal, nil)
			}
			r.ActiveAlertCount = 0
		}
		_ = audit.Write(ctx, tx, audit.Entry{
			WorkspaceID: workspaceID, ActorKind: actorKind, ActorID: actorID,
			Action: "alerting.rule.toggle", TargetKind: "alert_rule", TargetID: r.ID,
			RequestID: meta.RequestID, TraceID: meta.TraceID,
			Details: map[string]any{"enabled": enabled},
		})
		return r, nil
	})
	return updated, mapAPIError(err, v1.ErrInternal)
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
	return mapAPIError(sqlkit.WithTx(ctx, s.pool, func(tx pgx.Tx) error {
		isBuiltin, err := sqlkit.QueryScalar[bool](ctx, tx,
			`SELECT is_builtin FROM alert_rules WHERE workspace_id = $1 AND id = $2 FOR UPDATE`,
			workspaceID, ruleID)
		if err != nil {
			return mapAPIError(sqlkit.MapNotFound(err, v1.NewAPIError(v1.ErrNotFound, nil)), v1.ErrUnavailable)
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
		return nil
	}), v1.ErrInternal)
}

// resolveRuleActiveEventsTx resolves any active alert events and clears pending states when a rule is disabled or deleted.
func (s *Service) resolveRuleActiveEventsTx(ctx context.Context, tx pgx.Tx, workspaceID, ruleID, actorKind, actorID, reason string) error {
	now := s.now()
	if actorKind == "" {
		actorKind = "system"
	}
	if _, err := tx.Exec(ctx, `DELETE FROM alert_rule_states WHERE rule_id = $1`, ruleID); err != nil {
		return err
	}
	resolvedIDs, err := sqlkit.QueryScalars[string](ctx, tx, `
		UPDATE alert_events
		SET state = 'resolved', resolved_at = $3, resolved_by = $4, resolve_reason = $5, updated_at = $3
		WHERE workspace_id = $1 AND rule_id = $2 AND state IN ('firing', 'acknowledged')
		RETURNING id::text`,
		workspaceID, ruleID, now, optionalUUID(actorID), reason)
	if err != nil || len(resolvedIDs) == 0 {
		return err
	}
	actorIDClean := strings.TrimSpace(actorID)
	actorName := s.lookupUserName(ctx, actorIDClean)
	_, err = tx.Exec(ctx, `
		INSERT INTO alert_event_activities (workspace_id, event_id, action, actor_kind, actor_id, actor_name, message, created_at)
		SELECT $1, unnest($2::uuid[]), 'resolved', $3, $4, $5, $6, $7`,
		workspaceID, resolvedIDs, actorKind, actorIDClean, actorName, reason, now)
	return err
}

func scanRule(row sqlkit.Scanner) (Rule, error) {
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
	r.LabelMatchers = sqlkit.UnmarshalJSONOr(rawMatchers, []LabelMatcher{})
	r.Labels = sqlkit.UnmarshalJSONOr(rawLabels, map[string]string{})
	r.Annotations = sqlkit.UnmarshalJSONOr(rawAnns, map[string]string{})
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
