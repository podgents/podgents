package run

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// updateRunContextOnSuccessTx advances run_contexts continuity metadata, token estimates,
// and adaptive cache TTL observations after a successful attempt.
func (s *Service) updateRunContextOnSuccessTx(ctx context.Context, tx pgx.Tx, workspaceID string,
	run Run, attempt Attempt, req v1.RunResultRequest, spoke bool, postedBody string,
	replySequence int64, attemptEpoch int, now time.Time) error {
	syncedSeq := run.InputWatermark
	if maxConsumed, err := sqlkit.QueryScalar[int64](ctx, tx, `
		SELECT coalesce(max(watermark), 0)
		FROM run_inputs
		WHERE workspace_id = $1 AND run_id = $2 AND state = 'consumed'`,
		workspaceID, run.ID); err == nil && maxConsumed > syncedSeq {
		syncedSeq = maxConsumed
	}
	if replySequence > syncedSeq {
		// Only advance past replySequence when no unconsumed intervening message arrived
		// while this run was executing so concurrent messages are never skipped by delta prompts.
		hasIntervening, err := sqlkit.QueryScalar[bool](ctx, tx, `
			SELECT EXISTS (
				SELECT 1 FROM topic_messages
				WHERE workspace_id = $1 AND topic_id = $2
				  AND sequence > $3 AND sequence < $4
			)`, workspaceID, run.TopicID, syncedSeq, replySequence)
		if err == nil && !hasIntervening {
			syncedSeq = replySequence
		}
	}

	prevCtx, err := s.loadContextRow(ctx, tx, workspaceID, run.TopicID, run.AgentID, attempt.Tool)
	if err != nil {
		return err
	}
	topicKind, err := sqlkit.QueryScalar[string](ctx, tx, `
		SELECT kind FROM topics WHERE workspace_id = $1 AND id = $2`,
		workspaceID, run.TopicID)
	if err != nil {
		return unavailable()
	}
	memHash, todosHash, err := s.computeCurrentBotDigestsTx(ctx, tx, workspaceID, run.AgentID)
	if err != nil {
		return err
	}

	isResumed := attempt.SessionReuse == "resumed"
	usageObs := extractUsageObservation(req.Usage, len(req.ToolCalls), prevCtx.ContextTokens)
	liveCtx := usageObs.ContextTokens
	ctxWin := usageObs.ContextWindow
	obsTTL := usageObs.ObservedTierTTLSeconds
	if isResumed {
		if ctxWin == 0 {
			ctxWin = prevCtx.ContextWindow
		}
		if obsTTL == 0 {
			obsTTL = prevCtx.ObservedCacheTTLSeconds
		}
	}
	replyTokens := int64(0)
	if spoke && postedBody != "" {
		replyTokens = int64(estimateTokens(postedBody))
	} else if req.Reply != nil && req.Reply.Body != "" {
		replyTokens = int64(estimateTokens(req.Reply.Body))
	}
	estTokens := attempt.BootstrapTokens + int64(len(req.ToolCalls))*estimatedTokensPerToolUse + replyTokens
	turnCount := 1
	sessionStartedAt := now.UTC()
	lastBootstrapTokens := attempt.BootstrapTokens
	if isResumed {
		turnCount = prevCtx.TurnCount + 1
		if prevCtx.SessionStartedAt != nil && !prevCtx.SessionStartedAt.IsZero() {
			sessionStartedAt = prevCtx.SessionStartedAt.UTC()
		}
		estTokens = prevCtx.EstimatedTokens + attempt.DeltaTokens + int64(len(req.ToolCalls))*estimatedTokensPerToolUse + replyTokens
		if prevCtx.LastBootstrapTokens > 0 {
			lastBootstrapTokens = prevCtx.LastBootstrapTokens
		}
	}
	sessionStartSeq := prevCtx.SessionStartSequence
	if sessionStartSeq <= 0 && syncedSeq > 0 {
		sessionStartSeq = 1
	}
	dirRef := strings.TrimSpace(req.DirRef)
	if dirRef == "" {
		dirRef = attempt.DirRef
	}
	sessionRef := strings.TrimSpace(req.SessionRef)

	// Guard against stale attempts from an older session_epoch or pending recovery rotation.
	if _, err := tx.Exec(ctx, `
		INSERT INTO run_contexts (
			workspace_id, topic_id, agent_id, tool, session_ref, session_epoch, session_updated_at,
			dir_ref, dir_updated_at, config_version, model, prefix_hash, topic_state_hash,
			last_synced_sequence, session_start_sequence, session_started_at, last_activity_at,
			turn_count, context_tokens, context_window, estimated_tokens,
			observed_cache_ttl_seconds, last_bootstrap_tokens,
			memory_hash, todos_hash, pending_rotation_reason, updated_at)
		VALUES ($1, $2, $3, $4, $5, $15, $6, $7, $6, $8, $9, $10, $16, $11, $17, $18, $6, $19, $20, $21, $22, $23, $24, $12, $13, '', $6)
		ON CONFLICT (workspace_id, topic_id, agent_id, tool) DO UPDATE
		SET session_ref = CASE WHEN run_contexts.pending_rotation_reason <> '' THEN run_contexts.session_ref
		                       ELSE coalesce(nullif(EXCLUDED.session_ref, ''), run_contexts.session_ref) END,
		    session_updated_at = CASE WHEN run_contexts.pending_rotation_reason = '' AND EXCLUDED.session_ref <> '' THEN EXCLUDED.session_updated_at
		                              ELSE run_contexts.session_updated_at END,
		    dir_ref = EXCLUDED.dir_ref,
		    dir_updated_at = EXCLUDED.dir_updated_at,
		    config_version = EXCLUDED.config_version,
		    model = CASE WHEN EXCLUDED.model <> '' THEN EXCLUDED.model ELSE run_contexts.model END,
		    prefix_hash = EXCLUDED.prefix_hash,
		    topic_state_hash = EXCLUDED.topic_state_hash,
		    last_synced_sequence = CASE WHEN $14 THEN GREATEST(run_contexts.last_synced_sequence, EXCLUDED.last_synced_sequence)
		                                ELSE EXCLUDED.last_synced_sequence END,
		    session_start_sequence = CASE WHEN run_contexts.session_start_sequence > 0 THEN run_contexts.session_start_sequence
		                                  ELSE EXCLUDED.session_start_sequence END,
		    session_started_at = CASE WHEN $14 AND run_contexts.session_started_at IS NOT NULL THEN run_contexts.session_started_at
		                              ELSE EXCLUDED.session_started_at END,
		    last_activity_at = EXCLUDED.last_activity_at,
		    turn_count = EXCLUDED.turn_count,
		    context_tokens = CASE WHEN EXCLUDED.context_tokens > 0 THEN EXCLUDED.context_tokens
		                          WHEN $14 THEN run_contexts.context_tokens
		                          ELSE 0 END,
		    context_window = CASE WHEN EXCLUDED.context_window > 0 THEN EXCLUDED.context_window
		                          WHEN $14 THEN run_contexts.context_window
		                          ELSE 0 END,
		    estimated_tokens = EXCLUDED.estimated_tokens,
		    observed_cache_ttl_seconds = CASE WHEN EXCLUDED.observed_cache_ttl_seconds > 0 THEN EXCLUDED.observed_cache_ttl_seconds
		                                      WHEN $14 THEN run_contexts.observed_cache_ttl_seconds
		                                      ELSE 0 END,
		    last_bootstrap_tokens = CASE WHEN EXCLUDED.last_bootstrap_tokens > 0 THEN EXCLUDED.last_bootstrap_tokens
		                                 ELSE run_contexts.last_bootstrap_tokens END,
		    memory_hash = EXCLUDED.memory_hash,
		    todos_hash = EXCLUDED.todos_hash,
		    pending_rotation_reason = run_contexts.pending_rotation_reason,
		    updated_at = EXCLUDED.updated_at
		WHERE run_contexts.session_epoch = $15`,
		workspaceID, run.TopicID, run.AgentID, attempt.Tool, sessionRef, now, dirRef,
		attempt.ConfigVersion, attempt.Model, attempt.PrefixHash,
		syncedSeq, memHash, todosHash, isResumed, attemptEpoch, attempt.TopicStateHash,
		sessionStartSeq, sessionStartedAt, turnCount, liveCtx, ctxWin, estTokens, obsTTL, lastBootstrapTokens); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}

	if topicKind == "bot_home" && prevCtx.SessionEpoch == attemptEpoch && (usageObs.ObservedTierTTLSeconds > 0 || (isResumed && usageObs.HasInitialSample)) {
		idleSec := -1
		if prevCtx.LastActivityAt != nil && !prevCtx.LastActivityAt.IsZero() {
			attemptStart := attempt.CreatedAt
			if attempt.StartedAt != nil && !attempt.StartedAt.IsZero() {
				attemptStart = *attempt.StartedAt
			}
			idleSec = int(attemptStart.Sub(*prevCtx.LastActivityAt).Seconds())
			if idleSec < 0 {
				idleSec = 0
			}
		}
		effectiveModel := strings.TrimSpace(attempt.Model)
		if effectiveModel == "" {
			effectiveModel = strings.TrimSpace(prevCtx.Model)
		}
		scopeKey := cacheScopeKey(run.AgentID, attempt.SlotID)
		profile, err := s.loadCacheTTLProfileTx(ctx, tx, workspaceID, scopeKey, attempt.Tool, effectiveModel)
		if err != nil {
			return err
		}
		probe := cacheProbeObservation{
			IsResumed:              isResumed,
			PrefixChanged:          prevCtx.PrefixHash != "" && attempt.PrefixHash != "" && prevCtx.PrefixHash != attempt.PrefixHash,
			IdleSeconds:            idleSec,
			PrevContextTokens:      prevCtx.ContextTokens,
			InitialInputTokens:     usageObs.InitialInputTokens,
			InitialCacheReadTokens: usageObs.InitialCacheReadTokens,
			HasInitialSample:       usageObs.HasInitialSample,
			ObservedTierTTLSeconds: usageObs.ObservedTierTTLSeconds,
		}
		updatedProfile := updateCacheTTLProfile(profile, probe, defaultProviderTTLSeconds(attempt.Tool, effectiveModel, ""))
		if updatedProfile != profile {
			if err := s.upsertCacheTTLProfileTx(ctx, tx, updatedProfile, now); err != nil {
				return err
			}
		}
	}
	return nil
}
