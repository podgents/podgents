package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func (q *QuotaDetector) detectClaude(ctx context.Context, now time.Time) v1.ToolQuota {
	token, plan := q.claudeOAuthToken(ctx)
	if token != "" {
		quota, err := q.fetchClaudeOAuthUsage(ctx, token, plan, now)
		if err == nil {
			return quota
		}
		if fallback, ok := q.detectAPIProviderFromEnv(ctx, string(ClaudeCode), now, "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL"); ok {
			return fallback
		}
		if local, ok := q.scanLocalToolUsage(string(ClaudeCode), "anthropic", now); ok {
			local.Detail = "oauth_probe_failed"
			return local
		}
		return unavailableQuota(string(ClaudeCode), "anthropic", v1.QuotaKindSubscription, plan, "oauth_usage", "oauth_probe_failed", now)
	}
	if apiQuota, ok := q.detectAPIProviderFromEnv(ctx, string(ClaudeCode), now, "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL"); ok {
		return apiQuota
	}
	if local, ok := q.scanLocalToolUsage(string(ClaudeCode), "anthropic", now); ok {
		return local
	}
	return unconfiguredQuota(string(ClaudeCode), "anthropic", now)
}

func (q *QuotaDetector) claudeOAuthToken(ctx context.Context) (token, plan string) {
	if envToken := q.env("CLAUDE_CODE_OAUTH_TOKEN"); envToken != "" {
		return envToken, ""
	}
	if q.KeychainRead != nil {
		if raw, err := q.KeychainRead(ctx, "Claude Code-credentials"); err == nil && raw != "" {
			if tok, tier := parseClaudeCredentialsJSON([]byte(raw)); tok != "" {
				return tok, tier
			}
		}
	}
	if home := q.home(); home != "" {
		if data, err := q.readFile(filepath.Join(home, ".claude", ".credentials.json")); err == nil {
			if tok, tier := parseClaudeCredentialsJSON(data); tok != "" {
				return tok, tier
			}
		}
	}
	return "", ""
}

func parseClaudeCredentialsJSON(raw []byte) (token, plan string) {
	var doc struct {
		ClaudeAiOauth struct {
			AccessToken      string `json:"accessToken"`
			SubscriptionType string `json:"subscriptionType"`
			RateLimitTier    string `json:"rateLimitTier"`
		} `json:"claudeAiOauth"`
		AccessToken string `json:"accessToken"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return "", ""
	}
	token = strings.TrimSpace(doc.ClaudeAiOauth.AccessToken)
	if token == "" {
		token = strings.TrimSpace(doc.AccessToken)
	}
	plan = strings.TrimSpace(firstNonEmptyString(doc.ClaudeAiOauth.SubscriptionType, doc.ClaudeAiOauth.RateLimitTier))
	return token, plan
}

func (q *QuotaDetector) fetchClaudeOAuthUsage(ctx context.Context, token, plan string, now time.Time) (v1.ToolQuota, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.ClaudeUsageURL, nil)
	if err != nil {
		return v1.ToolQuota{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("Accept", "application/json")
	body, _, status, err := q.doRequest(req)
	if err != nil || status < 200 || status >= 300 {
		if err == nil {
			err = fmt.Errorf("http %d", status)
		}
		return v1.ToolQuota{}, err
	}
	var payload struct {
		FiveHour *struct {
			Utilization *float64 `json:"utilization"`
			ResetsAt    string   `json:"resets_at"`
		} `json:"five_hour"`
		SevenDay *struct {
			Utilization *float64 `json:"utilization"`
			ResetsAt    string   `json:"resets_at"`
		} `json:"seven_day"`
		SevenDaySonnet *struct {
			Utilization *float64 `json:"utilization"`
			ResetsAt    string   `json:"resets_at"`
		} `json:"seven_day_sonnet"`
		SevenDayOpus *struct {
			Utilization *float64 `json:"utilization"`
			ResetsAt    string   `json:"resets_at"`
		} `json:"seven_day_opus"`
		ExtraUsage *struct {
			IsEnabled    bool     `json:"is_enabled"`
			MonthlyLimit *float64 `json:"monthly_limit"`
			UsedCredits  *float64 `json:"used_credits"`
			Utilization  *float64 `json:"utilization"`
		} `json:"extra_usage"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return v1.ToolQuota{}, err
	}
	windows := make([]v1.QuotaWindow, 0, 4)
	if payload.FiveHour != nil && payload.FiveHour.Utilization != nil {
		windows = append(windows, percentWindow("5h", "5h", *payload.FiveHour.Utilization, payload.FiveHour.ResetsAt, 5*3600))
	}
	if payload.SevenDay != nil && payload.SevenDay.Utilization != nil {
		windows = append(windows, percentWindow("7d", "7d", *payload.SevenDay.Utilization, payload.SevenDay.ResetsAt, 7*24*3600))
	}
	if payload.SevenDaySonnet != nil && payload.SevenDaySonnet.Utilization != nil {
		windows = append(windows, percentWindow("7d_sonnet", "Sonnet 7d", *payload.SevenDaySonnet.Utilization, payload.SevenDaySonnet.ResetsAt, 7*24*3600))
	}
	if payload.SevenDayOpus != nil && payload.SevenDayOpus.Utilization != nil {
		windows = append(windows, percentWindow("7d_opus", "Opus 7d", *payload.SevenDayOpus.Utilization, payload.SevenDayOpus.ResetsAt, 7*24*3600))
	}
	var balance *v1.QuotaBalance
	if payload.ExtraUsage != nil && payload.ExtraUsage.IsEnabled && payload.ExtraUsage.MonthlyLimit != nil && payload.ExtraUsage.UsedCredits != nil {
		limit := *payload.ExtraUsage.MonthlyLimit / 100.0
		used := *payload.ExtraUsage.UsedCredits / 100.0
		rem := limit - used
		if rem < 0 {
			rem = 0
		}
		balance = &v1.QuotaBalance{Amount: rem, Limit: &limit, Used: &used, Currency: "USD"}
	}
	return v1.ToolQuota{
		Tool:       string(ClaudeCode),
		Provider:   "anthropic",
		Kind:       v1.QuotaKindSubscription,
		Plan:       plan,
		Status:     deriveQuotaStatus(windows, balance),
		Windows:    windows,
		Balance:    balance,
		Source:     "oauth_usage",
		DetectedAt: now,
	}, nil
}

func (q *QuotaDetector) detectCodex(ctx context.Context, now time.Time) v1.ToolQuota {
	token, accountID, apiKey := q.codexCredentials(ctx)
	if token != "" {
		quota, err := q.fetchCodexUsage(ctx, token, accountID, now)
		if err == nil {
			return quota
		}
		if local, ok := q.scanLocalToolUsage(string(Codex), "openai", now); ok {
			local.Detail = "wham_probe_failed"
			return local
		}
		return unavailableQuota(string(Codex), "openai", v1.QuotaKindSubscription, "", "wham_usage", "wham_probe_failed", now)
	}
	if apiKey != "" {
		if base := q.codexBaseURL(); base != "" {
			if apiQuota, ok := q.probeKnownAPIBalance(ctx, string(Codex), base, apiKey, now); ok {
				return apiQuota
			}
		}
		if local, ok := q.scanLocalToolUsage(string(Codex), "openai", now); ok {
			local.Kind = v1.QuotaKindAPICredit
			return local
		}
		return configuredAPIQuota(string(Codex), "openai", "api_key", now)
	}
	if apiQuota, ok := q.detectAPIProviderFromEnv(ctx, string(Codex), now, "OPENAI_API_KEY", "OPENAI_BASE_URL"); ok {
		return apiQuota
	}
	if local, ok := q.scanLocalToolUsage(string(Codex), "openai", now); ok {
		return local
	}
	return unconfiguredQuota(string(Codex), "openai", now)
}

func (q *QuotaDetector) codexCredentials(ctx context.Context) (accessToken, accountID, apiKey string) {
	var raw []byte
	if home := q.home(); home != "" {
		if data, err := q.readFile(filepath.Join(home, ".codex", "auth.json")); err == nil {
			raw = data
		}
	}
	if len(raw) == 0 && q.KeychainRead != nil {
		if kc, err := q.KeychainRead(ctx, "Codex Auth"); err == nil && kc != "" {
			raw = []byte(kc)
		}
	}
	if len(raw) > 0 {
		var doc struct {
			OpenAIAPIKey string `json:"OPENAI_API_KEY"`
			Tokens       struct {
				AccessToken string `json:"access_token"`
				AccountID   string `json:"account_id"`
			} `json:"tokens"`
		}
		if json.Unmarshal(raw, &doc) == nil {
			accessToken = strings.TrimSpace(doc.Tokens.AccessToken)
			accountID = strings.TrimSpace(doc.Tokens.AccountID)
			apiKey = strings.TrimSpace(doc.OpenAIAPIKey)
		}
	}
	if apiKey == "" {
		apiKey = q.env("OPENAI_API_KEY")
	}
	return accessToken, accountID, apiKey
}

func (q *QuotaDetector) codexBaseURL() string {
	if base := q.env("OPENAI_BASE_URL"); base != "" {
		return base
	}
	if home := q.home(); home != "" {
		if raw, err := q.readFile(filepath.Join(home, ".codex", "config.toml")); err == nil {
			for _, line := range strings.Split(string(raw), "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.HasPrefix(trimmed, "base_url") {
					if idx := strings.Index(trimmed, "="); idx >= 0 {
						val := strings.Trim(strings.TrimSpace(trimmed[idx+1:]), `"'`)
						if val != "" {
							return val
						}
					}
				}
			}
		}
	}
	return ""
}

func (q *QuotaDetector) fetchCodexUsage(ctx context.Context, token, accountID string, now time.Time) (v1.ToolQuota, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.CodexUsageURL, nil)
	if err != nil {
		return v1.ToolQuota{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if accountID != "" {
		req.Header.Set("ChatGPT-Account-Id", accountID)
	}
	req.Header.Set("Accept", "application/json")
	body, _, status, err := q.doRequest(req)
	if err != nil || status < 200 || status >= 300 {
		if err == nil {
			err = fmt.Errorf("http %d", status)
		}
		return v1.ToolQuota{}, err
	}
	var payload struct {
		PlanType  string `json:"plan_type"`
		RateLimit *struct {
			PrimaryWindow   *codexWindow `json:"primary_window"`
			SecondaryWindow *codexWindow `json:"secondary_window"`
		} `json:"rate_limit"`
		CodeReviewRateLimit *struct {
			PrimaryWindow *codexWindow `json:"primary_window"`
		} `json:"code_review_rate_limit"`
		Credits *struct {
			HasCredits bool     `json:"has_credits"`
			Unlimited  bool     `json:"unlimited"`
			Balance    *float64 `json:"balance"`
		} `json:"credits"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return v1.ToolQuota{}, err
	}
	windows := make([]v1.QuotaWindow, 0, 3)
	if payload.RateLimit != nil {
		if w := payload.RateLimit.PrimaryWindow; w != nil {
			key, label := codexWindowKey(w.LimitWindowSeconds, "5h")
			windows = append(windows, percentWindowFromUnix(key, label, w.UsedPercent, w.ResetAt, w.LimitWindowSeconds))
		}
		if w := payload.RateLimit.SecondaryWindow; w != nil {
			key, label := codexWindowKey(w.LimitWindowSeconds, "7d")
			windows = append(windows, percentWindowFromUnix(key, label, w.UsedPercent, w.ResetAt, w.LimitWindowSeconds))
		}
	}
	if payload.CodeReviewRateLimit != nil && payload.CodeReviewRateLimit.PrimaryWindow != nil {
		w := payload.CodeReviewRateLimit.PrimaryWindow
		windows = append(windows, percentWindowFromUnix("code_review", "Review", w.UsedPercent, w.ResetAt, w.LimitWindowSeconds))
	}
	var balance *v1.QuotaBalance
	if payload.Credits != nil && (payload.Credits.HasCredits || payload.Credits.Unlimited || payload.Credits.Balance != nil) {
		amount := 0.0
		if payload.Credits.Balance != nil {
			amount = *payload.Credits.Balance
		}
		balance = &v1.QuotaBalance{
			Amount:    amount,
			Currency:  "USD",
			Unlimited: payload.Credits.Unlimited,
		}
	}
	return v1.ToolQuota{
		Tool:       string(Codex),
		Provider:   "openai",
		Kind:       v1.QuotaKindSubscription,
		Plan:       strings.TrimSpace(payload.PlanType),
		Status:     deriveQuotaStatus(windows, balance),
		Windows:    windows,
		Balance:    balance,
		Source:     "wham_usage",
		DetectedAt: now,
	}, nil
}

type codexWindow struct {
	UsedPercent        float64 `json:"used_percent"`
	LimitWindowSeconds int64   `json:"limit_window_seconds"`
	ResetAt            int64   `json:"reset_at"`
}

func codexWindowKey(seconds int64, fallback string) (string, string) {
	switch {
	case seconds == 18000:
		return "5h", "5h"
	case seconds == 604800:
		return "7d", "7d"
	case seconds > 0 && seconds < 86400:
		label := strconv.FormatInt(seconds/3600, 10) + "h"
		return label, label
	case seconds >= 86400:
		label := strconv.FormatInt(seconds/86400, 10) + "d"
		return label, label
	default:
		return fallback, fallback
	}
}
