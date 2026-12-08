package bot

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/botctx"
)

type runContextSnapshot struct {
	Tool                  string
	Model                 string
	SessionRef            string
	SessionEpoch          int
	ContextTokens         int64
	ContextWindow         int64
	TurnCount             int
	LastInputTokens       int64
	LastCacheReadTokens   int64
	SessionStartedAt      *time.Time
	LastActivityAt        *time.Time
	PendingRotationReason string
}

type summarySnapshot struct {
	Summary            string
	CoveredThrough     int64
	HistoryFloor       int64
	CompactionCount    int
	CompactorKind      string
	LastCompactedAt    *time.Time
	LastRotationReason string
	LastRotatedAt      *time.Time
	TotalRotations     int
	Version            int
	UpdatedAt          *time.Time
}

func (s *Service) loadContextState(ctx context.Context, workspaceID string, item agent.Agent, cfg Config) (ContextView, error) {
	var rc runContextSnapshot
	if cfg.HomeTopicID != "" {
		err := s.pool.QueryRow(ctx, `
			SELECT tool, model, session_ref, session_epoch, context_tokens, context_window,
			       turn_count, last_input_tokens, last_cache_read_tokens,
			       session_started_at, last_activity_at, pending_rotation_reason
			FROM run_contexts
			WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3
			ORDER BY (tool = $4) DESC, updated_at DESC
			LIMIT 1`,
			workspaceID, cfg.HomeTopicID, item.ID, item.Tool).Scan(
			&rc.Tool, &rc.Model, &rc.SessionRef, &rc.SessionEpoch, &rc.ContextTokens, &rc.ContextWindow,
			&rc.TurnCount, &rc.LastInputTokens, &rc.LastCacheReadTokens,
			&rc.SessionStartedAt, &rc.LastActivityAt, &rc.PendingRotationReason,
		)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return ContextView{}, unavailable()
		}
	}

	var sum summarySnapshot
	err := s.pool.QueryRow(ctx, `
		SELECT summary, covered_through_sequence, history_floor_sequence,
		       compaction_count, compactor_kind, last_compacted_at,
		       last_rotation_reason, last_rotated_at, total_rotations, version, updated_at
		FROM agent_bot_context_summaries
		WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, item.ID).Scan(
		&sum.Summary, &sum.CoveredThrough, &sum.HistoryFloor,
		&sum.CompactionCount, &sum.CompactorKind, &sum.LastCompactedAt,
		&sum.LastRotationReason, &sum.LastRotatedAt, &sum.TotalRotations, &sum.Version, &sum.UpdatedAt,
	)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ContextView{}, unavailable()
	}

	model := rc.Model
	if model == "" {
		model = item.Model
	}
	tool := rc.Tool
	if tool == "" {
		tool = item.Tool
	}
	window := rc.ContextWindow
	if window <= 0 {
		window = botctx.ResolveContextWindow(model, 0)
	}
	softLimit := botctx.EffectiveSoftLimit(window, cfg.ContextSoftLimitTokens)
	epoch := rc.SessionEpoch
	if epoch < 1 {
		epoch = 1
	}

	var cacheHitRatio *float64
	if rc.LastInputTokens > 0 && rc.LastCacheReadTokens >= 0 {
		ratio := float64(rc.LastCacheReadTokens) / float64(rc.LastInputTokens)
		if ratio > 1 {
			ratio = 1
		}
		rounded := math.Round(ratio*1000) / 1000
		cacheHitRatio = &rounded
	}

	status := ContextStatus{
		SessionEpoch:          epoch,
		SessionActive:         strings.TrimSpace(rc.SessionRef) != "",
		Tool:                  tool,
		Model:                 model,
		ContextTokens:         rc.ContextTokens,
		ContextWindow:         window,
		SoftLimitTokens:       softLimit,
		TurnCount:             rc.TurnCount,
		LastInputTokens:       rc.LastInputTokens,
		LastCacheReadTokens:   rc.LastCacheReadTokens,
		CacheHitRatio:         cacheHitRatio,
		SummaryPresent:        strings.TrimSpace(sum.Summary) != "",
		SummaryCoveredThrough: sum.CoveredThrough,
		HistoryFloorSequence:  sum.HistoryFloor,
		CompactionCount:       sum.CompactionCount,
		CompactorKind:         sum.CompactorKind,
		TotalRotations:        sum.TotalRotations,
		SessionStartedAt:      utcPtr(rc.SessionStartedAt),
		LastActivityAt:        utcPtr(rc.LastActivityAt),
		LastCompactedAt:       utcPtr(sum.LastCompactedAt),
		LastRotatedAt:         utcPtr(sum.LastRotatedAt),
		LastRotationReason:    sum.LastRotationReason,
		PendingRotationReason: rc.PendingRotationReason,
	}

	return ContextView{
		ContextStatus:             status,
		Summary:                   sum.Summary,
		Version:                   sum.Version,
		AutoCompact:               cfg.ContextAutoCompact,
		ConfiguredSoftLimitTokens: cfg.ContextSoftLimitTokens,
		IdleRefreshMinutes:        cfg.ContextIdleRefreshMinutes,
		UpdatedAt:                 utcPtr(sum.UpdatedAt),
	}, nil
}

func (s *Service) deriveContextStatus(ctx context.Context, workspaceID string, item agent.Agent, cfg Config) (*ContextStatus, error) {
	view, err := s.loadContextState(ctx, workspaceID, item, cfg)
	if err != nil {
		return nil, err
	}
	status := view.ContextStatus
	return &status, nil
}

// GetContext returns the bot's active session occupancy, cache hit ratio, policy, and rolling handoff summary.
func (s *Service) GetContext(ctx context.Context, workspaceID, agentID string, actor Actor) (ContextView, error) {
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false)
	if err != nil {
		return ContextView{}, err
	}
	row, found, err := loadBotRow(ctx, s.pool, workspaceID, item.ID, false)
	if err != nil {
		return ContextView{}, err
	}
	cfg := defaultConfig(workspaceID, item.ID)
	if found {
		cfg = row.toConfig()
	}
	return s.loadContextState(ctx, workspaceID, item, cfg)
}

func (s *Service) requireContextWriter(ctx context.Context, workspaceID, agentID string, actor Actor) (agent.Agent, botRow, error) {
	if err := requireNonExternal(actor); err != nil {
		return agent.Agent{}, botRow{}, err
	}
	item, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true)
	if err != nil {
		return agent.Agent{}, botRow{}, err
	}
	row, found, err := loadBotRow(ctx, s.pool, workspaceID, item.ID, false)
	if err != nil {
		return agent.Agent{}, botRow{}, err
	}
	if !found || !row.Enabled || row.HomeTopicID == "" {
		return agent.Agent{}, botRow{}, v1.NewAPIError(v1.ErrConflict, map[string]any{"reason": "bot_not_enabled"})
	}
	if item.Visibility == "public" && !actor.ManagesAny && actor.UserID != item.CreatedBy && actor.UserID != row.DelegatedBy {
		return agent.Agent{}, botRow{}, forbidden("not_bot_manager")
	}
	return item, row, nil
}

// CompactContext folds uncovered conversation history into the rolling handoff summary and schedules
// a seamless fresh session rotation on the next turn so continuity is preserved without bloat.
func (s *Service) CompactContext(ctx context.Context, workspaceID, agentID string, actor Actor, meta RequestMeta) (ContextView, error) {
	item, row, err := s.requireContextWriter(ctx, workspaceID, agentID, actor)
	if err != nil {
		return ContextView{}, err
	}

	var prevSummary string
	var coveredThrough, historyFloor int64
	err = s.pool.QueryRow(ctx, `
		SELECT summary, covered_through_sequence, history_floor_sequence
		FROM agent_bot_context_summaries
		WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, item.ID).Scan(&prevSummary, &coveredThrough, &historyFloor)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ContextView{}, unavailable()
	}

	var lastSeq int64
	if err := s.pool.QueryRow(ctx, `
		SELECT last_message_sequence FROM topics
		WHERE workspace_id = $1 AND id = $2`,
		workspaceID, row.HomeTopicID).Scan(&lastSeq); err != nil {
		return ContextView{}, unavailable()
	}

	// Keep the latest 2 messages verbatim when available so immediate phrasing stays intact.
	targetSeq := lastSeq
	if lastSeq > 2 {
		targetSeq = lastSeq - 2
	}
	floor := coveredThrough
	if historyFloor > floor {
		floor = historyFloor
	}
	if targetSeq < floor {
		targetSeq = floor
	}

	var messages []botctx.Message
	if targetSeq > floor {
		messages, err = s.loadCompactableMessages(ctx, workspaceID, row.HomeTopicID, floor, targetSeq)
		if err != nil {
			return ContextView{}, err
		}
	}

	// Perform compaction outside any database transaction so helper LLM latency never holds locks.
	compCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	compacted := botctx.CompactWithLLM(compCtx, s.llm, prevSummary, messages)

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ContextView{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	newSummary := prevSummary
	newCovered := coveredThrough
	newKind := ""
	compactedInc := 0
	var compactedAt *time.Time
	if compacted.CoveredThrough > coveredThrough || (compacted.Summary != "" && compacted.Summary != prevSummary) {
		newSummary = compacted.Summary
		if compacted.CoveredThrough > newCovered {
			newCovered = compacted.CoveredThrough
		}
		newKind = compacted.Kind
		compactedInc = 1
		compactedAt = &now
	}

	var version int
	err = tx.QueryRow(ctx, `
		INSERT INTO agent_bot_context_summaries (
			workspace_id, agent_id, topic_id, summary, covered_through_sequence,
			history_floor_sequence, compaction_count, compactor_kind, last_compacted_at,
			version, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 1, $10)
		ON CONFLICT (workspace_id, agent_id) DO UPDATE
		SET topic_id = EXCLUDED.topic_id,
		    summary = CASE WHEN EXCLUDED.summary <> '' THEN EXCLUDED.summary ELSE agent_bot_context_summaries.summary END,
		    covered_through_sequence = GREATEST(agent_bot_context_summaries.covered_through_sequence, EXCLUDED.covered_through_sequence),
		    compaction_count = agent_bot_context_summaries.compaction_count + $7,
		    compactor_kind = CASE WHEN EXCLUDED.compactor_kind <> '' THEN EXCLUDED.compactor_kind ELSE agent_bot_context_summaries.compactor_kind END,
		    last_compacted_at = coalesce(EXCLUDED.last_compacted_at, agent_bot_context_summaries.last_compacted_at),
		    version = agent_bot_context_summaries.version + 1,
		    updated_at = EXCLUDED.updated_at
		WHERE agent_bot_context_summaries.history_floor_sequence <= $6
		RETURNING version`,
		workspaceID, item.ID, row.HomeTopicID, newSummary, newCovered,
		historyFloor, compactedInc, newKind, compactedAt, now).Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		// A concurrent ResetContext advanced history_floor_sequence while compaction was running:
		// do not overwrite the fresh reset boundary with a stale summary.
		return s.loadContextState(ctx, workspaceID, item, row.toConfig())
	}
	if err != nil {
		return ContextView{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	// Mark active home-topic sessions to rotate seamlessly on the next turn.
	if _, err := tx.Exec(ctx, `
		UPDATE run_contexts
		SET pending_rotation_reason = $4, updated_at = $5
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3 AND session_ref <> ''`,
		workspaceID, row.HomeTopicID, item.ID, botctx.ReasonManualCompact, now); err != nil {
		return ContextView{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.context.compacted",
		TargetKind:  "agent",
		TargetID:    item.ID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"covered_through_sequence": newCovered,
			"compactor_kind":           newKind,
		},
	}); err != nil {
		return ContextView{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return ContextView{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	view, err := s.loadContextState(ctx, workspaceID, item, row.toConfig())
	if err != nil {
		return ContextView{}, err
	}
	s.emitContextUpdated(ctx, workspaceID, actor.eventSource(), item.ID, row.HomeTopicID,
		"compacted", botctx.ReasonManualCompact, view.SessionEpoch, view.SummaryCoveredThrough, version, meta)
	return view, nil
}

// ResetContext starts a clean conversation boundary: clears the rolling working summary,
// advances history_floor_sequence past prior chat messages, rotates the active session,
// and posts a subtle hairline marker in the home topic while keeping MEMORY.md and Open Work intact.
func (s *Service) ResetContext(ctx context.Context, workspaceID, agentID string, actor Actor, meta RequestMeta) (ContextView, error) {
	item, row, err := s.requireContextWriter(ctx, workspaceID, agentID, actor)
	if err != nil {
		return ContextView{}, err
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return ContextView{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Post a non-triggering boundary marker first so history_floor_sequence sits cleanly at or past it.
	notice, err := s.topics.PostBotNoticeTx(ctx, tx, workspaceID, row.HomeTopicID, actor.ID,
		"已开启新会话", map[string]any{
			"type":   "bot_context_reset",
			"reason": botctx.ReasonManualReset,
		})
	if err != nil {
		return ContextView{}, err
	}
	floorSeq := notice.Sequence()

	var version int
	if err := tx.QueryRow(ctx, `
		INSERT INTO agent_bot_context_summaries (
			workspace_id, agent_id, topic_id, summary, covered_through_sequence,
			history_floor_sequence, compaction_count, compactor_kind,
			last_rotation_reason, last_rotated_at, total_rotations, version, updated_at)
		VALUES ($1, $2, $3, '', $4, $4, 0, '', $5, $6, 1, 1, $6)
		ON CONFLICT (workspace_id, agent_id) DO UPDATE
		SET topic_id = EXCLUDED.topic_id,
		    summary = '',
		    covered_through_sequence = GREATEST(agent_bot_context_summaries.covered_through_sequence, EXCLUDED.covered_through_sequence),
		    history_floor_sequence = GREATEST(agent_bot_context_summaries.history_floor_sequence, EXCLUDED.history_floor_sequence),
		    last_rotation_reason = EXCLUDED.last_rotation_reason,
		    last_rotated_at = EXCLUDED.last_rotated_at,
		    total_rotations = agent_bot_context_summaries.total_rotations + 1,
		    version = agent_bot_context_summaries.version + 1,
		    updated_at = EXCLUDED.updated_at
		RETURNING version`,
		workspaceID, item.ID, row.HomeTopicID, floorSeq, botctx.ReasonManualReset, now).Scan(&version); err != nil {
		return ContextView{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE run_contexts
		SET session_ref = '',
		    session_epoch = session_epoch + 1,
		    prefix_hash = '',
		    last_synced_sequence = 0,
		    memory_hash = '',
		    todos_hash = '',
		    context_tokens = 0,
		    turn_count = 0,
		    last_input_tokens = 0,
		    last_cache_read_tokens = 0,
		    session_started_at = $4,
		    pending_rotation_reason = $5,
		    updated_at = $4
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3`,
		workspaceID, row.HomeTopicID, item.ID, now, botctx.ReasonManualReset); err != nil {
		return ContextView{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.context.reset",
		TargetKind:  "agent",
		TargetID:    item.ID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"history_floor_sequence": floorSeq,
		},
	}); err != nil {
		return ContextView{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return ContextView{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	s.topics.EmitBotNotice(ctx, notice, meta)

	view, err := s.loadContextState(ctx, workspaceID, item, row.toConfig())
	if err != nil {
		return ContextView{}, err
	}
	s.emitContextUpdated(ctx, workspaceID, actor.eventSource(), item.ID, row.HomeTopicID,
		"reset", botctx.ReasonManualReset, view.SessionEpoch, view.SummaryCoveredThrough, version, meta)
	return view, nil
}

// ScheduleProactiveCompaction asynchronously pre-warms the rolling handoff summary after a bot_home
// run finishes so future session rotations happen with zero extra latency and zero cache disruption.
func (s *Service) ScheduleProactiveCompaction(workspaceID, agentID string) {
	if s == nil || s.pool == nil || workspaceID == "" || agentID == "" {
		return
	}
	key := workspaceID + ":" + agentID
	s.compactMu.Lock()
	if _, busy := s.compacting[key]; busy {
		s.compactMu.Unlock()
		return
	}
	s.compacting[key] = struct{}{}
	s.compactMu.Unlock()

	go func() {
		defer func() {
			s.compactMu.Lock()
			delete(s.compacting, key)
			s.compactMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		s.runProactiveCompaction(ctx, workspaceID, agentID)
	}()
}

func (s *Service) runProactiveCompaction(ctx context.Context, workspaceID, agentID string) {
	row, found, err := loadBotRow(ctx, s.pool, workspaceID, agentID, false)
	if err != nil || !found || !row.Enabled || !row.ContextAutoCompact || row.HomeTopicID == "" {
		return
	}

	var lastSeq int64
	if err := s.pool.QueryRow(ctx, `
		SELECT last_message_sequence FROM topics
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL`,
		workspaceID, row.HomeTopicID).Scan(&lastSeq); err != nil {
		return
	}

	var prevSummary string
	var coveredThrough, historyFloor int64
	err = s.pool.QueryRow(ctx, `
		SELECT summary, covered_through_sequence, history_floor_sequence
		FROM agent_bot_context_summaries
		WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID).Scan(&prevSummary, &coveredThrough, &historyFloor)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return
	}

	floor := coveredThrough
	if historyFloor > floor {
		floor = historyFloor
	}
	targetSeq := lastSeq - int64(botctx.DefaultKeepRecentAnchors)
	if targetSeq <= floor {
		return
	}

	var uncovered int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2 AND sequence > $3 AND sequence <= $4`,
		workspaceID, row.HomeTopicID, floor, targetSeq).Scan(&uncovered); err != nil {
		return
	}

	var contextTokens, contextWindow int64
	var turnCount, sessionEpoch int
	var model string
	_ = s.pool.QueryRow(ctx, `
		SELECT context_tokens, context_window, turn_count, session_epoch, model
		FROM run_contexts
		WHERE workspace_id = $1 AND topic_id = $2 AND agent_id = $3
		ORDER BY updated_at DESC LIMIT 1`,
		workspaceID, row.HomeTopicID, agentID).Scan(&contextTokens, &contextWindow, &turnCount, &sessionEpoch, &model)
	if contextWindow <= 0 {
		contextWindow = botctx.ResolveContextWindow(model, 0)
	}
	softLimit := botctx.EffectiveSoftLimit(contextWindow, row.ContextSoftLimitTokens)

	if !botctx.ShouldProactivelyCompact(botctx.ProactiveCompactInput{
		AutoCompact:       row.ContextAutoCompact,
		UncoveredMessages: uncovered,
		ContextTokens:     contextTokens,
		SoftLimitTokens:   softLimit,
		TurnCount:         turnCount,
	}) {
		return
	}

	messages, err := s.loadCompactableMessages(ctx, workspaceID, row.HomeTopicID, floor, targetSeq)
	if err != nil || len(messages) == 0 {
		return
	}

	res := botctx.CompactWithLLM(ctx, s.llm, prevSummary, messages)
	if res.CoveredThrough <= coveredThrough || strings.TrimSpace(res.Summary) == "" {
		return
	}

	now := s.now().UTC()
	var version int
	if err := s.pool.QueryRow(ctx, `
		INSERT INTO agent_bot_context_summaries (
			workspace_id, agent_id, topic_id, summary, covered_through_sequence,
			history_floor_sequence, compaction_count, compactor_kind, last_compacted_at,
			version, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, 1, $7, $8, 1, $8)
		ON CONFLICT (workspace_id, agent_id) DO UPDATE
		SET topic_id = EXCLUDED.topic_id,
		    summary = CASE WHEN EXCLUDED.covered_through_sequence > agent_bot_context_summaries.covered_through_sequence
		                   THEN EXCLUDED.summary ELSE agent_bot_context_summaries.summary END,
		    covered_through_sequence = GREATEST(agent_bot_context_summaries.covered_through_sequence, EXCLUDED.covered_through_sequence),
		    compaction_count = CASE WHEN EXCLUDED.covered_through_sequence > agent_bot_context_summaries.covered_through_sequence
		                            THEN agent_bot_context_summaries.compaction_count + 1
		                            ELSE agent_bot_context_summaries.compaction_count END,
		    compactor_kind = CASE WHEN EXCLUDED.covered_through_sequence > agent_bot_context_summaries.covered_through_sequence AND EXCLUDED.compactor_kind <> ''
		                          THEN EXCLUDED.compactor_kind ELSE agent_bot_context_summaries.compactor_kind END,
		    last_compacted_at = CASE WHEN EXCLUDED.covered_through_sequence > agent_bot_context_summaries.covered_through_sequence
		                             THEN EXCLUDED.last_compacted_at ELSE agent_bot_context_summaries.last_compacted_at END,
		    version = agent_bot_context_summaries.version + 1,
		    updated_at = EXCLUDED.updated_at
		WHERE agent_bot_context_summaries.history_floor_sequence <= $5
		RETURNING version`,
		workspaceID, agentID, row.HomeTopicID, res.Summary, res.CoveredThrough,
		historyFloor, res.Kind, now).Scan(&version); err != nil {
		return
	}

	s.emitContextUpdated(ctx, workspaceID, v1.EventSource{Kind: v1.SourceKindSystem, ID: "bot-context"},
		agentID, row.HomeTopicID, "compacted", "proactive", sessionEpoch, res.CoveredThrough, version, RequestMeta{})
}

func (s *Service) loadCompactableMessages(ctx context.Context, workspaceID, topicID string, afterSeq, throughSeq int64) ([]botctx.Message, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT m.sequence, m.author_kind,
		       coalesce(nullif(u.display_name, ''), u.email, a.name, ''),
		       m.body, m.created_at
		FROM topic_messages m
		LEFT JOIN users u ON m.author_kind = 'user' AND u.id::text = m.author_id
		LEFT JOIN agents a ON m.author_kind = 'agent' AND a.id::text = m.author_id
		WHERE m.workspace_id = $1 AND m.topic_id = $2
		  AND m.sequence > $3 AND m.sequence <= $4
		  AND coalesce(m.meta->>'type', '') <> 'bot_context_reset'
		ORDER BY m.sequence ASC
		LIMIT 240`,
		workspaceID, topicID, afterSeq, throughSeq)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()
	out := make([]botctx.Message, 0, 32)
	for rows.Next() {
		var msg botctx.Message
		if err := rows.Scan(&msg.Sequence, &msg.AuthorKind, &msg.AuthorName, &msg.Body, &msg.CreatedAt); err != nil {
			return nil, unavailable()
		}
		out = append(out, msg)
	}
	if rows.Err() != nil {
		return nil, unavailable()
	}
	return out, nil
}

func (s *Service) emitContextUpdated(ctx context.Context, workspaceID string, source v1.EventSource,
	agentID, topicID, action, reason string, epoch int, coveredThrough int64, version int, meta RequestMeta) {
	s.emit(ctx, workspaceID, v1.EventBotContextUpdated, source,
		v1.Subject{AgentID: agentID, TopicID: topicID},
		v1.BotContextUpdatedPayload{
			Action:                 action,
			Reason:                 reason,
			SessionEpoch:           epoch,
			CoveredThroughSequence: coveredThrough,
			Version:                version,
		}, meta)
}
