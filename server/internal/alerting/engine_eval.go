package alerting

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (e *Engine) evaluateRuleWithCache(ctx context.Context, rule Rule, now time.Time, cache *evalWorkspaceCache) error {
	if !rule.Enabled {
		return nil
	}

	firingSamples, evalErr := e.evaluateMatches(ctx, rule, now)
	if evalErr != nil {
		_, _ = e.pool.Exec(ctx, `UPDATE alert_rules SET last_eval_at = $2, last_eval_error = $3 WHERE id = $1`, rule.ID, now, evalErr.Error())
		return evalErr
	}
	_, _ = e.pool.Exec(ctx, `UPDATE alert_rules SET last_eval_at = $2, last_eval_error = '' WHERE id = $1`, rule.ID, now)

	activeSilences := cache.getSilences(ctx, e.svc, rule.WorkspaceID, now)
	targetNames := cache.getTargetNames(ctx, e.svc, rule.WorkspaceID)

	matchedFingerprints := make(map[string]bool, len(firingSamples))
	for _, sample := range firingSamples {
		scopeID := rule.ScopeID
		if scopeID == "" && sample.TargetID != "" && rule.ScopeKind != ScopeSystem {
			if _, parseErr := uuid.Parse(sample.TargetID); parseErr == nil {
				scopeID = sample.TargetID
			}
		}
		mergedLabels := mergeLabels(sample.Labels, rule.Labels)
		fp := alertFingerprint(rule.ID, rule.ScopeKind, scopeID, mergedLabels)
		matchedFingerprints[fp] = true

		// Track pending_since for Prometheus-style "for" duration absorption.
		pendingSince, curState, err := e.upsertRuleState(ctx, rule, fp, mergedLabels, sample.Value, now)
		if err != nil {
			continue
		}
		if rule.ForSeconds > 0 && now.Sub(pendingSince) < time.Duration(rule.ForSeconds)*time.Second {
			continue
		}
		if curState != StateFiring {
			_, _ = e.pool.Exec(ctx, `
				UPDATE alert_rule_states SET state = 'firing', last_value = $3, last_eval_at = $4
				WHERE rule_id = $1 AND fingerprint = $2`, rule.ID, fp, sample.Value, now)
		}

		targetName := resolveTargetName(rule.ScopeKind, scopeID, mergedLabels, targetNames)
		silenceID := matchActiveSilence(activeSilences, rule, scopeID, mergedLabels, now)

		ev, isNew, wasSilenced, err := e.upsertFiringEvent(ctx, rule, fp, scopeID, targetName, mergedLabels, sample.Value, silenceID, now)
		if err != nil || silenceID != "" {
			continue
		}

		// Dispatch notification on first trigger, after a silence expires without prior delivery,
		// or after the repeat interval while still unacknowledged.
		shouldNotify := isNew || (ev.State == StateFiring && (ev.LastNotifiedAt == nil ||
			(rule.RepeatIntervalSeconds > 0 && now.Sub(*ev.LastNotifiedAt) >= time.Duration(rule.RepeatIntervalSeconds)*time.Second)))
		if shouldNotify {
			e.dispatchEventNotification(ctx, rule, ev, false, now, cache)
		}
		if (isNew || (wasSilenced && ev.State == StateFiring)) && e.svc.onAlertFiring != nil {
			e.dispatchHook(ctx, e.svc.onAlertFiring, ev, rule)
		}
	}

	e.resolveRecoveredFingerprints(ctx, rule, matchedFingerprints, activeSilences, now, cache)
	return nil
}

func (e *Engine) evaluateMatches(ctx context.Context, rule Rule, now time.Time) ([]EvalSample, error) {
	scopeID := rule.ScopeID
	if rule.ScopeKind == ScopeSystem {
		scopeID = rule.WorkspaceID
	}
	if rule.QueryMode == QueryModeVisual {
		samples, err := EvalVisualSeries(
			ctx, e.svc.store, rule.WorkspaceID, rule.ScopeKind, scopeID,
			rule.MetricName, rule.Aggregation, rule.WindowSeconds, rule.LabelMatchers, now,
		)
		if err != nil {
			return nil, err
		}
		if len(samples) == 0 && rule.NoDataBehavior == NoDataAlert {
			return noDataSample(rule, scopeID), nil
		}
		matched := make([]EvalSample, 0)
		for _, smp := range samples {
			if CompareFloat(smp.Value, rule.Operator, rule.Threshold) {
				matched = append(matched, smp)
			}
		}
		return matched, nil
	}

	samples, filtered, err := EvalRuleExpression(ctx, e.svc.store, rule.WorkspaceID, rule.ScopeKind, scopeID, rule.PromQLExpr, now)
	if err != nil {
		return nil, err
	}
	if len(samples) == 0 && rule.NoDataBehavior == NoDataAlert {
		return noDataSample(rule, scopeID), nil
	}
	if filtered {
		return samples, nil
	}
	matched := make([]EvalSample, 0, len(samples))
	for _, smp := range samples {
		if smp.Value != 0 {
			matched = append(matched, smp)
		}
	}
	return matched, nil
}

func noDataSample(rule Rule, scopeID string) []EvalSample {
	return []EvalSample{{
		MetricName: rule.MetricName,
		TargetKind: rule.ScopeKind,
		TargetID:   scopeID,
		Labels:     map[string]string{"nodata": "true"},
		Value:      0,
	}}
}

func (e *Engine) upsertRuleState(ctx context.Context, rule Rule, fp string, labels map[string]string, val float64, now time.Time) (time.Time, string, error) {
	labelsJSON := sqlkit.MarshalJSONOr(labels, []byte("{}"))
	initState := "pending"
	if rule.ForSeconds <= 0 {
		initState = StateFiring
	}
	var pendingSince time.Time
	var state string
	err := e.pool.QueryRow(ctx, `
		INSERT INTO alert_rule_states (rule_id, fingerprint, workspace_id, state, pending_since, last_value, last_eval_at, labels)
		VALUES ($1, $2, $3, $7, $4, $5, $4, $6)
		ON CONFLICT (rule_id, fingerprint)
		DO UPDATE SET
			state = CASE WHEN $7 = 'firing' THEN 'firing' ELSE alert_rule_states.state END,
			last_value = EXCLUDED.last_value,
			last_eval_at = EXCLUDED.last_eval_at,
			labels = EXCLUDED.labels
		RETURNING pending_since, state`,
		rule.ID, fp, rule.WorkspaceID, now, val, labelsJSON, initState).Scan(&pendingSince, &state)
	return pendingSince.UTC(), state, err
}

func (e *Engine) upsertFiringEvent(ctx context.Context, rule Rule, fp, scopeID, targetName string, labels map[string]string, val float64, silenceID string, now time.Time) (Event, bool, bool, error) {
	var existingID, prevSilencedByID string
	err := e.pool.QueryRow(ctx, `
		SELECT id::text, coalesce(silenced_by_id::text, '') FROM alert_events
		WHERE workspace_id = $1 AND fingerprint = $2 AND state IN ('firing', 'acknowledged')`,
		rule.WorkspaceID, fp).Scan(&existingID, &prevSilencedByID)

	silenceUUID := sqlkit.NullString(silenceID)
	if err == nil && existingID != "" {
		_, _ = e.pool.Exec(ctx, `
			UPDATE alert_events
			SET trigger_value = $3, last_eval_at = $4, silenced_by_id = $5, updated_at = $4
			WHERE workspace_id = $1 AND id = $2`,
			rule.WorkspaceID, existingID, val, now, silenceUUID)
		ev, evErr := e.svc.getEvent(ctx, rule.WorkspaceID, existingID, now)
		return ev, false, prevSilencedByID != "" && silenceID == "", evErr
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Event{}, false, false, err
	}

	var scopeUUID any
	if rule.ScopeKind != ScopeSystem {
		scopeUUID = optionalUUID(scopeID)
	}
	labelsJSON := sqlkit.MarshalJSONOr(labels, []byte("{}"))
	annsJSON := sqlkit.MarshalJSONOr(rule.Annotations, []byte("{}"))

	newID, err := sqlkit.QueryScalar[string](ctx, e.pool, `
		INSERT INTO alert_events (
			workspace_id, rule_id, fingerprint, rule_name, scope_kind, scope_id, target_name,
			severity, state, metric_name, trigger_expr, trigger_value, threshold, operator,
			labels, annotations, started_at, last_eval_at, silenced_by_id
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7,
			$8, 'firing', $9, $10, $11, $12, $13,
			$14, $15, $16, $16, $17
		)
		RETURNING id::text`,
		rule.WorkspaceID, rule.ID, fp, rule.Name, rule.ScopeKind, scopeUUID, targetName,
		rule.Severity, rule.MetricName, rule.CompiledPromQL, val, rule.Threshold, rule.Operator,
		labelsJSON, annsJSON, now, silenceUUID)
	if err != nil {
		return Event{}, false, false, err
	}

	msg := fmt.Sprintf("%s %s %s", formatVal(val), rule.Operator, formatVal(rule.Threshold))
	_, _ = e.pool.Exec(ctx, `
		INSERT INTO alert_event_activities (workspace_id, event_id, action, actor_kind, message, created_at)
		VALUES ($1, $2, 'triggered', 'system', $3, $4)`,
		rule.WorkspaceID, newID, msg, now)
	if silenceID != "" {
		_, _ = e.pool.Exec(ctx, `
			INSERT INTO alert_event_activities (workspace_id, event_id, action, actor_kind, message, created_at)
			VALUES ($1, $2, 'silenced', 'system', 'matched active silence', $3)`,
			rule.WorkspaceID, newID, now)
	}
	ev, evErr := e.svc.getEvent(ctx, rule.WorkspaceID, newID, now)
	return ev, true, false, evErr
}

func (e *Engine) resolveRecoveredFingerprints(ctx context.Context, rule Rule, matched map[string]bool, silences []Silence, now time.Time, cache *evalWorkspaceCache) {
	matchedKeys := make([]string, 0, len(matched))
	for fp := range matched {
		matchedKeys = append(matchedKeys, fp)
	}

	// Remove stale pending/firing rule states and auto-resolve active events in bulk.
	var resolvedIDs []string
	var err error
	if len(matchedKeys) == 0 {
		_, _ = e.pool.Exec(ctx, `DELETE FROM alert_rule_states WHERE rule_id = $1`, rule.ID)
		resolvedIDs, err = sqlkit.QueryScalars[string](ctx, e.pool, `
			UPDATE alert_events
			SET state = 'resolved', resolved_at = $3, resolve_reason = 'auto', updated_at = $3
			WHERE workspace_id = $1 AND rule_id = $2 AND state IN ('firing', 'acknowledged')
			RETURNING id::text`,
			rule.WorkspaceID, rule.ID, now)
	} else {
		_, _ = e.pool.Exec(ctx, `DELETE FROM alert_rule_states WHERE rule_id = $1 AND NOT (fingerprint = ANY($2::text[]))`, rule.ID, matchedKeys)
		resolvedIDs, err = sqlkit.QueryScalars[string](ctx, e.pool, `
			UPDATE alert_events
			SET state = 'resolved', resolved_at = $3, resolve_reason = 'auto', updated_at = $3
			WHERE workspace_id = $1 AND rule_id = $2 AND state IN ('firing', 'acknowledged')
			  AND NOT (fingerprint = ANY($4::text[]))
			RETURNING id::text`,
			rule.WorkspaceID, rule.ID, now, matchedKeys)
	}
	if err != nil || len(resolvedIDs) == 0 {
		return
	}

	_, _ = e.pool.Exec(ctx, `
		INSERT INTO alert_event_activities (workspace_id, event_id, action, actor_kind, message, created_at)
		SELECT $1, unnest($2::uuid[]), 'resolved', 'system', 'auto', $3`,
		rule.WorkspaceID, resolvedIDs, now)

	if !rule.NotifyOnResolve && e.svc.onAlertResolved == nil {
		return
	}
	for _, evID := range resolvedIDs {
		ev, evErr := e.svc.getEvent(ctx, rule.WorkspaceID, evID, now)
		if evErr != nil {
			continue
		}
		if rule.NotifyOnResolve && matchActiveSilence(silences, rule, ev.ScopeID, ev.Labels, now) == "" {
			e.dispatchEventNotification(ctx, rule, ev, true, now, cache)
		}
		if e.svc.onAlertResolved != nil {
			e.dispatchHook(ctx, e.svc.onAlertResolved, ev, rule)
		}
	}
}

func matchActiveSilence(silences []Silence, rule Rule, scopeID string, labels map[string]string, now time.Time) string {
	for _, sl := range silences {
		if sl.ExpiredEarlyAt != nil || now.Before(sl.StartsAt) || !now.Before(sl.EndsAt) {
			continue
		}
		if sl.RuleID != "" && sl.RuleID != rule.ID {
			continue
		}
		if sl.ScopeKind != "" && sl.ScopeKind != rule.ScopeKind {
			continue
		}
		if sl.ScopeID != "" && sl.ScopeID != scopeID {
			continue
		}
		if sl.Severity != "" && sl.Severity != rule.Severity {
			continue
		}
		if len(sl.Matchers) > 0 && !MatchLabels(labels, sl.Matchers) {
			continue
		}
		return sl.ID
	}
	return ""
}

func resolveTargetName(scopeKind, scopeID string, labels map[string]string, nameMap map[string]string) string {
	if scopeID != "" {
		if name := nameMap[scopeKind+":"+scopeID]; name != "" {
			return name
		}
	}
	for _, k := range []string{"app_name", "cluster_name", "environment_name", "agent_hostname", "hostname", "node", "pod", "workspace_name"} {
		if v := strings.TrimSpace(labels[k]); v != "" {
			return v
		}
	}
	if scopeKind == ScopeSystem {
		return "PodGents"
	}
	if len(scopeID) > 8 {
		return scopeID[:8]
	}
	return scopeID
}

func mergeLabels(a, b map[string]string) map[string]string {
	out := make(map[string]string, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

func formatVal(v float64) string {
	return strconv.FormatFloat(roundDisplay(v), 'f', -1, 64)
}
