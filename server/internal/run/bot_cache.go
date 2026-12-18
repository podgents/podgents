package run

import (
	"strings"
	"time"

	"github.com/podgents/podgents/server/internal/agent"
)

const (
	rotationReasonCacheExpired = "cache_expired"
	rotationReasonNoCacheLimit = "context_limit"

	defaultContextWindowTokens int64   = 128_000
	defaultCacheRotateTokens   int64   = 32_000
	maxCacheRotateTokens       int64   = 48_000
	minCacheRotateTokens       int64   = 8_000
	cacheRotateWindowRatio     float64 = 0.25
	cacheRotateBootstrapMult   float64 = 2.5

	defaultNoCacheRotateTokens int64   = 48_000
	noCacheRotateWindowRatio   float64 = 0.35

	minIdleForCacheRotation = 2 * time.Minute
	minTTLSafetyMarginSec   = 15
	maxTTLSafetyMarginSec   = 300

	minContextTokensForProbe  int64   = 4_000
	probeHitRatioThreshold    float64 = 0.50
	probeMissRatioThreshold   float64 = 0.15
	compactionDropRatio       float64 = 0.70
	shortIdleProbeWindowSec   int     = 120
	shortIdleZeroCacheLimit   int     = 3
	minLearnedTTLSeconds      int     = 120
	maxLearnedTTLSeconds      int     = 86_400
	estimatedTokensPerToolUse int64   = 400
)

type cacheTTLProfile struct {
	WorkspaceID              string
	ScopeKey                 string
	Tool                     string
	Model                    string
	EffectiveTTLSeconds      int
	ObservedTierTTLSeconds   int
	MaxHitIdleSeconds        int
	MinMissIdleSeconds       int
	HitSamples               int
	MissSamples              int
	ConsecutiveMisses        int
	ShortIdleZeroCacheStreak int
	NoCacheDetected          bool
}

type usageObservation struct {
	ContextTokens          int64
	ContextWindow          int64
	InitialInputTokens     int64
	InitialCacheReadTokens int64
	HasInitialSample       bool
	ObservedTierTTLSeconds int
}

type cacheProbeObservation struct {
	IsResumed              bool
	PrefixChanged          bool
	IdleSeconds            int
	PrevContextTokens      int64
	InitialInputTokens     int64
	InitialCacheReadTokens int64
	HasInitialSample       bool
	ObservedTierTTLSeconds int
}

func cacheScopeKey(agentID, slotID string) string {
	if s := strings.TrimSpace(slotID); s != "" {
		return "slot:" + s
	}
	return "agent:" + strings.TrimSpace(agentID)
}

func modelProfileKey(model string) string {
	return strings.ToLower(strings.TrimSpace(model))
}

func configuredContextWindow(execution agent.Execution) int64 {
	if execution.ModelService == nil || len(execution.ModelService.Models) == 0 {
		return 0
	}
	target := strings.TrimSpace(execution.Model)
	if target == "" {
		target = strings.TrimSpace(execution.ModelService.DefaultModel)
	}
	for _, m := range execution.ModelService.Models {
		if m.ContextWindow > 0 && strings.EqualFold(strings.TrimSpace(m.ID), target) {
			return int64(m.ContextWindow)
		}
	}
	return 0
}

// resolveContextWindow determines the model context window from tool telemetry, model catalog
// metadata, or conservative model-family defaults.
func resolveContextWindow(model string, reported, configured int64) int64 {
	if reported > 0 {
		return reported
	}
	if configured > 0 {
		return configured
	}
	lower := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(lower, "gemini-4"),
		strings.Contains(lower, "gemini-3"),
		strings.Contains(lower, "gemini-2"),
		strings.Contains(lower, "gemini-1.5"),
		strings.Contains(lower, "gpt-4.1"):
		return 1_000_000
	case strings.Contains(lower, "gpt-5"),
		strings.Contains(lower, "codex"):
		return 400_000
	case strings.Contains(lower, "kimi-k3"),
		strings.Contains(lower, "kimi-k2"),
		strings.Contains(lower, "qwen3"):
		return 256_000
	case strings.Contains(lower, "claude"),
		strings.Contains(lower, "o3"),
		strings.Contains(lower, "o4"):
		return 200_000
	default:
		return defaultContextWindowTokens
	}
}

// defaultProviderTTLSeconds returns the initial cache TTL baseline before runtime observations arrive.
func defaultProviderTTLSeconds(tool, model, api string) int {
	t := strings.ToLower(strings.TrimSpace(tool))
	m := strings.ToLower(strings.TrimSpace(model))
	a := strings.ToLower(strings.TrimSpace(api))

	switch {
	case t == "claude-code" || a == "anthropic-messages" || strings.Contains(m, "claude"):
		return 300
	case t == "codex" || strings.Contains(m, "gpt-5") || strings.Contains(m, "codex"):
		// Non-ZDR OpenAI/Codex accounts default to 24h retention; ZDR accounts tighten on first miss.
		return 43_200
	case strings.Contains(m, "gpt-4") || strings.HasPrefix(m, "o1") || strings.HasPrefix(m, "o3") || strings.HasPrefix(m, "o4"):
		return 600
	case t == "gemini" || t == "antigravity" || strings.Contains(m, "gemini"):
		return 3_600
	case strings.Contains(m, "deepseek"):
		return 3_600
	case t == "qwen" || t == "kimi" || strings.Contains(m, "qwen") || strings.Contains(m, "kimi"):
		return 300
	default:
		return 300
	}
}

func applyTTLSafetyMargin(ttlSeconds int) int {
	if ttlSeconds <= 30 {
		return ttlSeconds
	}
	margin := ttlSeconds / 10
	if margin < minTTLSafetyMarginSec {
		margin = minTTLSafetyMarginSec
	}
	if margin > maxTTLSafetyMarginSec {
		margin = maxTTLSafetyMarginSec
	}
	if ttlSeconds-margin < 30 {
		return 30
	}
	return ttlSeconds - margin
}

func resolveEffectiveTTLSeconds(profile cacheTTLProfile, rowObservedTTL int, tool, model, api string) (int, bool) {
	if rowObservedTTL > 0 {
		return applyTTLSafetyMargin(rowObservedTTL), false
	}
	if profile.ObservedTierTTLSeconds > 0 {
		return applyTTLSafetyMargin(profile.ObservedTierTTLSeconds), false
	}
	if profile.NoCacheDetected {
		return 0, true
	}
	if profile.EffectiveTTLSeconds > 0 {
		return applyTTLSafetyMargin(profile.EffectiveTTLSeconds), false
	}
	return applyTTLSafetyMargin(defaultProviderTTLSeconds(tool, model, api)), false
}

// cacheRotateThreshold computes the live context size at which rotating an expired session
// saves enough cold-write input tokens compared to re-bootstrapping from compact handoff context.
func cacheRotateThreshold(contextWindow, bootstrapTokens int64) int64 {
	if contextWindow <= 0 {
		contextWindow = defaultContextWindowTokens
	}
	ratioFloor := int64(float64(contextWindow) * cacheRotateWindowRatio)
	threshold := defaultCacheRotateTokens
	if ratioFloor > 0 && ratioFloor < threshold {
		threshold = ratioFloor
	}
	if threshold < minCacheRotateTokens {
		threshold = minCacheRotateTokens
	}
	if bootstrapTokens > 0 {
		fromBootstrap := int64(float64(bootstrapTokens) * cacheRotateBootstrapMult)
		if fromBootstrap > threshold {
			threshold = fromBootstrap
		}
	}
	capTokens := maxCacheRotateTokens
	halfWindow := contextWindow / 2
	if halfWindow > 0 && halfWindow < capTokens {
		capTokens = halfWindow
	}
	if threshold > capTokens && capTokens >= minCacheRotateTokens {
		threshold = capTokens
	}
	return threshold
}

func noCacheRotateThreshold(contextWindow int64) int64 {
	if contextWindow <= 0 {
		contextWindow = defaultContextWindowTokens
	}
	ratioCap := int64(float64(contextWindow) * noCacheRotateWindowRatio)
	threshold := defaultNoCacheRotateTokens
	if ratioCap > 0 && ratioCap < threshold {
		threshold = ratioCap
	}
	if threshold < minCacheRotateTokens {
		threshold = minCacheRotateTokens
	}
	return threshold
}

// evaluateBotCacheRotation decides whether a bot_home session should rotate before the next run
// based on expected cache expiry and live session context size.
func evaluateBotCacheRotation(row contextRow, profile cacheTTLProfile, execution agent.Execution, isRetry bool, now time.Time) string {
	if isRetry || strings.TrimSpace(row.SessionRef) == "" || strings.TrimSpace(row.PrefixHash) == "" {
		return ""
	}
	liveTokens := row.ContextTokens
	if liveTokens <= 0 {
		liveTokens = row.EstimatedTokens
	}
	if liveTokens <= 0 {
		return ""
	}
	contextWindow := resolveContextWindow(execution.Model, row.ContextWindow, configuredContextWindow(execution))
	api := ""
	if execution.ModelService != nil {
		api = execution.ModelService.API
	}
	effectiveTTL, noCache := resolveEffectiveTTLSeconds(profile, row.ObservedCacheTTLSeconds, execution.Tool, execution.Model, api)
	if noCache {
		if liveTokens >= noCacheRotateThreshold(contextWindow) {
			return rotationReasonNoCacheLimit
		}
		return ""
	}
	var lastAt time.Time
	if row.LastActivityAt != nil && !row.LastActivityAt.IsZero() {
		lastAt = *row.LastActivityAt
	} else if row.SessionUpdatedAt != nil && !row.SessionUpdatedAt.IsZero() {
		lastAt = *row.SessionUpdatedAt
	}
	if lastAt.IsZero() {
		return ""
	}
	idle := now.Sub(lastAt)
	if idle < minIdleForCacheRotation {
		return ""
	}
	if idle >= time.Duration(effectiveTTL)*time.Second && liveTokens >= cacheRotateThreshold(contextWindow, row.LastBootstrapTokens) {
		return rotationReasonCacheExpired
	}
	return ""
}
