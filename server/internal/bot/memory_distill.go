package bot

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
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

type distillWindowMessage struct {
	Sequence   int64
	AuthorKind string
	AuthorID   string
	Body       string
}

// DistillEnabled reports whether control-plane helper LLM distillation is available.
func (s *Service) DistillEnabled() bool {
	return s != nil && s.pool != nil && s.llm != nil && s.llm.Enabled()
}

// maybeDistillRunTurn asynchronously extracts up to two durable atomic memories from a completed
// non-external bot conversation turn when the optional control-plane helper LLM is configured.
func (s *Service) maybeDistillRunTurn(workspaceID, agentID, runID, traceID string) {
	if !s.DistillEnabled() {
		return
	}
	if workspaceID == "" || agentID == "" || runID == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), postRunDistillTimeout)
		defer cancel()
		s.distillRunTurn(ctx, workspaceID, agentID, runID, traceID)
	}()
}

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

func (s *Service) distillRunTurn(ctx context.Context, workspaceID, agentID, runID, traceID string) {
	var topicID, originUserID, provenance, resultMessageID string
	var delegatedBy, visibility, createdBy string
	var enabled bool
	err := s.pool.QueryRow(ctx, `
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
	)
	if err != nil || !enabled || topicID == "" || originUserID == "" {
		return
	}
	if IsExternalProvenance(provenance) {
		return
	}

	managesAny, allowed := s.checkDistillWriteAccess(ctx, workspaceID, originUserID, visibility, createdBy, delegatedBy)
	if !allowed {
		return
	}

	// Locate the bot's reply produced by this run.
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

	// Load a compact multi-turn window ending at replySeq, excluding external-provenance messages
	// and messages from users who lack shared-memory write access so untrusted text cannot leak in.
	mRows, err := s.pool.Query(ctx, `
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
		LIMIT $4`, workspaceID, topicID, replySeq, postRunWindowMessages)
	if err != nil {
		return
	}
	userWriteAccess := map[string]bool{originUserID: true}
	windowMsgs := make([]distillWindowMessage, 0, postRunWindowMessages)
	for mRows.Next() {
		var m distillWindowMessage
		var isExternal bool
		if scanErr := mRows.Scan(&m.Sequence, &m.AuthorKind, &m.AuthorID, &m.Body, &isExternal); scanErr != nil {
			continue
		}
		if isExternal {
			continue
		}
		if m.AuthorKind == "user" {
			uid := strings.TrimSpace(m.AuthorID)
			if uid == "" {
				continue
			}
			canWrite, checked := userWriteAccess[uid]
			if !checked {
				_, canWrite = s.checkDistillWriteAccess(ctx, workspaceID, uid, visibility, createdBy, delegatedBy)
				userWriteAccess[uid] = canWrite
			}
			if !canWrite {
				continue
			}
		}
		windowMsgs = append(windowMsgs, m)
	}
	mRows.Close()
	if len(windowMsgs) == 0 {
		return
	}
	// Reverse to chronological order.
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
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(b.home_topic_id::text, ''), coalesce(b.enabled, false),
		       coalesce(b.delegated_by::text, ''), a.visibility, a.created_by::text
		FROM agent_bots b
		JOIN agents a ON a.workspace_id = b.workspace_id AND a.id = b.agent_id AND a.deleted_at IS NULL
		WHERE b.workspace_id = $1 AND b.agent_id = $2`,
		workspaceID, agentID).Scan(&homeTopicID, &enabled, &delegatedBy, &visibility, &createdBy)
	if err != nil || !enabled || homeTopicID == "" || topicID != homeTopicID {
		return
	}

	// Skip segments containing external-provenance runs so untrusted payloads cannot write shared memory.
	var hasExternal bool
	if err := s.pool.QueryRow(ctx, `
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
		)`, workspaceID, topicID, startSeq, endSeq).Scan(&hasExternal); err != nil || hasExternal {
		return
	}

	// Require at least one human participant and ensure every human in the segment has shared-memory
	// write access so an unauthorized member cannot influence shared memory via archive synthesis.
	uRows, err := s.pool.Query(ctx, `
		SELECT DISTINCT author_id
		FROM topic_messages
		WHERE workspace_id = $1 AND topic_id = $2
		  AND sequence >= $3 AND sequence <= $4
		  AND author_kind = 'user' AND withdrawn_at IS NULL`, workspaceID, topicID, startSeq, endSeq)
	if err != nil {
		return
	}
	humanIDs := make([]string, 0, 2)
	for uRows.Next() {
		var uid string
		if uRows.Scan(&uid) == nil && strings.TrimSpace(uid) != "" {
			humanIDs = append(humanIDs, strings.TrimSpace(uid))
		}
	}
	uRows.Close()
	if len(humanIDs) == 0 {
		return
	}

	var originUserID string
	var managesAny bool
	for _, uid := range humanIDs {
		mgr, allowed := s.checkDistillWriteAccess(ctx, workspaceID, uid, visibility, createdBy, delegatedBy)
		if !allowed {
			return
		}
		if originUserID == "" {
			originUserID = uid
			managesAny = mgr
		}
	}

	// Keep the tail of chronological transcripts so final settled decisions and corrections survive.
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
		UserID:     originUserID,
		ManagesAny: managesAny,
	}
	s.applyDistilledDrafts(ctx, workspaceID, agentID, topicID, actor, drafts, existingEntries, archiveDistillMaxEntries, RequestMeta{})
}

func (s *Service) checkDistillWriteAccess(ctx context.Context, workspaceID, originUserID, visibility, createdBy, delegatedBy string) (bool, bool) {
	var managesAny bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM workspace_members m
			LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
			WHERE m.workspace_id = $1 AND m.user_id = $2 AND m.removed_at IS NULL
			  AND (
			      m.role = 'superadmin'
			      OR (m.role_id IS NULL AND m.role = 'admin')
			      OR (m.role_id IS NOT NULL AND $3 = ANY(r.permission_points))
			  )
		)`, workspaceID, originUserID, string(v1.PermAgentManageAny)).Scan(&managesAny); err != nil {
		return false, false
	}
	if visibility == "public" && !managesAny && originUserID != createdBy && originUserID != delegatedBy {
		return false, false
	}
	if visibility == "private" && !managesAny && originUserID != createdBy {
		return false, false
	}
	return managesAny, true
}

func (s *Service) loadDistillExistingContext(ctx context.Context, workspaceID, agentID, cueText string) (string, []MemoryEntry) {
	var coreMem string
	if err := s.pool.QueryRow(ctx, `
		SELECT content
		FROM agent_bot_memories
		WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID).Scan(&coreMem); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		coreMem = ""
	}
	coreMem = clipRunes(strings.TrimSpace(coreMem), postRunCoreMemoryMaxRunes)

	seen := make(map[string]struct{}, postRunExistingMemoriesLimit)
	entries := make([]MemoryEntry, 0, postRunExistingMemoriesLimit)
	if recalled, err := s.recallMemoryCore(ctx, workspaceID, agentID, MemoryRecallInput{
		Query: clipRunes(strings.TrimSpace(cueText), 600),
		Limit: postRunExistingMemoriesLimit,
	}, false); err == nil {
		for _, item := range recalled.Items {
			if _, dup := seen[item.Entry.ID]; dup {
				continue
			}
			seen[item.Entry.ID] = struct{}{}
			entries = append(entries, item.Entry)
		}
	}

	if len(entries) < postRunExistingMemoriesLimit {
		now := s.now().UTC()
		if rows, err := s.pool.Query(ctx, `
			SELECT `+memoryEntryColumns+`
			FROM agent_bot_memory_entries
			WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active'
			ORDER BY updated_at DESC, id DESC
			LIMIT $3`, workspaceID, agentID, postRunExistingMemoriesLimit); err == nil {
			for rows.Next() {
				if len(entries) >= postRunExistingMemoriesLimit {
					break
				}
				e, scanErr := scanMemoryEntry(rows, now)
				if scanErr != nil {
					continue
				}
				if _, dup := seen[e.ID]; dup {
					continue
				}
				seen[e.ID] = struct{}{}
				entries = append(entries, e)
			}
			rows.Close()
		}
	}
	return coreMem, entries
}

func (s *Service) applyDistilledDrafts(ctx context.Context, workspaceID, agentID, topicID string, actor Actor, drafts []distilledMemoryDraft, shownExisting []MemoryEntry, maxEntries int, meta RequestMeta) {
	// Load existing active memories directly to prevent near-duplicates.
	eRows, err := s.pool.Query(ctx, `
		SELECT id::text, summary, content
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active'
		ORDER BY updated_at DESC
		LIMIT 200`, workspaceID, agentID)
	if err != nil {
		return
	}
	type existingItem struct {
		id     string
		tokens map[string]struct{}
	}
	existing := make([]existingItem, 0, 64)
	knownActiveIDs := make(map[string]bool, 64)
	for _, entry := range shownExisting {
		if entry.ID != "" {
			knownActiveIDs[entry.ID] = true
		}
	}
	for eRows.Next() {
		var id, sum, cnt string
		if scanErr := eRows.Scan(&id, &sum, &cnt); scanErr == nil {
			knownActiveIDs[id] = true
			existing = append(existing, existingItem{
				id:     id,
				tokens: tokenSet(TokenizeMemoryText(sum + " " + cnt)),
			})
		}
	}
	eRows.Close()

	consumedSupersede := make(map[string]bool)
	saved := 0
	for _, d := range drafts {
		if saved >= maxEntries {
			break
		}
		action := strings.ToLower(strings.TrimSpace(d.Action))
		if action == "skip" {
			continue
		}
		if action != "" && action != "create" && action != "supersede" {
			continue
		}
		summary := strings.TrimSpace(d.Summary)
		content := strings.TrimSpace(d.Content)
		if summary == "" || content == "" {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(d.Kind))
		if !validMemoryKind[kind] {
			kind = MemoryKindSemantic
		}

		supersedesID := strings.TrimSpace(d.SupersedesID)
		if action == "create" {
			supersedesID = ""
		} else if action == "supersede" {
			// Do not degrade an invalid or already-consumed supersede target into a duplicate create.
			if supersedesID == "" || consumedSupersede[supersedesID] || !knownActiveIDs[supersedesID] {
				continue
			}
		} else if supersedesID != "" {
			if consumedSupersede[supersedesID] {
				continue
			}
			if !knownActiveIDs[supersedesID] {
				supersedesID = ""
			}
		}

		candSet := tokenSet(TokenizeMemoryText(summary + " " + content))
		duplicate := false
		for _, prev := range existing {
			if prev.id != "" && prev.id == supersedesID {
				continue
			}
			if jaccardSimilarity(candSet, prev.tokens) >= 0.78 {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}

		created, err := s.CreateMemoryEntry(ctx, workspaceID, agentID, actor, MemoryEntryCreateInput{
			Kind:          kind,
			Summary:       clipRunes(summary, MaxMemorySummaryRunes),
			Content:       clipRunes(content, MaxMemoryContentRunes),
			Tags:          d.Tags,
			Importance:    d.Importance,
			SupersedesID:  supersedesID,
			SourceTopicID: topicID,
		}, meta)
		if err == nil {
			if supersedesID != "" {
				consumedSupersede[supersedesID] = true
				delete(knownActiveIDs, supersedesID)
			}
			knownActiveIDs[created.ID] = true
			existing = append(existing, existingItem{id: created.ID, tokens: candSet})
			saved++
		}
	}
}

// formatDistillWindow formats a chronological conversation window within maxRunes, prioritizing
// the newest messages so the triggering exchange always survives clipping.
func formatDistillWindow(messages []distillWindowMessage, selfAgentID string, maxRunes int) (string, int) {
	if len(messages) == 0 || maxRunes <= 0 {
		return "", 0
	}
	lines := make([]string, 0, len(messages))
	used := 0
	totalContentRunes := 0
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		body := strings.TrimSpace(m.Body)
		if body == "" || body == v1.NoReplyToken {
			continue
		}
		label := "Other"
		switch m.AuthorKind {
		case "user":
			label = "User"
		case "agent":
			if m.AuthorID == selfAgentID {
				label = "Bot"
			} else {
				label = "OtherAgent"
			}
		case "system":
			label = "System"
		}
		clipped := clipRunes(body, postRunMsgExcerptMaxRunes)
		line := label + ":\n" + clipped
		rlen := utf8.RuneCountInString(line)
		if len(lines) > 0 && used+rlen+2 > maxRunes {
			break
		}
		if len(lines) == 0 && rlen > maxRunes {
			line = clipRunes(line, maxRunes)
			rlen = utf8.RuneCountInString(line)
		}
		used += rlen + 2
		totalContentRunes += utf8.RuneCountInString(clipped)
		lines = append(lines, line)
	}
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return strings.Join(lines, "\n\n"), totalContentRunes
}

func formatExistingMemoriesForDistill(entries []MemoryEntry) string {
	if len(entries) == 0 {
		return ""
	}
	var b strings.Builder
	for _, e := range entries {
		fmt.Fprintf(&b, "- [%s] (%s) %s: %s\n",
			e.ID, e.Kind, clipRunes(strings.TrimSpace(e.Summary), 100), clipRunes(strings.TrimSpace(e.Content), 200))
	}
	return strings.TrimSpace(b.String())
}

func buildDistillUserPrompt(coreMemory string, existing []MemoryEntry, sectionTitle, conversation string) string {
	var b strings.Builder
	if trimmed := strings.TrimSpace(coreMemory); trimmed != "" {
		b.WriteString("CORE MEMORY (MEMORY.md):\n")
		b.WriteString(trimmed)
		b.WriteString("\n\n")
	}
	if formatted := formatExistingMemoriesForDistill(existing); formatted != "" {
		b.WriteString("EXISTING MEMORIES (reference IDs if superseding):\n")
		b.WriteString(formatted)
		b.WriteString("\n\n")
	}
	b.WriteString(sectionTitle)
	b.WriteString(":\n")
	b.WriteString(conversation)
	return b.String()
}

func clipRunes(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// clipTailRunesByLine retains the trailing portion of a chronological multi-line transcript
// within max runes, keeping whole lines in chronological order where possible.
func clipTailRunesByLine(s string, max int) string {
	if max <= 0 || utf8.RuneCountInString(s) <= max {
		return s
	}
	lines := strings.Split(s, "\n")
	kept := make([]string, 0, len(lines))
	used := 0
	for i := len(lines) - 1; i >= 0; i-- {
		line := lines[i]
		rlen := utf8.RuneCountInString(line)
		sep := 0
		if len(kept) > 0 {
			sep = 1
		}
		if len(kept) > 0 && used+rlen+sep > max {
			break
		}
		if len(kept) == 0 && rlen > max {
			runes := []rune(line)
			line = string(runes[len(runes)-max:])
			rlen = max
		}
		used += rlen + sep
		kept = append(kept, line)
	}
	for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
		kept[i], kept[j] = kept[j], kept[i]
	}
	return strings.Join(kept, "\n")
}
