package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func (q *QuotaDetector) detectMiniMaxWithKey(ctx context.Context, tool, apiKey string, now time.Time) (v1.ToolQuota, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.MiniMaxUsageURL, nil)
	if err != nil {
		return v1.ToolQuota{}, false
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	body, _, status, err := q.doRequest(req)
	if err != nil || status < 200 || status >= 300 {
		return v1.ToolQuota{}, false
	}
	var payload struct {
		ModelRemains []struct {
			CurrentIntervalTotalCount float64 `json:"current_interval_total_count"`
			CurrentIntervalUsageCount float64 `json:"current_interval_usage_count"`
		} `json:"model_remains"`
	}
	if json.Unmarshal(body, &payload) != nil || len(payload.ModelRemains) == 0 {
		return v1.ToolQuota{}, false
	}
	entry := payload.ModelRemains[0]
	if entry.CurrentIntervalTotalCount <= 0 {
		return v1.ToolQuota{}, false
	}
	rem := entry.CurrentIntervalUsageCount
	used := entry.CurrentIntervalTotalCount - rem
	if used < 0 {
		used = 0
	}
	usedPct := clampPercent((used / entry.CurrentIntervalTotalCount) * 100.0)
	win := percentWindow("5h", "5h", usedPct, "", 5*3600)
	return v1.ToolQuota{
		Tool:       tool,
		Provider:   "minimax",
		Kind:       v1.QuotaKindSubscription,
		Status:     deriveQuotaStatus([]v1.QuotaWindow{win}, nil),
		Windows:    []v1.QuotaWindow{win},
		Source:     "minimax_api",
		DetectedAt: now,
	}, true
}

func (q *QuotaDetector) fetchOpenRouterCredits(ctx context.Context, tool, apiKey string, now time.Time) (v1.ToolQuota, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.OpenRouterCredit, nil)
	if err != nil {
		return v1.ToolQuota{}, false
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	body, _, status, err := q.doRequest(req)
	if err != nil || status < 200 || status >= 300 {
		return v1.ToolQuota{}, false
	}
	var credits struct {
		Data struct {
			TotalCredits float64 `json:"total_credits"`
			TotalUsage   float64 `json:"total_usage"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &credits) != nil {
		return v1.ToolQuota{}, false
	}
	limit := credits.Data.TotalCredits
	used := credits.Data.TotalUsage
	rem := limit - used
	if rem < 0 {
		rem = 0
	}
	balance := &v1.QuotaBalance{Amount: rem, Limit: &limit, Used: &used, Currency: "USD"}
	var windows []v1.QuotaWindow
	if limit > 0 {
		usedPct := clampPercent((used / limit) * 100.0)
		win := percentWindow("fixed", "Credit", usedPct, "", 0)
		win.Used = &used
		win.Limit = &limit
		win.Remaining = &rem
		win.Unit = "usd"
		windows = append(windows, win)
	}
	return v1.ToolQuota{
		Tool:       tool,
		Provider:   "openrouter",
		Kind:       v1.QuotaKindAPICredit,
		Status:     deriveQuotaStatus(windows, balance),
		Windows:    windows,
		Balance:    balance,
		Source:     "provider_balance",
		DetectedAt: now,
	}, true
}

func (q *QuotaDetector) fetchDeepSeekBalance(ctx context.Context, tool, apiKey string, now time.Time) (v1.ToolQuota, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.DeepSeekBalanceURL, nil)
	if err != nil {
		return v1.ToolQuota{}, false
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	body, _, status, err := q.doRequest(req)
	if err != nil || status < 200 || status >= 300 {
		return v1.ToolQuota{}, false
	}
	var payload struct {
		IsAvailable  bool `json:"is_available"`
		BalanceInfos []struct {
			Currency     string `json:"currency"`
			TotalBalance string `json:"total_balance"`
		} `json:"balance_infos"`
	}
	if json.Unmarshal(body, &payload) != nil || len(payload.BalanceInfos) == 0 {
		return v1.ToolQuota{}, false
	}
	info := payload.BalanceInfos[0]
	amount, _ := strconv.ParseFloat(info.TotalBalance, 64)
	balance := &v1.QuotaBalance{Amount: amount, Currency: firstNonEmptyString(info.Currency, "CNY")}
	st := v1.QuotaStatusOK
	if !payload.IsAvailable || amount <= 0 {
		st = v1.QuotaStatusExhausted
	}
	return v1.ToolQuota{
		Tool:       tool,
		Provider:   "deepseek",
		Kind:       v1.QuotaKindAPICredit,
		Status:     st,
		Windows:    []v1.QuotaWindow{},
		Balance:    balance,
		Source:     "provider_balance",
		DetectedAt: now,
	}, true
}

func (q *QuotaDetector) fetchMoonshotBalance(ctx context.Context, tool, apiKey string, now time.Time) (v1.ToolQuota, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.MoonshotBalanceURL, nil)
	if err != nil {
		return v1.ToolQuota{}, false
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	body, _, status, err := q.doRequest(req)
	if err != nil || status < 200 || status >= 300 {
		return v1.ToolQuota{}, false
	}
	var payload struct {
		Data struct {
			AvailableBalance float64 `json:"available_balance"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return v1.ToolQuota{}, false
	}
	balance := &v1.QuotaBalance{Amount: payload.Data.AvailableBalance, Currency: "CNY"}
	return v1.ToolQuota{
		Tool:       tool,
		Provider:   "moonshot",
		Kind:       v1.QuotaKindAPICredit,
		Status:     deriveQuotaStatus(nil, balance),
		Windows:    []v1.QuotaWindow{},
		Balance:    balance,
		Source:     "provider_balance",
		DetectedAt: now,
	}, true
}

func (q *QuotaDetector) fetchSiliconFlowBalance(ctx context.Context, tool, apiKey string, now time.Time) (v1.ToolQuota, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.SiliconFlowUserURL, nil)
	if err != nil {
		return v1.ToolQuota{}, false
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	body, _, status, err := q.doRequest(req)
	if err != nil || status < 200 || status >= 300 {
		return v1.ToolQuota{}, false
	}
	var payload struct {
		Data struct {
			TotalBalance string `json:"totalBalance"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return v1.ToolQuota{}, false
	}
	amount, err := strconv.ParseFloat(payload.Data.TotalBalance, 64)
	if err != nil {
		return v1.ToolQuota{}, false
	}
	balance := &v1.QuotaBalance{Amount: amount, Currency: "CNY"}
	return v1.ToolQuota{
		Tool:       tool,
		Provider:   "siliconflow",
		Kind:       v1.QuotaKindAPICredit,
		Status:     deriveQuotaStatus(nil, balance),
		Windows:    []v1.QuotaWindow{},
		Balance:    balance,
		Source:     "provider_balance",
		DetectedAt: now,
	}, true
}

func (q *QuotaDetector) fetchZaiQuota(ctx context.Context, tool, apiKey string, now time.Time) (v1.ToolQuota, bool) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.ZaiQuotaURL, nil)
	if err != nil {
		return v1.ToolQuota{}, false
	}
	req.Header.Set("Authorization", apiKey)
	req.Header.Set("Accept", "application/json")
	body, _, status, err := q.doRequest(req)
	if err != nil || status < 200 || status >= 300 {
		return v1.ToolQuota{}, false
	}
	var payload struct {
		Data struct {
			Limits []struct {
				Type          string  `json:"type"`
				Percentage    float64 `json:"percentage"`
				CurrentValue  float64 `json:"currentValue"`
				Usage         float64 `json:"usage"`
				Remaining     float64 `json:"remaining"`
				NextResetTime int64   `json:"nextResetTime"`
			} `json:"limits"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &payload) != nil || len(payload.Data.Limits) == 0 {
		return v1.ToolQuota{}, false
	}
	windows := make([]v1.QuotaWindow, 0, len(payload.Data.Limits))
	for _, item := range payload.Data.Limits {
		key := "5h"
		label := "5h"
		var span int64 = 5 * 3600
		if strings.Contains(strings.ToUpper(item.Type), "TIME") {
			key = "7d"
			label = "7d"
			span = 7 * 24 * 3600
		}
		win := percentWindow(key, label, item.Percentage, "", span)
		if item.NextResetTime > 0 {
			t := time.UnixMilli(item.NextResetTime).UTC()
			if item.NextResetTime < 1_000_000_000_000 {
				t = time.Unix(item.NextResetTime, 0).UTC()
			}
			win.ResetsAt = &t
		}
		windows = append(windows, win)
	}
	return v1.ToolQuota{
		Tool:       tool,
		Provider:   "zhipu",
		Kind:       v1.QuotaKindSubscription,
		Status:     deriveQuotaStatus(windows, nil),
		Windows:    windows,
		Source:     "provider_balance",
		DetectedAt: now,
	}, true
}
