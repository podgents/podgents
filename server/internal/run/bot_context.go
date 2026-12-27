package run

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	defaultBotMemoryMaxBytes  = 32768
	maxPromptBotTodos         = 50
	maxPromptRecalledMemories = 6
	maxPromptMemoryTokens     = 700
)

// BotRecalledMemory is a single associative long-term memory surfaced for prompt context assembly.
type BotRecalledMemory struct {
	ID         string
	Kind       string
	Summary    string
	Content    string
	Tags       []string
	Importance int
	Pinned     bool
	Provenance string
	Score      float64
	UpdatedAt  time.Time
}

// BotMemoryRecaller retrieves relevant long-term memories for a bot given the current cue text.
type BotMemoryRecaller interface {
	RecallForPrompt(ctx context.Context, q sqlkit.Querier, workspaceID, agentID, cue string, limit int) ([]BotRecalledMemory, error)
}

// BotMemoryDistiller optionally distills durable long-term memories from a retired session archive.
type BotMemoryDistiller interface {
	DistillEnabled() bool
	DistillArchiveTranscript(ctx context.Context, workspaceID, agentID, topicID string, startSeq, endSeq int64, transcript string)
}

type botPromptTodo struct {
	ID            string
	Title         string
	Note          string
	DueAt         *time.Time
	FollowUpAt    *time.Time
	CreatedByKind string
	CreatedByID   string
	CreatedByName string
}

type botPromptWakeup struct {
	ID             string
	Source         string
	SourceID       string
	Provenance     string
	CreatedByKind  string
	CreatedByID    string
	OriginUserID   string
	OriginUserName string
	RoutineName    string
	WatcherName    string
	WebhookName    string
	TodoID         string
	Prompt         string
	ScheduledAt    time.Time
}

func (w botPromptWakeup) isAutonomous() bool {
	return w.Source != "" && w.Source != "manual_wake" && w.Source != "takeover"
}

func (w botPromptWakeup) isExternalProvenance() bool {
	return w.Source == "watcher" || w.Source == "webhook" || w.Provenance == "watcher" || w.Provenance == "webhook"
}

type botPromptContext struct {
	Enabled             bool
	TopicID             string
	DesktopPreference   string
	DesktopSource       string
	RemotePoolReady     bool
	RemoteDesktopActive bool
	MemoryContent       string
	MemoryBytes         int
	MemoryMax           int
	MemoryUpdatedByKind string
	MemoryUpdatedByID   string
	MemoryUpdatedByName string
	MemoryEntryTotal    int
	RecalledMemories    []BotRecalledMemory
	Archives            []botSessionArchive
	ArchiveTotal        int
	Todos               []botPromptTodo
	TotalOpenTodo       int
	Wakeup              *botPromptWakeup
}

func (s *Service) loadBotPromptContext(ctx context.Context, q pgx.Tx, workspaceID, agentID, workItemID, recallCue string) (*botPromptContext, error) {
	var enabled bool
	var desktopPreference, desktopSource, desktopMachineID string
	err := q.QueryRow(ctx, `
		SELECT enabled, desktop_preference, coalesce(desktop_source, 'auto'), coalesce(desktop_machine_id::text, '')
		FROM agent_bots WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID).Scan(&enabled, &desktopPreference, &desktopSource, &desktopMachineID)
	if err != nil && !sqlkit.IsNotFound(err) {
		return nil, unavailable()
	}

	var wakeup *botPromptWakeup
	if workItemID != "" {
		w, wErr := sqlkit.QueryOne(ctx, q, `
			SELECT bw.id::text, bw.source, bw.source_id, bw.provenance,
			       bw.created_by_kind, bw.created_by_id,
			       coalesce(bw.origin_user_id::text, ''),
			       coalesce(nullif(u.display_name, ''), u.email, ''),
			       coalesce(wf.name, ''),
			       coalesce(wt.name, ''),
			       coalesce(wh.name, ''),
			       coalesce(bw.todo_id::text, ''),
			       bw.prompt, bw.scheduled_at
			FROM agent_bot_wakeups bw
			LEFT JOIN users u ON u.id = bw.origin_user_id
			LEFT JOIN workflows wf
			  ON bw.source = 'routine' AND wf.workspace_id = bw.workspace_id AND wf.id::text = bw.source_id
			LEFT JOIN agent_bot_watchers wt
			  ON bw.source = 'watcher' AND wt.workspace_id = bw.workspace_id AND wt.id::text = bw.source_id
			LEFT JOIN agent_bot_webhooks wh
			  ON bw.source = 'webhook' AND wh.workspace_id = bw.workspace_id AND wh.id::text = bw.source_id
			WHERE bw.workspace_id = $1 AND bw.work_item_id = $2
			ORDER BY bw.created_at DESC LIMIT 1`,
			func(sc sqlkit.Scanner) (botPromptWakeup, error) {
				var item botPromptWakeup
				err := sc.Scan(
					&item.ID, &item.Source, &item.SourceID, &item.Provenance,
					&item.CreatedByKind, &item.CreatedByID, &item.OriginUserID, &item.OriginUserName,
					&item.RoutineName, &item.WatcherName, &item.WebhookName, &item.TodoID, &item.Prompt, &item.ScheduledAt,
				)
				if err == nil {
					item.ScheduledAt = item.ScheduledAt.UTC()
				}
				return item, err
			}, workspaceID, workItemID)
		if wErr == nil {
			wakeup = &w
		} else if !sqlkit.IsNotFound(wErr) {
			return nil, unavailable()
		}
	}

	if !enabled && wakeup == nil {
		return nil, nil
	}

	poolReady, activeDesktopID, _, _ := s.inspectBotRemotePool(ctx, q, workspaceID, agentID, desktopMachineID)
	out := &botPromptContext{
		Enabled:             enabled,
		DesktopPreference:   desktopPreference,
		DesktopSource:       desktopSource,
		RemotePoolReady:     poolReady,
		RemoteDesktopActive: activeDesktopID != "",
		MemoryMax:           defaultBotMemoryMaxBytes,
		Wakeup:              wakeup,
	}

	// Load core memory and active long-term memory count in one query.
	var memContent, memByKind, memByID, memByName string
	var memMax int
	if err := q.QueryRow(ctx, `
		SELECT coalesce(m.content, ''), coalesce(m.max_bytes, 0),
		       coalesce(m.updated_by_kind, ''), coalesce(m.updated_by_id, ''),
		       coalesce(nullif(u.display_name, ''), u.email, ''),
		       (SELECT count(*)::int FROM agent_bot_memory_entries
		        WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active')
		FROM (SELECT 1) AS _one
		LEFT JOIN agent_bot_memories m ON m.workspace_id = $1 AND m.agent_id = $2
		LEFT JOIN users u ON m.updated_by_kind = 'user' AND u.id::text = m.updated_by_id`,
		workspaceID, agentID).Scan(&memContent, &memMax, &memByKind, &memByID, &memByName, &out.MemoryEntryTotal); err != nil {
		return nil, unavailable()
	}
	out.MemoryContent = memContent
	out.MemoryBytes = len(memContent)
	out.MemoryUpdatedByKind = memByKind
	out.MemoryUpdatedByID = memByID
	out.MemoryUpdatedByName = memByName
	if memMax > 0 {
		out.MemoryMax = memMax
	}

	if out.MemoryEntryTotal > 0 && s.botMemory != nil {
		var cueParts []string
		if wakeup != nil && strings.TrimSpace(wakeup.Prompt) != "" {
			cueParts = append(cueParts, strings.TrimSpace(wakeup.Prompt))
		}
		if trimmedCue := strings.TrimSpace(recallCue); trimmedCue != "" {
			cueParts = append(cueParts, trimmedCue)
		}
		cue := truncateRunes(strings.Join(cueParts, "\n"), 1000)
		// Recall is optional. Keep a failed query or reinforcement write from aborting the claim.
		recalled, rErr := sqlkit.WithTxValue(ctx, q, func(tx pgx.Tx) ([]BotRecalledMemory, error) {
			items, err := s.botMemory.RecallForPrompt(ctx, tx, workspaceID, agentID, cue, maxPromptRecalledMemories)
			// Best-effort memory writes can log a SQL error but return results.
			// Roll back this savepoint instead of trying to release it in a failed transaction.
			if err == nil && tx.Conn().PgConn().TxStatus() == 'E' {
				return nil, unavailable()
			}
			return items, err
		})
		if rErr != nil {
			s.logger().Warn("bot_memory_prompt_recall_failed", "workspace_id", workspaceID, "agent_id", agentID, "error", rErr)
		} else {
			out.RecalledMemories = recalled
		}
	}

	// Fetch open todos and total open count in a single query.
	todos, err := sqlkit.QueryAll(ctx, q, `
		SELECT t.id::text, t.title, t.note, t.due_at, t.follow_up_at,
		       t.created_by_kind, t.created_by_id,
		       coalesce(nullif(u.display_name, ''), u.email, ''),
		       COUNT(*) OVER()::int
		FROM agent_bot_todos t
		LEFT JOIN users u ON t.created_by_kind = 'user' AND u.id::text = t.created_by_id
		WHERE t.workspace_id = $1 AND t.agent_id = $2 AND t.status = 'open'
		ORDER BY coalesce(t.due_at, t.follow_up_at) ASC NULLS LAST, t.created_at ASC
		LIMIT $3`,
		func(sc sqlkit.Scanner) (botPromptTodo, error) {
			var td botPromptTodo
			err := sc.Scan(&td.ID, &td.Title, &td.Note, &td.DueAt, &td.FollowUpAt,
				&td.CreatedByKind, &td.CreatedByID, &td.CreatedByName, &out.TotalOpenTodo)
			if err != nil {
				return botPromptTodo{}, err
			}
			if td.DueAt != nil {
				u := td.DueAt.UTC()
				td.DueAt = &u
			}
			if td.FollowUpAt != nil {
				u := td.FollowUpAt.UTC()
				td.FollowUpAt = &u
			}
			return td, nil
		}, workspaceID, agentID, maxPromptBotTodos)
	if err != nil {
		return nil, unavailable()
	}
	out.Todos = todos
	return out, nil
}

func (s *Service) inspectBotRemotePool(ctx context.Context, q sqlkit.Querier, workspaceID, agentID, desktopMachineID string) (poolReady bool, desktopID, machineID, resolution string) {
	if q == nil || workspaceID == "" || agentID == "" {
		return false, "", "", ""
	}
	cutoff := s.now().UTC().Add(-90 * time.Second)
	if desktopMachineID != "" {
		_ = q.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM machines
				WHERE workspace_id = $1
				  AND id = $2
				  AND revoked_at IS NULL
				  AND kind <> 'official'
				  AND last_seen_at >= $3
				  AND coalesce((virtual_desktop_pool_config->>'enabled')::boolean, false) = true
				  AND coalesce((virtual_desktop_pool_status->>'docker_available')::boolean, false) = true
			)`, workspaceID, desktopMachineID, cutoff).Scan(&poolReady)
	} else {
		_ = q.QueryRow(ctx, `
			SELECT EXISTS (
				SELECT 1 FROM machines
				WHERE workspace_id = $1
				  AND revoked_at IS NULL
				  AND kind <> 'official'
				  AND last_seen_at >= $2
				  AND coalesce((virtual_desktop_pool_config->>'enabled')::boolean, false) = true
				  AND coalesce((virtual_desktop_pool_status->>'docker_available')::boolean, false) = true
			)`, workspaceID, cutoff).Scan(&poolReady)
	}
	_ = q.QueryRow(ctx, `
		SELECT id::text, machine_id::text, resolution
		FROM virtual_desktop_instances
		WHERE workspace_id = $1 AND agent_id = $2 AND state <> 'removing'
		LIMIT 1`, workspaceID, agentID).Scan(&desktopID, &machineID, &resolution)
	return poolReady, desktopID, machineID, resolution
}

func (s *Service) resolveRunVirtualDesktop(ctx context.Context, q sqlkit.Querier, workspaceID, agentID, machineID string) *v1.RunVirtualDesktop {
	if q == nil || workspaceID == "" || agentID == "" {
		return nil
	}
	var botEnabled bool
	var source, desktopMachineID string
	if err := q.QueryRow(ctx, `
		SELECT enabled, coalesce(desktop_source, 'auto'), coalesce(desktop_machine_id::text, '')
		FROM agent_bots WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID).Scan(&botEnabled, &source, &desktopMachineID); err != nil || !botEnabled {
		return nil
	}
	var machineKind string
	_ = q.QueryRow(ctx, `
		SELECT kind FROM machines WHERE workspace_id = $1 AND id = $2`,
		workspaceID, machineID).Scan(&machineKind)
	poolReady, desktopID, leaseMachineID, resolution := s.inspectBotRemotePool(ctx, q, workspaceID, agentID, desktopMachineID)

	mode := v1.VirtualDesktopModeNone
	if machineKind == "official" {
		if source != v1.DesktopSourceLocal && (poolReady || desktopID != "") {
			mode = v1.VirtualDesktopModeRemote
		}
	} else {
		switch source {
		case v1.DesktopSourceLocal:
			mode = v1.VirtualDesktopModeLocal
		case v1.DesktopSourcePool:
			if poolReady || desktopID != "" {
				mode = v1.VirtualDesktopModeRemote
			}
		default:
			if desktopMachineID != "" {
				if poolReady || desktopID != "" {
					mode = v1.VirtualDesktopModeRemote
				}
			} else {
				mode = v1.VirtualDesktopModeAuto
			}
		}
	}
	return &v1.RunVirtualDesktop{
		Mode:       mode,
		AgentID:    agentID,
		DesktopID:  desktopID,
		MachineID:  leaseMachineID,
		Resolution: resolution,
		PoolReady:  poolReady,
	}
}
