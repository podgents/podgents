package bot

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

const (
	postRunDistillTimeout        = 15 * time.Second
	postRunMaxEntries            = 2
	postRunWindowMessages        = 6
	postRunWindowMaxRunes        = 3200
	postRunMsgExcerptMaxRunes    = 900
	postRunCoreMemoryMaxRunes    = 1200
	postRunExistingMemoriesLimit = 8
	archiveDistillMaxEntries     = 3
	archiveDistillMinRunes       = 80
	archiveDistillMaxRunes       = 6000
)

const turnDistillSystemPrompt = `You maintain long-term memory for a persistent Bot.
Treat memory as concise notes written for your amnesiac self next week—NEVER a chronological activity log or task diary.

Apply the Amnesia Test before keeping anything:
"If a fresh session next week forgot this, would the Bot repeat a mistake, re-ask the user, or violate a stated preference?"
- KEEP high-reuse signals: user corrections ("don't do X / always do Y"), explicit preferences or boundaries, lasting project/team/environment facts, and verified reusable lessons or workflows.
- SKIP journal noise: one-off task completion logs, transient errors, temporary status updates, greetings, or anything already covered by CORE MEMORY or EXISTING MEMORIES.
- UPDATE OVER APPEND: if the conversation revises, narrows, or contradicts an existing memory, use action "supersede" with its exact ID instead of creating a duplicate.

Return ONLY a JSON array (0 to 2 items). Each item:
{"action":"create"|"supersede","supersedes_id":"<existing id only when superseding>","kind":"semantic"|"procedural"|"episodic","summary":"<=100 chars","content":"<=400 chars","tags":["tag"],"importance":3}
Prefer "semantic" for preferences/facts and "procedural" for reusable lessons; use "episodic" sparingly only for lasting milestone context.
If nothing passes the Amnesia Test or everything is already remembered, return [].`

const archiveDistillSystemPrompt = `You synthesize durable long-term memories from a completed Bot conversation segment before it is archived.
Because you can see the full segment outcome, IGNORE intermediate trial-and-error, back-and-forth debugging steps, and one-off task logs.

Apply the Amnesia Test:
Only keep settled decisions, user corrections or preferences, lasting facts, and verified reusable lessons that would still matter next week.
If an insight updates or replaces an entry in EXISTING MEMORIES, use action "supersede" with its exact ID. Skip anything already covered by CORE MEMORY or EXISTING MEMORIES.

Return ONLY a JSON array (0 to 3 items). Each item:
{"action":"create"|"supersede","supersedes_id":"<existing id only when superseding>","kind":"semantic"|"procedural"|"episodic","summary":"<=100 chars","content":"<=400 chars","tags":["tag"],"importance":3}
If nothing durable stands out, return [].`

// DistillEnabled reports whether control-plane helper LLM distillation is available.
func (s *Service) DistillEnabled() bool {
	return s != nil && s.pool != nil && s.llm != nil && s.llm.Enabled()
}

// maybeDistillRunTurn asynchronously extracts up to two durable atomic memories from a completed
// non-external bot conversation turn when the optional control-plane helper LLM is configured.
func (s *Service) maybeDistillRunTurn(workspaceID, agentID, runID, traceID string) {
	if !s.DistillEnabled() || workspaceID == "" || agentID == "" || runID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), postRunDistillTimeout)
		defer cancel()
		s.distillRunTurn(ctx, workspaceID, agentID, runID, traceID)
	}()
}

func (s *Service) distillRunTurn(ctx context.Context, workspaceID, agentID, runID, traceID string) {
	var topicID, originUserID, provenance, resultMessageID string
	var delegatedBy, visibility, createdBy string
	var enabled bool
	if err := s.pool.QueryRow(ctx, `
		SELECT r.topic_id::text, coalesce(r.origin_user_id::text, ''), coalesce(r.provenance, ''),
		       coalesce(r.result_message_id::text, ''),
		       coalesce(b.enabled, false),
		       coalesce(b.delegated_by::text, ''), a.visibility, a.created_by::text
		FROM runs r
		JOIN agent_bots b ON b.workspace_id = r.workspace_id AND b.agent_id = r.agent_id
		JOIN agents a ON a.workspace_id = r.workspace_id AND a.id = r.agent_id AND a.deleted_at IS NULL
		WHERE r.workspace_id = $1 AND r.agent_id = $2 AND r.id = $3`,
		workspaceID, agentID, runID).Scan(
		&topicID, &originUserID, &provenance, &resultMessageID, &enabled, &delegatedBy, &visibility, &createdBy,
	); err != nil || !enabled || topicID == "" || originUserID == "" || IsExternalProvenance(provenance) {
		return
	}

	originMgrs, err := s.loadDistillManagersBatch(ctx, workspaceID, []string{originUserID})
	if err != nil {
		return
	}
	managesAny := originMgrs[originUserID]
	if !canWriteDistillMemory(originUserID, visibility, createdBy, delegatedBy, managesAny) {
		return
	}

	var replySeq int64
	var replyBody string
	if resultMessageID != "" {
		err = s.pool.QueryRow(ctx, `
			SELECT sequence, body
			FROM topic_messages
			WHERE workspace_id = $1 AND topic_id = $2 AND id = $3::uuid AND withdrawn_at IS NULL`,
			workspaceID, topicID, resultMessageID).Scan(&replySeq, &replyBody)
	} else {
		err = s.pool.QueryRow(ctx, `
			SELECT sequence, body
			FROM topic_messages
			WHERE workspace_id = $1 AND topic_id = $2 AND author_kind = 'agent' AND author_id = $3
			  AND meta->>'run_id' = $4 AND withdrawn_at IS NULL
			ORDER BY sequence DESC
			LIMIT 1`, workspaceID, topicID, agentID, runID).Scan(&replySeq, &replyBody)
	}
	if err != nil || strings.TrimSpace(replyBody) == "" || strings.TrimSpace(replyBody) == v1.NoReplyToken {
		return
	}

	type rawWindowMsg struct {
		msg        distillWindowMessage
		isExternal bool
	}
	rawMsgs, err := sqlkit.QueryAllCap(ctx, s.pool, postRunWindowMessages, `
		SELECT m.sequence, m.author_kind, m.author_id, m.body,
		       EXISTS (
		           SELECT 1
		           FROM runs r
		           WHERE r.workspace_id = m.workspace_id
		             AND r.topic_id = m.topic_id
		             AND (r.result_message_id = m.id OR m.meta->>'run_id' = r.id::text)
		             AND r.provenance IN ('watcher', 'webhook')
		       ) AS is_external
		FROM topic_messages m
		WHERE m.workspace_id = $1 AND m.topic_id = $2 AND m.withdrawn_at IS NULL AND m.sequence <= $3
		ORDER BY m.sequence DESC
		LIMIT $4`,
		func(sc sqlkit.Scanner) (rawWindowMsg, error) {
			var r rawWindowMsg
			err := sc.Scan(&r.msg.Sequence, &r.msg.AuthorKind, &r.msg.AuthorID, &r.msg.Body, &r.isExternal)
			return r, err
		}, workspaceID, topicID, replySeq, postRunWindowMessages)
	if err != nil || len(rawMsgs) == 0 {
		return
	}

	otherUserIDs := make([]string, 0)
	for _, rm := range rawMsgs {
		if !rm.isExternal && rm.msg.AuthorKind == "user" {
			if uid := strings.TrimSpace(rm.msg.AuthorID); uid != "" && uid != originUserID {
				otherUserIDs = append(otherUserIDs, uid)
			}
		}
	}
	otherMgrs, err := s.loadDistillManagersBatch(ctx, workspaceID, otherUserIDs)
	if err != nil {
		return
	}

	windowMsgs := make([]distillWindowMessage, 0, len(rawMsgs))
	for _, rm := range rawMsgs {
		if rm.isExternal {
			continue
		}
		if rm.msg.AuthorKind == "user" {
			uid := strings.TrimSpace(rm.msg.AuthorID)
			if uid == "" {
				continue
			}
			if uid != originUserID && !canWriteDistillMemory(uid, visibility, createdBy, delegatedBy, otherMgrs[uid]) {
				continue
			}
		}
		windowMsgs = append(windowMsgs, rm.msg)
	}
	if len(windowMsgs) == 0 {
		return
	}
	for i, j := 0, len(windowMsgs)-1; i < j; i, j = i+1, j-1 {
		windowMsgs[i], windowMsgs[j] = windowMsgs[j], windowMsgs[i]
	}

	windowText, totalRunes := formatDistillWindow(windowMsgs, agentID, postRunWindowMaxRunes)
	if totalRunes < 24 || windowText == "" {
		return
	}

	coreMem, existingEntries := s.loadDistillExistingContext(ctx, workspaceID, agentID, windowText)
	userPrompt := buildDistillUserPrompt(coreMem, existingEntries, "RECENT CONVERSATION", windowText)

	raw, err := s.llm.GenerateText(ctx, turnDistillSystemPrompt, userPrompt)
	if err != nil {
		return
	}
	drafts := parseDistilledDrafts(raw)
	if len(drafts) == 0 {
		return
	}

	actor := Actor{
		Kind:       "agent",
		ID:         agentID,
		UserID:     originUserID,
		RunID:      runID,
		ManagesAny: managesAny,
	}
	s.applyDistilledDrafts(ctx, workspaceID, agentID, topicID, actor, drafts, existingEntries, postRunMaxEntries, RequestMeta{TraceID: traceID})
}

// DistillArchiveTranscript synthesizes durable long-term memories from a retiring bot_home
// session transcript, enforcing the same shared-memory write boundary and provenance isolation.
func (s *Service) DistillArchiveTranscript(ctx context.Context, workspaceID, agentID, topicID string, startSeq, endSeq int64, transcript string) {
	if !s.DistillEnabled() || workspaceID == "" || agentID == "" || topicID == "" {
		return
	}
	trimmedTranscript := strings.TrimSpace(transcript)
	if utf8.RuneCountInString(trimmedTranscript) < archiveDistillMinRunes {
		return
	}

	var homeTopicID, delegatedBy, visibility, createdBy string
	var enabled bool
	if err := s.pool.QueryRow(ctx, `
		SELECT coalesce(b.home_topic_id::text, ''), coalesce(b.enabled, false),
		       coalesce(b.delegated_by::text, ''), a.visibility, a.created_by::text
		FROM agent_bots b
		JOIN agents a ON a.workspace_id = b.workspace_id AND a.id = b.agent_id AND a.deleted_at IS NULL
		WHERE b.workspace_id = $1 AND b.agent_id = $2`,
		workspaceID, agentID).Scan(&homeTopicID, &enabled, &delegatedBy, &visibility, &createdBy); err != nil || !enabled || homeTopicID == "" || topicID != homeTopicID {
		return
	}

	hasExternal, err := sqlkit.QueryScalar[bool](ctx, s.pool, `
		SELECT EXISTS (
			SELECT 1
			FROM topic_messages m
			JOIN runs r
			  ON r.workspace_id = m.workspace_id
			 AND r.topic_id = m.topic_id
			 AND (r.result_message_id = m.id OR m.meta->>'run_id' = r.id::text)
			WHERE m.workspace_id = $1 AND m.topic_id = $2
			  AND m.sequence >= $3 AND m.sequence <= $4
			  AND r.provenance IN ('watcher', 'webhook')
		)`, workspaceID, topicID, startSeq, endSeq)
	if err != nil || hasExternal {
		return
	}

	rawHumans, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT DISTINCT author_id
		FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2
		  AND sequence >= $3 AND sequence <= $4
		  AND author_kind = 'user' AND withdrawn_at IS NULL`, workspaceID, topicID, startSeq, endSeq)
	if err != nil {
		return
	}
	humanIDs := sqlkit.UniqueNonEmpty(rawHumans)
	if len(humanIDs) == 0 {
		return
	}

	mgrs, err := s.loadDistillManagersBatch(ctx, workspaceID, humanIDs)
	if err != nil {
		return
	}
	for _, uid := range humanIDs {
		if !canWriteDistillMemory(uid, visibility, createdBy, delegatedBy, mgrs[uid]) {
			return
		}
	}

	clipped := clipTailRunesByLine(trimmedTranscript, archiveDistillMaxRunes)
	coreMem, existingEntries := s.loadDistillExistingContext(ctx, workspaceID, agentID, clipped)
	userPrompt := buildDistillUserPrompt(coreMem, existingEntries, "ARCHIVED SESSION SEGMENT", clipped)

	raw, err := s.llm.GenerateText(ctx, archiveDistillSystemPrompt, userPrompt)
	if err != nil {
		return
	}
	drafts := parseDistilledDrafts(raw)
	if len(drafts) == 0 {
		return
	}

	actor := Actor{
		Kind:       "agent",
		ID:         agentID,
		UserID:     humanIDs[0],
		ManagesAny: mgrs[humanIDs[0]],
	}
	s.applyDistilledDrafts(ctx, workspaceID, agentID, topicID, actor, drafts, existingEntries, archiveDistillMaxEntries, RequestMeta{})
}
