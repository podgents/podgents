// Package botctx implements cache-aware session rotation policies, state digests,
// and dual-engine rolling context compaction for always-on Bot conversations.
package botctx

import (
	"strings"
	"time"
)

const (
	ReasonManualCompact        = "manual_compact"
	ReasonManualReset          = "manual_reset"
	ReasonOverflowRecovery     = "overflow_recovery"
	ReasonStaleSessionRecovery = "stale_session_recovery"
	ReasonConfigChanged        = "config_changed"
	ReasonContextPressure      = "context_pressure"
	ReasonIdleRefresh          = "idle_refresh"

	DefaultContextWindow           int64   = 128_000
	DefaultSoftRatio               float64 = 0.65
	DefaultHardRatio               float64 = 0.85
	DefaultMaxHealthyContextTokens int64   = 120_000
	MinSoftLimitTokens             int64   = 16_000
	DefaultMaxSessionTurns         int     = 60
	DefaultIdleRefreshMinutes      int     = 45
	MaxIdleRefreshMinutes          int     = 1440
	MaxConfiguredSoftLimitTokens   int     = 2_000_000
	IdleRotateMinContextRatio      float64 = 0.20
	IdleRotateMinTokensFloor       int64   = 16_000
	IdleRotateMinTurns             int     = 16
	MinTurnsBeforeSoftRotate       int     = 2
	DefaultKeepRecentAnchors       int     = 6
	ProactiveCompactMinUncovered   int     = 8
	ProactiveCompactForceUncovered int     = 16
	ProactiveCompactContextRatio   float64 = 0.45
	MaxSummaryRunes                int     = 3600
)

// ResolveContextWindow determines the model's context window from explicit catalog metadata
// or known model-family defaults.
func ResolveContextWindow(model string, configured int) int64 {
	if configured > 0 {
		return int64(configured)
	}
	lower := strings.ToLower(strings.TrimSpace(model))
	switch {
	case strings.Contains(lower, "gemini-2"),
		strings.Contains(lower, "gemini-3"),
		strings.Contains(lower, "gemini-1.5"),
		strings.Contains(lower, "gpt-4.1"):
		return 1_000_000
	case strings.Contains(lower, "gpt-5"),
		strings.Contains(lower, "codex"):
		return 400_000
	case strings.Contains(lower, "kimi-k2"),
		strings.Contains(lower, "qwen3"):
		return 256_000
	case strings.Contains(lower, "claude"),
		strings.Contains(lower, "o3"),
		strings.Contains(lower, "o4"):
		return 200_000
	default:
		return DefaultContextWindow
	}
}

// EffectiveSoftLimit computes the healthy session compaction threshold for a model context window.
func EffectiveSoftLimit(contextWindow int64, configuredSoftLimit int) int64 {
	if contextWindow <= 0 {
		contextWindow = DefaultContextWindow
	}
	hardCap := int64(float64(contextWindow) * DefaultHardRatio)
	if hardCap <= 0 {
		hardCap = contextWindow
	}
	if configuredSoftLimit > 0 {
		target := int64(configuredSoftLimit)
		if target > hardCap {
			target = hardCap
		}
		if target < MinSoftLimitTokens && hardCap >= MinSoftLimitTokens {
			target = MinSoftLimitTokens
		}
		return target
	}
	target := int64(float64(contextWindow) * DefaultSoftRatio)
	if target > DefaultMaxHealthyContextTokens {
		target = DefaultMaxHealthyContextTokens
	}
	if target < MinSoftLimitTokens && hardCap >= MinSoftLimitTokens {
		target = MinSoftLimitTokens
	}
	if target > hardCap {
		target = hardCap
	}
	return target
}

// RotationInput holds the facts needed to decide whether a Bot session should resume or rotate.
type RotationInput struct {
	SessionRef            string
	PendingRotationReason string
	AutoCompact           bool
	ContextWindow         int64
	SoftLimitTokens       int64
	ContextTokens         int64
	EstimatedDeltaTokens  int64
	TurnCount             int
	StoredConfigVersion   int
	CurrentConfigVersion  int
	StoredModel           string
	CurrentModel          string
	IdleRefreshMinutes    int
	LastActivityAt        time.Time
	Now                   time.Time
}

// RotationDecision reports whether the active Bot session should be rotated before the next run.
type RotationDecision struct {
	ShouldRotate bool
	Reason       string
}

// EvaluateRotation decides whether to resume the active session (preserving prompt cache)
// or seamlessly rotate to a fresh compacted session.
func EvaluateRotation(in RotationInput) RotationDecision {
	if reason := strings.TrimSpace(in.PendingRotationReason); reason != "" {
		return RotationDecision{ShouldRotate: true, Reason: reason}
	}
	if strings.TrimSpace(in.SessionRef) == "" {
		return RotationDecision{ShouldRotate: false}
	}
	if in.StoredConfigVersion > 0 && in.CurrentConfigVersion > 0 && in.StoredConfigVersion != in.CurrentConfigVersion {
		return RotationDecision{ShouldRotate: true, Reason: ReasonConfigChanged}
	}
	if strings.TrimSpace(in.StoredModel) != "" && strings.TrimSpace(in.CurrentModel) != "" &&
		!strings.EqualFold(strings.TrimSpace(in.StoredModel), strings.TrimSpace(in.CurrentModel)) {
		return RotationDecision{ShouldRotate: true, Reason: ReasonConfigChanged}
	}
	if !in.AutoCompact {
		return RotationDecision{ShouldRotate: false}
	}

	window := in.ContextWindow
	if window <= 0 {
		window = DefaultContextWindow
	}
	softLimit := in.SoftLimitTokens
	if softLimit <= 0 {
		softLimit = EffectiveSoftLimit(window, 0)
	}
	projected := in.ContextTokens
	if in.EstimatedDeltaTokens > 0 {
		projected += in.EstimatedDeltaTokens
	}

	// Hard overflow guard applies immediately regardless of turn count.
	hardThreshold := int64(float64(window) * DefaultHardRatio)
	if hardThreshold > 0 && projected >= hardThreshold {
		return RotationDecision{ShouldRotate: true, Reason: ReasonContextPressure}
	}

	// Soft pressure rotates after at least two turns so a single heavy turn does not thrash cache.
	if (in.TurnCount >= MinTurnsBeforeSoftRotate && projected >= softLimit) ||
		in.TurnCount >= DefaultMaxSessionTurns {
		return RotationDecision{ShouldRotate: true, Reason: ReasonContextPressure}
	}

	// Idle refresh rotates once the provider prompt cache has likely expired and enough context accumulated.
	if in.IdleRefreshMinutes > 0 && !in.LastActivityAt.IsZero() && !in.Now.IsZero() {
		idleWindow := time.Duration(in.IdleRefreshMinutes) * time.Minute
		if in.Now.Sub(in.LastActivityAt) >= idleWindow {
			idleMinTokens := int64(float64(softLimit) * IdleRotateMinContextRatio)
			if idleMinTokens < IdleRotateMinTokensFloor && softLimit >= IdleRotateMinTokensFloor {
				idleMinTokens = IdleRotateMinTokensFloor
			}
			if in.ContextTokens >= idleMinTokens || in.TurnCount >= IdleRotateMinTurns {
				return RotationDecision{ShouldRotate: true, Reason: ReasonIdleRefresh}
			}
		}
	}

	return RotationDecision{ShouldRotate: false}
}

// ProactiveCompactInput determines whether background rolling compaction should pre-warm the summary.
type ProactiveCompactInput struct {
	AutoCompact       bool
	UncoveredMessages int
	ContextTokens     int64
	SoftLimitTokens   int64
	TurnCount         int
}

// ShouldProactivelyCompact reports whether enough uncovered conversation has accumulated
// to update the rolling summary asynchronously before a session rotation occurs.
func ShouldProactivelyCompact(in ProactiveCompactInput) bool {
	if !in.AutoCompact || in.UncoveredMessages < ProactiveCompactMinUncovered {
		return false
	}
	if in.UncoveredMessages >= ProactiveCompactForceUncovered {
		return true
	}
	if in.TurnCount >= 12 {
		return true
	}
	if in.SoftLimitTokens > 0 && in.ContextTokens >= int64(float64(in.SoftLimitTokens)*ProactiveCompactContextRatio) {
		return true
	}
	return false
}
