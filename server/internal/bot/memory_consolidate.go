package bot

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/sqlkit"
)

// supersedeMemoriesTx marks every duplicate ID in superseded as superseded by its winner in one query.
func supersedeMemoriesTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID string, superseded map[string]string, now time.Time) (int, error) {
	if len(superseded) == 0 {
		return 0, nil
	}
	dupIDs := make([]string, 0, len(superseded))
	winnerIDs := make([]string, 0, len(superseded))
	for dupID, winnerID := range superseded {
		dupIDs = append(dupIDs, dupID)
		winnerIDs = append(winnerIDs, winnerID)
	}
	tag, err := tx.Exec(ctx, `
		UPDATE agent_bot_memory_entries m
		SET status = 'superseded', superseded_by = p.winner_id, archived_at = $5, updated_at = $5, version = version + 1
		FROM unnest($3::uuid[], $4::uuid[]) AS p(dup_id, winner_id)
		WHERE m.workspace_id = $1 AND m.agent_id = $2 AND m.id = p.dup_id AND m.status = 'active'`,
		workspaceID, agentID, dupIDs, winnerIDs, now)
	if err != nil {
		return 0, err
	}
	return int(tag.RowsAffected()), nil
}

// ConsolidateMemory runs natural forgetting, suppresses near-duplicate active entries,
// and optionally distills old episodic memories into semantic/procedural insights.
func (s *Service) ConsolidateMemory(ctx context.Context, workspaceID, agentID string, actor Actor, in MemoryConsolidateInput, meta RequestMeta) (MemoryConsolidateResult, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return MemoryConsolidateResult{}, err
	}
	if actor.IsExternalProvenance() {
		return MemoryConsolidateResult{}, forbidden("external_provenance_cannot_consolidate")
	}

	now := s.now().UTC()
	result, err := withAPITxValue(ctx, s, func(tx pgx.Tx) (MemoryConsolidateResult, error) {
		if err := s.requireMemoryWriteAccessTx(ctx, tx, workspaceID, agentID, actor); err != nil {
			return MemoryConsolidateResult{}, err
		}
		active, err := sqlkit.QueryAllCap(ctx, tx, 64, `
			SELECT `+memoryEntryWithVecColumns+`
			FROM agent_bot_memory_entries
			WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active'
			ORDER BY pinned DESC, importance DESC, recall_count DESC, updated_at DESC
			FOR UPDATE`,
			func(sc sqlkit.Scanner) (memoryEntryRow, error) { return scanMemoryEntryWithVec(sc, now) },
			workspaceID, agentID)
		if err != nil {
			return MemoryConsolidateResult{}, unavailable()
		}

		var res MemoryConsolidateResult
		superseded := findDuplicateMemorySuperseded(active)
		if res.SupersededCount, err = supersedeMemoriesTx(ctx, tx, workspaceID, agentID, superseded, now); err != nil {
			return MemoryConsolidateResult{}, internalErr()
		}

		archiveIDs := make([]string, 0)
		for _, item := range active {
			e := item.entry
			if _, gone := superseded[e.ID]; gone || e.Pinned {
				continue
			}
			if shouldArchiveByDecay(e, now) {
				archiveIDs = append(archiveIDs, e.ID)
			}
		}
		if len(archiveIDs) > 0 {
			tag, err := tx.Exec(ctx, `
				UPDATE agent_bot_memory_entries
				SET status = 'archived', archived_at = $3, updated_at = $3, version = version + 1
				WHERE workspace_id = $1 AND agent_id = $2 AND id = ANY($4::uuid[]) AND status = 'active'`,
				workspaceID, agentID, now, archiveIDs)
			if err != nil {
				return MemoryConsolidateResult{}, internalErr()
			}
			res.ArchivedCount = int(tag.RowsAffected())
		}

		if err := writeAgentAuditTx(ctx, tx, workspaceID, agentID, actor, "bot.memory_entry.consolidated", map[string]any{
			"archived_count":   res.ArchivedCount,
			"superseded_count": res.SupersededCount,
			"distill":          in.Distill,
		}, meta); err != nil {
			return MemoryConsolidateResult{}, err
		}
		return res, nil
	})
	if err != nil {
		return MemoryConsolidateResult{}, err
	}

	if in.Distill && s.llm != nil && s.llm.Enabled() {
		distilledIDs, archivedEpisodes := s.distillOldEpisodes(ctx, workspaceID, agentID, actor, meta)
		result.DistilledCount = len(distilledIDs)
		result.DistilledIDs = distilledIDs
		result.ArchivedCount += archivedEpisodes
	}

	if result.ArchivedCount > 0 || result.SupersededCount > 0 || result.DistilledCount > 0 {
		s.emitMemoryEntryUpdated(ctx, workspaceID, actor, agentID, "", "consolidated", "", "", 0, meta)
	}
	return result, nil
}

// maintainDecayedMemories periodically archives faded trivial memories, suppresses duplicates,
// and schedules background episodic distillation.
func (s *Service) maintainDecayedMemories(ctx context.Context) error {
	now := s.now().UTC()
	s.memoryMaintMu.Lock()
	if !s.lastMemoryMaint.IsZero() && now.Sub(s.lastMemoryMaint) < memoryMaintenanceInterval {
		s.memoryMaintMu.Unlock()
		return nil
	}
	s.lastMemoryMaint = now
	s.memoryMaintMu.Unlock()

	candidates, err := sqlkit.QueryAll(ctx, s.pool, `
		SELECT `+memoryEntryColumns+`
		FROM agent_bot_memory_entries
		WHERE status = 'active' AND NOT pinned AND importance <= $1
		  AND updated_at < $2
		  AND (last_recalled_at IS NULL OR last_recalled_at < $2)
		ORDER BY coalesce(last_recalled_at, updated_at) ASC, id ASC
		LIMIT 200`,
		func(sc sqlkit.Scanner) (MemoryEntry, error) { return scanMemoryEntry(sc, now) },
		DefaultMemoryImportance, now.Add(-14*24*time.Hour))
	if err != nil {
		return err
	}

	wsIDs := make([]string, 0)
	agIDs := make([]string, 0)
	entryIDs := make([]string, 0)
	for _, e := range candidates {
		if shouldArchiveByDecay(e, now) {
			wsIDs = append(wsIDs, e.WorkspaceID)
			agIDs = append(agIDs, e.AgentID)
			entryIDs = append(entryIDs, e.ID)
		}
	}

	touchedBots := make(map[string][2]string)
	if len(entryIDs) > 0 {
		archivedBots, aErr := sqlkit.QueryAll(ctx, s.pool, `
			UPDATE agent_bot_memory_entries m
			SET status = 'archived', archived_at = $4, updated_at = $4, version = version + 1
			FROM unnest($1::uuid[], $2::uuid[], $3::uuid[]) AS t(ws_id, ag_id, entry_id)
			WHERE m.workspace_id = t.ws_id AND m.agent_id = t.ag_id AND m.id = t.entry_id
			  AND m.status = 'active' AND NOT m.pinned
			RETURNING m.workspace_id::text, m.agent_id::text`,
			func(sc sqlkit.Scanner) ([2]string, error) {
				var p [2]string
				err := sc.Scan(&p[0], &p[1])
				return p, err
			}, wsIDs, agIDs, entryIDs, now)
		if aErr != nil {
			s.logger.Warn("bot_memory_decay_archive_failed", "count", len(entryIDs), "error", aErr)
		} else {
			for _, bp := range archivedBots {
				touchedBots[bp[0]+":"+bp[1]] = bp
			}
		}
	}

	if botPairs, dErr := sqlkit.QueryAll(ctx, s.pool, `
		SELECT workspace_id::text, agent_id::text
		FROM agent_bot_memory_entries
		WHERE status = 'active'
		GROUP BY workspace_id, agent_id
		HAVING count(*) >= 2
		ORDER BY max(updated_at) DESC
		LIMIT $1`,
		func(sc sqlkit.Scanner) ([2]string, error) {
			var p [2]string
			err := sc.Scan(&p[0], &p[1])
			return p, err
		}, autoMaintMaxDedupBots); dErr == nil {
		for _, bp := range botPairs {
			if n := s.dedupeBotMemoriesBackground(ctx, bp[0], bp[1], now); n > 0 {
				touchedBots[bp[0]+":"+bp[1]] = bp
			}
		}
	}

	if s.llm != nil && s.llm.Enabled() {
		s.maybeScheduleEpisodicDistill(ctx, now)
	}

	sysActor := Actor{Kind: "system", ID: "bot-scheduler", ManagesAny: true}
	for _, botPair := range touchedBots {
		s.emitMemoryEntryUpdated(ctx, botPair[0], sysActor, botPair[1], "", "consolidated", "", "", 0, RequestMeta{})
	}
	return nil
}

type episodicDistillTarget struct {
	ws        string
	agent     string
	createdBy string
}

func (s *Service) maybeScheduleEpisodicDistill(ctx context.Context, now time.Time) {
	candidates, err := sqlkit.QueryAllCap(ctx, s.pool, autoMaintCandidateScan, `
		SELECT e.workspace_id::text, e.agent_id::text, a.created_by::text
		FROM agent_bot_memory_entries e
		JOIN agent_bots b ON b.workspace_id = e.workspace_id AND b.agent_id = e.agent_id AND b.enabled = true
		JOIN agents a ON a.workspace_id = e.workspace_id AND a.id = e.agent_id AND a.deleted_at IS NULL
		WHERE e.status = 'active' AND e.kind = 'episodic' AND NOT e.pinned AND e.provenance = ''
		GROUP BY e.workspace_id, e.agent_id, a.created_by
		HAVING (count(*) >= $1 AND min(e.created_at) <= $2) OR count(*) >= $3
		ORDER BY count(*) DESC, min(e.created_at) ASC
		LIMIT $4`,
		func(sc sqlkit.Scanner) (episodicDistillTarget, error) {
			var t episodicDistillTarget
			err := sc.Scan(&t.ws, &t.agent, &t.createdBy)
			return t, err
		}, autoDistillEpisodicMinCount, now.Add(-autoDistillEpisodicMinAge), autoDistillEpisodicBurstCount, autoMaintCandidateScan)
	if err != nil || len(candidates) == 0 {
		return
	}

	s.memoryMaintMu.Lock()
	if s.episodicDistillBusy {
		s.memoryMaintMu.Unlock()
		return
	}
	for k, until := range s.episodicDistillCooldown {
		if !now.Before(until) {
			delete(s.episodicDistillCooldown, k)
		}
	}
	selected := make([]episodicDistillTarget, 0, autoMaintMaxDistillBots)
	for _, c := range candidates {
		if len(selected) >= autoMaintMaxDistillBots {
			break
		}
		if until, ok := s.episodicDistillCooldown[c.ws+":"+c.agent]; ok && now.Before(until) {
			continue
		}
		selected = append(selected, c)
	}
	if len(selected) == 0 {
		s.memoryMaintMu.Unlock()
		return
	}
	s.episodicDistillBusy = true
	s.memoryMaintMu.Unlock()

	go s.runBackgroundEpisodicDistill(selected)
}

func (s *Service) runBackgroundEpisodicDistill(targets []episodicDistillTarget) {
	defer func() {
		s.memoryMaintMu.Lock()
		s.episodicDistillBusy = false
		s.memoryMaintMu.Unlock()
	}()

	for _, target := range targets {
		now := s.now().UTC()
		distillActor := Actor{Kind: "system", ID: "bot-scheduler", UserID: target.createdBy, ManagesAny: true}
		distillCtx, cancel := context.WithTimeout(context.Background(), postRunDistillTimeout)
		ids, archived := s.distillOldEpisodes(distillCtx, target.ws, target.agent, distillActor, RequestMeta{})
		cancel()

		if len(ids) > 0 || archived > 0 {
			emitCtx, emitCancel := context.WithTimeout(context.Background(), 3*time.Second)
			s.emitMemoryEntryUpdated(emitCtx, target.ws, distillActor, target.agent, "", "consolidated", "", "", 0, RequestMeta{})
			emitCancel()
			continue
		}

		s.memoryMaintMu.Lock()
		if s.episodicDistillCooldown == nil {
			s.episodicDistillCooldown = make(map[string]time.Time)
		}
		s.episodicDistillCooldown[target.ws+":"+target.agent] = now.Add(autoDistillNoopCooldown)
		s.memoryMaintMu.Unlock()
	}
}

func (s *Service) dedupeBotMemoriesBackground(ctx context.Context, workspaceID, agentID string, now time.Time) int {
	count, err := sqlkit.WithTxValue(ctx, s.pool, func(tx pgx.Tx) (int, error) {
		active, err := sqlkit.QueryAllCap(ctx, tx, 32, `
			SELECT `+memoryEntryWithVecColumns+`
			FROM agent_bot_memory_entries
			WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active'
			ORDER BY pinned DESC, importance DESC, recall_count DESC, updated_at DESC
			LIMIT 200
			FOR UPDATE`,
			func(sc sqlkit.Scanner) (memoryEntryRow, error) { return scanMemoryEntryWithVec(sc, now) },
			workspaceID, agentID)
		if err != nil || len(active) < 2 {
			return 0, err
		}
		superseded := findDuplicateMemorySuperseded(active)
		return supersedeMemoriesTx(ctx, tx, workspaceID, agentID, superseded, now)
	})
	if err != nil {
		return 0
	}
	return count
}
