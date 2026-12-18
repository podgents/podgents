package bot

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

const watcherColumns = `
	id::text, workspace_id::text, agent_id::text, name, kind, target,
	config, filter, prompt, slot_id, interval_minutes, enabled,
	last_digest, last_snapshot, last_checked_at, last_changed_at, last_error,
	next_check_at, skip_unchanged_count, skip_filtered_count, trigger_count,
	created_by_kind, created_by_id, coalesce(origin_user_id::text, ''),
	version, created_at, updated_at`

type watcherRow struct {
	Watcher
	LastSnapshot string
}

var blockedWatcherHeaderKeys = map[string]bool{
	"host":                true,
	"content-length":      true,
	"transfer-encoding":   true,
	"connection":          true,
	"proxy-authorization": true,
	"proxy-connection":    true,
	"te":                  true,
	"upgrade":             true,
}

func scanWatcherRow(row sqlkit.Scanner) (watcherRow, error) {
	var r watcherRow
	var cfgRaw, filterRaw []byte
	err := row.Scan(
		&r.ID, &r.WorkspaceID, &r.AgentID, &r.Name, &r.Kind, &r.Target,
		&cfgRaw, &filterRaw, &r.Prompt, &r.SlotID, &r.IntervalMinutes, &r.Enabled,
		&r.LastDigest, &r.LastSnapshot, &r.LastCheckedAt, &r.LastChangedAt, &r.LastError,
		&r.NextCheckAt, &r.SkipUnchangedCount, &r.SkipFilteredCount, &r.TriggerCount,
		&r.CreatedByKind, &r.CreatedByID, &r.OriginUserID,
		&r.Version, &r.CreatedAt, &r.UpdatedAt,
	)
	if err != nil {
		return watcherRow{}, err
	}
	r.Config = sqlkit.UnmarshalJSONOr(cfgRaw, WatcherConfig{})
	r.Filter = sqlkit.UnmarshalJSONOr(filterRaw, WatcherFilter{})
	if r.Filter.Keywords == nil {
		r.Filter.Keywords = []string{}
	}
	if r.Filter.FieldFilters == nil {
		r.Filter.FieldFilters = []FieldFilter{}
	}
	r.LastCheckedAt = utcPtr(r.LastCheckedAt)
	r.LastChangedAt = utcPtr(r.LastChangedAt)
	r.NextCheckAt = utcPtr(r.NextCheckAt)
	r.CreatedAt = r.CreatedAt.UTC()
	r.UpdatedAt = r.UpdatedAt.UTC()
	return r, nil
}

func normalizeWatcherTarget(kind, raw string) (string, error) {
	target := strings.TrimSpace(raw)
	if target == "" {
		return "", invalid("target", "required")
	}
	if len(target) > MaxWatcherTargetBytes {
		return "", invalid("target", "too_long")
	}
	if strings.ContainsRune(target, '\x00') {
		return "", invalid("target", "invalid_character")
	}
	switch kind {
	case WatcherKindHTTP:
		if _, err := ValidateWatcherURL(target); err != nil {
			return "", err
		}
		return target, nil
	case WatcherKindCommand:
		return target, nil
	case WatcherKindFile:
		if strings.ContainsAny(target, "\r\n") {
			return "", invalid("target", "invalid_path")
		}
		return target, nil
	default:
		return "", invalid("kind", "invalid_kind")
	}
}

func normalizeWatcherConfig(kind string, in WatcherConfig) (WatcherConfig, error) {
	out := WatcherConfig{}
	switch kind {
	case WatcherKindHTTP:
		method := strings.ToUpper(strings.TrimSpace(in.Method))
		if method == "" {
			method = http.MethodGet
		}
		if method != http.MethodGet && method != http.MethodHead {
			return WatcherConfig{}, invalid("config.method", "unsupported_method")
		}
		out.Method = method
		if len(in.Headers) > MaxWatcherHeaders {
			return WatcherConfig{}, invalid("config.headers", "too_many_headers")
		}
		if len(in.Headers) > 0 {
			headers := make(map[string]string, len(in.Headers))
			for k, v := range in.Headers {
				key := strings.TrimSpace(k)
				val := strings.TrimSpace(v)
				if key == "" || len(key) > MaxWatcherHeaderKeyBytes || strings.ContainsAny(key, "\r\n:\x00") {
					return WatcherConfig{}, invalid("config.headers", "invalid_header_name")
				}
				if blockedWatcherHeaderKeys[strings.ToLower(key)] {
					return WatcherConfig{}, invalid("config.headers", "blocked_header_name")
				}
				if len(val) > MaxWatcherHeaderValueBytes || strings.ContainsAny(val, "\r\n\x00") {
					return WatcherConfig{}, invalid("config.headers", "invalid_header_value")
				}
				headers[key] = val
			}
			out.Headers = headers
		}
		timeout := in.TimeoutSeconds
		if timeout == 0 {
			timeout = DefaultHTTPWatcherTimeoutSeconds
		}
		if timeout < 1 || timeout > MaxHTTPWatcherTimeoutSeconds {
			return WatcherConfig{}, invalid("config.timeout_seconds", "out_of_range")
		}
		out.TimeoutSeconds = timeout
	case WatcherKindCommand:
		cwd := strings.TrimSpace(in.CWD)
		if len(cwd) > MaxWatcherCWDBytes || strings.ContainsAny(cwd, "\r\n\x00") {
			return WatcherConfig{}, invalid("config.cwd", "invalid_path")
		}
		out.CWD = cwd
		timeout := in.TimeoutSeconds
		if timeout == 0 {
			timeout = DefaultCommandWatcherTimeoutSeconds
		}
		if timeout < 1 || timeout > MaxCommandWatcherTimeoutSeconds {
			return WatcherConfig{}, invalid("config.timeout_seconds", "out_of_range")
		}
		out.TimeoutSeconds = timeout
	case WatcherKindFile:
		if in.TimeoutSeconds < 0 || in.TimeoutSeconds > MaxCommandWatcherTimeoutSeconds {
			return WatcherConfig{}, invalid("config.timeout_seconds", "out_of_range")
		}
		if in.TimeoutSeconds > 0 {
			out.TimeoutSeconds = in.TimeoutSeconds
		}
	default:
		return WatcherConfig{}, invalid("kind", "invalid_kind")
	}
	return out, nil
}

func requireNonExternal(actor Actor) error {
	if actor.IsExternalProvenance() {
		return forbidden("external_provenance_restricted")
	}
	return nil
}

func redactWatcher(w Watcher) Watcher {
	w.Target = ""
	w.Config.Headers = nil
	w.Config.CWD = ""
	w.LastDigest = ""
	w.LastError = ""
	return w
}

// ListWatchers returns all change watchers configured for a Bot ordered oldest first.
func (s *Service) ListWatchers(ctx context.Context, workspaceID, agentID string, actor Actor) ([]Watcher, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false)
	if err != nil {
		return nil, err
	}
	canInspect := !actor.IsExternalProvenance() && (actor.ManagesAny || (actor.Kind == "user" && item.CreatedBy == actor.UserID))
	rows, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+watcherColumns+`
		FROM agent_bot_watchers
		WHERE workspace_id = $1 AND agent_id = $2
		ORDER BY created_at ASC, id ASC`, scanWatcherRow, workspaceID, agentID)
	if err != nil {
		return nil, unavailable()
	}
	out := make([]Watcher, 0, len(rows))
	for _, r := range rows {
		w := r.Watcher
		if !canInspect {
			w = redactWatcher(w)
		}
		out = append(out, w)
	}
	return out, nil
}

// CreateWatcher creates a zero-token change watcher bound to a Bot (creator/manager only).
func (s *Service) CreateWatcher(ctx context.Context, workspaceID, agentID string, actor Actor, in WatcherCreateInput, meta RequestMeta) (Watcher, error) {
	if err := requireNonExternal(actor); err != nil {
		return Watcher{}, err
	}
	item, err := s.requireManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return Watcher{}, err
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return Watcher{}, forbidden("origin_user_required")
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		return Watcher{}, invalid("name", "required")
	}
	if utf8.RuneCountInString(name) > MaxWatcherNameRunes {
		return Watcher{}, invalid("name", "too_long")
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if !validWatcherKind[kind] {
		return Watcher{}, invalid("kind", "invalid_kind")
	}
	target, err := normalizeWatcherTarget(kind, in.Target)
	if err != nil {
		return Watcher{}, err
	}
	cfg, err := normalizeWatcherConfig(kind, in.Config)
	if err != nil {
		return Watcher{}, err
	}
	filter, err := NormalizeWatcherFilter(in.Filter)
	if err != nil {
		return Watcher{}, err
	}
	prompt := strings.TrimSpace(in.Prompt)
	if utf8.RuneCountInString(prompt) > MaxWakeupPromptRunes {
		return Watcher{}, invalid("prompt", "too_long")
	}
	slotID := strings.TrimSpace(in.SlotID)
	if err := validateSlotExists(item, slotID); err != nil {
		return Watcher{}, err
	}
	interval := in.IntervalMinutes
	if interval == 0 {
		interval = DefaultWatcherIntervalMinutes
	}
	if interval < MinWatcherIntervalMinutes || interval > MaxWatcherIntervalMinutes {
		return Watcher{}, invalid("interval_minutes", "out_of_range")
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}

	now := s.now().UTC()
	var nextCheck *time.Time
	if enabled {
		t := now
		nextCheck = &t
	}
	cfgJSON, _ := json.Marshal(cfg)
	filterJSON, _ := json.Marshal(filter)

	created, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (watcherRow, error) {
		botCfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
		if err != nil {
			return watcherRow{}, err
		}
		if !found || !botCfg.Enabled || botCfg.HomeTopicID == "" {
			return watcherRow{}, conflict("bot_disabled")
		}
		count, err := sqlkit.QueryScalar[int](ctx, tx, `
			SELECT count(*)::int FROM agent_bot_watchers
			WHERE workspace_id = $1 AND agent_id = $2`, workspaceID, agentID)
		if err != nil {
			return watcherRow{}, unavailable()
		}
		if count >= MaxWatchersPerBot {
			return watcherRow{}, conflict("watcher_limit_reached", map[string]any{"limit": MaxWatchersPerBot})
		}

		row, err := sqlkit.QueryOne(ctx, tx, `
			INSERT INTO agent_bot_watchers (
				workspace_id, agent_id, name, kind, target, config, filter, prompt, slot_id,
				interval_minutes, enabled, next_check_at, created_by_kind, created_by_id,
				origin_user_id, version, created_at, updated_at
			) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15::uuid,1,$16,$16)
			RETURNING `+watcherColumns,
			scanWatcherRow,
			workspaceID, agentID, name, kind, target, cfgJSON, filterJSON, prompt, slotID,
			interval, enabled, nextCheck, actor.Kind, actor.ID, actor.UserID, now)
		if err != nil {
			return watcherRow{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.watcher.created", map[string]any{
			"watcher_id":       row.ID,
			"name":             row.Name,
			"kind":             row.Kind,
			"interval_minutes": row.IntervalMinutes,
			"enabled":          row.Enabled,
		}, meta); err != nil {
			return watcherRow{}, err
		}
		return row, nil
	})
	if err != nil {
		return Watcher{}, err
	}

	s.emitWatcherUpdated(ctx, workspaceID, actor.eventSource(), created.Watcher, "created", meta)
	return created.Watcher, nil
}

// DeleteWatcher deletes a Bot watcher permanently (creator/manager only).
func (s *Service) DeleteWatcher(ctx context.Context, workspaceID, agentID, watcherID string, actor Actor, meta RequestMeta) error {
	if err := requireNonExternal(actor); err != nil {
		return err
	}
	if _, err := s.requireManager(ctx, workspaceID, agentID, actor); err != nil {
		return err
	}
	if _, err := uuid.Parse(watcherID); err != nil {
		return notFound("watcher")
	}

	var deletedKind string
	if err := s.withAPITx(ctx, func(tx pgx.Tx) error {
		kind, err := sqlkit.QueryScalar[string](ctx, tx, `
			DELETE FROM agent_bot_watchers
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING kind`, workspaceID, agentID, watcherID)
		if sqlkit.IsNotFound(err) {
			return notFound("watcher")
		}
		if err != nil {
			return unavailable()
		}
		deletedKind = kind
		return writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.watcher.deleted", map[string]any{
			"watcher_id": watcherID, "kind": deletedKind,
		}, meta)
	}); err != nil {
		return err
	}

	s.emitWatcherUpdated(ctx, workspaceID, actor.eventSource(), Watcher{
		ID: watcherID, WorkspaceID: workspaceID, AgentID: agentID, Kind: deletedKind,
	}, "deleted", meta)
	return nil
}
