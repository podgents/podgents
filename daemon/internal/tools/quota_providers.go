package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func (q *QuotaDetector) detectMiniMax(ctx context.Context, now time.Time) v1.ToolQuota {
	apiKey := firstNonEmptyString(q.env("MINIMAX_CODING_API_KEY"), q.env("MINIMAX_API_KEY"))
	if apiKey == "" {
		apiKey = q.readKeyFromJSON(filepath.Join(".minimax", "config.json"), "apiKey", "api_key")
	}
	if apiKey == "" {
		return unconfiguredQuota(string(MiniMaxCode), "minimax", now)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.MiniMaxUsageURL, nil)
	if err != nil {
		return unavailableQuota(string(MiniMaxCode), "minimax", v1.QuotaKindSubscription, "", "minimax_api", "request_failed", now)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")
	body, _, status, err := q.doRequest(req)
	if err != nil || status < 200 || status >= 300 {
		return unavailableQuota(string(MiniMaxCode), "minimax", v1.QuotaKindSubscription, "", "minimax_api", "minimax_probe_failed", now)
	}
	var payload struct {
		ModelRemains []struct {
			ModelName                 string  `json:"model_name"`
			CurrentIntervalTotalCount float64 `json:"current_interval_total_count"`
			CurrentIntervalUsageCount float64 `json:"current_interval_usage_count"`
			RemainsTime               int64   `json:"remains_time"`
			EndTime                   int64   `json:"end_time"`
		} `json:"model_remains"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || len(payload.ModelRemains) == 0 {
		return unavailableQuota(string(MiniMaxCode), "minimax", v1.QuotaKindSubscription, "", "minimax_api", "invalid_response", now)
	}
	entry := payload.ModelRemains[0]
	var windows []v1.QuotaWindow
	if entry.CurrentIntervalTotalCount > 0 {
		rem := entry.CurrentIntervalUsageCount
		used := entry.CurrentIntervalTotalCount - rem
		if used < 0 {
			used = 0
		}
		usedPct := clampPercent((used / entry.CurrentIntervalTotalCount) * 100.0)
		var resetsAt *time.Time
		if entry.EndTime > 0 {
			t := time.UnixMilli(entry.EndTime).UTC()
			if entry.EndTime < 1_000_000_000_000 {
				t = time.Unix(entry.EndTime, 0).UTC()
			}
			resetsAt = &t
		} else if entry.RemainsTime > 0 {
			t := now.Add(time.Duration(entry.RemainsTime) * time.Millisecond)
			resetsAt = &t
		}
		remPct := clampPercent(100.0 - usedPct)
		limit := entry.CurrentIntervalTotalCount
		windows = append(windows, v1.QuotaWindow{
			Key:              "5h",
			Label:            "5h",
			UsedPercent:      &usedPct,
			RemainingPercent: &remPct,
			Used:             &used,
			Limit:            &limit,
			Remaining:        &rem,
			Unit:             "prompts",
			ResetsAt:         resetsAt,
			WindowSeconds:    5 * 3600,
		})
	}
	return v1.ToolQuota{
		Tool:       string(MiniMaxCode),
		Provider:   "minimax",
		Kind:       v1.QuotaKindSubscription,
		Status:     deriveQuotaStatus(windows, nil),
		Windows:    windows,
		Source:     "minimax_api",
		DetectedAt: now,
	}
}

func (q *QuotaDetector) detectKimi(ctx context.Context, now time.Time) v1.ToolQuota {
	apiKey := firstNonEmptyString(q.env("MOONSHOT_API_KEY"), q.env("KIMI_API_KEY"))
	if apiKey == "" {
		apiKey = q.readKeyFromJSON(filepath.Join(".kimi", "credentials.json"), "api_key", "apiKey", "token")
	}
	if apiKey == "" {
		return unconfiguredQuota(string(Kimi), "moonshot", now)
	}
	if quota, ok := q.fetchMoonshotBalance(ctx, string(Kimi), apiKey, now); ok {
		return quota
	}
	return configuredAPIQuota(string(Kimi), "moonshot", "api_key", now)
}

func (q *QuotaDetector) detectGeneric(ctx context.Context, tool Tool, now time.Time) v1.ToolQuota {
	if zaiKey := firstNonEmptyString(q.env("ZAI_API_KEY"), q.env("ZHIPU_API_KEY")); zaiKey != "" {
		if quota, ok := q.fetchZaiQuota(ctx, string(tool), zaiKey, now); ok {
			return quota
		}
	}
	// Check tool-specific local auth files and known API env pairs.
	switch tool {
	case Pi:
		if quota, ok := q.detectPiLocalAuth(ctx, now); ok {
			return quota
		}
	case OpenCode:
		if quota, ok := q.detectOpenCodeAuth(ctx, now); ok {
			return quota
		}
	case Qwen:
		if apiQuota, ok := q.detectAPIProviderFromEnv(ctx, string(tool), now, "DASHSCOPE_API_KEY", "OPENAI_BASE_URL"); ok {
			return apiQuota
		}
	}
	for _, pair := range [][2]string{
		{"OPENROUTER_API_KEY", "https://openrouter.ai/api/v1"},
		{"DEEPSEEK_API_KEY", "https://api.deepseek.com"},
		{"SILICONFLOW_API_KEY", "https://api.siliconflow.cn/v1"},
		{"MOONSHOT_API_KEY", "https://api.moonshot.cn/v1"},
		{"OPENAI_API_KEY", "OPENAI_BASE_URL"},
		{"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL"},
	} {
		key := q.env(pair[0])
		if key == "" {
			continue
		}
		base := pair[1]
		if !strings.HasPrefix(base, "http") {
			base = q.env(base)
		}
		if quota, ok := q.probeKnownAPIBalance(ctx, string(tool), base, key, now); ok {
			return quota
		}
	}
	if local, ok := q.scanLocalToolUsage(string(tool), string(tool), now); ok {
		return local
	}
	return unconfiguredQuota(string(tool), "", now)
}

func (q *QuotaDetector) detectPiLocalAuth(ctx context.Context, now time.Time) (v1.ToolQuota, bool) {
	home := q.home()
	if home == "" {
		return v1.ToolQuota{}, false
	}
	raw, err := q.readFile(filepath.Join(home, ".pi", "agent", "auth.json"))
	if err == nil {
		var entries map[string]struct {
			Type    string `json:"type"`
			Key     string `json:"key"`
			Access  string `json:"access"`
			BaseURL string `json:"baseUrl"`
		}
		if json.Unmarshal(raw, &entries) == nil {
			for provider, entry := range entries {
				token := firstNonEmptyString(entry.Key, entry.Access)
				if token == "" {
					continue
				}
				if provider == "anthropic" && entry.Type == "oauth" {
					if quota, err := q.fetchClaudeOAuthUsage(ctx, token, "", now); err == nil {
						quota.Tool = string(Pi)
						return quota, true
					}
				}
				if quota, ok := q.probeKnownAPIBalance(ctx, string(Pi), firstNonEmptyString(entry.BaseURL, provider), token, now); ok {
					return quota, true
				}
			}
		}
	}
	if local, ok := q.scanLocalToolUsage(string(Pi), "pi", now); ok {
		return local, true
	}
	return v1.ToolQuota{}, false
}

func (q *QuotaDetector) detectOpenCodeAuth(ctx context.Context, now time.Time) (v1.ToolQuota, bool) {
	home := q.home()
	if home == "" {
		return v1.ToolQuota{}, false
	}
	raw, err := q.readFile(filepath.Join(home, ".local", "share", "opencode", "auth.json"))
	if err == nil {
		var entries map[string]struct {
			Type   string `json:"type"`
			Key    string `json:"key"`
			Access string `json:"access"`
		}
		if json.Unmarshal(raw, &entries) == nil {
			for provider, entry := range entries {
				token := firstNonEmptyString(entry.Key, entry.Access)
				if token == "" {
					continue
				}
				if quota, ok := q.probeKnownAPIBalance(ctx, string(OpenCode), provider, token, now); ok {
					return quota, true
				}
			}
		}
	}
	if local, ok := q.scanLocalToolUsage(string(OpenCode), "opencode", now); ok {
		return local, true
	}
	return v1.ToolQuota{}, false
}

func (q *QuotaDetector) detectAPIProviderFromEnv(ctx context.Context, tool string, now time.Time, keyEnv, baseEnv string) (v1.ToolQuota, bool) {
	key := q.env(keyEnv)
	if key == "" {
		return v1.ToolQuota{}, false
	}
	base := q.env(baseEnv)
	if quota, ok := q.probeKnownAPIBalance(ctx, tool, base, key, now); ok {
		return quota, true
	}
	if local, ok := q.scanLocalToolUsage(tool, "", now); ok {
		local.Kind = v1.QuotaKindAPICredit
		return local, true
	}
	return configuredAPIQuota(tool, inferProviderFromBase(base, keyEnv), "api_key", now), true
}

func (q *QuotaDetector) probeKnownAPIBalance(ctx context.Context, tool, baseOrProvider, key string, now time.Time) (v1.ToolQuota, bool) {
	lower := strings.ToLower(strings.TrimSpace(baseOrProvider))
	switch {
	case strings.Contains(lower, "openrouter"):
		return q.fetchOpenRouterCredits(ctx, tool, key, now)
	case strings.Contains(lower, "deepseek"):
		return q.fetchDeepSeekBalance(ctx, tool, key, now)
	case strings.Contains(lower, "moonshot") || strings.Contains(lower, "kimi"):
		return q.fetchMoonshotBalance(ctx, tool, key, now)
	case strings.Contains(lower, "siliconflow"):
		return q.fetchSiliconFlowBalance(ctx, tool, key, now)
	case strings.Contains(lower, "z.ai") || strings.Contains(lower, "bigmodel") || strings.Contains(lower, "zhipu"):
		return q.fetchZaiQuota(ctx, tool, key, now)
	case strings.Contains(lower, "minimax"):
		return q.detectMiniMaxWithKey(ctx, tool, key, now)
	default:
		return v1.ToolQuota{}, false
	}
}
