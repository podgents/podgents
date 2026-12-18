package bot

import (
	"context"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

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
	updated, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (watcherRow, error) {
		current, err := sqlkit.QueryOneOrNotFound(ctx, tx, notFound("watcher"), `
			SELECT `+watcherColumns+`
			FROM agent_bot_watchers
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			FOR UPDATE`, scanWatcherRow, workspaceID, agentID, watcherID)
		if err != nil {
			return watcherRow{}, mapAPITxErr(err, false)
		}
		if err := checkVersionMatch(in.IfMatch, current.Version); err != nil {
			return watcherRow{}, err
		}

		next := current
		resetBaseline := false
		refreshOrigin := false
		if in.Name != nil {
			name := strings.TrimSpace(*in.Name)
			if name == "" {
				return watcherRow{}, invalid("name", "required")
			}
			if utf8.RuneCountInString(name) > MaxWatcherNameRunes {
				return watcherRow{}, invalid("name", "too_long")
			}
			next.Name = name
		}
		if in.Target != nil {
			target, err := normalizeWatcherTarget(current.Kind, *in.Target)
			if err != nil {
				return watcherRow{}, err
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
				return watcherRow{}, err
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
				return watcherRow{}, err
			}
			next.Filter = filter
			refreshOrigin = true
		}
		if in.Prompt != nil {
			prompt := strings.TrimSpace(*in.Prompt)
			if utf8.RuneCountInString(prompt) > MaxWakeupPromptRunes {
				return watcherRow{}, invalid("prompt", "too_long")
			}
			if prompt != current.Prompt {
				refreshOrigin = true
			}
			next.Prompt = prompt
		}
		if in.SlotID != nil {
			slotID := strings.TrimSpace(*in.SlotID)
			if err := validateSlotExists(item, slotID); err != nil {
				return watcherRow{}, err
			}
			next.SlotID = slotID
		}
		if in.IntervalMinutes != nil {
			if *in.IntervalMinutes < MinWatcherIntervalMinutes || *in.IntervalMinutes > MaxWatcherIntervalMinutes {
				return watcherRow{}, invalid("interval_minutes", "out_of_range")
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
		row, err := sqlkit.QueryOne(ctx, tx, `
			UPDATE agent_bot_watchers
			SET name = $4, target = $5, config = $6, filter = $7, prompt = $8, slot_id = $9,
			    interval_minutes = $10, enabled = $11, last_digest = $12, last_snapshot = $13,
			    last_error = $14, next_check_at = $15, origin_user_id = NULLIF($16,'')::uuid,
			    claimed_at = CASE WHEN $11 = false OR $17 = true THEN NULL ELSE claimed_at END,
			    claimed_by_machine_id = CASE WHEN $11 = false OR $17 = true THEN NULL ELSE claimed_by_machine_id END,
			    version = version + 1, updated_at = $18
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+watcherColumns,
			scanWatcherRow,
			workspaceID, agentID, watcherID, next.Name, next.Target, cfgJSON, filterJSON,
			next.Prompt, next.SlotID, next.IntervalMinutes, next.Enabled, next.LastDigest,
			next.LastSnapshot, next.LastError, next.NextCheckAt, next.OriginUserID, resetBaseline, now)
		if err != nil {
			return watcherRow{}, internalErr()
		}
		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.watcher.updated", map[string]any{
			"watcher_id": row.ID,
			"enabled":    row.Enabled,
			"version":    row.Version,
		}, meta); err != nil {
			return watcherRow{}, err
		}
		return row, nil
	})
	if err != nil {
		return Watcher{}, err
	}

	s.emitWatcherUpdated(ctx, workspaceID, actor.eventSource(), updated.Watcher, "updated", meta)
	return updated.Watcher, nil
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

	current, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, notFound("watcher"), `
		SELECT `+watcherColumns+`
		FROM agent_bot_watchers
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`, scanWatcherRow, workspaceID, agentID, watcherID)
	if err != nil {
		return WatcherRunResult{}, false, mapAPITxErr(err, false)
	}

	now := s.now().UTC()
	if current.Kind != WatcherKindHTTP {
		updated, err := sqlkit.QueryOneOrNotFound(ctx, s.pool, notFound("watcher"), `
			UPDATE agent_bot_watchers
			SET force_run_requested_at = $4,
			    next_check_at = CASE WHEN enabled THEN LEAST(coalesce(next_check_at, $4), $4) ELSE next_check_at END,
			    claimed_at = NULL,
			    claimed_by_machine_id = NULL,
			    updated_at = $4
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			RETURNING `+watcherColumns, scanWatcherRow, workspaceID, agentID, watcherID, now)
		if err != nil {
			return WatcherRunResult{}, false, mapAPITxErr(err, false)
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
