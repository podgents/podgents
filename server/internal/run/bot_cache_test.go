package run

import (
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/agent"
)

func i64ptr(v int64) *int64 { return &v }

func TestDefaultProviderTTLAndSafetyMargin(t *testing.T) {
	if got := defaultProviderTTLSeconds("claude-code", "claude-sonnet-4-6", ""); got != 300 {
		t.Fatalf("claude default TTL = %d, want 300", got)
	}
	if got := defaultProviderTTLSeconds("codex", "gpt-5.3-codex", ""); got != 43200 {
		t.Fatalf("codex default TTL = %d, want 43200", got)
	}
	if got := defaultProviderTTLSeconds("gemini", "gemini-3-pro", ""); got != 3600 {
		t.Fatalf("gemini default TTL = %d, want 3600", got)
	}
	if got := defaultProviderTTLSeconds("pi", "deepseek-chat", "openai-completions"); got != 3600 {
		t.Fatalf("deepseek default TTL = %d, want 3600", got)
	}
	if got := applyTTLSafetyMargin(300); got != 270 {
		t.Fatalf("margin(300) = %d, want 270", got)
	}
	if got := applyTTLSafetyMargin(3600); got != 3300 {
		t.Fatalf("margin(3600) = %d, want 3300", got)
	}
}

func TestCacheRotateThreshold(t *testing.T) {
	if got := cacheRotateThreshold(200_000, 6_000); got != 32_000 {
		t.Fatalf("200k/6k = %d, want 32000", got)
	}
	if got := cacheRotateThreshold(200_000, 16_000); got != 40_000 {
		t.Fatalf("200k/16k = %d, want 40000", got)
	}
	if got := cacheRotateThreshold(200_000, 30_000); got != 48_000 {
		t.Fatalf("200k/30k = %d, want 48000 cap", got)
	}
	if got := cacheRotateThreshold(64_000, 4_000); got != 16_000 {
		t.Fatalf("64k/4k = %d, want 16000", got)
	}
}

func TestEvaluateBotCacheRotation(t *testing.T) {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	claudeExec := agent.Execution{Tool: "claude-code", Model: "claude-sonnet-4-6"}
	at := func(d time.Duration) *time.Time {
		ts := now.Add(-d)
		return &ts
	}

	baseRow := contextRow{
		SessionRef:          "sess-1",
		PrefixHash:          "sha256:abc",
		ContextTokens:       50_000,
		LastBootstrapTokens: 6_000,
		LastActivityAt:      at(3 * time.Minute),
	}
	if got := evaluateBotCacheRotation(baseRow, cacheTTLProfile{}, claudeExec, false, now); got != "" {
		t.Fatalf("warm cache should resume, got %q", got)
	}

	// Expired (> 4m30s) with small context still resumes for passive TTL probing.
	smallRow := baseRow
	smallRow.ContextTokens = 18_000
	smallRow.LastActivityAt = at(10 * time.Minute)
	if got := evaluateBotCacheRotation(smallRow, cacheTTLProfile{}, claudeExec, false, now); got != "" {
		t.Fatalf("small context should resume, got %q", got)
	}

	// Expired with large context rotates.
	largeExpired := baseRow
	largeExpired.LastActivityAt = at(5 * time.Minute)
	if got := evaluateBotCacheRotation(largeExpired, cacheTTLProfile{}, claudeExec, false, now); got != rotationReasonCacheExpired {
		t.Fatalf("expired large context = %q, want %q", got, rotationReasonCacheExpired)
	}

	// Retry never proactively cache-rotates.
	if got := evaluateBotCacheRotation(largeExpired, cacheTTLProfile{}, claudeExec, true, now); got != "" {
		t.Fatalf("retry should not cache-rotate, got %q", got)
	}

	// Explicit 1h ephemeral tier keeps session warm at 30m and rotates at 56m.
	tier1h := baseRow
	tier1h.ObservedCacheTTLSeconds = 3600
	tier1h.LastActivityAt = at(30 * time.Minute)
	if got := evaluateBotCacheRotation(tier1h, cacheTTLProfile{}, claudeExec, false, now); got != "" {
		t.Fatalf("1h tier at 30m should resume, got %q", got)
	}
	tier1h.LastActivityAt = at(56 * time.Minute)
	if got := evaluateBotCacheRotation(tier1h, cacheTTLProfile{}, claudeExec, false, now); got != rotationReasonCacheExpired {
		t.Fatalf("1h tier at 56m = %q, want %q", got, rotationReasonCacheExpired)
	}

	// Non-caching endpoint rotates once over soft cap even on short idle.
	noCacheProf := cacheTTLProfile{NoCacheDetected: true}
	noCacheRow := baseRow
	noCacheRow.LastActivityAt = at(30 * time.Second)
	noCacheRow.ContextTokens = 40_000
	if got := evaluateBotCacheRotation(noCacheRow, noCacheProf, claudeExec, false, now); got != "" {
		t.Fatalf("no-cache below 48k should resume, got %q", got)
	}
	noCacheRow.ContextTokens = 50_000
	if got := evaluateBotCacheRotation(noCacheRow, noCacheProf, claudeExec, false, now); got != rotationReasonNoCacheLimit {
		t.Fatalf("no-cache above 48k = %q, want %q", got, rotationReasonNoCacheLimit)
	}

	// Fallback to EstimatedTokens when usage telemetry is missing.
	estRow := baseRow
	estRow.ContextTokens = 0
	estRow.EstimatedTokens = 36_000
	estRow.LastActivityAt = at(6 * time.Minute)
	if got := evaluateBotCacheRotation(estRow, cacheTTLProfile{}, claudeExec, false, now); got != rotationReasonCacheExpired {
		t.Fatalf("estimated fallback = %q, want %q", got, rotationReasonCacheExpired)
	}
}

func TestUpdateCacheTTLProfileAdaptiveLearning(t *testing.T) {
	// ZDR Codex miss at 15m shrinks default 12h baseline promptly.
	p := cacheTTLProfile{Tool: "codex", Model: "gpt-5.3-codex"}
	p = updateCacheTTLProfile(p, cacheProbeObservation{
		IsResumed:              true,
		IdleSeconds:            900,
		PrevContextTokens:      40_000,
		InitialInputTokens:     42_000,
		InitialCacheReadTokens: 0,
		HasInitialSample:       true,
	}, 43_200)
	if p.EffectiveTTLSeconds != 630 || p.MissSamples != 1 {
		t.Fatalf("after 15m miss: %+v, want EffectiveTTLSeconds=630", p)
	}

	// Passive hit at 1200s raises effective TTL and clears stale MinMissIdleSeconds.
	p = updateCacheTTLProfile(p, cacheProbeObservation{
		IsResumed:              true,
		IdleSeconds:            1200,
		PrevContextTokens:      12_000,
		InitialInputTokens:     13_000,
		InitialCacheReadTokens: 11_000,
		HasInitialSample:       true,
	}, 43_200)
	if p.EffectiveTTLSeconds != 1200 || p.MaxHitIdleSeconds != 1200 || p.MinMissIdleSeconds != 0 {
		t.Fatalf("after 1200s hit: %+v", p)
	}

	// Prefix change and native compaction do not penalize TTL on miss.
	before := p
	p = updateCacheTTLProfile(p, cacheProbeObservation{
		IsResumed:              true,
		PrefixChanged:          true,
		IdleSeconds:            400,
		PrevContextTokens:      50_000,
		InitialInputTokens:     51_000,
		InitialCacheReadTokens: 0,
		HasInitialSample:       true,
	}, 43_200)
	if p != before {
		t.Fatalf("prefix change must not alter profile: got %+v, want %+v", p, before)
	}
	p = updateCacheTTLProfile(p, cacheProbeObservation{
		IsResumed:              true,
		IdleSeconds:            400,
		PrevContextTokens:      100_000,
		InitialInputTokens:     40_000,
		InitialCacheReadTokens: 0,
		HasInitialSample:       true,
	}, 43_200)
	if p != before {
		t.Fatalf("compaction drop must not alter profile: got %+v, want %+v", p, before)
	}

	// Three short-idle zero-cache turns detect a non-caching endpoint; a cache hit resets it.
	nc := cacheTTLProfile{Tool: "pi", Model: "custom"}
	for i := 0; i < 3; i++ {
		nc = updateCacheTTLProfile(nc, cacheProbeObservation{
			IsResumed:              true,
			IdleSeconds:            45,
			PrevContextTokens:      10_000,
			InitialInputTokens:     11_000,
			InitialCacheReadTokens: 0,
			HasInitialSample:       true,
		}, 300)
	}
	if !nc.NoCacheDetected {
		t.Fatalf("expected NoCacheDetected=true after 3 short-idle misses, got %+v", nc)
	}
	nc = updateCacheTTLProfile(nc, cacheProbeObservation{
		IsResumed:              true,
		IdleSeconds:            45,
		PrevContextTokens:      10_000,
		InitialInputTokens:     11_000,
		InitialCacheReadTokens: 9_000,
		HasInitialSample:       true,
	}, 300)
	if nc.NoCacheDetected || nc.ShortIdleZeroCacheStreak != 0 {
		t.Fatalf("cache hit must clear NoCacheDetected, got %+v", nc)
	}

	// Explicit tier downgrade overrides earlier 1h tier.
	tier := cacheTTLProfile{ObservedTierTTLSeconds: 3600}
	tier = updateCacheTTLProfile(tier, cacheProbeObservation{ObservedTierTTLSeconds: 300}, 300)
	if tier.ObservedTierTTLSeconds != 300 {
		t.Fatalf("ObservedTierTTLSeconds = %d, want 300", tier.ObservedTierTTLSeconds)
	}
}

func TestExtractUsageObservationLegacyFallback(t *testing.T) {
	legacyMulti := &v1.Usage{
		InputTokens:     i64ptr(100_000),
		OutputTokens:    i64ptr(500),
		CacheReadTokens: i64ptr(80_000),
		Completeness:    "complete",
	}
	obs := extractUsageObservation(legacyMulti, 4, 15_000)
	if obs.ContextTokens != 20_000 || obs.HasInitialSample {
		t.Fatalf("legacy multi-step = %+v, want ContextTokens=20000 HasInitialSample=false", obs)
	}

	legacySingle := &v1.Usage{
		InputTokens:     i64ptr(25_000),
		OutputTokens:    i64ptr(200),
		CacheReadTokens: i64ptr(22_000),
		Completeness:    "complete",
	}
	obsSingle := extractUsageObservation(legacySingle, 0, 20_000)
	if obsSingle.ContextTokens != 25_000 || !obsSingle.HasInitialSample || obsSingle.InitialCacheReadTokens != 22_000 {
		t.Fatalf("legacy single-step = %+v", obsSingle)
	}
}

func TestArchiveSummaryAndParsing(t *testing.T) {
	msgs := []archiveMessageRow{
		{Sequence: 1, AuthorKind: "user", AuthorName: "Alice", Body: "Please inspect server/internal/run/bot_cache.go on feat/cache-opt"},
		{Sequence: 2, AuthorKind: "agent", AuthorName: "Bot", Body: "Checked PR #106 and https://example.com/spec; threshold set to 32k."},
	}
	title, summary := buildExtractiveArchiveSummary(msgs, 1, 2, 2)
	if !strings.Contains(title, "bot_cache.go") {
		t.Fatalf("unexpected title: %q", title)
	}
	for _, want := range []string{"#1–#2", "feat/cache-opt", "PR #106", "server/internal/run/bot_cache.go"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("summary missing %q:\n%s", want, summary)
		}
	}

	lt, ls := parseArchiveLLMResponse("```json\n{\"title\":\"缓存策略调研\",\"summary\":\"结论：32k 阈值\"}\n```")
	if lt != "缓存策略调研" || ls != "结论：32k 阈值" {
		t.Fatalf("parsed JSON = (%q, %q)", lt, ls)
	}
	pt, ps := parseArchiveLLMResponse("纯文本交接摘要")
	if pt != "" || ps != "纯文本交接摘要" {
		t.Fatalf("parsed plain = (%q, %q)", pt, ps)
	}

	rendered := renderBotArchivesSection("agent-1", "topic-1", []botSessionArchive{{
		ID: "a1", Tool: "claude-code", SessionEpoch: 1, StartSequence: 1, EndSequence: 20,
		MessageCount: 20, Title: "缓存策略", Summary: "已确定 32k 阈值", EndedAt: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC),
	}}, 1)
	if !strings.Contains(rendered, "不要向用户提及会话切换或归档机制") || !strings.Contains(rendered, "podgents bot archive messages agent-1") {
		t.Fatalf("rendered archive missing instructions:\n%s", rendered)
	}
}
