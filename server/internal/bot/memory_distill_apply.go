package bot

import (
	"context"
	"strings"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

func (s *Service) loadDistillManagersBatch(ctx context.Context, workspaceID string, userIDs []string) (map[string]bool, error) {
	validIDs := make([]string, 0, len(userIDs))
	for _, uid := range sqlkit.UniqueNonEmpty(userIDs) {
		if _, err := uuid.Parse(uid); err == nil {
			validIDs = append(validIDs, uid)
		}
	}
	if len(validIDs) == 0 {
		return map[string]bool{}, nil
	}
	mgrIDs, err := sqlkit.QueryScalars[string](ctx, s.pool, `
		SELECT DISTINCT m.user_id::text
		FROM workspace_members m
		LEFT JOIN workspace_roles r ON r.id = m.role_id AND r.workspace_id = m.workspace_id
		WHERE m.workspace_id = $1 AND m.user_id = ANY($2::uuid[]) AND m.removed_at IS NULL
		  AND (
		      m.role = 'superadmin'
		      OR (m.role_id IS NULL AND m.role = 'admin')
		      OR (m.role_id IS NOT NULL AND $3 = ANY(r.permission_points))
		  )`, workspaceID, validIDs, string(v1.PermAgentManageAny))
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(mgrIDs))
	for _, id := range mgrIDs {
		out[id] = true
	}
	return out, nil
}

func canWriteDistillMemory(userID, visibility, createdBy, delegatedBy string, managesAny bool) bool {
	if visibility == "public" && !managesAny && userID != createdBy && userID != delegatedBy {
		return false
	}
	if visibility == "private" && !managesAny && userID != createdBy {
		return false
	}
	return true
}

func (s *Service) loadDistillExistingContext(ctx context.Context, workspaceID, agentID, cueText string) (string, []MemoryEntry) {
	coreMem, err := sqlkit.QueryScalar[string](ctx, s.pool, `
		SELECT content
		FROM agent_bot_memories
		WHERE workspace_id = $1 AND agent_id = $2`,
		workspaceID, agentID)
	if err != nil && !sqlkit.IsNotFound(err) {
		coreMem = ""
	}
	coreMem = clipRunes(strings.TrimSpace(coreMem), postRunCoreMemoryMaxRunes)

	seen := make(map[string]struct{}, postRunExistingMemoriesLimit)
	entries := make([]MemoryEntry, 0, postRunExistingMemoriesLimit)
	if recalled, err := s.recallMemoryCore(ctx, s.pool, workspaceID, agentID, MemoryRecallInput{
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
		if recent, err := sqlkit.QueryAllCap(ctx, s.pool, postRunExistingMemoriesLimit, `
			SELECT `+memoryEntryColumns+`
			FROM agent_bot_memory_entries
			WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active'
			ORDER BY updated_at DESC, id DESC
			LIMIT $3`,
			func(sc sqlkit.Scanner) (MemoryEntry, error) { return scanMemoryEntry(sc, now) },
			workspaceID, agentID, postRunExistingMemoriesLimit); err == nil {
			for _, e := range recent {
				if len(entries) >= postRunExistingMemoriesLimit {
					break
				}
				if _, dup := seen[e.ID]; dup {
					continue
				}
				seen[e.ID] = struct{}{}
				entries = append(entries, e)
			}
		}
	}
	return coreMem, entries
}

func (s *Service) applyDistilledDrafts(ctx context.Context, workspaceID, agentID, topicID string, actor Actor, drafts []distilledMemoryDraft, shownExisting []MemoryEntry, maxEntries int, meta RequestMeta) {
	type existingItem struct {
		id     string
		tokens map[string]struct{}
	}
	existing, err := sqlkit.QueryAllCap(ctx, s.pool, 64, `
		SELECT id::text, summary, content
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active'
		ORDER BY updated_at DESC
		LIMIT 200`,
		func(sc sqlkit.Scanner) (existingItem, error) {
			var id, sum, cnt string
			if err := sc.Scan(&id, &sum, &cnt); err != nil {
				return existingItem{}, err
			}
			return existingItem{id: id, tokens: tokenSet(TokenizeMemoryText(sum + " " + cnt))}, nil
		}, workspaceID, agentID)
	if err != nil {
		return
	}

	knownActiveIDs := make(map[string]bool, len(existing)+len(shownExisting))
	for _, entry := range shownExisting {
		if entry.ID != "" {
			knownActiveIDs[entry.ID] = true
		}
	}
	for _, item := range existing {
		knownActiveIDs[item.id] = true
	}

	consumedSupersede := make(map[string]bool)
	saved := 0
	for _, d := range drafts {
		if saved >= maxEntries {
			break
		}
		action := strings.ToLower(strings.TrimSpace(d.Action))
		if action == "skip" || (action != "" && action != "create" && action != "supersede") {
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
		switch {
		case action == "create":
			supersedesID = ""
		case action == "supersede":
			if supersedesID == "" || consumedSupersede[supersedesID] || !knownActiveIDs[supersedesID] {
				continue
			}
		case supersedesID != "":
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

func (s *Service) distillOldEpisodes(ctx context.Context, workspaceID, agentID string, actor Actor, meta RequestMeta) ([]string, int) {
	now := s.now().UTC()
	episodes, err := sqlkit.QueryAllCap(ctx, s.pool, 12, `
		SELECT `+memoryEntryColumns+`
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active' AND kind = 'episodic'
		  AND NOT pinned AND provenance = ''
		ORDER BY created_at ASC
		LIMIT 12`,
		func(sc sqlkit.Scanner) (MemoryEntry, error) { return scanMemoryEntry(sc, now) },
		workspaceID, agentID)
	if err != nil || len(episodes) < 4 {
		return nil, 0
	}

	var b strings.Builder
	for _, e := range episodes {
		b.WriteString("- [")
		b.WriteString(e.CreatedAt.Format("2006-01-02"))
		b.WriteString("] ")
		b.WriteString(e.Summary)
		b.WriteString(": ")
		b.WriteString(e.Content)
		b.WriteString("\n")
	}

	existingSets, _ := sqlkit.QueryAllCap(ctx, s.pool, 64, `
		SELECT summary, content
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active' AND kind IN ('semantic', 'procedural')
		ORDER BY updated_at DESC
		LIMIT 100`,
		func(sc sqlkit.Scanner) (map[string]struct{}, error) {
			var sum, cnt string
			if err := sc.Scan(&sum, &cnt); err != nil {
				return nil, err
			}
			return tokenSet(TokenizeMemoryText(sum + " " + cnt)), nil
		}, workspaceID, agentID)

	const sysPrompt = `You consolidate episodic bot memories into durable semantic facts or procedural lessons.
Keep only takeaways that would still prevent repeated mistakes or save re-asking next month; drop routine activity logs.
Return ONLY a JSON array (0 to 3 items). Each item must have:
{"kind":"semantic"|"procedural","summary":"concise title <=120 chars","content":"durable takeaway <=500 chars","tags":["tag"],"importance":3}
If nothing durable stands out, return [].`
	raw, err := s.llm.GenerateText(ctx, sysPrompt, b.String())
	if err != nil {
		return nil, 0
	}
	drafts := parseDistilledDrafts(raw)
	if len(drafts) == 0 {
		return nil, 0
	}

	createdIDs := make([]string, 0, len(drafts))
	for _, d := range drafts {
		if len(createdIDs) >= 3 {
			break
		}
		if d.Kind != MemoryKindSemantic && d.Kind != MemoryKindProcedural {
			d.Kind = MemoryKindSemantic
		}
		summary := strings.TrimSpace(d.Summary)
		content := strings.TrimSpace(d.Content)
		if summary == "" || content == "" {
			continue
		}
		candSet := tokenSet(TokenizeMemoryText(summary + " " + content))
		duplicate := false
		for _, prev := range existingSets {
			if jaccardSimilarity(candSet, prev) >= 0.78 {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		created, err := s.CreateMemoryEntry(ctx, workspaceID, agentID, actor, MemoryEntryCreateInput{
			Kind:       d.Kind,
			Summary:    clipRunes(summary, MaxMemorySummaryRunes),
			Content:    clipRunes(content, MaxMemoryContentRunes),
			Tags:       d.Tags,
			Importance: d.Importance,
		}, meta)
		if err == nil {
			existingSets = append(existingSets, candSet)
			createdIDs = append(createdIDs, created.ID)
		}
	}
	if len(createdIDs) == 0 {
		return nil, 0
	}

	epIDs := make([]string, 0, len(episodes))
	for _, e := range episodes {
		epIDs = append(epIDs, e.ID)
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE agent_bot_memory_entries
		SET status = 'archived', archived_at = $3, updated_at = $3, version = version + 1
		WHERE workspace_id = $1 AND agent_id = $2 AND id = ANY($4::uuid[]) AND status = 'active'`,
		workspaceID, agentID, now, epIDs)
	if err != nil {
		return createdIDs, 0
	}
	return createdIDs, int(tag.RowsAffected())
}
