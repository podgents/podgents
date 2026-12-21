package run

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

// extractUsageObservation reads live context size, context window, first-step cache hit sample,
// and explicit cache TTL tier from a reported usage payload, degrading safely for older daemons.
func extractUsageObservation(usage *v1.Usage, toolCallCount int, prevContext int64) usageObservation {
	if usage == nil || usage.Completeness == "" || usage.Completeness == "missing" {
		return usageObservation{}
	}
	var out usageObservation
	if usage.ContextWindow != nil && *usage.ContextWindow > 0 {
		out.ContextWindow = *usage.ContextWindow
	}
	if usage.CacheTTLSeconds != nil && *usage.CacheTTLSeconds > 0 {
		out.ObservedTierTTLSeconds = int(*usage.CacheTTLSeconds)
	}
	if usage.ContextTokens != nil && *usage.ContextTokens > 0 {
		out.ContextTokens = *usage.ContextTokens
	} else if usage.InputTokens != nil && *usage.InputTokens > 0 {
		if toolCallCount <= 0 {
			out.ContextTokens = *usage.InputTokens
		} else {
			perStep := *usage.InputTokens / int64(toolCallCount+1)
			if prevContext > perStep {
				perStep = prevContext
			}
			out.ContextTokens = perStep
		}
	}
	if usage.InitialInputTokens != nil && *usage.InitialInputTokens > 0 {
		out.HasInitialSample = true
		out.InitialInputTokens = *usage.InitialInputTokens
		if usage.InitialCacheReadTokens != nil && *usage.InitialCacheReadTokens > 0 {
			out.InitialCacheReadTokens = *usage.InitialCacheReadTokens
		}
	} else if toolCallCount <= 0 && usage.InputTokens != nil && *usage.InputTokens > 0 {
		out.HasInitialSample = true
		out.InitialInputTokens = *usage.InputTokens
		if usage.CacheReadTokens != nil && *usage.CacheReadTokens > 0 {
			out.InitialCacheReadTokens = *usage.CacheReadTokens
		}
	}
	return out
}

func clampTTL(seconds int) int {
	if seconds < minLearnedTTLSeconds {
		return minLearnedTTLSeconds
	}
	if seconds > maxLearnedTTLSeconds {
		return maxLearnedTTLSeconds
	}
	return seconds
}

// updateCacheTTLProfile updates learned effective TTL bounds from a completed resumed turn's
// first-step cache telemetry. Misses shrink future expectations without triggering an immediate
// rotation on the freshly warmed cache.
func updateCacheTTLProfile(profile cacheTTLProfile, obs cacheProbeObservation, defaultTTL int) cacheTTLProfile {
	if obs.ObservedTierTTLSeconds > 0 {
		profile.ObservedTierTTLSeconds = obs.ObservedTierTTLSeconds
		profile.NoCacheDetected = false
		profile.ShortIdleZeroCacheStreak = 0
	}
	if !obs.IsResumed || !obs.HasInitialSample || obs.PrevContextTokens < minContextTokensForProbe || obs.IdleSeconds < 0 {
		return profile
	}
	if obs.InitialCacheReadTokens > 0 {
		profile.ShortIdleZeroCacheStreak = 0
		profile.NoCacheDetected = false
	}
	// Skip miss penalties when native runtime compaction significantly shrunk the live prompt.
	compacted := obs.InitialInputTokens > 0 && obs.InitialInputTokens < int64(float64(obs.PrevContextTokens)*compactionDropRatio)
	denom := obs.PrevContextTokens
	if obs.InitialInputTokens > 0 && obs.InitialInputTokens < denom {
		denom = obs.InitialInputTokens
	}
	if denom <= 0 {
		return profile
	}
	hitRatio := float64(obs.InitialCacheReadTokens) / float64(denom)

	current := profile.EffectiveTTLSeconds
	if current <= 0 {
		current = defaultTTL
	}
	if current <= 0 {
		current = 300
	}

	switch {
	case hitRatio >= probeHitRatioThreshold:
		profile.HitSamples++
		profile.ConsecutiveMisses = 0
		profile.ShortIdleZeroCacheStreak = 0
		profile.NoCacheDetected = false
		if obs.IdleSeconds > profile.MaxHitIdleSeconds {
			profile.MaxHitIdleSeconds = obs.IdleSeconds
		}
		if obs.IdleSeconds > current {
			profile.EffectiveTTLSeconds = clampTTL(obs.IdleSeconds)
		} else if profile.EffectiveTTLSeconds == 0 {
			profile.EffectiveTTLSeconds = clampTTL(current)
		}
		if profile.MinMissIdleSeconds > 0 && obs.IdleSeconds >= profile.MinMissIdleSeconds {
			profile.MinMissIdleSeconds = 0
		}

	case hitRatio < probeMissRatioThreshold:
		if obs.PrefixChanged || compacted {
			return profile
		}
		if obs.IdleSeconds <= shortIdleProbeWindowSec && obs.InitialCacheReadTokens == 0 {
			profile.ShortIdleZeroCacheStreak++
			if profile.ShortIdleZeroCacheStreak >= shortIdleZeroCacheLimit && profile.ObservedTierTTLSeconds == 0 {
				profile.NoCacheDetected = true
			}
			return profile
		}
		if obs.IdleSeconds <= shortIdleProbeWindowSec {
			return profile
		}
		profile.MissSamples++
		profile.ConsecutiveMisses++
		if profile.MinMissIdleSeconds == 0 || obs.IdleSeconds < profile.MinMissIdleSeconds {
			profile.MinMissIdleSeconds = obs.IdleSeconds
		}
		var target int
		if profile.MaxHitIdleSeconds > 0 && profile.MaxHitIdleSeconds < obs.IdleSeconds {
			if profile.ConsecutiveMisses >= 2 {
				target = max(profile.MaxHitIdleSeconds, obs.IdleSeconds*7/10)
			} else {
				target = (profile.MaxHitIdleSeconds + obs.IdleSeconds) / 2
			}
		} else if obs.IdleSeconds < current/2 || profile.HitSamples == 0 || profile.ConsecutiveMisses >= 2 {
			target = obs.IdleSeconds * 7 / 10
		} else {
			target = (current + obs.IdleSeconds*7/10) / 2
		}
		if target < current || profile.EffectiveTTLSeconds == 0 {
			profile.EffectiveTTLSeconds = clampTTL(target)
		}
	}
	return profile
}

func (s *Service) loadCacheTTLProfileTx(ctx context.Context, tx pgx.Tx, workspaceID, scopeKey, tool, model string) (cacheTTLProfile, error) {
	modelKey := modelProfileKey(model)
	p := cacheTTLProfile{
		WorkspaceID: workspaceID,
		ScopeKey:    scopeKey,
		Tool:        tool,
		Model:       modelKey,
	}
	err := tx.QueryRow(ctx, `
		SELECT effective_ttl_seconds, observed_tier_ttl_seconds,
		       max_hit_idle_seconds, min_miss_idle_seconds,
		       hit_samples, miss_samples, consecutive_misses,
		       short_idle_zero_cache_streak, no_cache_detected
		FROM agent_cache_ttl_profiles
		WHERE workspace_id = $1 AND scope_key = $2 AND tool = $3 AND model = $4`,
		workspaceID, scopeKey, tool, modelKey).Scan(
		&p.EffectiveTTLSeconds, &p.ObservedTierTTLSeconds,
		&p.MaxHitIdleSeconds, &p.MinMissIdleSeconds,
		&p.HitSamples, &p.MissSamples, &p.ConsecutiveMisses,
		&p.ShortIdleZeroCacheStreak, &p.NoCacheDetected,
	)
	if sqlkit.IsNotFound(err) {
		return p, nil
	}
	if err != nil {
		return cacheTTLProfile{}, unavailable()
	}
	return p, nil
}

func (s *Service) upsertCacheTTLProfileTx(ctx context.Context, tx pgx.Tx, p cacheTTLProfile, now time.Time) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO agent_cache_ttl_profiles (
			workspace_id, scope_key, tool, model,
			effective_ttl_seconds, observed_tier_ttl_seconds,
			max_hit_idle_seconds, min_miss_idle_seconds,
			hit_samples, miss_samples, consecutive_misses,
			short_idle_zero_cache_streak, no_cache_detected, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)
		ON CONFLICT (workspace_id, scope_key, tool, model) DO UPDATE
		SET effective_ttl_seconds = EXCLUDED.effective_ttl_seconds,
		    observed_tier_ttl_seconds = EXCLUDED.observed_tier_ttl_seconds,
		    max_hit_idle_seconds = EXCLUDED.max_hit_idle_seconds,
		    min_miss_idle_seconds = EXCLUDED.min_miss_idle_seconds,
		    hit_samples = EXCLUDED.hit_samples,
		    miss_samples = EXCLUDED.miss_samples,
		    consecutive_misses = EXCLUDED.consecutive_misses,
		    short_idle_zero_cache_streak = EXCLUDED.short_idle_zero_cache_streak,
		    no_cache_detected = EXCLUDED.no_cache_detected,
		    updated_at = EXCLUDED.updated_at`,
		p.WorkspaceID, p.ScopeKey, p.Tool, modelProfileKey(p.Model),
		p.EffectiveTTLSeconds, p.ObservedTierTTLSeconds,
		p.MaxHitIdleSeconds, p.MinMissIdleSeconds,
		p.HitSamples, p.MissSamples, p.ConsecutiveMisses,
		p.ShortIdleZeroCacheStreak, p.NoCacheDetected, now.UTC(),
	)
	if err != nil {
		return unavailable()
	}
	return nil
}
