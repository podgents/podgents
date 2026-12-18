package bot

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
	"github.com/podgents/podgents/server/internal/topic"
)

func updateWatcherProbeTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID, watcherID, digest, snapshot string, now time.Time, nextCheck *time.Time, setChanged bool, counterExpr string) (watcherRow, error) {
	extra := ""
	if setChanged {
		extra += ", last_changed_at = $6"
	}
	if counterExpr != "" {
		extra += ", " + counterExpr
	}
	row, err := sqlkit.QueryOne(ctx, tx, `
		UPDATE agent_bot_watchers
		SET last_digest = $4, last_snapshot = $5, last_checked_at = $6, last_error = '',
		    next_check_at = $7, claimed_at = NULL, claimed_by_machine_id = NULL,
		    force_run_requested_at = NULL`+extra+`, updated_at = $6
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		RETURNING `+watcherColumns,
		scanWatcherRow, workspaceID, agentID, watcherID, digest, snapshot, now, nextCheck)
	if err != nil {
		return watcherRow{}, internalErr()
	}
	return row, nil
}

func (s *Service) applyWatcherProbe(
	ctx context.Context,
	workspaceID, agentID, watcherID, expectedMachineID string,
	probe watcherProbeOutcome,
	eventSource v1.EventSource,
	meta RequestMeta,
) (WatcherRunResult, error) {
	now := s.now().UTC()
	var emittedWakeup *Wakeup
	var budgetGate *gateOutcome

	res, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (WatcherRunResult, error) {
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
		if err := tx.QueryRow(ctx, `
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
		); err != nil {
			if sqlkit.IsNotFound(err) {
				return WatcherRunResult{}, notFound("watcher")
			}
			return WatcherRunResult{}, unavailable()
		}
		current.Config = sqlkit.UnmarshalJSONOr(cfgRaw, WatcherConfig{})
		current.Filter = sqlkit.UnmarshalJSONOr(filterRaw, WatcherFilter{})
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
			updated, uErr := sqlkit.QueryOne(ctx, tx, `
				UPDATE agent_bot_watchers
				SET last_checked_at = $4, last_error = $5, next_check_at = $6,
				    claimed_at = NULL, claimed_by_machine_id = NULL, force_run_requested_at = NULL,
				    updated_at = $4
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
				RETURNING `+watcherColumns, scanWatcherRow, workspaceID, agentID, watcherID, now, probe.Error, nextCheck)
			if uErr != nil {
				return WatcherRunResult{}, internalErr()
			}
			return WatcherRunResult{Status: "error", Error: probe.Error, Watcher: updated.Watcher}, nil
		}

		if current.LastDigest == "" || current.LastDigest == probe.Digest {
			reason := "unchanged"
			if current.LastDigest == "" {
				reason = "baseline_initialized"
			}
			updated, err := updateWatcherProbeTx(ctx, tx, workspaceID, agentID, watcherID, probe.Digest, probe.Snapshot, now, nextCheck, false, "skip_unchanged_count = skip_unchanged_count + 1")
			if err != nil {
				return WatcherRunResult{}, err
			}
			w, wErr := insertWakeupTx(ctx, tx, wakeupInsert{
				WorkspaceID: workspaceID, AgentID: agentID, Source: SourceWatcher, SourceID: watcherID,
				Provenance: SourceWatcher, CreatedByKind: "system", CreatedByID: "bot-watcher",
				OriginUserID: current.OriginUserID, Prompt: current.Name, SlotID: current.SlotID,
				ScheduledAt: now, Status: WakeupSkippedUnchanged, Reason: reason, CreatedAt: now, FinishedAt: &now,
			})
			if wErr != nil {
				return WatcherRunResult{}, internalErr()
			}
			emittedWakeup = &w
			return WatcherRunResult{Status: WakeupSkippedUnchanged, Digest: probe.Digest, Reason: reason, WakeupID: w.ID, Watcher: updated.Watcher}, nil
		}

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
		if matched, filterReason := MatchWatcherFilter(filterInput, diff, current.Filter); !matched {
			updated, err := updateWatcherProbeTx(ctx, tx, workspaceID, agentID, watcherID, probe.Digest, probe.Snapshot, now, nextCheck, false, "skip_filtered_count = skip_filtered_count + 1")
			if err != nil {
				return WatcherRunResult{}, err
			}
			w, wErr := insertWakeupTx(ctx, tx, wakeupInsert{
				WorkspaceID: workspaceID, AgentID: agentID, Source: SourceWatcher, SourceID: watcherID,
				Provenance: SourceWatcher, CreatedByKind: "system", CreatedByID: "bot-watcher",
				OriginUserID: current.OriginUserID, Prompt: current.Name, SlotID: current.SlotID,
				ScheduledAt: now, Status: WakeupSkippedFiltered, Reason: filterReason, CreatedAt: now, FinishedAt: &now,
			})
			if wErr != nil {
				return WatcherRunResult{}, internalErr()
			}
			emittedWakeup = &w
			return WatcherRunResult{Status: WakeupSkippedFiltered, Changed: true, Digest: probe.Digest, Diff: diff, Reason: filterReason, WakeupID: w.ID, Watcher: updated.Watcher}, nil
		}

		prompt := formatWatcherWakeupPrompt(current.Watcher, current.LastDigest, probe.Digest, diff)
		effectiveSlot := nonEmpty(current.SlotID, cfg.WakeSlotID)

		if !botFound || !cfg.Enabled || cfg.HomeTopicID == "" || !agFound || !ag.Enabled || ag.Archived || ag.Deleted || cfg.AutonomyPaused {
			reason := "bot_disabled"
			if botFound && cfg.Enabled && cfg.AutonomyPaused {
				reason = "autonomy_paused"
			}
			updated, err := updateWatcherProbeTx(ctx, tx, workspaceID, agentID, watcherID, probe.Digest, probe.Snapshot, now, nextCheck, true, "")
			if err != nil {
				return WatcherRunResult{}, err
			}
			w, wErr := insertWakeupTx(ctx, tx, wakeupInsert{
				WorkspaceID: workspaceID, AgentID: agentID, Source: SourceWatcher, SourceID: watcherID,
				Provenance: SourceWatcher, CreatedByKind: "system", CreatedByID: "bot-watcher",
				OriginUserID: current.OriginUserID, Prompt: prompt, SlotID: effectiveSlot,
				ScheduledAt: now, Status: WakeupCancelled, Reason: reason, CreatedAt: now, FinishedAt: &now,
			})
			if wErr != nil {
				return WatcherRunResult{}, internalErr()
			}
			emittedWakeup = &w
			return WatcherRunResult{Status: WakeupCancelled, Changed: true, Digest: probe.Digest, Diff: diff, Reason: reason, WakeupID: w.ID, Watcher: updated.Watcher}, nil
		}

		originUser := current.OriginUserID
		if originUser == "" && current.CreatedByKind == "system" {
			originUser = cfg.DelegatedBy
		}
		gate, err := s.evaluateAutonomousGateTx(ctx, tx, cfg, ag, originUser, false, now)
		if err != nil {
			return WatcherRunResult{}, err
		}

		if gate.DeferUntil != nil {
			updated, err := updateWatcherProbeTx(ctx, tx, workspaceID, agentID, watcherID, probe.Digest, probe.Snapshot, now, nextCheck, true, "trigger_count = trigger_count + 1")
			if err != nil {
				return WatcherRunResult{}, err
			}
			w, wErr := insertWakeupTx(ctx, tx, wakeupInsert{
				WorkspaceID: workspaceID, AgentID: agentID, Source: SourceWatcher, SourceID: watcherID,
				Provenance: SourceWatcher, CreatedByKind: "system", CreatedByID: "bot-watcher",
				OriginUserID: originUser, Prompt: prompt, SlotID: effectiveSlot,
				ScheduledAt: *gate.DeferUntil, Status: WakeupScheduled, Reason: gate.Reason, CreatedAt: now,
			})
			if wErr != nil {
				return WatcherRunResult{}, internalErr()
			}
			emittedWakeup = &w
			return WatcherRunResult{Status: WakeupScheduled, Changed: true, Digest: probe.Digest, Diff: diff, Reason: gate.Reason, WakeupID: w.ID, Watcher: updated.Watcher}, nil
		}

		if !gate.Allowed {
			updated, err := updateWatcherProbeTx(ctx, tx, workspaceID, agentID, watcherID, probe.Digest, probe.Snapshot, now, nextCheck, true, "")
			if err != nil {
				return WatcherRunResult{}, err
			}
			w, wErr := insertWakeupTx(ctx, tx, wakeupInsert{
				WorkspaceID: workspaceID, AgentID: agentID, Source: SourceWatcher, SourceID: watcherID,
				Provenance: SourceWatcher, CreatedByKind: "system", CreatedByID: "bot-watcher",
				OriginUserID: originUser, Prompt: prompt, SlotID: effectiveSlot,
				ScheduledAt: now, Status: gate.Status, Reason: gate.Reason, CreatedAt: now, FinishedAt: &now,
			})
			if wErr != nil {
				return WatcherRunResult{}, internalErr()
			}
			emittedWakeup = &w
			if gate.NotifyBudget {
				budgetGate = &gate
			}
			return WatcherRunResult{Status: gate.Status, Changed: true, Digest: probe.Digest, Diff: diff, Reason: gate.Reason, WakeupID: w.ID, Watcher: updated.Watcher}, nil
		}

		wakeupID := uuid.NewString()
		work, err := s.topics.EnqueueSilentWorkTx(ctx, tx, workspaceID, cfg.HomeTopicID, agentID,
			originUser, "bot_wakeup:"+wakeupID, []string{topic.TriggerSchedule})
		if err != nil {
			return WatcherRunResult{}, err
		}
		updated, err := updateWatcherProbeTx(ctx, tx, workspaceID, agentID, watcherID, probe.Digest, probe.Snapshot, now, nextCheck, true, "trigger_count = trigger_count + 1")
		if err != nil {
			return WatcherRunResult{}, err
		}
		w, wErr := insertWakeupTx(ctx, tx, wakeupInsert{
			ID: wakeupID, WorkspaceID: workspaceID, AgentID: agentID, Source: SourceWatcher, SourceID: watcherID,
			Provenance: SourceWatcher, CreatedByKind: "system", CreatedByID: "bot-watcher",
			OriginUserID: originUser, Prompt: prompt, SlotID: effectiveSlot,
			ScheduledAt: now, Status: WakeupQueued, WorkItemID: work.ID, CreatedAt: now,
		})
		if wErr != nil {
			return WatcherRunResult{}, internalErr()
		}
		emittedWakeup = &w
		return WatcherRunResult{Status: WakeupQueued, Changed: true, Digest: probe.Digest, Diff: diff, WakeupID: w.ID, Watcher: updated.Watcher}, nil
	})
	if err != nil {
		return WatcherRunResult{}, err
	}

	s.emitWatcherUpdated(ctx, workspaceID, eventSource, res.Watcher, "checked", meta)
	if emittedWakeup != nil {
		s.emitWakeupUpdated(ctx, workspaceID, eventSource, *emittedWakeup, meta)
	}
	if budgetGate != nil {
		s.notifyBudgetReached(ctx, workspaceID, agentID, *budgetGate)
	}
	return res, nil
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
	return systemEventSource("bot-watcher")
}
