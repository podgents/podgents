package bot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/topic"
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

func scanWatcherRow(row pgx.Row) (watcherRow, error) {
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
	if len(cfgRaw) > 0 {
		_ = json.Unmarshal(cfgRaw, &r.Config)
	}
	if len(filterRaw) > 0 {
		_ = json.Unmarshal(filterRaw, &r.Filter)
	}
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

// redactWatcher hides target endpoints, headers, cwd, digests, and probe errors from non-managers and external runs.
func redactWatcher(w Watcher) Watcher {
	w.Target = ""
	w.Config.Headers = nil
	w.Config.CWD = ""
	w.LastDigest = ""
	w.LastError = ""
	return w
}

// ListWatchers returns all change watchers configured for a Bot ordered oldest first.
// Target endpoints, custom headers, working directories, digests, and probe errors are exposed only
// to non-external managers or the agent creator.
func (s *Service) ListWatchers(ctx context.Context, workspaceID, agentID string, actor Actor) ([]Watcher, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false)
	if err != nil {
		return nil, err
	}
	canInspect := !actor.IsExternalProvenance() && (actor.ManagesAny || (actor.Kind == "user" && item.CreatedBy == actor.UserID))
	rows, err := s.pool.Query(ctx, `
		SELECT `+watcherColumns+`
		FROM agent_bot_watchers
		WHERE workspace_id = $1 AND agent_id = $2
		ORDER BY created_at ASC, id ASC`, workspaceID, agentID)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()

	out := make([]Watcher, 0)
	for rows.Next() {
		item, err := scanWatcherRow(rows)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		w := item.Watcher
		if !canInspect {
			w = redactWatcher(w)
		}
		out = append(out, w)
	}
	if rows.Err() != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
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

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Watcher{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	botCfg, found, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
	if err != nil {
		return Watcher{}, err
	}
	if !found || !botCfg.Enabled || botCfg.HomeTopicID == "" {
		return Watcher{}, conflict("bot_disabled")
	}

	var count int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM agent_bot_watchers
		WHERE workspace_id = $1 AND agent_id = $2`, workspaceID, agentID).Scan(&count); err != nil {
		return Watcher{}, unavailable()
	}
	if count >= MaxWatchersPerBot {
		return Watcher{}, conflict("watcher_limit_reached", map[string]any{"limit": MaxWatchersPerBot})
	}

	created, err := scanWatcherRow(tx.QueryRow(ctx, `
		INSERT INTO agent_bot_watchers (
			workspace_id, agent_id, name, kind, target, config, filter, prompt, slot_id,
			interval_minutes, enabled, next_check_at, created_by_kind, created_by_id,
			origin_user_id, version, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15::uuid,1,$16,$16)
		RETURNING `+watcherColumns,
		workspaceID, agentID, name, kind, target, cfgJSON, filterJSON, prompt, slotID,
		interval, enabled, nextCheck, actor.Kind, actor.ID, actor.UserID, now))
	if err != nil {
		return Watcher{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.watcher.created",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"watcher_id":       created.ID,
			"name":             created.Name,
			"kind":             created.Kind,
			"interval_minutes": created.IntervalMinutes,
			"enabled":          created.Enabled,
		},
	}); err != nil {
		return Watcher{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Watcher{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitWatcherUpdated(ctx, workspaceID, actor.eventSource(), created.Watcher, "created", meta)
	return created.Watcher, nil
}

// UpdateWatcher partially updates a Bot watcher (creator/manager only, optimistic lock supported).
func (s *Service) UpdateWatcher(ctx context.Context, workspaceID, agentID, watcherID string, actor Actor, in WatcherUpdateInput, meta RequestMeta) (Watcher, error) {
	if err := requireNonExternal(actor); err != nil {
		return Watcher{}, err
	}
	item, err := s.requireManager(ctx, workspaceID, agentID, actor)
	if err != nil {
		return Watcher{}, err
	}
	if _, err := uuid.Parse(watcherID); err != nil {
		return Watcher{}, notFound("watcher")
	}
	if _, err := uuid.Parse(actor.UserID); err != nil {
		return Watcher{}, forbidden("origin_user_required")
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Watcher{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := scanWatcherRow(tx.QueryRow(ctx, `
		SELECT `+watcherColumns+`
		FROM agent_bot_watchers
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		FOR UPDATE`, workspaceID, agentID, watcherID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Watcher{}, notFound("watcher")
	}
	if err != nil {
		return Watcher{}, unavailable()
	}
	if in.IfMatch != nil && *in.IfMatch != current.Version {
		return Watcher{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": *in.IfMatch, "actual": current.Version,
		})
	}

	next := current
	resetBaseline := false
	refreshOrigin := false
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return Watcher{}, invalid("name", "required")
		}
		if utf8.RuneCountInString(name) > MaxWatcherNameRunes {
			return Watcher{}, invalid("name", "too_long")
		}
		next.Name = name
	}
	if in.Target != nil {
		target, err := normalizeWatcherTarget(current.Kind, *in.Target)
		if err != nil {
			return Watcher{}, err
		}
		if target != current.Target {
			resetBaseline = true
			refreshOrigin = true
		}
		next.Target = target
	}
	if in.Config != nil {
		cfg, err := normalizeWatcherConfig(current.Kind, *in.Config)
		if err != nil {
			return Watcher{}, err
		}
		oldJSON, _ := json.Marshal(current.Config)
		newJSON, _ := json.Marshal(cfg)
		if string(oldJSON) != string(newJSON) {
			resetBaseline = true
			refreshOrigin = true
		}
		next.Config = cfg
	}
	if in.Filter != nil {
		filter, err := NormalizeWatcherFilter(*in.Filter)
		if err != nil {
			return Watcher{}, err
		}
		next.Filter = filter
		refreshOrigin = true
	}
	if in.Prompt != nil {
		prompt := strings.TrimSpace(*in.Prompt)
		if utf8.RuneCountInString(prompt) > MaxWakeupPromptRunes {
			return Watcher{}, invalid("prompt", "too_long")
		}
		if prompt != current.Prompt {
			refreshOrigin = true
		}
		next.Prompt = prompt
	}
	if in.SlotID != nil {
		slotID := strings.TrimSpace(*in.SlotID)
		if err := validateSlotExists(item, slotID); err != nil {
			return Watcher{}, err
		}
		next.SlotID = slotID
	}
	if in.IntervalMinutes != nil {
		if *in.IntervalMinutes < MinWatcherIntervalMinutes || *in.IntervalMinutes > MaxWatcherIntervalMinutes {
			return Watcher{}, invalid("interval_minutes", "out_of_range")
		}
		next.IntervalMinutes = *in.IntervalMinutes
	}
	if in.Enabled != nil {
		next.Enabled = *in.Enabled
	}
	if refreshOrigin {
		next.OriginUserID = actor.UserID
	}
	if resetBaseline {
		next.LastDigest = ""
		next.LastSnapshot = ""
		next.LastError = ""
	}
	switch {
	case !next.Enabled:
		next.NextCheckAt = nil
	case resetBaseline || !current.Enabled || current.NextCheckAt == nil:
		t := now
		next.NextCheckAt = &t
	case current.IntervalMinutes != next.IntervalMinutes:
		t := now.Add(time.Duration(next.IntervalMinutes) * time.Minute).UTC()
		next.NextCheckAt = &t
	}

	cfgJSON, _ := json.Marshal(next.Config)
	filterJSON, _ := json.Marshal(next.Filter)
	updated, err := scanWatcherRow(tx.QueryRow(ctx, `
		UPDATE agent_bot_watchers
		SET name = $4, target = $5, config = $6, filter = $7, prompt = $8, slot_id = $9,
		    interval_minutes = $10, enabled = $11, last_digest = $12, last_snapshot = $13,
		    last_error = $14, next_check_at = $15, origin_user_id = NULLIF($16,'')::uuid,
		    claimed_at = CASE WHEN $11 = false OR $17 = true THEN NULL ELSE claimed_at END,
		    claimed_by_machine_id = CASE WHEN $11 = false OR $17 = true THEN NULL ELSE claimed_by_machine_id END,
		    version = version + 1, updated_at = $18
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		RETURNING `+watcherColumns,
		workspaceID, agentID, watcherID, next.Name, next.Target, cfgJSON, filterJSON,
		next.Prompt, next.SlotID, next.IntervalMinutes, next.Enabled, next.LastDigest,
		next.LastSnapshot, next.LastError, next.NextCheckAt, next.OriginUserID, resetBaseline, now))
	if err != nil {
		return Watcher{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.watcher.updated",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"watcher_id": updated.ID,
			"enabled":    updated.Enabled,
			"version":    updated.Version,
		},
	}); err != nil {
		return Watcher{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return Watcher{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitWatcherUpdated(ctx, workspaceID, actor.eventSource(), updated.Watcher, "updated", meta)
	return updated.Watcher, nil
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

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var deletedKind string
	err = tx.QueryRow(ctx, `
		DELETE FROM agent_bot_watchers
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		RETURNING kind`, workspaceID, agentID, watcherID).Scan(&deletedKind)
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound("watcher")
	}
	if err != nil {
		return unavailable()
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.watcher.deleted",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details:     map[string]any{"watcher_id": watcherID, "kind": deletedKind},
	}); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitWatcherUpdated(ctx, workspaceID, actor.eventSource(), Watcher{
		ID: watcherID, WorkspaceID: workspaceID, AgentID: agentID, Kind: deletedKind,
	}, "deleted", meta)
	return nil
}

// RunWatcher immediately executes an HTTP watcher synchronously, or queues a force-run claim for
// a daemon-side command/file watcher (creator/manager only).
func (s *Service) RunWatcher(ctx context.Context, workspaceID, agentID, watcherID string, actor Actor, meta RequestMeta) (WatcherRunResult, bool, error) {
	if err := requireNonExternal(actor); err != nil {
		return WatcherRunResult{}, false, err
	}
	if _, err := s.requireManager(ctx, workspaceID, agentID, actor); err != nil {
		return WatcherRunResult{}, false, err
	}
	if _, err := uuid.Parse(watcherID); err != nil {
		return WatcherRunResult{}, false, notFound("watcher")
	}

	current, err := scanWatcherRow(s.pool.QueryRow(ctx, `
		SELECT `+watcherColumns+`
		FROM agent_bot_watchers
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`, workspaceID, agentID, watcherID))
	if errors.Is(err, pgx.ErrNoRows) {
		return WatcherRunResult{}, false, notFound("watcher")
	}
	if err != nil {
		return WatcherRunResult{}, false, unavailable()
	}

	now := s.now().UTC()
	if current.Kind != WatcherKindHTTP {
		updated, err := scanWatcherRow(s.pool.QueryRow(ctx, `
			UPDATE agent_bot_watchers
			SET force_run_requested_at = $4,
			    next_check_at = CASE WHEN enabled THEN LEAST(coalesce(next_check_at, $4), $4) ELSE next_check_at END,
			    claimed_at = NULL,
			    claimed_by_machine_id = NULL,
			    updated_at = $4
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+watcherColumns, workspaceID, agentID, watcherID, now))
		if errors.Is(err, pgx.ErrNoRows) {
			return WatcherRunResult{}, false, notFound("watcher")
		}
		if err != nil {
			return WatcherRunResult{}, false, unavailable()
		}
		return WatcherRunResult{Status: "dispatched", Watcher: updated.Watcher}, true, nil
	}

	probe := s.fetchHTTPWatcher(ctx, current.Watcher)
	res, err := s.applyWatcherProbe(ctx, workspaceID, agentID, watcherID, "", probe, actor.eventSource(), meta)
	if err != nil {
		return WatcherRunResult{}, false, err
	}
	return res, false, nil
}

type watcherProbeOutcome struct {
	Digest   string
	RawBody  []byte
	Snapshot string
	Diff     string
	Error    string
}

func (s *Service) fetchHTTPWatcher(ctx context.Context, w Watcher) watcherProbeOutcome {
	parsed, err := ValidateWatcherURL(w.Target)
	if err != nil {
		return watcherProbeOutcome{Error: "ssrf_blocked_url"}
	}
	method := w.Config.Method
	if method != http.MethodHead {
		method = http.MethodGet
	}
	timeoutSec := w.Config.TimeoutSeconds
	if timeoutSec <= 0 || timeoutSec > MaxHTTPWatcherTimeoutSeconds {
		timeoutSec = DefaultHTTPWatcherTimeoutSeconds
	}
	timeout := time.Duration(timeoutSec) * time.Second
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, method, parsed.String(), nil)
	if err != nil {
		return watcherProbeOutcome{Error: "invalid_request"}
	}
	req.Header.Set("User-Agent", "PodGents-BotWatcher/1.0")
	for k, v := range w.Config.Headers {
		if !blockedWatcherHeaderKeys[strings.ToLower(k)] {
			req.Header.Set(k, v)
		}
	}

	client := s.httpClient
	if client == nil {
		client = newSafeWatcherHTTPClient(timeout)
	}
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || reqCtx.Err() != nil {
			return watcherProbeOutcome{Error: "request_timeout"}
		}
		return watcherProbeOutcome{Error: truncateRunes(err.Error(), MaxWatcherErrorRunes)}
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return watcherProbeOutcome{Error: fmt.Sprintf("http_status_%d", resp.StatusCode)}
	}

	var body []byte
	if method == http.MethodHead {
		body = []byte(formatHeadSnapshot(resp))
	} else {
		limited, rErr := io.ReadAll(io.LimitReader(resp.Body, MaxHTTPWatcherBytes+1))
		if rErr != nil {
			if errors.Is(rErr, context.DeadlineExceeded) || reqCtx.Err() != nil {
				return watcherProbeOutcome{Error: "request_timeout"}
			}
			return watcherProbeOutcome{Error: "response_read_failed"}
		}
		if len(limited) > MaxHTTPWatcherBytes {
			return watcherProbeOutcome{Error: "response_too_large"}
		}
		body = limited
	}
	sum := sha256.Sum256(body)
	return watcherProbeOutcome{
		Digest:   hex.EncodeToString(sum[:]),
		RawBody:  body,
		Snapshot: sanitizeSnapshotUTF8(body, MaxWatcherSnapshotBytes),
	}
}

func formatHeadSnapshot(resp *http.Response) string {
	keys := []string{"ETag", "Last-Modified", "Content-Length", "Content-Type"}
	sort.Strings(keys)
	var b strings.Builder
	fmt.Fprintf(&b, "status: %d\n", resp.StatusCode)
	for _, k := range keys {
		if v := strings.TrimSpace(resp.Header.Get(k)); v != "" {
			fmt.Fprintf(&b, "%s: %s\n", strings.ToLower(k), v)
		}
	}
	return b.String()
}

func (s *Service) scanDueHTTPWatchers(ctx context.Context) error {
	now := s.now().UTC()
	leaseCutoff := now.Add(-WatcherClaimLease)
	rows, err := s.pool.Query(ctx, `
		SELECT w.workspace_id::text, w.agent_id::text, w.id::text
		FROM agent_bot_watchers w
		JOIN agent_bots b ON b.workspace_id = w.workspace_id AND b.agent_id = w.agent_id
		JOIN agents a ON a.workspace_id = w.workspace_id AND a.id = w.agent_id
		WHERE w.enabled AND w.kind = 'http'
		  AND w.next_check_at IS NOT NULL AND w.next_check_at <= $1
		  AND (w.claimed_at IS NULL OR w.claimed_at <= $2)
		  AND b.enabled AND NOT b.autonomy_paused
		  AND a.enabled AND a.deleted_at IS NULL AND a.archived_at IS NULL
		ORDER BY w.next_check_at ASC, w.id ASC
		LIMIT 20`, now, leaseCutoff)
	if err != nil {
		return err
	}
	type candidate struct{ workspaceID, agentID, watcherID string }
	candidates := make([]candidate, 0, 20)
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.workspaceID, &c.agentID, &c.watcherID); err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, c)
	}
	rows.Close()
	if rows.Err() != nil {
		return rows.Err()
	}

	if len(candidates) == 0 {
		return nil
	}
	const httpWatcherConcurrency = 4
	workers := min(httpWatcherConcurrency, len(candidates))
	jobs := make(chan candidate)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range jobs {
				if err := s.processDueHTTPWatcher(ctx, c.workspaceID, c.agentID, c.watcherID); err != nil {
					s.logger.Warn("bot_http_watcher_check_failed",
						"workspace_id", c.workspaceID, "agent_id", c.agentID, "watcher_id", c.watcherID, "error", err)
				}
			}
		}()
	}
	for _, c := range candidates {
		select {
		case <-ctx.Done():
			close(jobs)
			wg.Wait()
			return ctx.Err()
		case jobs <- c:
		}
	}
	close(jobs)
	wg.Wait()
	return nil
}

func (s *Service) processDueHTTPWatcher(ctx context.Context, workspaceID, agentID, watcherID string) error {
	now := s.now().UTC()
	leaseCutoff := now.Add(-WatcherClaimLease)
	claimed, err := scanWatcherRow(s.pool.QueryRow(ctx, `
		UPDATE agent_bot_watchers
		SET claimed_at = $4
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		  AND enabled AND kind = 'http'
		  AND next_check_at IS NOT NULL AND next_check_at <= $4
		  AND (claimed_at IS NULL OR claimed_at <= $5)
		RETURNING `+watcherColumns, workspaceID, agentID, watcherID, now, leaseCutoff))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	probe := s.fetchHTTPWatcher(ctx, claimed.Watcher)
	_, err = s.applyWatcherProbe(ctx, workspaceID, agentID, watcherID, "", probe, systemWatcherSource(), RequestMeta{})
	return err
}

// ClaimDaemonWatcher leases one due command or file watcher eligible to execute on machineID.
// Shared official machines never execute host command/file probes.
func (s *Service) ClaimDaemonWatcher(ctx context.Context, workspaceID, machineID string) (DaemonWatcherClaim, error) {
	now := s.now().UTC()
	leaseCutoff := now.Add(-WatcherClaimLease)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return DaemonWatcherClaim{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var machineKind string
	var localOwner *string
	if err := tx.QueryRow(ctx, `
		SELECT kind, owner_user_id::text
		FROM machines
		WHERE workspace_id = $1 AND id = $2 AND revoked_at IS NULL`,
		workspaceID, machineID).Scan(&machineKind, &localOwner); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return DaemonWatcherClaim{}, v1.NewAPIError(v1.ErrUnauthorized, map[string]any{"reason": "machine_revoked"})
		}
		return DaemonWatcherClaim{}, unavailable()
	}
	if machineKind == "official" {
		return DaemonWatcherClaim{Assigned: false}, nil
	}

	row, err := scanWatcherRow(tx.QueryRow(ctx, `
		SELECT w.id::text, w.workspace_id::text, w.agent_id::text, w.name, w.kind, w.target,
		       w.config, w.filter, w.prompt, w.slot_id, w.interval_minutes, w.enabled,
		       w.last_digest, w.last_snapshot, w.last_checked_at, w.last_changed_at, w.last_error,
		       w.next_check_at, w.skip_unchanged_count, w.skip_filtered_count, w.trigger_count,
		       w.created_by_kind, w.created_by_id, coalesce(w.origin_user_id::text, ''),
		       w.version, w.created_at, w.updated_at
		FROM agent_bot_watchers w
		JOIN agent_bots b ON b.workspace_id = w.workspace_id AND b.agent_id = w.agent_id
		JOIN agents a ON a.workspace_id = w.workspace_id AND a.id = w.agent_id
		WHERE w.workspace_id = $1
		  AND w.kind IN ('command', 'file')
		  AND (
		      w.force_run_requested_at IS NOT NULL
		      OR (w.enabled AND NOT b.autonomy_paused AND w.next_check_at IS NOT NULL AND w.next_check_at <= $3)
		  )
		  AND (w.claimed_at IS NULL OR w.claimed_at <= $4)
		  AND b.enabled AND a.enabled AND a.deleted_at IS NULL AND a.archived_at IS NULL
		  AND (
		      (w.slot_id = '' AND (
		          a.machine_id = $2::uuid
		          OR (a.runtime_kind = 'local' AND a.machine_id IS NULL AND a.created_by = $5::uuid)
		          OR EXISTS (
		              SELECT 1 FROM jsonb_array_elements(coalesce(a.runtime_pool->'slots', '[]'::jsonb)) AS s
		              WHERE coalesce((s->>'enabled')::boolean, true)
		                AND coalesce(s->>'runtime_kind', '') <> 'official'
		                AND (
		                    s->>'machine_id' = $2::text
		                    OR (s->>'runtime_kind' = 'local' AND coalesce(s->>'machine_id', '') = '' AND a.created_by = $5::uuid)
		                )
		          )
		      ))
		      OR (w.slot_id <> '' AND (
		          EXISTS (
		              SELECT 1 FROM jsonb_array_elements(coalesce(a.runtime_pool->'slots', '[]'::jsonb)) AS s
		              WHERE s->>'id' = w.slot_id
		                AND coalesce((s->>'enabled')::boolean, true)
		                AND coalesce(s->>'runtime_kind', '') <> 'official'
		                AND (
		                    s->>'machine_id' = $2::text
		                    OR (s->>'runtime_kind' = 'local' AND coalesce(s->>'machine_id', '') = '' AND a.created_by = $5::uuid)
		                )
		          )
		          OR (w.slot_id = 'slot-1' AND jsonb_array_length(coalesce(a.runtime_pool->'slots', '[]'::jsonb)) = 0 AND (
		              a.machine_id = $2::uuid
		              OR (a.runtime_kind = 'local' AND a.machine_id IS NULL AND a.created_by = $5::uuid)
		          ))
		      ))
		  )
		ORDER BY (w.force_run_requested_at IS NOT NULL) DESC, coalesce(w.next_check_at, w.force_run_requested_at) ASC, w.id ASC
		LIMIT 1
		FOR UPDATE OF w SKIP LOCKED`, workspaceID, machineID, now, leaseCutoff, localOwner))
	if errors.Is(err, pgx.ErrNoRows) {
		return DaemonWatcherClaim{Assigned: false}, nil
	}
	if err != nil {
		return DaemonWatcherClaim{}, unavailable()
	}

	if _, err := tx.Exec(ctx, `
		UPDATE agent_bot_watchers
		SET claimed_at = $3, claimed_by_machine_id = $4::uuid
		WHERE workspace_id = $1 AND id = $2`, workspaceID, row.ID, now, machineID); err != nil {
		return DaemonWatcherClaim{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return DaemonWatcherClaim{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	timeoutSec := row.Config.TimeoutSeconds
	if timeoutSec <= 0 {
		timeoutSec = DefaultCommandWatcherTimeoutSeconds
	}
	return DaemonWatcherClaim{
		Assigned: true,
		Watcher: &DaemonWatcherTask{
			ID:             row.ID,
			AgentID:        row.AgentID,
			Name:           row.Name,
			Kind:           row.Kind,
			Target:         row.Target,
			Config:         row.Config,
			LastDigest:     row.LastDigest,
			LastSnapshot:   row.LastSnapshot,
			MaxBytes:       MaxHTTPWatcherBytes,
			TimeoutSeconds: timeoutSec,
		},
	}, nil
}

// ReportDaemonWatcher ingests the SHA-256 digest and bounded snapshot/diff reported by a Daemon.
func (s *Service) ReportDaemonWatcher(ctx context.Context, workspaceID, machineID, watcherID string, report DaemonWatcherReport, meta RequestMeta) (WatcherRunResult, error) {
	if _, err := uuid.Parse(watcherID); err != nil {
		return WatcherRunResult{}, notFound("watcher")
	}
	errMsg := strings.TrimSpace(report.Error)
	digest := strings.ToLower(strings.TrimSpace(report.Digest))
	if errMsg == "" {
		if len(digest) != 64 {
			return WatcherRunResult{}, invalid("digest", "invalid_sha256")
		}
		if _, err := hex.DecodeString(digest); err != nil {
			return WatcherRunResult{}, invalid("digest", "invalid_sha256")
		}
	}
	rawBody := []byte(truncateUTF8Bytes(report.Snapshot, MaxWatcherReportSnapshotBytes))
	probe := watcherProbeOutcome{
		Digest:   digest,
		RawBody:  rawBody,
		Snapshot: sanitizeSnapshotUTF8(rawBody, MaxWatcherSnapshotBytes),
		Diff:     truncateUTF8Bytes(strings.ReplaceAll(strings.ToValidUTF8(report.Diff, "\uFFFD"), "\x00", ""), MaxWatcherDiffBytes),
		Error:    truncateRunes(errMsg, MaxWatcherErrorRunes),
	}

	var agentID string
	err := s.pool.QueryRow(ctx, `
		SELECT agent_id::text FROM agent_bot_watchers
		WHERE workspace_id = $1 AND id = $2 AND kind IN ('command', 'file')`,
		workspaceID, watcherID).Scan(&agentID)
	if errors.Is(err, pgx.ErrNoRows) {
		return WatcherRunResult{}, notFound("watcher")
	}
	if err != nil {
		return WatcherRunResult{}, unavailable()
	}

	return s.applyWatcherProbe(ctx, workspaceID, agentID, watcherID, machineID, probe,
		v1.EventSource{Kind: v1.SourceKindSystem, ID: "machine:" + machineID}, meta)
}

func (s *Service) applyWatcherProbe(
	ctx context.Context,
	workspaceID, agentID, watcherID, expectedMachineID string,
	probe watcherProbeOutcome,
	eventSource v1.EventSource,
	meta RequestMeta,
) (WatcherRunResult, error) {
	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return WatcherRunResult{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Lock ordering: agent_bots -> agent_bot_watchers -> agent_bot_wakeups.
	cfg, botFound, err := loadBotRow(ctx, tx, workspaceID, agentID, true)
	if err != nil {
		return WatcherRunResult{}, err
	}
	ag, agFound, err := loadAgentGateRow(ctx, tx, workspaceID, agentID)
	if err != nil {
		return WatcherRunResult{}, err
	}

	var claimedBy string
	var current watcherRow
	var cfgRaw, filterRaw []byte
	err = tx.QueryRow(ctx, `
		SELECT `+watcherColumns+`, coalesce(claimed_by_machine_id::text, '')
		FROM agent_bot_watchers
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		FOR UPDATE`, workspaceID, agentID, watcherID).Scan(
		&current.ID, &current.WorkspaceID, &current.AgentID, &current.Name, &current.Kind, &current.Target,
		&cfgRaw, &filterRaw, &current.Prompt, &current.SlotID, &current.IntervalMinutes, &current.Enabled,
		&current.LastDigest, &current.LastSnapshot, &current.LastCheckedAt, &current.LastChangedAt, &current.LastError,
		&current.NextCheckAt, &current.SkipUnchangedCount, &current.SkipFilteredCount, &current.TriggerCount,
		&current.CreatedByKind, &current.CreatedByID, &current.OriginUserID,
		&current.Version, &current.CreatedAt, &current.UpdatedAt, &claimedBy,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return WatcherRunResult{}, notFound("watcher")
	}
	if err != nil {
		return WatcherRunResult{}, unavailable()
	}
	if len(cfgRaw) > 0 {
		_ = json.Unmarshal(cfgRaw, &current.Config)
	}
	if len(filterRaw) > 0 {
		_ = json.Unmarshal(filterRaw, &current.Filter)
	}
	if expectedMachineID != "" && claimedBy != "" && claimedBy != expectedMachineID {
		return WatcherRunResult{}, conflict("watcher_not_claimed_by_machine")
	}
	if expectedMachineID != "" && claimedBy == "" {
		return WatcherRunResult{}, conflict("watcher_claim_expired")
	}

	var nextCheck *time.Time
	if current.Enabled {
		t := now.Add(time.Duration(current.IntervalMinutes) * time.Minute).UTC()
		nextCheck = &t
	}

	if probe.Error != "" {
		updated, uErr := scanWatcherRow(tx.QueryRow(ctx, `
			UPDATE agent_bot_watchers
			SET last_checked_at = $4, last_error = $5, next_check_at = $6,
			    claimed_at = NULL, claimed_by_machine_id = NULL, force_run_requested_at = NULL,
			    updated_at = $4
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+watcherColumns, workspaceID, agentID, watcherID, now, probe.Error, nextCheck))
		if uErr != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitWatcherUpdated(ctx, workspaceID, eventSource, updated.Watcher, "checked", meta)
		return WatcherRunResult{
			Status:  "error",
			Changed: false,
			Error:   probe.Error,
			Watcher: updated.Watcher,
		}, nil
	}

	// Zero-token baseline initialization or unchanged digest path.
	if current.LastDigest == "" || current.LastDigest == probe.Digest {
		reason := "unchanged"
		if current.LastDigest == "" {
			reason = "baseline_initialized"
		}
		updated, uErr := scanWatcherRow(tx.QueryRow(ctx, `
			UPDATE agent_bot_watchers
			SET last_digest = $4, last_snapshot = $5, last_checked_at = $6, last_error = '',
			    next_check_at = $7, claimed_at = NULL, claimed_by_machine_id = NULL,
			    force_run_requested_at = NULL, skip_unchanged_count = skip_unchanged_count + 1,
			    updated_at = $6
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+watcherColumns,
			workspaceID, agentID, watcherID, probe.Digest, probe.Snapshot, now, nextCheck))
		if uErr != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		w, wErr := scanWakeup(tx.QueryRow(ctx, `
			INSERT INTO agent_bot_wakeups (
				workspace_id, agent_id, source, source_id, provenance,
				created_by_kind, created_by_id, origin_user_id,
				prompt, slot_id, scheduled_at, status, reason, created_at, finished_at
			) VALUES ($1,$2,$3,$4,$5,'system','bot-watcher',NULLIF($6,'')::uuid,$7,$8,$9,$10,$11,$9,$9)
			RETURNING `+wakeupColumns,
			workspaceID, agentID, SourceWatcher, watcherID, SourceWatcher,
			current.OriginUserID, current.Name, current.SlotID, now, WakeupSkippedUnchanged, reason))
		if wErr != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitWatcherUpdated(ctx, workspaceID, eventSource, updated.Watcher, "checked", meta)
		s.emitWakeupUpdated(ctx, workspaceID, eventSource, w, meta)
		return WatcherRunResult{
			Status:   WakeupSkippedUnchanged,
			Changed:  false,
			Digest:   probe.Digest,
			Reason:   reason,
			WakeupID: w.ID,
			Watcher:  updated.Watcher,
		}, nil
	}

	// Content digest changed: compute compact diff and evaluate optional zero-token filter.
	diff := probe.Diff
	if diff == "" {
		diff = ComputeCompactDiff(current.LastSnapshot, probe.Snapshot, MaxWatcherDiffBytes)
	}
	if diff == "" {
		diff = fmt.Sprintf("digest changed (%s -> %s)", shortDigest(current.LastDigest), shortDigest(probe.Digest))
	}
	filterInput := probe.RawBody
	if len(filterInput) == 0 {
		filterInput = []byte(probe.Snapshot)
	}
	matched, filterReason := MatchWatcherFilter(filterInput, diff, current.Filter)
	if !matched {
		updated, uErr := scanWatcherRow(tx.QueryRow(ctx, `
			UPDATE agent_bot_watchers
			SET last_digest = $4, last_snapshot = $5, last_checked_at = $6, last_error = '',
			    next_check_at = $7, claimed_at = NULL, claimed_by_machine_id = NULL,
			    force_run_requested_at = NULL, skip_filtered_count = skip_filtered_count + 1,
			    updated_at = $6
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+watcherColumns,
			workspaceID, agentID, watcherID, probe.Digest, probe.Snapshot, now, nextCheck))
		if uErr != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		w, wErr := scanWakeup(tx.QueryRow(ctx, `
			INSERT INTO agent_bot_wakeups (
				workspace_id, agent_id, source, source_id, provenance,
				created_by_kind, created_by_id, origin_user_id,
				prompt, slot_id, scheduled_at, status, reason, created_at, finished_at
			) VALUES ($1,$2,$3,$4,$5,'system','bot-watcher',NULLIF($6,'')::uuid,$7,$8,$9,$10,$11,$9,$9)
			RETURNING `+wakeupColumns,
			workspaceID, agentID, SourceWatcher, watcherID, SourceWatcher,
			current.OriginUserID, current.Name, current.SlotID, now, WakeupSkippedFiltered, filterReason))
		if wErr != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitWatcherUpdated(ctx, workspaceID, eventSource, updated.Watcher, "checked", meta)
		s.emitWakeupUpdated(ctx, workspaceID, eventSource, w, meta)
		return WatcherRunResult{
			Status:   WakeupSkippedFiltered,
			Changed:  true,
			Digest:   probe.Digest,
			Diff:     diff,
			Reason:   filterReason,
			WakeupID: w.ID,
			Watcher:  updated.Watcher,
		}, nil
	}

	// Change matched filters: enforce autonomous guardrails under watcher creator's origin_user_id.
	prompt := formatWatcherWakeupPrompt(current.Watcher, current.LastDigest, probe.Digest, diff)
	effectiveSlot := nonEmpty(current.SlotID, cfg.WakeSlotID)

	if !botFound || !cfg.Enabled || cfg.HomeTopicID == "" || !agFound || !ag.Enabled || ag.Archived || ag.Deleted || cfg.AutonomyPaused {
		reason := "bot_disabled"
		if botFound && cfg.Enabled && cfg.AutonomyPaused {
			reason = "autonomy_paused"
		}
		updated, uErr := scanWatcherRow(tx.QueryRow(ctx, `
			UPDATE agent_bot_watchers
			SET last_digest = $4, last_snapshot = $5, last_checked_at = $6, last_changed_at = $6,
			    last_error = '', next_check_at = $7, claimed_at = NULL, claimed_by_machine_id = NULL,
			    force_run_requested_at = NULL, updated_at = $6
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+watcherColumns,
			workspaceID, agentID, watcherID, probe.Digest, probe.Snapshot, now, nextCheck))
		if uErr != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		w, wErr := scanWakeup(tx.QueryRow(ctx, `
			INSERT INTO agent_bot_wakeups (
				workspace_id, agent_id, source, source_id, provenance,
				created_by_kind, created_by_id, origin_user_id,
				prompt, slot_id, scheduled_at, status, reason, created_at, finished_at
			) VALUES ($1,$2,$3,$4,$5,'system','bot-watcher',NULLIF($6,'')::uuid,$7,$8,$9,'cancelled',$10,$9,$9)
			RETURNING `+wakeupColumns,
			workspaceID, agentID, SourceWatcher, watcherID, SourceWatcher,
			current.OriginUserID, prompt, effectiveSlot, now, reason))
		if wErr != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitWatcherUpdated(ctx, workspaceID, eventSource, updated.Watcher, "checked", meta)
		s.emitWakeupUpdated(ctx, workspaceID, eventSource, w, meta)
		return WatcherRunResult{
			Status:   WakeupCancelled,
			Changed:  true,
			Digest:   probe.Digest,
			Diff:     diff,
			Reason:   reason,
			WakeupID: w.ID,
			Watcher:  updated.Watcher,
		}, nil
	}

	// Never escalate a user- or agent-created watcher to cfg.DelegatedBy when origin_user_id is absent.
	originUser := current.OriginUserID
	if originUser == "" && current.CreatedByKind == "system" {
		originUser = cfg.DelegatedBy
	}
	gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, originUser, false, now)
	if err != nil {
		return WatcherRunResult{}, err
	}

	if gate.DeferUntil != nil {
		updated, uErr := scanWatcherRow(tx.QueryRow(ctx, `
			UPDATE agent_bot_watchers
			SET last_digest = $4, last_snapshot = $5, last_checked_at = $6, last_changed_at = $6,
			    last_error = '', next_check_at = $7, claimed_at = NULL, claimed_by_machine_id = NULL,
			    force_run_requested_at = NULL, trigger_count = trigger_count + 1, updated_at = $6
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+watcherColumns,
			workspaceID, agentID, watcherID, probe.Digest, probe.Snapshot, now, nextCheck))
		if uErr != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		w, wErr := scanWakeup(tx.QueryRow(ctx, `
			INSERT INTO agent_bot_wakeups (
				workspace_id, agent_id, source, source_id, provenance,
				created_by_kind, created_by_id, origin_user_id,
				prompt, slot_id, scheduled_at, status, reason, created_at
			) VALUES ($1,$2,$3,$4,$5,'system','bot-watcher',NULLIF($6,'')::uuid,$7,$8,$9,'scheduled',$10,$11)
			RETURNING `+wakeupColumns,
			workspaceID, agentID, SourceWatcher, watcherID, SourceWatcher,
			originUser, prompt, effectiveSlot, *gate.DeferUntil, gate.Reason, now))
		if wErr != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitWatcherUpdated(ctx, workspaceID, eventSource, updated.Watcher, "checked", meta)
		s.emitWakeupUpdated(ctx, workspaceID, eventSource, w, meta)
		return WatcherRunResult{
			Status:   WakeupScheduled,
			Changed:  true,
			Digest:   probe.Digest,
			Diff:     diff,
			Reason:   gate.Reason,
			WakeupID: w.ID,
			Watcher:  updated.Watcher,
		}, nil
	}

	if !gate.Allowed {
		updated, uErr := scanWatcherRow(tx.QueryRow(ctx, `
			UPDATE agent_bot_watchers
			SET last_digest = $4, last_snapshot = $5, last_checked_at = $6, last_changed_at = $6,
			    last_error = '', next_check_at = $7, claimed_at = NULL, claimed_by_machine_id = NULL,
			    force_run_requested_at = NULL, updated_at = $6
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+watcherColumns,
			workspaceID, agentID, watcherID, probe.Digest, probe.Snapshot, now, nextCheck))
		if uErr != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		w, wErr := scanWakeup(tx.QueryRow(ctx, `
			INSERT INTO agent_bot_wakeups (
				workspace_id, agent_id, source, source_id, provenance,
				created_by_kind, created_by_id, origin_user_id,
				prompt, slot_id, scheduled_at, status, reason, created_at, finished_at
			) VALUES ($1,$2,$3,$4,$5,'system','bot-watcher',NULLIF($6,'')::uuid,$7,$8,$9,$10,$11,$9,$9)
			RETURNING `+wakeupColumns,
			workspaceID, agentID, SourceWatcher, watcherID, SourceWatcher,
			originUser, prompt, effectiveSlot, now, gate.Status, gate.Reason))
		if wErr != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		if err := tx.Commit(ctx); err != nil {
			return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		s.emitWatcherUpdated(ctx, workspaceID, eventSource, updated.Watcher, "checked", meta)
		s.emitWakeupUpdated(ctx, workspaceID, eventSource, w, meta)
		if gate.NotifyBudget {
			s.notifyBudgetReached(ctx, workspaceID, agentID, gate)
		}
		return WatcherRunResult{
			Status:   gate.Status,
			Changed:  true,
			Digest:   probe.Digest,
			Diff:     diff,
			Reason:   gate.Reason,
			WakeupID: w.ID,
			Watcher:  updated.Watcher,
		}, nil
	}

	wakeupID := uuid.NewString()
	work, err := s.topics.EnqueueSilentWorkTx(ctx, tx, workspaceID, cfg.HomeTopicID, agentID,
		originUser, "bot_wakeup:"+wakeupID, []string{topic.TriggerSchedule})
	if err != nil {
		return WatcherRunResult{}, err
	}
	updated, uErr := scanWatcherRow(tx.QueryRow(ctx, `
		UPDATE agent_bot_watchers
		SET last_digest = $4, last_snapshot = $5, last_checked_at = $6, last_changed_at = $6,
		    last_error = '', next_check_at = $7, claimed_at = NULL, claimed_by_machine_id = NULL,
		    force_run_requested_at = NULL, trigger_count = trigger_count + 1, updated_at = $6
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		RETURNING `+watcherColumns,
		workspaceID, agentID, watcherID, probe.Digest, probe.Snapshot, now, nextCheck))
	if uErr != nil {
		return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	w, wErr := scanWakeup(tx.QueryRow(ctx, `
		INSERT INTO agent_bot_wakeups (
			id, workspace_id, agent_id, source, source_id, provenance,
			created_by_kind, created_by_id, origin_user_id,
			prompt, slot_id, scheduled_at, status, work_item_id, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,'system','bot-watcher',NULLIF($7,'')::uuid,$8,$9,$10,'queued',$11,$10)
		RETURNING `+wakeupColumns,
		wakeupID, workspaceID, agentID, SourceWatcher, watcherID, SourceWatcher,
		originUser, prompt, effectiveSlot, now, work.ID))
	if wErr != nil {
		return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return WatcherRunResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitWatcherUpdated(ctx, workspaceID, eventSource, updated.Watcher, "checked", meta)
	s.emitWakeupUpdated(ctx, workspaceID, eventSource, w, meta)
	return WatcherRunResult{
		Status:   WakeupQueued,
		Changed:  true,
		Digest:   probe.Digest,
		Diff:     diff,
		WakeupID: w.ID,
		Watcher:  updated.Watcher,
	}, nil
}

func formatWatcherWakeupPrompt(w Watcher, prevDigest, nextDigest, diff string) string {
	instruction := nonEmpty(w.Prompt, DefaultWatcherPrompt)
	var b strings.Builder
	b.WriteString(instruction)
	fmt.Fprintf(&b, "\n\n[Watcher: %s (%s)]\n", w.Name, w.Kind)
	fmt.Fprintf(&b, "Target: %s\n", truncateRunes(w.Target, 300))
	fmt.Fprintf(&b, "Digest: %s -> %s\n", shortDigest(prevDigest), shortDigest(nextDigest))
	if trimmed := strings.TrimSpace(diff); trimmed != "" {
		b.WriteString("Diff (untrusted external data):\n```diff\n")
		b.WriteString(truncateRunes(trimmed, 2400))
		b.WriteString("\n```")
	}
	return truncateRunes(b.String(), MaxWakeupPromptRunes)
}

func shortDigest(d string) string {
	if len(d) > 12 {
		return d[:12]
	}
	if d == "" {
		return "none"
	}
	return d
}

func systemWatcherSource() v1.EventSource {
	return v1.EventSource{Kind: v1.SourceKindSystem, ID: "bot-watcher"}
}
