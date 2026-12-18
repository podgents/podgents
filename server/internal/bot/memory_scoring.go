package bot

import (
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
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
	r1, n1 := utf8.DecodeRuneInString(tok)
	if n1 == len(tok) {
		if isCJKRune(r1) {
			return 0.55
		}
		return 1.0
	}
	r2, n2 := utf8.DecodeRuneInString(tok[n1:])
	if n1+n2 == len(tok) && isCJKRune(r1) && isCJKRune(r2) {
		return 1.35
	}
	return 1.0
}

// tokenCoverage measures lexical overlap between query and document token sets, combining
// query-side coverage with guarded document-side coverage so long cues do not dilute matches.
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
