package run

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/podgents/podgents/server/internal/agent"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	rotationReasonConfigDrift          = "config_drift"
	rotationReasonOverflowRecovery     = "overflow_recovery"
	rotationReasonStaleSessionRecovery = "stale_session_recovery"
)

// sessionPlan carries session continuity and automatic recovery state into prompt assembly.
type sessionPlan struct {
	TopicKind           string
	CanResume           bool
	ForceNewSession     bool
	RotationReason      string
	ResumeAfterSequence int64
	PrevPrefixHash      string
	PrevTopicStateHash  string
	PrevMemoryHash      string
	PrevTodosHash       string
}

func isSessionRecoveryReason(reason string) bool {
	switch strings.TrimSpace(reason) {
	case "context_overflow", "stale_session":
		return true
	default:
		return false
	}
}

func rotationReasonForFailure(reason string) string {
	switch strings.TrimSpace(reason) {
	case "context_overflow":
		return rotationReasonOverflowRecovery
	case "stale_session":
		return rotationReasonStaleSessionRecovery
	default:
		return ""
	}
}

func hashMemory(content string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(content)))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func hashTodos(items []botPromptTodo, totalOpen int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "total=%d\n", totalOpen)
	for _, it := range items {
		due := ""
		if it.DueAt != nil {
			due = it.DueAt.UTC().Format(time.RFC3339)
		}
		fu := ""
		if it.FollowUpAt != nil {
			fu = it.FollowUpAt.UTC().Format(time.RFC3339)
		}
		fmt.Fprintf(&b, "%s|%s|%s|%s|%s\n",
			strings.TrimSpace(it.ID),
			strings.TrimSpace(it.Title),
			strings.TrimSpace(it.Note),
			due, fu)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func detectSessionResetReason(row contextRow, currentConfigVersion int, currentModel string) string {
	if reason := strings.TrimSpace(row.PendingRotationReason); reason != "" {
		return reason
	}
	if strings.TrimSpace(row.SessionRef) == "" {
		return ""
	}
	if row.ConfigVersion > 0 && currentConfigVersion > 0 && row.ConfigVersion != currentConfigVersion {
		return rotationReasonConfigDrift
	}
	if stored := strings.TrimSpace(row.Model); stored != "" && strings.TrimSpace(currentModel) != "" &&
		!strings.EqualFold(stored, strings.TrimSpace(currentModel)) {
		return rotationReasonConfigDrift
	}
	return ""
}

// hashTopicState hashes topic metadata, group rules, repository roster, and participants so
// resumed turns only resend topic-level context when one of those fields actually changes.
func hashTopicState(topic topicPromptRow, participants []promptParticipant, reposBlock string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "title=%s\nvisibility=%s\nmode=%s\nbackground=%s\ngroup=%s\ngroup_prompt=%s\n",
		strings.TrimSpace(topic.Title),
		strings.TrimSpace(topic.Visibility),
		strings.TrimSpace(topic.Mode),
		strings.TrimSpace(topic.Background),
		strings.TrimSpace(topic.GroupName),
		strings.TrimSpace(topic.GroupPrompt),
	)
	for _, rule := range topic.GroupRoutingRules {
		fmt.Fprintf(&b, "rule=%s|%s|%s|%s|%s|%s\n",
			rule.ID, rule.When.Kind, rule.When.Value, rule.When.Condition,
			rule.Then.Action, strings.Join(rule.Then.AgentIDs, ","))
	}
	b.WriteString("repos=" + strings.TrimSpace(reposBlock) + "\n")
	if strings.TrimSpace(topic.ProjectContext) != "" {
		b.WriteString("project=" + strings.TrimSpace(topic.ProjectContext) + "\n")
	}
	for _, p := range participants {
		fmt.Fprintf(&b, "member=%s|%s|%t|%s|%s|%s\n",
			p.Kind, p.ID, p.IsBot, p.Role, p.Name, roleLine(p.Description))
	}
	sum := sha256.Sum256([]byte(b.String()))
	return "sha256:" + hex.EncodeToString(sum[:])
}

// prepareSessionPlanTx determines whether a run should resume its active runtime session with a
// cache-friendly delta prompt or rotate to a fresh session on config drift, failure recovery,
// or cache expiry (for bot_home conversations). When rotating a bot_home session with synced
// history, it writes an idempotent extractive archive entry inside tx and returns an optional
// background job to upgrade the summary via the helper LLM after commit.
func (s *Service) prepareSessionPlanTx(ctx context.Context, tx pgx.Tx, workspaceID string, run Run,
	execution agent.Execution, contextRow *contextRow, now time.Time) (*sessionPlan, *pendingArchiveJob, error) {
	topicKind, err := sqlkit.QueryScalar[string](ctx, tx, `
		SELECT kind FROM topics WHERE workspace_id = $1 AND id = $2`,
		workspaceID, run.TopicID)
	if err != nil {
		return nil, nil, unavailable()
	}

	reason := detectSessionResetReason(*contextRow, execution.ConfigVersion, execution.Model)
	if reason == "" && topicKind == "bot_home" {
		scopeKey := cacheScopeKey(run.AgentID, execution.SlotID)
		profile, err := s.loadCacheTTLProfileTx(ctx, tx, workspaceID, scopeKey, execution.Tool, execution.Model)
		if err != nil {
			return nil, nil, err
		}
		reason = evaluateBotCacheRotation(*contextRow, profile, execution, run.AttemptCount >= 1, now)
	}

	if reason != "" {
		var archiveJob *pendingArchiveJob
		if topicKind == "bot_home" && contextRow.LastSyncedSequence > 0 {
			job, err := s.archiveBotSessionTx(ctx, tx, workspaceID, run.TopicID, run.AgentID, execution.Tool, *contextRow, reason, now)
			if err != nil {
				return nil, nil, err
			}
			archiveJob = job
		}
		nextEpoch := contextRow.SessionEpoch
		if nextEpoch < 1 {
			nextEpoch = 1
		}
		if strings.TrimSpace(contextRow.SessionRef) != "" || (topicKind == "bot_home" && contextRow.LastSyncedSequence > 0) {
			nextEpoch++
		}
		nextStartSeq := contextRow.SessionStartSequence
		if topicKind == "bot_home" && contextRow.LastSyncedSequence > 0 {
			nextStartSeq = contextRow.LastSyncedSequence + 1
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO run_contexts (
				workspace_id, topic_id, agent_id, tool, session_ref, dir_ref,
				session_epoch, config_version, model, prefix_hash, topic_state_hash,
				last_synced_sequence, session_start_sequence, session_started_at, last_activity_at,
				turn_count, context_tokens, context_window, estimated_tokens,
				observed_cache_ttl_seconds, last_bootstrap_tokens,
				memory_hash, todos_hash, pending_rotation_reason, updated_at)
			VALUES ($1, $2, $3, $4, '', $5, $6, $7, $8, '', '', 0, $10, NULL, NULL, 0, 0, 0, 0, 0, 0, '', '', '', $9)
			ON CONFLICT (workspace_id, topic_id, agent_id, tool) DO UPDATE
			SET session_ref = '',
			    session_epoch = $6,
			    config_version = $7,
			    model = $8,
			    prefix_hash = '',
			    topic_state_hash = '',
			    last_synced_sequence = 0,
			    session_start_sequence = $10,
			    session_started_at = NULL,
			    last_activity_at = NULL,
			    turn_count = 0,
			    context_tokens = 0,
			    context_window = 0,
			    estimated_tokens = 0,
			    observed_cache_ttl_seconds = 0,
			    last_bootstrap_tokens = 0,
			    memory_hash = '',
			    todos_hash = '',
			    pending_rotation_reason = '',
			    updated_at = $9`,
			workspaceID, run.TopicID, run.AgentID, execution.Tool, contextRow.DirRef,
			nextEpoch, execution.ConfigVersion, execution.Model, now.UTC(), nextStartSeq); err != nil {
			return nil, nil, unavailable()
		}
		contextRow.SessionRef = ""
		contextRow.SessionEpoch = nextEpoch
		contextRow.PrefixHash = ""
		contextRow.TopicStateHash = ""
		contextRow.LastSyncedSequence = 0
		contextRow.SessionStartSequence = nextStartSeq
		contextRow.SessionStartedAt = nil
		contextRow.LastActivityAt = nil
		contextRow.TurnCount = 0
		contextRow.ContextTokens = 0
		contextRow.ContextWindow = 0
		contextRow.EstimatedTokens = 0
		contextRow.ObservedCacheTTLSeconds = 0
		contextRow.LastBootstrapTokens = 0
		contextRow.PendingRotationReason = ""

		return &sessionPlan{
			TopicKind:       topicKind,
			CanResume:       false,
			ForceNewSession: true,
			RotationReason:  reason,
		}, archiveJob, nil
	}

	// Only build a delta resume prompt after at least one completed turn recorded its prefix hash;
	// an interrupted first attempt keeps SessionRef for recovery without dropping bootstrap context.
	canResume := strings.TrimSpace(contextRow.SessionRef) != "" && strings.TrimSpace(contextRow.PrefixHash) != ""
	return &sessionPlan{
		TopicKind:           topicKind,
		CanResume:           canResume,
		ResumeAfterSequence: contextRow.LastSyncedSequence,
		PrevPrefixHash:      contextRow.PrefixHash,
		PrevTopicStateHash:  contextRow.TopicStateHash,
		PrevMemoryHash:      contextRow.MemoryHash,
		PrevTodosHash:       contextRow.TodosHash,
	}, nil, nil
}

func (s *Service) computeCurrentBotDigestsTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID string) (string, string, error) {
	memContent, err := sqlkit.QueryScalar[string](ctx, tx, `
		SELECT content FROM agent_bot_memories
		WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID)
	if err != nil && !sqlkit.IsNotFound(err) {
		return "", "", unavailable()
	}
	memHash := hashMemory(memContent)

	totalOpen := 0
	items, err := sqlkit.QueryAll(ctx, tx, `
		SELECT id::text, title, note, due_at, follow_up_at, COUNT(*) OVER()::int
		FROM agent_bot_todos
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'open'
		ORDER BY coalesce(due_at, follow_up_at) ASC NULLS LAST, created_at ASC
		LIMIT $3`,
		func(sc sqlkit.Scanner) (botPromptTodo, error) {
			var td botPromptTodo
			err := sc.Scan(&td.ID, &td.Title, &td.Note, &td.DueAt, &td.FollowUpAt, &totalOpen)
			return td, err
		}, workspaceID, agentID, maxPromptBotTodos)
	if err != nil {
		return "", "", unavailable()
	}
	return memHash, hashTodos(items, totalOpen), nil
}
