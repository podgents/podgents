package bot

import (
	"context"
	"math"
	"sort"
	"strings"

	"github.com/podgents/podgents/server/internal/llm"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

type scoredMemoryCandidate struct {
	row        memoryEntryRow
	vec        []float32
	tokenSet   map[string]struct{}
	score      float64
	relevance  float64
	retention  float64
	salience   float64
	usedVector bool
}

// RecallMemory retrieves ranked long-term memories using hybrid lexical + optional embedding
// similarity, Ebbinghaus retention decay, importance salience, and MMR diversification.
func (s *Service) RecallMemory(ctx context.Context, workspaceID, agentID string, actor Actor, in MemoryRecallInput) (MemoryRecallResult, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false); err != nil {
		return MemoryRecallResult{}, err
	}
	reinforce := true
	if in.Reinforce != nil {
		reinforce = *in.Reinforce
	}
	return s.recallMemoryCore(ctx, s.pool, workspaceID, agentID, in, reinforce)
}

// RecallForPrompt retrieves top-K associative memories for automatic prompt injection.
func (s *Service) RecallForPrompt(ctx context.Context, q sqlkit.Querier, workspaceID, agentID, cue string, limit int) ([]MemoryRecallItem, error) {
	if limit <= 0 {
		limit = DefaultPromptRecallLimit
	}
	trimmedCue := strings.TrimSpace(cue)
	res, err := s.recallMemoryCore(ctx, q, workspaceID, agentID, MemoryRecallInput{
		Query: trimmedCue,
		Limit: limit,
	}, true)
	if err != nil {
		return nil, err
	}
	if trimmedCue == "" {
		return res.Items, nil
	}
	now := s.now().UTC()
	pinned, pErr := sqlkit.QueryAllCap(ctx, q, maxPromptPinnedMemories, `
		SELECT `+memoryEntryColumns+`
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active' AND pinned = true
		ORDER BY importance DESC, updated_at DESC, id DESC
		LIMIT $3`,
		func(sc sqlkit.Scanner) (MemoryEntry, error) { return scanMemoryEntry(sc, now) },
		workspaceID, agentID, maxPromptPinnedMemories)
	if pErr != nil || len(pinned) == 0 {
		return res.Items, nil
	}
	return mergePinnedPromptMemories(res.Items, pinned, limit, maxPromptPinnedMemories), nil
}

// mergePinnedPromptMemories ensures up to maxPinned pinned active memories appear in prompt
// context without duplicating already-recalled items or crowding out the strongest query matches.
func mergePinnedPromptMemories(recalled []MemoryRecallItem, pinned []MemoryEntry, limit, maxPinned int) []MemoryRecallItem {
	if limit <= 0 || len(pinned) == 0 || maxPinned <= 0 {
		return recalled
	}
	seen := make(map[string]struct{}, len(recalled))
	pinnedPresent := 0
	for _, item := range recalled {
		seen[item.Entry.ID] = struct{}{}
		if item.Entry.Pinned {
			pinnedPresent++
		}
	}
	if pinnedPresent >= maxPinned {
		return recalled
	}

	maxExtra := maxPinned - pinnedPresent
	if limit > 1 {
		half := max(1, limit/2)
		if maxExtra > half {
			maxExtra = half
		}
	} else if len(recalled) > 0 {
		return recalled
	}

	extras := make([]MemoryRecallItem, 0, maxExtra)
	for _, entry := range pinned {
		if len(extras) >= maxExtra {
			break
		}
		if _, dup := seen[entry.ID]; dup {
			continue
		}
		seen[entry.ID] = struct{}{}
		salience := clamp(float64(entry.Importance)/float64(MaxMemoryImportance), 0.2, 1.0)
		extras = append(extras, MemoryRecallItem{
			Entry:     entry,
			Score:     roundScore(0.55 + 0.45*salience),
			Relevance: 0,
			Retention: 1.0,
			Salience:  roundScore(salience),
		})
	}
	if len(extras) == 0 {
		return recalled
	}

	recalledPinned := make([]MemoryRecallItem, 0, pinnedPresent)
	recalledRegular := make([]MemoryRecallItem, 0, len(recalled))
	for _, item := range recalled {
		if item.Entry.Pinned {
			recalledPinned = append(recalledPinned, item)
		} else {
			recalledRegular = append(recalledRegular, item)
		}
	}
	out := make([]MemoryRecallItem, 0, min(limit, len(recalled)+len(extras)))
	for _, group := range [][]MemoryRecallItem{recalledPinned, extras, recalledRegular} {
		for _, item := range group {
			if len(out) >= limit {
				return out
			}
			out = append(out, item)
		}
	}
	return out
}

func (s *Service) recallMemoryCore(ctx context.Context, q sqlkit.Querier, workspaceID, agentID string, in MemoryRecallInput, reinforce bool) (MemoryRecallResult, error) {
	limit := sqlkit.ClampLimit(in.Limit, DefaultMemoryRecallLimit, MaxMemoryRecallLimit)
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind != "" && kind != "all" && !validMemoryKind[kind] {
		return MemoryRecallResult{}, invalid("kind", "invalid_kind")
	}
	filterTags, err := normalizeMemoryTags(in.Tags)
	if err != nil {
		return MemoryRecallResult{}, err
	}

	w := sqlkit.NewWhere().AndEq("workspace_id", workspaceID).AndEq("agent_id", agentID)
	if in.IncludeArchived {
		w.And("status IN ('active', 'archived')")
	} else {
		w.And("status = 'active'")
	}
	if kind != "" && kind != "all" {
		w.AndEq("kind", kind)
	}
	if len(filterTags) > 0 {
		w.And("tags && ?", filterTags)
	}
	limitArg := w.AddArg(maxMemoryCandidateScan)

	now := s.now().UTC()
	loaded, err := sqlkit.QueryAllCap(ctx, q, 64, `
		SELECT `+memoryEntryWithVecColumns+`
		FROM agent_bot_memory_entries
		`+w.Clause()+`
		ORDER BY pinned DESC, updated_at DESC
		LIMIT `+limitArg,
		func(sc sqlkit.Scanner) (memoryEntryRow, error) { return scanMemoryEntryWithVec(sc, now) },
		w.Args()...)
	if err != nil {
		return MemoryRecallResult{}, unavailable()
	}

	query := strings.TrimSpace(in.Query)
	var queryVec []float32
	var queryModel string
	if query != "" && s.llm != nil && s.llm.EmbeddingEnabled() {
		embedCtx, cancel := context.WithTimeout(ctx, memoryEmbedTimeout)
		vec, err := s.llm.Embed(embedCtx, query)
		cancel()
		if err == nil && len(vec) > 0 {
			queryVec = vec
			queryModel = s.llm.EmbeddingModel()
		}
	}

	scored, mode := scoreMemoryCandidates(query, queryVec, queryModel, loaded)
	selected := selectWithMMR(scored, limit, memoryMMRLambda)

	items := make([]MemoryRecallItem, 0, len(selected))
	reinforceIDs := make([]string, 0, len(selected))
	cooldownCutoff := now.Add(-memoryReinforceCooldown)
	for _, c := range selected {
		entry := c.row.entry
		if reinforce && (entry.LastRecalled == nil || entry.LastRecalled.Before(cooldownCutoff)) {
			reinforceIDs = append(reinforceIDs, entry.ID)
			entry.RecallCount++
			t := now
			entry.LastRecalled = &t
			entry.Retention = ComputeMemoryRetention(entry.Kind, entry.Importance, entry.RecallCount, entry.Pinned, now, now)
		}
		items = append(items, MemoryRecallItem{
			Entry:     entry,
			Score:     roundScore(c.score),
			Relevance: roundScore(c.relevance),
			Retention: roundScore(c.retention),
			Salience:  roundScore(c.salience),
		})
	}

	if reinforce && len(reinforceIDs) > 0 {
		if _, err := q.Exec(ctx, `
			UPDATE agent_bot_memory_entries
			SET recall_count = recall_count + 1, last_recalled_at = $3
			WHERE workspace_id = $1 AND agent_id = $2 AND id = ANY($4::uuid[])
			  AND (last_recalled_at IS NULL OR last_recalled_at < $5)`,
			workspaceID, agentID, now, reinforceIDs, cooldownCutoff); err != nil {
			s.logger.Warn("bot_memory_reinforce_failed", "workspace_id", workspaceID, "agent_id", agentID, "error", err)
		}
	}

	return MemoryRecallResult{
		Query:          query,
		Mode:           mode,
		CandidateCount: len(loaded),
		Items:          items,
	}, nil
}

func scoreMemoryCandidates(query string, queryVec []float32, queryModel string, loaded []memoryEntryRow) ([]scoredMemoryCandidate, string) {
	queryTokens := TokenizeMemoryText(query)
	hasQuery := query != ""
	usedHybrid := false

	out := make([]scoredMemoryCandidate, 0, len(loaded))
	for _, row := range loaded {
		e := row.entry
		retention := clamp(e.Retention, 0.05, 1.0)
		salience := clamp(float64(e.Importance)/float64(MaxMemoryImportance), 0.2, 1.0)

		var vec []float32
		var relevance, score float64
		var usedVector bool
		if hasQuery {
			lex := ScoreLexicalMatch(query, queryTokens, e.Summary, e.Content, e.Tags)
			if len(queryVec) > 0 && row.embeddingModel == queryModel && len(row.embedding) > 0 {
				vec = llm.DecodeEmbedding(row.embedding)
				if len(vec) == len(queryVec) {
					cos := clamp(llm.CosineSimilarity(queryVec, vec), 0.0, 1.0)
					relevance = 0.65*cos + 0.35*lex
					usedVector = true
					usedHybrid = true
				} else {
					relevance = lex
				}
			} else {
				relevance = lex
			}
			minRel := 0.08
			if usedVector {
				minRel = 0.26
			}
			if relevance < minRel {
				continue
			}
			score = relevance * (0.55 + 0.25*retention + 0.20*salience)
		} else {
			relevance = 1.0
			score = 0.55*retention + 0.45*salience
			if e.Pinned {
				score = math.Min(1.0, score+0.08)
			}
		}

		if e.Status == MemoryStatusArchived {
			score *= 0.80
		}
		if vec == nil && len(row.embedding) > 0 {
			vec = llm.DecodeEmbedding(row.embedding)
		}

		out = append(out, scoredMemoryCandidate{
			row:        row,
			vec:        vec,
			tokenSet:   tokenSet(TokenizeMemoryText(e.Summary + " " + e.Content)),
			score:      score,
			relevance:  relevance,
			retention:  retention,
			salience:   salience,
			usedVector: usedVector,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].row.entry.UpdatedAt.After(out[j].row.entry.UpdatedAt)
	})

	mode := "salience"
	if hasQuery {
		if usedHybrid {
			mode = "hybrid"
		} else {
			mode = "lexical"
		}
	}
	return out, mode
}

func selectWithMMR(candidates []scoredMemoryCandidate, limit int, lambda float64) []scoredMemoryCandidate {
	if len(candidates) == 0 || limit <= 0 {
		return nil
	}
	poolCap := max(24, limit*4)
	if len(candidates) > poolCap {
		candidates = candidates[:poolCap]
	}
	if len(candidates) <= 1 || limit == 1 {
		return candidates[:1]
	}

	maxScore := candidates[0].score
	if maxScore <= 0 {
		maxScore = 1.0
	}

	selected := make([]scoredMemoryCandidate, 0, limit)
	used := make([]bool, len(candidates))
	selected = append(selected, candidates[0])
	used[0] = true

	for len(selected) < limit && len(selected) < len(candidates) {
		bestIdx := -1
		bestVal := -math.MaxFloat64
		for i := range candidates {
			if used[i] {
				continue
			}
			maxSim := 0.0
			for _, sel := range selected {
				if sim := candidateSimilarity(candidates[i], sel); sim > maxSim {
					maxSim = sim
				}
			}
			mmr := lambda*(candidates[i].score/maxScore) - (1.0-lambda)*maxSim
			if mmr > bestVal {
				bestVal = mmr
				bestIdx = i
			}
		}
		if bestIdx < 0 {
			break
		}
		used[bestIdx] = true
		selected = append(selected, candidates[bestIdx])
	}
	return selected
}

func candidateSimilarity(a, b scoredMemoryCandidate) float64 {
	lexSim := jaccardSimilarity(a.tokenSet, b.tokenSet)
	if len(a.vec) > 0 && len(a.vec) == len(b.vec) && a.row.embeddingModel == b.row.embeddingModel {
		cosSim := clamp(llm.CosineSimilarity(a.vec, b.vec), 0.0, 1.0)
		return 0.55*cosSim + 0.45*lexSim
	}
	return lexSim
}
