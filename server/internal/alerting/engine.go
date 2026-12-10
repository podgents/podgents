package alerting

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	defaultEvalTickInterval   = 15 * time.Second
	defaultBuiltinSyncPeriod  = 2 * time.Minute
	alertingEngineLockKey     = int64(781029384710399)
	maxConcurrentAlertHooks   = 8
	alertHookTimeout          = 15 * time.Second
	alertChannelSendTimeout   = 15 * time.Second
)

// Engine runs the background alert rule evaluator under a single-leader PostgreSQL advisory lock.
type Engine struct {
	svc        *Service
	pool       *pgxpool.Pool
	logger     *slog.Logger
	leaderConn *pgxpool.Conn
	lastSync   time.Time
	hookSem    chan struct{}
	hookWG     sync.WaitGroup
}

// NewEngine constructs the background alert evaluation engine.
func NewEngine(svc *Service, logger *slog.Logger) *Engine {
	if logger == nil {
		logger = slog.Default()
	}
	var pool *pgxpool.Pool
	if svc != nil {
		pool = svc.pool
	}
	return &Engine{
		svc:     svc,
		pool:    pool,
		logger:  logger,
		hookSem: make(chan struct{}, maxConcurrentAlertHooks),
	}
}

// WaitHooks blocks until all asynchronously dispatched alert hooks have finished.
func (e *Engine) WaitHooks() {
	e.hookWG.Wait()
}

func (e *Engine) dispatchHook(ctx context.Context, hook AlertHook, ev Event, rule Rule) {
	if hook == nil {
		return
	}
	sem := e.hookSem
	e.hookWG.Add(1)
	go func() {
		defer e.hookWG.Done()
		if sem != nil {
			sem <- struct{}{}
			defer func() { <-sem }()
		}
		defer func() {
			if rec := recover(); rec != nil {
				e.logger.Error("alert_hook_panic", "event_id", ev.ID, "rule_id", rule.ID, "panic", rec)
			}
		}()
		hookCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), alertHookTimeout)
		defer cancel()
		hook(hookCtx, ev, rule)
	}()
}

func (e *Engine) ensureLeader(ctx context.Context) bool {
	if e.leaderConn != nil {
		var ok bool
		if err := e.leaderConn.QueryRow(ctx, "SELECT true").Scan(&ok); err == nil && ok {
			return true
		}
		e.leaderConn.Release()
		e.leaderConn = nil
	}
	conn, err := e.pool.Acquire(ctx)
	if err != nil {
		return false
	}
	var acquired bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1)", alertingEngineLockKey).Scan(&acquired); err != nil || !acquired {
		conn.Release()
		return false
	}
	e.leaderConn = conn
	return true
}

func (e *Engine) releaseLeader() {
	if e.leaderConn == nil {
		return
	}
	_, _ = e.leaderConn.Exec(context.Background(), "SELECT pg_advisory_unlock($1)", alertingEngineLockKey)
	e.leaderConn.Release()
	e.leaderConn = nil
}

// Run starts the alert evaluation loop until ctx is canceled.
func (e *Engine) Run(ctx context.Context) {
	if e.pool == nil || e.svc == nil {
		return
	}
	defer func() {
		e.WaitHooks()
		e.releaseLeader()
	}()

	ticker := time.NewTicker(defaultEvalTickInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !e.ensureLeader(ctx) {
				continue
			}
			now := e.svc.now()
			if now.Sub(e.lastSync) >= defaultBuiltinSyncPeriod {
				e.syncAllWorkspaces(ctx)
				e.lastSync = now
			}
			e.EvaluateDueRules(ctx, now)
		}
	}
}

func (e *Engine) syncAllWorkspaces(ctx context.Context) {
	rows, err := e.pool.Query(ctx, `SELECT id::text FROM workspaces WHERE deleted_at IS NULL`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		_ = e.svc.EnsureWorkspaceDefaults(ctx, id)
	}
}

type evalWorkspaceCache struct {
	silences    map[string][]Silence
	targetNames map[string]map[string]string
}

func newEvalWorkspaceCache() *evalWorkspaceCache {
	return &evalWorkspaceCache{
		silences:    make(map[string][]Silence),
		targetNames: make(map[string]map[string]string),
	}
}

func (c *evalWorkspaceCache) getSilences(ctx context.Context, svc *Service, workspaceID string, now time.Time) []Silence {
	if c == nil {
		list, _ := svc.listActiveSilencesRaw(ctx, workspaceID, now)
		return list
	}
	if list, ok := c.silences[workspaceID]; ok {
		return list
	}
	list, _ := svc.listActiveSilencesRaw(ctx, workspaceID, now)
	c.silences[workspaceID] = list
	return list
}

func (c *evalWorkspaceCache) getTargetNames(ctx context.Context, svc *Service, workspaceID string) map[string]string {
	if c == nil {
		return svc.loadTargetNames(ctx, workspaceID)
	}
	if names, ok := c.targetNames[workspaceID]; ok {
		return names
	}
	names := svc.loadTargetNames(ctx, workspaceID)
	c.targetNames[workspaceID] = names
	return names
}

// EvaluateDueRules evaluates all enabled rules whose evaluation interval has elapsed.
func (e *Engine) EvaluateDueRules(ctx context.Context, now time.Time) {
	rows, err := e.pool.Query(ctx, `
		SELECT r.id::text, r.workspace_id::text, r.name, r.description, r.scope_kind, coalesce(r.scope_id::text, ''),
		       r.is_builtin, r.builtin_key, r.preset_id, r.enabled, r.severity, r.query_mode, r.metric_name,
		       r.aggregation, r.window_seconds, r.label_matchers, r.operator, r.threshold, r.no_data_behavior,
		       r.promql_expr, r.eval_interval_seconds, r.for_seconds, r.repeat_interval_seconds, r.notify_on_resolve,
		       r.labels, r.annotations, r.last_eval_at, r.last_eval_error, coalesce(r.created_by::text, ''),
		       r.created_at, r.updated_at, 0
		FROM alert_rules r
		JOIN workspaces w ON w.id = r.workspace_id AND w.deleted_at IS NULL
		WHERE r.enabled = true
		  AND (r.last_eval_at IS NULL OR r.last_eval_at + make_interval(secs => r.eval_interval_seconds) <= $1)
		ORDER BY r.last_eval_at NULLS FIRST
		LIMIT 500`, now)
	if err != nil {
		return
	}
	var rules []Rule
	for rows.Next() {
		if r, scanErr := scanRule(rows); scanErr == nil {
			rules = append(rules, r)
		}
	}
	rows.Close()

	cache := newEvalWorkspaceCache()
	for _, rule := range rules {
		if ctx.Err() != nil {
			return
		}
		if err := e.evaluateRuleWithCache(ctx, rule, now, cache); err != nil {
			e.logger.Debug("alert_rule_eval_error", "rule_id", rule.ID, "error", err)
		}
	}
}

// EvaluateRule runs one evaluation cycle for a single alert rule, updating pending/firing/resolved state and dispatching notifications.
func (e *Engine) EvaluateRule(ctx context.Context, rule Rule, now time.Time) error {
	return e.evaluateRuleWithCache(ctx, rule, now, nil)
}

func (e *Engine) evaluateRuleWithCache(ctx context.Context, rule Rule, now time.Time, cache *evalWorkspaceCache) error {
	if !rule.Enabled {
		return nil
	}

	firingSamples, evalErr := e.evaluateMatches(ctx, rule, now)
	errMsg := ""
	if evalErr != nil {
		errMsg = evalErr.Error()
		_, _ = e.pool.Exec(ctx, `UPDATE alert_rules SET last_eval_at = $2, last_eval_error = $3 WHERE id = $1`, rule.ID, now, errMsg)
		return evalErr
	}
	_, _ = e.pool.Exec(ctx, `UPDATE alert_rules SET last_eval_at = $2, last_eval_error = '' WHERE id = $1`, rule.ID, now)

	activeSilences := cache.getSilences(ctx, e.svc, rule.WorkspaceID, now)
	targetNames := cache.getTargetNames(ctx, e.svc, rule.WorkspaceID)

	matchedFingerprints := map[string]bool{}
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
		pendingSince, err := e.upsertRuleState(ctx, rule, fp, mergedLabels, sample.Value, now)
		if err != nil {
			continue
		}
		if rule.ForSeconds > 0 && now.Sub(pendingSince) < time.Duration(rule.ForSeconds)*time.Second {
			continue
		}

		// Transition to firing state.
		_, _ = e.pool.Exec(ctx, `
			UPDATE alert_rule_states SET state = 'firing', last_value = $3, last_eval_at = $4
			WHERE rule_id = $1 AND fingerprint = $2`, rule.ID, fp, sample.Value, now)

		targetName := resolveTargetName(rule.ScopeKind, scopeID, mergedLabels, targetNames)
		silenceID := matchActiveSilence(activeSilences, rule, scopeID, mergedLabels, now)

		ev, isNew, wasSilenced, err := e.upsertFiringEvent(ctx, rule, fp, scopeID, targetName, mergedLabels, sample.Value, silenceID, now)
		if err != nil {
			continue
		}
		if silenceID != "" {
			continue
		}

		// Dispatch notification on first trigger, after a silence expires without prior delivery,
		// or after the repeat interval while still unacknowledged.
		shouldNotify := isNew || (ev.State == StateFiring && (ev.LastNotifiedAt == nil ||
			(rule.RepeatIntervalSeconds > 0 && now.Sub(*ev.LastNotifiedAt) >= time.Duration(rule.RepeatIntervalSeconds)*time.Second)))
		if shouldNotify {
			e.dispatchEventNotification(ctx, rule, ev, false, now)
		}
		if (isNew || (wasSilenced && ev.State == StateFiring)) && e.svc.onAlertFiring != nil {
			e.dispatchHook(ctx, e.svc.onAlertFiring, ev, rule)
		}
	}

	// Auto-resolve any fingerprints that are no longer firing.
	e.resolveRecoveredFingerprints(ctx, rule, matchedFingerprints, activeSilences, now)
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
			return []EvalSample{{
				MetricName: rule.MetricName,
				TargetKind: rule.ScopeKind,
				TargetID:   scopeID,
				Labels:     map[string]string{"nodata": "true"},
				Value:      0,
			}}, nil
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
		return []EvalSample{{
			MetricName: rule.MetricName,
			TargetKind: rule.ScopeKind,
			TargetID:   scopeID,
			Labels:     map[string]string{"nodata": "true"},
			Value:      0,
		}}, nil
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

func (e *Engine) upsertRuleState(ctx context.Context, rule Rule, fp string, labels map[string]string, val float64, now time.Time) (time.Time, error) {
	labelsJSON, _ := json.Marshal(labels)
	var pendingSince time.Time
	err := e.pool.QueryRow(ctx, `
		INSERT INTO alert_rule_states (rule_id, fingerprint, workspace_id, state, pending_since, last_value, last_eval_at, labels)
		VALUES ($1, $2, $3, 'pending', $4, $5, $4, $6)
		ON CONFLICT (rule_id, fingerprint)
		DO UPDATE SET last_value = EXCLUDED.last_value, last_eval_at = EXCLUDED.last_eval_at, labels = EXCLUDED.labels
		RETURNING pending_since`,
		rule.ID, fp, rule.WorkspaceID, now, val, labelsJSON).Scan(&pendingSince)
	return pendingSince.UTC(), err
}

func (e *Engine) upsertFiringEvent(ctx context.Context, rule Rule, fp, scopeID, targetName string, labels map[string]string, val float64, silenceID string, now time.Time) (Event, bool, bool, error) {
	var existingID, prevSilencedByID string
	err := e.pool.QueryRow(ctx, `
		SELECT id::text, coalesce(silenced_by_id::text, '') FROM alert_events
		WHERE workspace_id = $1 AND fingerprint = $2 AND state IN ('firing', 'acknowledged')`,
		rule.WorkspaceID, fp).Scan(&existingID, &prevSilencedByID)

	var silenceUUID any
	if silenceID != "" {
		silenceUUID = silenceID
	}

	if err == nil && existingID != "" {
		_, _ = e.pool.Exec(ctx, `
			UPDATE alert_events
			SET trigger_value = $3, last_eval_at = $4, silenced_by_id = $5, updated_at = $4
			WHERE workspace_id = $1 AND id = $2`,
			rule.WorkspaceID, existingID, val, now, silenceUUID)
		detail, dErr := e.svc.GetEventDetail(ctx, rule.WorkspaceID, existingID)
		wasSilenced := prevSilencedByID != "" && silenceID == ""
		return detail.Event, false, wasSilenced, dErr
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return Event{}, false, false, err
	}

	var scopeUUID any
	if scopeID != "" && rule.ScopeKind != ScopeSystem {
		if _, parseErr := uuid.Parse(scopeID); parseErr == nil {
			scopeUUID = scopeID
		}
	}
	labelsJSON, _ := json.Marshal(labels)
	annsJSON, _ := json.Marshal(rule.Annotations)

	var newID string
	err = e.pool.QueryRow(ctx, `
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
		labelsJSON, annsJSON, now, silenceUUID).Scan(&newID)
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
	detail, dErr := e.svc.GetEventDetail(ctx, rule.WorkspaceID, newID)
	return detail.Event, true, false, dErr
}

func (e *Engine) resolveRecoveredFingerprints(ctx context.Context, rule Rule, matched map[string]bool, silences []Silence, now time.Time) {
	// Remove stale pending/firing rule states that no longer match.
	stateRows, err := e.pool.Query(ctx, `SELECT fingerprint FROM alert_rule_states WHERE rule_id = $1`, rule.ID)
	if err == nil {
		var toDelete []string
		for stateRows.Next() {
			var fp string
			if stateRows.Scan(&fp) == nil && !matched[fp] {
				toDelete = append(toDelete, fp)
			}
		}
		stateRows.Close()
		for _, fp := range toDelete {
			_, _ = e.pool.Exec(ctx, `DELETE FROM alert_rule_states WHERE rule_id = $1 AND fingerprint = $2`, rule.ID, fp)
		}
	}

	// Auto-resolve active alert events belonging to this rule whose fingerprint is no longer firing.
	evRows, err := e.pool.Query(ctx, `
		SELECT id::text, fingerprint FROM alert_events
		WHERE workspace_id = $1 AND rule_id = $2 AND state IN ('firing', 'acknowledged')`,
		rule.WorkspaceID, rule.ID)
	if err != nil {
		return
	}
	type activeEv struct{ id, fp string }
	var toResolve []activeEv
	for evRows.Next() {
		var item activeEv
		if evRows.Scan(&item.id, &item.fp) == nil && !matched[item.fp] {
			toResolve = append(toResolve, item)
		}
	}
	evRows.Close()

	for _, item := range toResolve {
		_, err := e.pool.Exec(ctx, `
			UPDATE alert_events
			SET state = 'resolved', resolved_at = $3, resolve_reason = 'auto', updated_at = $3
			WHERE workspace_id = $1 AND id = $2 AND state IN ('firing', 'acknowledged')`,
			rule.WorkspaceID, item.id, now)
		if err != nil {
			continue
		}
		_, _ = e.pool.Exec(ctx, `
			INSERT INTO alert_event_activities (workspace_id, event_id, action, actor_kind, message, created_at)
			VALUES ($1, $2, 'resolved', 'system', 'auto', $3)`,
			rule.WorkspaceID, item.id, now)
		if rule.NotifyOnResolve || e.svc.onAlertResolved != nil {
			if detail, dErr := e.svc.GetEventDetail(ctx, rule.WorkspaceID, item.id); dErr == nil {
				if rule.NotifyOnResolve && matchActiveSilence(silences, rule, detail.Event.ScopeID, detail.Event.Labels, now) == "" {
					e.dispatchEventNotification(ctx, rule, detail.Event, true, now)
				}
				if e.svc.onAlertResolved != nil {
					e.dispatchHook(ctx, e.svc.onAlertResolved, detail.Event, rule)
				}
			}
		}
	}
}

func (e *Engine) dispatchEventNotification(ctx context.Context, rule Rule, ev Event, resolved bool, now time.Time) {
	recipientRoutes := e.resolveRecipients(ctx, rule, ev)
	if len(recipientRoutes) == 0 {
		return
	}
	channels, err := e.svc.listChannelsWithSecrets(ctx, rule.WorkspaceID)
	if err != nil {
		return
	}

	summary := ev.Annotations["summary"]
	if summary == "" {
		summary = rule.Description
	}
	valueText := fmt.Sprintf("%s %s %s", formatVal(ev.TriggerValue), ev.Operator, formatVal(ev.Threshold))
	link := "monitoring/alerts?event=" + ev.ID

	notifiedUsers := map[string]bool{}
	dispatchedAny := false
	for _, ch := range channels {
		if !ch.Enabled {
			continue
		}
		provider, ok := e.svc.channels.Get(ch.ChannelType)
		if !ok || !provider.Descriptor().Available {
			continue
		}
		chRecipients := make([]string, 0, len(recipientRoutes))
		for uid, allowedChannels := range recipientRoutes {
			if allowedChannels == nil || allowedChannels[ch.ID] {
				chRecipients = append(chRecipients, uid)
			}
		}
		if len(chRecipients) == 0 {
			continue
		}
		sendCtx, sendCancel := context.WithTimeout(ctx, alertChannelSendTimeout)
		sendErr := provider.Send(sendCtx, ch, DispatchPayload{
			WorkspaceID: rule.WorkspaceID,
			Event:       ev,
			Resolved:    resolved,
			Recipients:  chRecipients,
			Summary:     summary,
			ValueText:   valueText,
			Link:        link,
		})
		sendCancel()
		status := "sent"
		errText := ""
		if sendErr != nil {
			status = "failed"
			errText = sendErr.Error()
			var partial *PartialDeliveryError
			if errors.As(sendErr, &partial) && partial.Succeeded > 0 {
				dispatchedAny = true
				for _, uid := range chRecipients {
					notifiedUsers[uid] = true
				}
			}
		} else {
			dispatchedAny = true
			for _, uid := range chRecipients {
				notifiedUsers[uid] = true
			}
		}
		for _, uid := range chRecipients {
			var uUUID any
			if _, parseErr := uuid.Parse(uid); parseErr == nil {
				uUUID = uid
			}
			_, _ = e.pool.Exec(ctx, `
				INSERT INTO alert_deliveries (workspace_id, event_id, channel_id, channel_type, recipient_user_id, status, error_message, sent_at)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
				rule.WorkspaceID, ev.ID, ch.ID, ch.ChannelType, uUUID, status, errText, now)
		}
	}

	if dispatchedAny && !resolved {
		_, _ = e.pool.Exec(ctx, `
			UPDATE alert_events SET last_notified_at = $3, notify_count = notify_count + 1, updated_at = $3
			WHERE workspace_id = $1 AND id = $2`, rule.WorkspaceID, ev.ID, now)
		_, _ = e.pool.Exec(ctx, `
			INSERT INTO alert_event_activities (workspace_id, event_id, action, actor_kind, message, metadata, created_at)
			VALUES ($1, $2, 'notified', 'system', $3, $4, $5)`,
			rule.WorkspaceID, ev.ID, fmt.Sprintf("%d recipients", len(notifiedUsers)),
			mustJSON(map[string]any{"recipient_count": len(notifiedUsers)}), now)
	}
}

// resolveRecipients collects default recipients (object creator / owner) plus explicit user subscriptions.
// Explicit subscriptions override defaults by specificity (rule > object > scope), allowing default
// responsible users to unsubscribe (enabled=false) or restrict severities and channels.
func (e *Engine) resolveRecipients(ctx context.Context, rule Rule, ev Event) map[string]map[string]bool {
	defaultUsers := map[string]bool{}
	addDefault := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" {
			return
		}
		if _, err := uuid.Parse(id); err != nil {
			return
		}
		defaultUsers[id] = true
	}

	// 1. Default object creator / owner.
	scopeID := ev.ScopeID
	if scopeID == "" {
		scopeID = rule.ScopeID
	}
	switch ev.ScopeKind {
	case ScopeMachine:
		if scopeID != "" {
			var ownerID, creatorID string
			_ = e.pool.QueryRow(ctx, `
				SELECT coalesce(m.owner_user_id::text, ''),
				       coalesce((
				           SELECT t.created_by::text FROM machine_connect_tokens t
				           WHERE t.workspace_id = m.workspace_id AND t.machine_id = m.id
				           ORDER BY t.used_at DESC NULLS LAST, t.created_at DESC LIMIT 1
				       ), '')
				FROM machines m WHERE m.workspace_id = $1 AND m.id = $2`,
				rule.WorkspaceID, scopeID).Scan(&ownerID, &creatorID)
			addDefault(ownerID)
			addDefault(creatorID)
		}
	case ScopeCluster:
		if scopeID != "" {
			var creatorID string
			_ = e.pool.QueryRow(ctx, `SELECT created_by::text FROM clusters WHERE workspace_id = $1 AND id = $2`, rule.WorkspaceID, scopeID).Scan(&creatorID)
			addDefault(creatorID)
		}
	case ScopeEnvironment:
		if scopeID != "" {
			var creatorID string
			_ = e.pool.QueryRow(ctx, `SELECT created_by::text FROM environments WHERE workspace_id = $1 AND id = $2`, rule.WorkspaceID, scopeID).Scan(&creatorID)
			addDefault(creatorID)
		}
	case ScopeApp:
		if scopeID != "" {
			var ownerID, creatorID string
			_ = e.pool.QueryRow(ctx, `SELECT owner_id::text, created_by::text FROM apps WHERE workspace_id = $1 AND id = $2`, rule.WorkspaceID, scopeID).Scan(&ownerID, &creatorID)
			addDefault(ownerID)
			addDefault(creatorID)
		}
	case ScopeSystem:
		if e.svc.notifier != nil {
			if admins, err := e.svc.notifier.Admins(ctx, rule.WorkspaceID); err == nil {
				for _, a := range admins {
					addDefault(a)
				}
			}
		}
	}
	// Custom rule creator also receives alerts for workspace-wide custom rules.
	if !rule.IsBuiltin && rule.CreatedBy != "" {
		addDefault(rule.CreatedBy)
	}
	// Fall back to workspace admins if no object owner/creator could be determined.
	if len(defaultUsers) == 0 && e.svc.notifier != nil {
		if admins, err := e.svc.notifier.Admins(ctx, rule.WorkspaceID); err == nil {
			for _, a := range admins {
				addDefault(a)
			}
		}
	}

	// 2. Explicit user subscriptions (including enabled=false opt-out overrides) across rule/object/scope.
	var scopeUUID any
	if _, err := uuid.Parse(scopeID); err == nil {
		scopeUUID = scopeID
	}
	var ruleUUID any
	if _, err := uuid.Parse(rule.ID); err == nil {
		ruleUUID = rule.ID
	}
	type subRow struct {
		targetType string
		enabled    bool
		severities []string
		channelIDs []string
	}
	subsByUser := map[string][]subRow{}
	if rows, err := e.pool.Query(ctx, `
		SELECT user_id::text, target_type, enabled, severities, coalesce(channel_ids, '{}'::uuid[])::text[]
		FROM alert_subscriptions
		WHERE workspace_id = $1
		  AND (
		      (target_type = 'rule' AND rule_id = $2) OR
		      (target_type = 'object' AND scope_kind = $3 AND scope_id = $4) OR
		      (target_type = 'scope' AND scope_kind = $3)
		  )`, rule.WorkspaceID, ruleUUID, ev.ScopeKind, scopeUUID); err == nil {
		defer rows.Close()
		for rows.Next() {
			var uid string
			var row subRow
			if rows.Scan(&uid, &row.targetType, &row.enabled, &row.severities, &row.channelIDs) == nil {
				uid = strings.TrimSpace(uid)
				if _, parseErr := uuid.Parse(uid); parseErr == nil {
					subsByUser[uid] = append(subsByUser[uid], row)
				}
			}
		}
	}

	subPriority := func(targetType string) int {
		switch targetType {
		case SubTargetRule:
			return 3
		case SubTargetObject:
			return 2
		case SubTargetScope:
			return 1
		default:
			return 0
		}
	}
	hasSeverity := func(list []string, target string) bool {
		for _, item := range list {
			if item == target {
				return true
			}
		}
		return false
	}

	routes := map[string]map[string]bool{}
	for uid := range defaultUsers {
		if _, hasExplicit := subsByUser[uid]; !hasExplicit {
			routes[uid] = nil
		}
	}
	for uid, userSubs := range subsByUser {
		bestPri := 0
		for _, sub := range userSubs {
			if p := subPriority(sub.targetType); p > bestPri {
				bestPri = p
			}
		}
		var enabledMatching []subRow
		for _, sub := range userSubs {
			if subPriority(sub.targetType) != bestPri || !sub.enabled {
				continue
			}
			if hasSeverity(sub.severities, ev.Severity) {
				enabledMatching = append(enabledMatching, sub)
			}
		}
		if len(enabledMatching) == 0 {
			// Either explicitly disabled at the highest-specificity tier or severity filtered out.
			continue
		}
		var allowed map[string]bool
		allowAll := false
		for _, sub := range enabledMatching {
			if len(sub.channelIDs) == 0 {
				allowAll = true
				break
			}
			if allowed == nil {
				allowed = map[string]bool{}
			}
			for _, chID := range sub.channelIDs {
				if trimmed := strings.TrimSpace(chID); trimmed != "" {
					allowed[trimmed] = true
				}
			}
		}
		if allowAll {
			routes[uid] = nil
		} else if len(allowed) > 0 {
			routes[uid] = allowed
		}
	}

	return routes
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

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
