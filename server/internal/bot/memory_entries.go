package bot

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/audit"
	"github.com/podgents/podgents/server/internal/llm"
)

const (
	episodicBaseHalfLifeDays      = 14.0
	semanticBaseHalfLifeDays      = 60.0
	proceduralBaseHalfLifeDays    = 90.0
	memoryReinforceCooldown       = 5 * time.Minute
	memoryDecayArchiveCutoff      = 0.15
	memoryDuplicateThreshold      = 0.90
	memoryMMRLambda               = 0.65
	memoryMaintenanceInterval     = time.Hour
	maxMemoryCandidateScan        = 2000
	memoryEmbedTimeout            = 4 * time.Second
	maxPromptPinnedMemories       = 2
	autoDistillEpisodicMinCount   = 8
	autoDistillEpisodicBurstCount = 12
	autoDistillEpisodicMinAge     = 7 * 24 * time.Hour
	autoDistillNoopCooldown       = 24 * time.Hour
	autoMaintMaxDedupBots         = 20
	autoMaintMaxDistillBots       = 2
	autoMaintCandidateScan        = 16
)

const memoryEntryColumns = `
	id::text, workspace_id::text, agent_id::text, kind, summary, content, tags,
	importance, pinned, status, coalesce(superseded_by::text, ''),
	recall_count, last_recalled_at, source_kind, source_id,
	coalesce(source_topic_id::text, ''), coalesce(source_run_id::text, ''),
	provenance, embedding_model <> '', version, created_at, updated_at, archived_at`

const memoryEntryWithVecColumns = `
	id::text, workspace_id::text, agent_id::text, kind, summary, content, tags,
	importance, pinned, status, coalesce(superseded_by::text, ''),
	recall_count, last_recalled_at, source_kind, source_id,
	coalesce(source_topic_id::text, ''), coalesce(source_run_id::text, ''),
	provenance, embedding, embedding_model, version, created_at, updated_at, archived_at`

type memoryEntryRow struct {
	entry          MemoryEntry
	embedding      []byte
	embeddingModel string
}

func scanMemoryEntry(row pgx.Row, now time.Time) (MemoryEntry, error) {
	var e MemoryEntry
	err := row.Scan(
		&e.ID, &e.WorkspaceID, &e.AgentID, &e.Kind, &e.Summary, &e.Content, &e.Tags,
		&e.Importance, &e.Pinned, &e.Status, &e.SupersededBy,
		&e.RecallCount, &e.LastRecalled, &e.SourceKind, &e.SourceID,
		&e.SourceTopicID, &e.SourceRunID,
		&e.Provenance, &e.HasEmbedding, &e.Version, &e.CreatedAt, &e.UpdatedAt, &e.ArchivedAt,
	)
	if err != nil {
		return MemoryEntry{}, err
	}
	return finalizeMemoryEntry(e, now), nil
}

func scanMemoryEntryWithVec(row pgx.Row, now time.Time) (memoryEntryRow, error) {
	var out memoryEntryRow
	err := row.Scan(
		&out.entry.ID, &out.entry.WorkspaceID, &out.entry.AgentID, &out.entry.Kind, &out.entry.Summary, &out.entry.Content, &out.entry.Tags,
		&out.entry.Importance, &out.entry.Pinned, &out.entry.Status, &out.entry.SupersededBy,
		&out.entry.RecallCount, &out.entry.LastRecalled, &out.entry.SourceKind, &out.entry.SourceID,
		&out.entry.SourceTopicID, &out.entry.SourceRunID,
		&out.entry.Provenance, &out.embedding, &out.embeddingModel, &out.entry.Version, &out.entry.CreatedAt, &out.entry.UpdatedAt, &out.entry.ArchivedAt,
	)
	if err != nil {
		return memoryEntryRow{}, err
	}
	out.entry.HasEmbedding = len(out.embedding) > 0 && out.embeddingModel != ""
	out.entry = finalizeMemoryEntry(out.entry, now)
	return out, nil
}

func finalizeMemoryEntry(e MemoryEntry, now time.Time) MemoryEntry {
	if e.Tags == nil {
		e.Tags = []string{}
	}
	e.CreatedAt = e.CreatedAt.UTC()
	e.UpdatedAt = e.UpdatedAt.UTC()
	e.LastRecalled = utcPtr(e.LastRecalled)
	e.ArchivedAt = utcPtr(e.ArchivedAt)
	e.Retention = ComputeMemoryRetention(e.Kind, e.Importance, e.RecallCount, e.Pinned, memoryAnchorTime(e), now)
	return e
}

func memoryAnchorTime(e MemoryEntry) time.Time {
	anchor := e.CreatedAt
	if e.UpdatedAt.After(anchor) {
		anchor = e.UpdatedAt
	}
	if e.LastRecalled != nil && e.LastRecalled.After(anchor) {
		anchor = *e.LastRecalled
	}
	return anchor
}

// ComputeMemoryRetention calculates an Ebbinghaus retention score in [0, 1] modulated by
// cognitive kind half-life, importance durability, and spacing-effect recall count.
func ComputeMemoryRetention(kind string, importance int, recallCount int, pinned bool, anchorTime, now time.Time) float64 {
	if pinned {
		return 1.0
	}
	if importance < MinMemoryImportance {
		importance = MinMemoryImportance
	}
	if importance > MaxMemoryImportance {
		importance = MaxMemoryImportance
	}
	if recallCount < 0 {
		recallCount = 0
	}
	ageDays := now.UTC().Sub(anchorTime.UTC()).Hours() / 24.0
	if ageDays <= 0 {
		return 1.0
	}
	baseHalfLife := semanticBaseHalfLifeDays
	switch kind {
	case MemoryKindEpisodic:
		baseHalfLife = episodicBaseHalfLifeDays
	case MemoryKindProcedural:
		baseHalfLife = proceduralBaseHalfLifeDays
	}
	spacingFactor := 1.0 + 0.35*math.Log(1.0+float64(recallCount))
	importanceFactor := 0.70 + 0.15*float64(importance)
	effectiveHalfLife := baseHalfLife * spacingFactor * importanceFactor
	if effectiveHalfLife <= 0 {
		return 0.05
	}
	ret := math.Exp(-math.Ln2 * ageDays / effectiveHalfLife)
	return roundScore(clamp(ret, 0.0, 1.0))
}

func roundScore(v float64) float64 {
	return math.Round(v*10000) / 10000
}

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func isCJKRune(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// TokenizeMemoryText extracts normalized alphanumeric tokens and CJK unigrams/bigrams so
// lexical matching and MMR deduplication work consistently for both Chinese and English text.
func TokenizeMemoryText(text string) []string {
	lower := strings.ToLower(strings.TrimSpace(text))
	if lower == "" {
		return nil
	}
	seen := make(map[string]struct{}, 32)
	tokens := make([]string, 0, 32)
	add := func(tok string) {
		if tok == "" {
			return
		}
		if _, ok := seen[tok]; ok {
			return
		}
		seen[tok] = struct{}{}
		tokens = append(tokens, tok)
	}

	var wordBuf []rune
	var cjkBuf []rune
	flushWord := func() {
		if len(wordBuf) == 0 {
			return
		}
		if len(wordBuf) >= 2 || unicode.IsDigit(wordBuf[0]) {
			add(string(wordBuf))
		}
		wordBuf = wordBuf[:0]
	}
	flushCJK := func() {
		if len(cjkBuf) == 0 {
			return
		}
		for i := 0; i < len(cjkBuf); i++ {
			if i+1 < len(cjkBuf) {
				add(string(cjkBuf[i : i+2]))
			}
			add(string(cjkBuf[i : i+1]))
		}
		cjkBuf = cjkBuf[:0]
	}

	for _, r := range lower {
		switch {
		case isCJKRune(r):
			flushWord()
			cjkBuf = append(cjkBuf, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-':
			flushCJK()
			wordBuf = append(wordBuf, r)
		default:
			flushWord()
			flushCJK()
		}
	}
	flushWord()
	flushCJK()
	if len(tokens) == 0 && utf8.RuneCountInString(lower) == 1 {
		add(lower)
	}
	return tokens
}

func tokenWeight(tok string) float64 {
	runes := []rune(tok)
	if len(runes) == 1 && isCJKRune(runes[0]) {
		return 0.55
	}
	if len(runes) == 2 && isCJKRune(runes[0]) && isCJKRune(runes[1]) {
		return 1.35
	}
	return 1.0
}

// tokenCoverage measures lexical overlap between query and document token sets.
// Combining query-side coverage with a guarded document-side coverage prevents long prompt cues
// from diluting matches against concise memories while rejecting accidental single-token noise.
func tokenCoverage(queryTokens []string, docTokens map[string]struct{}) float64 {
	if len(queryTokens) == 0 || len(docTokens) == 0 {
		return 0
	}
	var matched, totalQuery float64
	for _, tok := range queryTokens {
		w := tokenWeight(tok)
		totalQuery += w
		if _, ok := docTokens[tok]; ok {
			matched += w
		}
	}
	if totalQuery == 0 || matched == 0 {
		return 0
	}
	qCov := matched / totalQuery
	if matched < 1.8 {
		return qCov
	}
	var totalDoc float64
	for tok := range docTokens {
		totalDoc += tokenWeight(tok)
	}
	if totalDoc == 0 {
		return qCov
	}
	// Dampen doc-side coverage gently until multiple query terms match so long queries still rank
	// multi-term hits ahead of shallow partial matches.
	strength := math.Min(1.0, matched/3.0)
	dCov := (matched / totalDoc) * strength
	if dCov > qCov {
		return dCov
	}
	return qCov
}

func tokenSet(tokens []string) map[string]struct{} {
	if len(tokens) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(tokens))
	for _, t := range tokens {
		set[t] = struct{}{}
	}
	return set
}

func jaccardSimilarity(a, b map[string]struct{}) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	inter := 0
	if len(a) > len(b) {
		a, b = b, a
	}
	for k := range a {
		if _, ok := b[k]; ok {
			inter++
		}
	}
	union := len(a) + len(b) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// ScoreLexicalMatch computes a normalized lexical relevance score in [0, 1] across summary,
// content, and tags, rewarding exact phrase hits and bilingual token/bigram overlap.
func ScoreLexicalMatch(query string, queryTokens []string, summary, content string, tags []string) float64 {
	qNorm := strings.ToLower(strings.TrimSpace(query))
	if qNorm == "" {
		return 0
	}
	summaryLower := strings.ToLower(summary)
	contentLower := strings.ToLower(content)
	tagJoined := strings.ToLower(strings.Join(tags, " "))

	sumCov := tokenCoverage(queryTokens, tokenSet(TokenizeMemoryText(summaryLower)))
	cntCov := tokenCoverage(queryTokens, tokenSet(TokenizeMemoryText(contentLower)))
	tagCov := tokenCoverage(queryTokens, tokenSet(TokenizeMemoryText(tagJoined)))

	base := 0.50*sumCov + 0.35*cntCov + 0.15*tagCov
	// Reward exact query or tag matches so short precise queries rank cleanly at the top.
	phraseBonus := 0.0
	if strings.Contains(summaryLower, qNorm) {
		phraseBonus = 0.28
	} else if strings.Contains(contentLower, qNorm) {
		phraseBonus = 0.18
	}
	for _, tag := range tags {
		tLower := strings.ToLower(tag)
		if tLower == qNorm || (len(tLower) >= 2 && strings.Contains(qNorm, tLower)) {
			phraseBonus += 0.15
			break
		}
	}
	// If summary already carries a strong signal, let the maximum field lift the score so
	// short summaries are not penalized by unrelated details in the body.
	peak := math.Max(sumCov*0.92, math.Max(cntCov*0.80, tagCov*0.75))
	score := math.Max(base, peak*0.70+base*0.30) + phraseBonus
	return clamp(score, 0.0, 1.0)
}

func normalizeMemoryTags(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return []string{}, nil
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		tag := strings.ToLower(strings.TrimSpace(item))
		if tag == "" {
			continue
		}
		if strings.ContainsRune(tag, 0) {
			return nil, invalid("tags", "null_byte")
		}
		if utf8.RuneCountInString(tag) > MaxMemoryTagRunes {
			return nil, invalid("tags", "too_long")
		}
		if _, dup := seen[tag]; dup {
			continue
		}
		seen[tag] = struct{}{}
		out = append(out, tag)
		if len(out) > MaxMemoryTags {
			return nil, invalid("tags", "too_many")
		}
	}
	return out, nil
}

func memoryEmbeddingText(kind, summary, content string, tags []string) string {
	var b strings.Builder
	b.WriteString(kind)
	b.WriteString(": ")
	b.WriteString(summary)
	if content != "" {
		b.WriteString("\n")
		b.WriteString(content)
	}
	if len(tags) > 0 {
		b.WriteString("\ntags: ")
		b.WriteString(strings.Join(tags, ", "))
	}
	return b.String()
}

func (s *Service) computeEmbeddingBestEffort(ctx context.Context, text string) ([]byte, string) {
	if s.llm == nil || !s.llm.EmbeddingEnabled() {
		return nil, ""
	}
	embedCtx, cancel := context.WithTimeout(ctx, memoryEmbedTimeout)
	defer cancel()
	vec, err := s.llm.Embed(embedCtx, text)
	if err != nil {
		s.logger.Debug("bot_memory_embed_skipped", "error", err)
		return nil, ""
	}
	return llm.EncodeEmbedding(vec), s.llm.EmbeddingModel()
}

func (s *Service) requireMemoryWriteAccessTx(ctx context.Context, tx pgx.Tx, workspaceID, agentID string, actor Actor) error {
	var visibility, createdBy string
	if err := tx.QueryRow(ctx, `
		SELECT visibility, created_by::text
		FROM agents
		WHERE workspace_id = $1 AND id = $2 AND deleted_at IS NULL
		FOR SHARE`,
		workspaceID, agentID).Scan(&visibility, &createdBy); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound("agent")
		}
		return unavailable()
	}
	if visibility == "public" && !actor.ManagesAny && actor.UserID != createdBy {
		var delegatedBy string
		err := tx.QueryRow(ctx, `
			SELECT delegated_by::text FROM agent_bots WHERE workspace_id = $1 AND agent_id = $2`,
			workspaceID, agentID).Scan(&delegatedBy)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return unavailable()
		}
		if delegatedBy == "" || actor.UserID != delegatedBy {
			return forbidden("bot_memory_manager_only")
		}
	}
	return nil
}

// ListMemoryEntries returns structured long-term memory entries for a bot ordered by pinned status and recency.
func (s *Service) ListMemoryEntries(ctx context.Context, workspaceID, agentID string, actor Actor, filter MemoryEntryFilter) ([]MemoryEntry, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, false); err != nil {
		return nil, err
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 200 {
		limit = 200
	}

	args := []any{workspaceID, agentID}
	conds := []string{"workspace_id = $1", "agent_id = $2"}

	if kind := strings.TrimSpace(filter.Kind); kind != "" && kind != "all" {
		if !validMemoryKind[kind] {
			return nil, invalid("kind", "invalid_kind")
		}
		args = append(args, kind)
		conds = append(conds, "kind = $"+strconv.Itoa(len(args)))
	}
	status := strings.TrimSpace(filter.Status)
	if status == "" {
		status = MemoryStatusActive
	}
	if status != "all" {
		if !validMemoryStatus[status] {
			return nil, invalid("status", "invalid_status")
		}
		args = append(args, status)
		conds = append(conds, "status = $"+strconv.Itoa(len(args)))
	}
	if tag := strings.ToLower(strings.TrimSpace(filter.Tag)); tag != "" {
		args = append(args, tag)
		conds = append(conds, "$"+strconv.Itoa(len(args))+" = ANY(tags)")
	}
	if filter.Pinned != nil {
		args = append(args, *filter.Pinned)
		conds = append(conds, "pinned = $"+strconv.Itoa(len(args)))
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		like := "%" + escapeMemoryLike(q) + "%"
		args = append(args, like, strings.ToLower(q))
		pLike := "$" + strconv.Itoa(len(args)-1)
		pTag := "$" + strconv.Itoa(len(args))
		conds = append(conds, "(summary ILIKE "+pLike+" ESCAPE '\\' OR content ILIKE "+pLike+" ESCAPE '\\' OR "+pTag+" = ANY(tags))")
	}

	args = append(args, limit)
	rows, err := s.pool.Query(ctx, `
		SELECT `+memoryEntryColumns+`
		FROM agent_bot_memory_entries
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY pinned DESC, importance DESC, updated_at DESC, id DESC
		LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return nil, unavailable()
	}
	defer rows.Close()

	now := s.now().UTC()
	out := make([]MemoryEntry, 0)
	for rows.Next() {
		entry, err := scanMemoryEntry(rows, now)
		if err != nil {
			return nil, v1.NewAPIError(v1.ErrInternal, nil)
		}
		out = append(out, entry)
	}
	if rows.Err() != nil {
		return nil, v1.NewAPIError(v1.ErrInternal, nil)
	}
	return out, nil
}

func escapeMemoryLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// CreateMemoryEntry stores a new atomic long-term memory entry and optionally supersedes an older active entry.
func (s *Service) CreateMemoryEntry(ctx context.Context, workspaceID, agentID string, actor Actor, in MemoryEntryCreateInput, meta RequestMeta) (MemoryEntry, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return MemoryEntry{}, err
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind == "" {
		kind = MemoryKindSemantic
	}
	if !validMemoryKind[kind] {
		return MemoryEntry{}, invalid("kind", "invalid_kind")
	}
	summary := strings.TrimSpace(in.Summary)
	if summary == "" {
		return MemoryEntry{}, invalid("summary", "required")
	}
	if strings.ContainsRune(summary, 0) {
		return MemoryEntry{}, invalid("summary", "null_byte")
	}
	if utf8.RuneCountInString(summary) > MaxMemorySummaryRunes {
		return MemoryEntry{}, invalid("summary", "too_long")
	}
	content := strings.TrimSpace(in.Content)
	if content == "" {
		return MemoryEntry{}, invalid("content", "required")
	}
	if strings.ContainsRune(content, 0) {
		return MemoryEntry{}, invalid("content", "null_byte")
	}
	if utf8.RuneCountInString(content) > MaxMemoryContentRunes {
		return MemoryEntry{}, invalid("content", "too_long")
	}
	tags, err := normalizeMemoryTags(in.Tags)
	if err != nil {
		return MemoryEntry{}, err
	}
	importance := in.Importance
	if importance == 0 {
		importance = DefaultMemoryImportance
	}
	if importance < MinMemoryImportance || importance > MaxMemoryImportance {
		return MemoryEntry{}, invalid("importance", "out_of_range")
	}
	if actor.IsExternalProvenance() {
		if in.Pinned {
			return MemoryEntry{}, forbidden("external_provenance_cannot_pin")
		}
		if importance > DefaultMemoryImportance {
			importance = DefaultMemoryImportance
		}
	}
	supersedesID := strings.TrimSpace(in.SupersedesID)
	if supersedesID != "" {
		if _, err := uuid.Parse(supersedesID); err != nil {
			return MemoryEntry{}, invalid("supersedes_id", "invalid_uuid")
		}
	}
	sourceTopicID := strings.TrimSpace(in.SourceTopicID)
	if sourceTopicID != "" {
		if _, err := uuid.Parse(sourceTopicID); err != nil {
			return MemoryEntry{}, invalid("source_topic_id", "invalid_uuid")
		}
	}
	sourceRunID := ""
	if actor.RunID != "" {
		if _, err := uuid.Parse(actor.RunID); err == nil {
			sourceRunID = actor.RunID
		}
	}
	provenance := ""
	if actor.IsExternalProvenance() {
		provenance = actor.Provenance
	}

	embedBytes, embedModel := s.computeEmbeddingBestEffort(ctx, memoryEmbeddingText(kind, summary, content, tags))

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MemoryEntry{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := s.requireMemoryWriteAccessTx(ctx, tx, workspaceID, agentID, actor); err != nil {
		return MemoryEntry{}, err
	}

	var activeCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(*)
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active'`,
		workspaceID, agentID).Scan(&activeCount); err != nil {
		return MemoryEntry{}, unavailable()
	}
	if activeCount >= MaxMemoryEntriesPerBot && supersedesID == "" {
		return MemoryEntry{}, conflict("memory_entry_limit_reached", map[string]any{"limit": MaxMemoryEntriesPerBot})
	}

	if supersedesID != "" {
		var oldStatus, oldProvenance string
		err := tx.QueryRow(ctx, `
			SELECT status, provenance
			FROM agent_bot_memory_entries
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
			FOR UPDATE`,
			workspaceID, agentID, supersedesID).Scan(&oldStatus, &oldProvenance)
		if errors.Is(err, pgx.ErrNoRows) {
			return MemoryEntry{}, notFound("memory_entry")
		}
		if err != nil {
			return MemoryEntry{}, unavailable()
		}
		if actor.IsExternalProvenance() && !IsExternalProvenance(oldProvenance) {
			return MemoryEntry{}, forbidden("external_provenance_cannot_supersede")
		}
		if oldStatus != MemoryStatusActive {
			return MemoryEntry{}, conflict("memory_entry_not_active", map[string]any{"status": oldStatus})
		}
	}

	sourceKind := actor.Kind
	if sourceKind != "user" && sourceKind != "agent" && sourceKind != "system" {
		sourceKind = "user"
	}

	created, err := scanMemoryEntry(tx.QueryRow(ctx, `
		INSERT INTO agent_bot_memory_entries (
			workspace_id, agent_id, kind, summary, content, tags,
			importance, pinned, status, source_kind, source_id,
			source_topic_id, source_run_id, provenance,
			embedding, embedding_model, version, created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, 'active', $9, $10,
			NULLIF($11, '')::uuid, NULLIF($12, '')::uuid, $13,
			$14, $15, 1, $16, $16
		)
		RETURNING `+memoryEntryColumns,
		workspaceID, agentID, kind, summary, content, tags,
		importance, in.Pinned, sourceKind, actor.ID,
		sourceTopicID, sourceRunID, provenance,
		embedBytes, embedModel, now), now)
	if err != nil {
		return MemoryEntry{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if supersedesID != "" {
		if _, err := tx.Exec(ctx, `
			UPDATE agent_bot_memory_entries
			SET status = 'superseded', superseded_by = $4::uuid, archived_at = $5, updated_at = $5, version = version + 1
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
			workspaceID, agentID, supersedesID, created.ID, now); err != nil {
			return MemoryEntry{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.memory_entry.created",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"entry_id":      created.ID,
			"kind":          created.Kind,
			"importance":    created.Importance,
			"pinned":        created.Pinned,
			"supersedes_id": supersedesID,
		},
	}); err != nil {
		return MemoryEntry{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return MemoryEntry{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitMemoryEntryUpdated(ctx, workspaceID, actor, agentID, created.ID, "created", created.Kind, created.Status, created.Version, meta)
	return created, nil
}

// UpdateMemoryEntry updates editable fields on a long-term memory entry with optimistic locking.
func (s *Service) UpdateMemoryEntry(ctx context.Context, workspaceID, agentID, entryID string, actor Actor, in MemoryEntryUpdateInput, meta RequestMeta) (MemoryEntry, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return MemoryEntry{}, err
	}
	if _, err := uuid.Parse(entryID); err != nil {
		return MemoryEntry{}, notFound("memory_entry")
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MemoryEntry{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := s.requireMemoryWriteAccessTx(ctx, tx, workspaceID, agentID, actor); err != nil {
		return MemoryEntry{}, err
	}

	current, err := scanMemoryEntry(tx.QueryRow(ctx, `
		SELECT `+memoryEntryColumns+`
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		FOR UPDATE`, workspaceID, agentID, entryID), now)
	if errors.Is(err, pgx.ErrNoRows) {
		return MemoryEntry{}, notFound("memory_entry")
	}
	if err != nil {
		return MemoryEntry{}, unavailable()
	}
	if in.IfMatch != nil && *in.IfMatch != current.Version {
		return MemoryEntry{}, v1.NewAPIError(v1.ErrPrecondition, map[string]any{
			"expected": *in.IfMatch, "actual": current.Version,
		})
	}
	if actor.IsExternalProvenance() && !IsExternalProvenance(current.Provenance) {
		return MemoryEntry{}, forbidden("external_provenance_cannot_modify")
	}

	nextKind := current.Kind
	if in.Kind != nil {
		k := strings.ToLower(strings.TrimSpace(*in.Kind))
		if !validMemoryKind[k] {
			return MemoryEntry{}, invalid("kind", "invalid_kind")
		}
		nextKind = k
	}
	nextSummary := current.Summary
	if in.Summary != nil {
		sum := strings.TrimSpace(*in.Summary)
		if sum == "" {
			return MemoryEntry{}, invalid("summary", "required")
		}
		if strings.ContainsRune(sum, 0) {
			return MemoryEntry{}, invalid("summary", "null_byte")
		}
		if utf8.RuneCountInString(sum) > MaxMemorySummaryRunes {
			return MemoryEntry{}, invalid("summary", "too_long")
		}
		nextSummary = sum
	}
	nextContent := current.Content
	if in.Content != nil {
		cnt := strings.TrimSpace(*in.Content)
		if cnt == "" {
			return MemoryEntry{}, invalid("content", "required")
		}
		if strings.ContainsRune(cnt, 0) {
			return MemoryEntry{}, invalid("content", "null_byte")
		}
		if utf8.RuneCountInString(cnt) > MaxMemoryContentRunes {
			return MemoryEntry{}, invalid("content", "too_long")
		}
		nextContent = cnt
	}
	nextTags := current.Tags
	if in.Tags != nil {
		parsedTags, tErr := normalizeMemoryTags(*in.Tags)
		if tErr != nil {
			return MemoryEntry{}, tErr
		}
		nextTags = parsedTags
	}
	nextImportance := current.Importance
	if in.Importance != nil {
		imp := *in.Importance
		if imp < MinMemoryImportance || imp > MaxMemoryImportance {
			return MemoryEntry{}, invalid("importance", "out_of_range")
		}
		if actor.IsExternalProvenance() && imp > DefaultMemoryImportance {
			imp = DefaultMemoryImportance
		}
		nextImportance = imp
	}
	nextPinned := current.Pinned
	if in.Pinned != nil {
		if actor.IsExternalProvenance() && *in.Pinned {
			return MemoryEntry{}, forbidden("external_provenance_cannot_pin")
		}
		nextPinned = *in.Pinned
	}
	nextStatus := current.Status
	nextArchivedAt := current.ArchivedAt
	if in.Status != nil {
		st := strings.ToLower(strings.TrimSpace(*in.Status))
		if st != MemoryStatusActive && st != MemoryStatusArchived {
			return MemoryEntry{}, invalid("status", "invalid_status")
		}
		nextStatus = st
		if st == MemoryStatusArchived {
			t := now
			nextArchivedAt = &t
		} else {
			nextArchivedAt = nil
		}
	}

	textChanged := nextKind != current.Kind || nextSummary != current.Summary || nextContent != current.Content ||
		strings.Join(nextTags, ",") != strings.Join(current.Tags, ",")

	updated, err := scanMemoryEntry(tx.QueryRow(ctx, `
		UPDATE agent_bot_memory_entries
		SET kind = $4, summary = $5, content = $6, tags = $7,
		    importance = $8, pinned = $9, status = $10, archived_at = $11,
		    superseded_by = CASE WHEN $10 = 'active' THEN NULL ELSE superseded_by END,
		    embedding = CASE WHEN $13 THEN NULL ELSE embedding END,
		    embedding_model = CASE WHEN $13 THEN '' ELSE embedding_model END,
		    version = version + 1, updated_at = $12
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		RETURNING `+memoryEntryColumns,
		workspaceID, agentID, entryID,
		nextKind, nextSummary, nextContent, nextTags,
		nextImportance, nextPinned, nextStatus, nextArchivedAt, now, textChanged), now)
	if err != nil {
		return MemoryEntry{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.memory_entry.updated",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"entry_id": updated.ID,
			"kind":     updated.Kind,
			"status":   updated.Status,
			"pinned":   updated.Pinned,
			"version":  updated.Version,
		},
	}); err != nil {
		return MemoryEntry{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return MemoryEntry{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	if textChanged && s.llm != nil && s.llm.EmbeddingEnabled() {
		if embBytes, embModel := s.computeEmbeddingBestEffort(ctx, memoryEmbeddingText(updated.Kind, updated.Summary, updated.Content, updated.Tags)); len(embBytes) > 0 {
			if _, err := s.pool.Exec(ctx, `
				UPDATE agent_bot_memory_entries
				SET embedding = $4, embedding_model = $5
				WHERE workspace_id = $1 AND agent_id = $2 AND id = $3 AND version = $6`,
				workspaceID, agentID, updated.ID, embBytes, embModel, updated.Version); err == nil {
				updated.HasEmbedding = true
			}
		}
	}

	s.emitMemoryEntryUpdated(ctx, workspaceID, actor, agentID, updated.ID, "updated", updated.Kind, updated.Status, updated.Version, meta)
	return updated, nil
}

// DeleteMemoryEntry permanently removes a long-term memory entry.
func (s *Service) DeleteMemoryEntry(ctx context.Context, workspaceID, agentID, entryID string, actor Actor, meta RequestMeta) error {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return err
	}
	if _, err := uuid.Parse(entryID); err != nil {
		return notFound("memory_entry")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := s.requireMemoryWriteAccessTx(ctx, tx, workspaceID, agentID, actor); err != nil {
		return err
	}

	var kind, provenance string
	err = tx.QueryRow(ctx, `
		SELECT kind, provenance
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3
		FOR UPDATE`, workspaceID, agentID, entryID).Scan(&kind, &provenance)
	if errors.Is(err, pgx.ErrNoRows) {
		return notFound("memory_entry")
	}
	if err != nil {
		return unavailable()
	}
	if actor.IsExternalProvenance() && !IsExternalProvenance(provenance) {
		return forbidden("external_provenance_cannot_delete")
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND id = $3`,
		workspaceID, agentID, entryID); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.memory_entry.deleted",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details:     map[string]any{"entry_id": entryID, "kind": kind},
	}); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return v1.NewAPIError(v1.ErrInternal, nil)
	}

	s.emitMemoryEntryUpdated(ctx, workspaceID, actor, agentID, entryID, "deleted", kind, "", 0, meta)
	return nil
}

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
	return s.recallMemoryCore(ctx, workspaceID, agentID, in, reinforce)
}

// RecallForPrompt retrieves top-K associative memories for automatic prompt injection.
// A bounded quota of pinned active entries is preserved even when the current cue has low lexical
// overlap, while explicit search via RecallMemory continues to enforce relevance thresholds.
func (s *Service) RecallForPrompt(ctx context.Context, workspaceID, agentID, cue string, limit int) ([]MemoryRecallItem, error) {
	if limit <= 0 {
		limit = DefaultPromptRecallLimit
	}
	trimmedCue := strings.TrimSpace(cue)
	res, err := s.recallMemoryCore(ctx, workspaceID, agentID, MemoryRecallInput{
		Query: trimmedCue,
		Limit: limit,
	}, true)
	if err != nil {
		return nil, err
	}
	if trimmedCue == "" {
		return res.Items, nil
	}
	pinnedRows, pErr := s.pool.Query(ctx, `
		SELECT `+memoryEntryColumns+`
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active' AND pinned = true
		ORDER BY importance DESC, updated_at DESC, id DESC
		LIMIT $3`, workspaceID, agentID, maxPromptPinnedMemories)
	if pErr != nil {
		return res.Items, nil
	}
	defer pinnedRows.Close()

	now := s.now().UTC()
	pinned := make([]MemoryEntry, 0, maxPromptPinnedMemories)
	for pinnedRows.Next() {
		entry, scanErr := scanMemoryEntry(pinnedRows, now)
		if scanErr == nil {
			pinned = append(pinned, entry)
		}
	}
	if len(pinned) == 0 {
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
		half := limit / 2
		if half < 1 {
			half = 1
		}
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

	// Partition recalled items before capping so a matched pinned entry near the end is never dropped.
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
	for _, item := range recalledPinned {
		if len(out) >= limit {
			break
		}
		out = append(out, item)
	}
	for _, item := range extras {
		if len(out) >= limit {
			break
		}
		out = append(out, item)
	}
	for _, item := range recalledRegular {
		if len(out) >= limit {
			break
		}
		out = append(out, item)
	}
	return out
}

func (s *Service) recallMemoryCore(ctx context.Context, workspaceID, agentID string, in MemoryRecallInput, reinforce bool) (MemoryRecallResult, error) {
	limit := in.Limit
	if limit <= 0 {
		limit = DefaultMemoryRecallLimit
	}
	if limit > MaxMemoryRecallLimit {
		limit = MaxMemoryRecallLimit
	}
	kind := strings.ToLower(strings.TrimSpace(in.Kind))
	if kind != "" && kind != "all" && !validMemoryKind[kind] {
		return MemoryRecallResult{}, invalid("kind", "invalid_kind")
	}
	filterTags, err := normalizeMemoryTags(in.Tags)
	if err != nil {
		return MemoryRecallResult{}, err
	}

	args := []any{workspaceID, agentID}
	conds := []string{"workspace_id = $1", "agent_id = $2"}
	if in.IncludeArchived {
		conds = append(conds, "status IN ('active', 'archived')")
	} else {
		conds = append(conds, "status = 'active'")
	}
	if kind != "" && kind != "all" {
		args = append(args, kind)
		conds = append(conds, "kind = $"+strconv.Itoa(len(args)))
	}
	if len(filterTags) > 0 {
		args = append(args, filterTags)
		conds = append(conds, "tags && $"+strconv.Itoa(len(args)))
	}
	args = append(args, maxMemoryCandidateScan)

	rows, err := s.pool.Query(ctx, `
		SELECT `+memoryEntryWithVecColumns+`
		FROM agent_bot_memory_entries
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY pinned DESC, updated_at DESC
		LIMIT $`+strconv.Itoa(len(args)), args...)
	if err != nil {
		return MemoryRecallResult{}, unavailable()
	}
	defer rows.Close()

	now := s.now().UTC()
	loaded := make([]memoryEntryRow, 0, 64)
	for rows.Next() {
		item, err := scanMemoryEntryWithVec(rows, now)
		if err != nil {
			return MemoryRecallResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		loaded = append(loaded, item)
	}
	if rows.Err() != nil {
		return MemoryRecallResult{}, v1.NewAPIError(v1.ErrInternal, nil)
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
		if _, err := s.pool.Exec(ctx, `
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
		if len(row.embedding) > 0 {
			vec = llm.DecodeEmbedding(row.embedding)
		}

		var relevance, score float64
		var usedVector bool
		if hasQuery {
			lex := ScoreLexicalMatch(query, queryTokens, e.Summary, e.Content, e.Tags)
			if len(queryVec) > 0 && row.embeddingModel == queryModel && len(vec) == len(queryVec) {
				cos := clamp(llm.CosineSimilarity(queryVec, vec), 0.0, 1.0)
				relevance = 0.65*cos + 0.35*lex
				usedVector = true
				usedHybrid = true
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
	poolCap := limit * 4
	if poolCap < 24 {
		poolCap = 24
	}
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

	// Always pick the top-scoring item first.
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
				sim := candidateSimilarity(candidates[i], sel)
				if sim > maxSim {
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

// ConsolidateMemory runs natural forgetting (archiving faded low-importance entries), suppresses
// near-duplicate active entries into a supersede chain, and optionally distills old episodic
// memories into semantic/procedural insights when the control-plane helper LLM is configured.
func (s *Service) ConsolidateMemory(ctx context.Context, workspaceID, agentID string, actor Actor, in MemoryConsolidateInput, meta RequestMeta) (MemoryConsolidateResult, error) {
	if _, err := s.loadAccessibleAgent(ctx, workspaceID, agentID, actor, true); err != nil {
		return MemoryConsolidateResult{}, err
	}
	if actor.IsExternalProvenance() {
		return MemoryConsolidateResult{}, forbidden("external_provenance_cannot_consolidate")
	}

	now := s.now().UTC()
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MemoryConsolidateResult{}, unavailable()
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := s.requireMemoryWriteAccessTx(ctx, tx, workspaceID, agentID, actor); err != nil {
		return MemoryConsolidateResult{}, err
	}

	rows, err := tx.Query(ctx, `
		SELECT `+memoryEntryWithVecColumns+`
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active'
		ORDER BY pinned DESC, importance DESC, recall_count DESC, updated_at DESC
		FOR UPDATE`, workspaceID, agentID)
	if err != nil {
		return MemoryConsolidateResult{}, unavailable()
	}
	active := make([]memoryEntryRow, 0, 64)
	for rows.Next() {
		item, err := scanMemoryEntryWithVec(rows, now)
		if err != nil {
			rows.Close()
			return MemoryConsolidateResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		active = append(active, item)
	}
	rows.Close()
	if rows.Err() != nil {
		return MemoryConsolidateResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	var result MemoryConsolidateResult
	superseded := findDuplicateMemorySuperseded(active)

	for dupID, winnerID := range superseded {
		if _, err := tx.Exec(ctx, `
			UPDATE agent_bot_memory_entries
			SET status = 'superseded', superseded_by = $4::uuid, archived_at = $5, updated_at = $5, version = version + 1
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3 AND status = 'active'`,
			workspaceID, agentID, dupID, winnerID, now); err != nil {
			return MemoryConsolidateResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		result.SupersededCount++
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
			return MemoryConsolidateResult{}, v1.NewAPIError(v1.ErrInternal, nil)
		}
		result.ArchivedCount = int(tag.RowsAffected())
	}

	if err := audit.Write(ctx, tx, audit.Entry{
		WorkspaceID: workspaceID,
		ActorKind:   actor.Kind,
		ActorID:     actor.ID,
		Action:      "bot.memory_entry.consolidated",
		TargetKind:  "agent",
		TargetID:    agentID,
		RequestID:   meta.RequestID,
		TraceID:     meta.TraceID,
		Details: map[string]any{
			"archived_count":   result.ArchivedCount,
			"superseded_count": result.SupersededCount,
			"distill":          in.Distill,
		},
	}); err != nil {
		return MemoryConsolidateResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}
	if err := tx.Commit(ctx); err != nil {
		return MemoryConsolidateResult{}, v1.NewAPIError(v1.ErrInternal, nil)
	}

	// Optional LLM-assisted episodic distillation runs outside the DB lock so network latency never holds locks.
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

func shouldArchiveByDecay(e MemoryEntry, now time.Time) bool {
	if e.Pinned || e.Status != MemoryStatusActive {
		return false
	}
	if e.Retention < memoryDecayArchiveCutoff && e.Importance <= DefaultMemoryImportance {
		return true
	}
	if e.Kind == MemoryKindEpisodic && e.RecallCount == 0 && e.Importance <= 2 {
		if now.UTC().Sub(memoryAnchorTime(e)) >= 30*24*time.Hour {
			return true
		}
	}
	return false
}

// findDuplicateMemorySuperseded identifies near-duplicate active entries of the same kind,
// keeping the earlier higher-priority entry as winner and mapping duplicate IDs to winner IDs.
func findDuplicateMemorySuperseded(active []memoryEntryRow) map[string]string {
	tokenSets := make([]map[string]struct{}, len(active))
	for i, item := range active {
		tokenSets[i] = tokenSet(TokenizeMemoryText(item.entry.Summary + " " + item.entry.Content))
	}
	superseded := make(map[string]string)
	for i := 0; i < len(active); i++ {
		if _, gone := superseded[active[i].entry.ID]; gone {
			continue
		}
		for j := i + 1; j < len(active); j++ {
			if _, gone := superseded[active[j].entry.ID]; gone {
				continue
			}
			if active[i].entry.Kind != active[j].entry.Kind || active[j].entry.Pinned {
				continue
			}
			if jaccardSimilarity(tokenSets[i], tokenSets[j]) >= memoryDuplicateThreshold {
				superseded[active[j].entry.ID] = active[i].entry.ID
			}
		}
	}
	return superseded
}

// maintainDecayedMemories periodically archives naturally faded trivial memories, suppresses
// near-duplicate active entries, and distills accumulated episodic memories into lasting insights.
func (s *Service) maintainDecayedMemories(ctx context.Context) error {
	now := s.now().UTC()
	s.memoryMaintMu.Lock()
	if !s.lastMemoryMaint.IsZero() && now.Sub(s.lastMemoryMaint) < memoryMaintenanceInterval {
		s.memoryMaintMu.Unlock()
		return nil
	}
	s.lastMemoryMaint = now
	s.memoryMaintMu.Unlock()

	rows, err := s.pool.Query(ctx, `
		SELECT `+memoryEntryColumns+`
		FROM agent_bot_memory_entries
		WHERE status = 'active' AND NOT pinned AND importance <= $1
		  AND updated_at < $2
		  AND (last_recalled_at IS NULL OR last_recalled_at < $2)
		ORDER BY coalesce(last_recalled_at, updated_at) ASC, id ASC
		LIMIT 200`, DefaultMemoryImportance, now.Add(-14*24*time.Hour))
	if err != nil {
		return err
	}
	type pair struct{ ws, agent, id string }
	toArchive := make([]pair, 0)
	for rows.Next() {
		e, err := scanMemoryEntry(rows, now)
		if err != nil {
			rows.Close()
			return err
		}
		if shouldArchiveByDecay(e, now) {
			toArchive = append(toArchive, pair{ws: e.WorkspaceID, agent: e.AgentID, id: e.ID})
		}
	}
	rows.Close()
	if rows.Err() != nil {
		return rows.Err()
	}

	touchedBots := make(map[string][2]string)
	for _, p := range toArchive {
		if _, err := s.pool.Exec(ctx, `
			UPDATE agent_bot_memory_entries
			SET status = 'archived', archived_at = $4, updated_at = $4, version = version + 1
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3 AND status = 'active' AND NOT pinned`,
			p.ws, p.agent, p.id, now); err == nil {
			touchedBots[p.ws+":"+p.agent] = [2]string{p.ws, p.agent}
		}
	}

	// Deterministic near-duplicate cleanup across bots with multiple active entries.
	if dupBots, dErr := s.pool.Query(ctx, `
		SELECT workspace_id::text, agent_id::text
		FROM agent_bot_memory_entries
		WHERE status = 'active'
		GROUP BY workspace_id, agent_id
		HAVING count(*) >= 2
		ORDER BY max(updated_at) DESC
		LIMIT $1`, autoMaintMaxDedupBots); dErr == nil {
		var botPairs [][2]string
		for dupBots.Next() {
			var ws, ag string
			if dupBots.Scan(&ws, &ag) == nil {
				botPairs = append(botPairs, [2]string{ws, ag})
			}
		}
		dupBots.Close()
		for _, bp := range botPairs {
			if n := s.dedupeBotMemoriesBackground(ctx, bp[0], bp[1], now); n > 0 {
				touchedBots[bp[0]+":"+bp[1]] = bp
			}
		}
	}

	sysActor := Actor{Kind: "system", ID: "bot-scheduler", ManagesAny: true}

	// Optional LLM-assisted episodic-to-semantic/procedural distillation runs asynchronously so
	// scheduler ticks never block on LLM latency, with per-bot cooldown on no-op passes.
	if s.llm != nil && s.llm.Enabled() {
		s.maybeScheduleEpisodicDistill(ctx, now)
	}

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
	ageCutoff := now.Add(-autoDistillEpisodicMinAge)
	epBots, err := s.pool.Query(ctx, `
		SELECT e.workspace_id::text, e.agent_id::text, a.created_by::text
		FROM agent_bot_memory_entries e
		JOIN agent_bots b ON b.workspace_id = e.workspace_id AND b.agent_id = e.agent_id AND b.enabled = true
		JOIN agents a ON a.workspace_id = e.workspace_id AND a.id = e.agent_id AND a.deleted_at IS NULL
		WHERE e.status = 'active' AND e.kind = 'episodic' AND NOT e.pinned AND e.provenance = ''
		GROUP BY e.workspace_id, e.agent_id, a.created_by
		HAVING (count(*) >= $1 AND min(e.created_at) <= $2) OR count(*) >= $3
		ORDER BY count(*) DESC, min(e.created_at) ASC
		LIMIT $4`,
		autoDistillEpisodicMinCount, ageCutoff, autoDistillEpisodicBurstCount, autoMaintCandidateScan)
	if err != nil {
		return
	}
	candidates := make([]episodicDistillTarget, 0, autoMaintCandidateScan)
	for epBots.Next() {
		var t episodicDistillTarget
		if epBots.Scan(&t.ws, &t.agent, &t.createdBy) == nil {
			candidates = append(candidates, t)
		}
	}
	epBots.Close()
	if len(candidates) == 0 {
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
		key := c.ws + ":" + c.agent
		if until, ok := s.episodicDistillCooldown[key]; ok && now.Before(until) {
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

		// Record a cooldown when nothing durable emerged so the same bot does not spin or starve others.
		s.memoryMaintMu.Lock()
		if s.episodicDistillCooldown == nil {
			s.episodicDistillCooldown = make(map[string]time.Time)
		}
		s.episodicDistillCooldown[target.ws+":"+target.agent] = now.Add(autoDistillNoopCooldown)
		s.memoryMaintMu.Unlock()
	}
}

func (s *Service) dedupeBotMemoriesBackground(ctx context.Context, workspaceID, agentID string, now time.Time) int {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		SELECT `+memoryEntryWithVecColumns+`
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active'
		ORDER BY pinned DESC, importance DESC, recall_count DESC, updated_at DESC
		LIMIT 200
		FOR UPDATE`, workspaceID, agentID)
	if err != nil {
		return 0
	}
	active := make([]memoryEntryRow, 0, 32)
	for rows.Next() {
		item, scanErr := scanMemoryEntryWithVec(rows, now)
		if scanErr == nil {
			active = append(active, item)
		}
	}
	rows.Close()
	if len(active) < 2 {
		return 0
	}
	superseded := findDuplicateMemorySuperseded(active)
	if len(superseded) == 0 {
		return 0
	}
	count := 0
	for dupID, winnerID := range superseded {
		if _, err := tx.Exec(ctx, `
			UPDATE agent_bot_memory_entries
			SET status = 'superseded', superseded_by = $4::uuid, archived_at = $5, updated_at = $5, version = version + 1
			WHERE workspace_id = $1 AND agent_id = $2 AND id = $3 AND status = 'active'`,
			workspaceID, agentID, dupID, winnerID, now); err == nil {
			count++
		}
	}
	if count == 0 || tx.Commit(ctx) != nil {
		return 0
	}
	return count
}

type distilledMemoryDraft struct {
	Action       string   `json:"action,omitempty"`
	SupersedesID string   `json:"supersedes_id,omitempty"`
	Kind         string   `json:"kind"`
	Summary      string   `json:"summary"`
	Content      string   `json:"content"`
	Tags         []string `json:"tags"`
	Importance   int      `json:"importance"`
}

func (s *Service) distillOldEpisodes(ctx context.Context, workspaceID, agentID string, actor Actor, meta RequestMeta) ([]string, int) {
	now := s.now().UTC()
	rows, err := s.pool.Query(ctx, `
		SELECT `+memoryEntryColumns+`
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active' AND kind = 'episodic'
		  AND NOT pinned AND provenance = ''
		ORDER BY created_at ASC
		LIMIT 12`, workspaceID, agentID)
	if err != nil {
		return nil, 0
	}
	episodes := make([]MemoryEntry, 0, 12)
	for rows.Next() {
		e, err := scanMemoryEntry(rows, now)
		if err != nil {
			rows.Close()
			return nil, 0
		}
		episodes = append(episodes, e)
	}
	rows.Close()
	if len(episodes) < 4 {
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

	// Include existing semantic/procedural memories so distillation avoids recreating known facts.
	existingSets := make([]map[string]struct{}, 0, 64)
	if exRows, exErr := s.pool.Query(ctx, `
		SELECT summary, content
		FROM agent_bot_memory_entries
		WHERE workspace_id = $1 AND agent_id = $2 AND status = 'active' AND kind IN ('semantic', 'procedural')
		ORDER BY updated_at DESC
		LIMIT 100`, workspaceID, agentID); exErr == nil {
		for exRows.Next() {
			var sum, cnt string
			if exRows.Scan(&sum, &cnt) == nil {
				existingSets = append(existingSets, tokenSet(TokenizeMemoryText(sum+" "+cnt)))
			}
		}
		exRows.Close()
	}

	sysPrompt := `You consolidate episodic bot memories into durable semantic facts or procedural lessons.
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

func parseDistilledDrafts(raw string) []distilledMemoryDraft {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimPrefix(trimmed, "```json")
	trimmed = strings.TrimPrefix(trimmed, "```")
	trimmed = strings.TrimSuffix(trimmed, "```")
	trimmed = strings.TrimSpace(trimmed)
	start := strings.IndexByte(trimmed, '[')
	end := strings.LastIndexByte(trimmed, ']')
	if start >= 0 && end > start {
		trimmed = trimmed[start : end+1]
	}
	var out []distilledMemoryDraft
	if err := json.Unmarshal([]byte(trimmed), &out); err != nil {
		return nil
	}
	return out
}
