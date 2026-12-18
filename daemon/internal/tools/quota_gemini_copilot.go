package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func (q *QuotaDetector) detectGemini(ctx context.Context, tool Tool, now time.Time) v1.ToolQuota {
	home := q.home()
	var token string
	if home != "" {
		paths := []string{filepath.Join(home, ".gemini", "oauth_creds.json")}
		if tool == Antigravity {
			paths = append([]string{
				filepath.Join(home, ".gemini", "antigravity", "oauth_creds.json"),
			}, paths...)
		}
		for _, path := range paths {
			if raw, err := q.readFile(path); err == nil {
				var creds struct {
					AccessToken string `json:"access_token"`
				}
				if json.Unmarshal(raw, &creds) == nil && strings.TrimSpace(creds.AccessToken) != "" {
					token = strings.TrimSpace(creds.AccessToken)
					break
				}
			}
		}
	}
	if token != "" {
		if quota, err := q.fetchGeminiQuota(ctx, tool, token, now); err == nil {
			return quota
		}
		if local, ok := q.scanLocalToolUsage(string(tool), "google", now); ok {
			local.Detail = "cloudcode_probe_failed"
			return local
		}
		return unavailableQuota(string(tool), "google", v1.QuotaKindSubscription, "", "cloudcode_quota", "cloudcode_probe_failed", now)
	}
	if q.env("GEMINI_API_KEY") != "" || q.env("GOOGLE_API_KEY") != "" {
		if local, ok := q.scanLocalToolUsage(string(tool), "google", now); ok {
			local.Kind = v1.QuotaKindAPICredit
			return local
		}
		return configuredAPIQuota(string(tool), "google", "api_key", now)
	}
	if local, ok := q.scanLocalToolUsage(string(tool), "google", now); ok {
		return local
	}
	return unconfiguredQuota(string(tool), "google", now)
}

func (q *QuotaDetector) fetchGeminiQuota(ctx context.Context, tool Tool, token string, now time.Time) (v1.ToolQuota, error) {
	projectID := ""
	plan := ""
	if q.GeminiLoadURL != "" {
		loadReq, err := http.NewRequestWithContext(ctx, http.MethodPost, q.GeminiLoadURL, bytes.NewBufferString(`{"metadata":{"ideType":"IDE_UNSPECIFIED","platform":"PLATFORM_UNSPECIFIED","pluginType":"GEMINI"}}`))
		if err == nil {
			loadReq.Header.Set("Authorization", "Bearer "+token)
			loadReq.Header.Set("Content-Type", "application/json")
			if body, _, status, err := q.doRequest(loadReq); err == nil && status >= 200 && status < 300 {
				var loadResp struct {
					CloudaicompanionProject string `json:"cloudaicompanionProject"`
					CurrentTier             *struct {
						ID   string `json:"id"`
						Name string `json:"name"`
					} `json:"currentTier"`
				}
				if json.Unmarshal(body, &loadResp) == nil {
					projectID = strings.TrimSpace(loadResp.CloudaicompanionProject)
					if loadResp.CurrentTier != nil {
						plan = strings.TrimSpace(firstNonEmptyString(loadResp.CurrentTier.Name, loadResp.CurrentTier.ID))
					}
				}
			}
		}
	}
	reqBody := `{}`
	if projectID != "" {
		reqBody = fmt.Sprintf(`{"project":%q}`, projectID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, q.GeminiQuotaURL, bytes.NewBufferString(reqBody))
	if err != nil {
		return v1.ToolQuota{}, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	body, _, status, err := q.doRequest(req)
	if err != nil || status < 200 || status >= 300 {
		if err == nil {
			err = fmt.Errorf("http %d", status)
		}
		return v1.ToolQuota{}, err
	}
	var payload struct {
		Buckets []struct {
			ModelID           string   `json:"modelId"`
			RemainingFraction *float64 `json:"remainingFraction"`
			ResetTime         string   `json:"resetTime"`
		} `json:"buckets"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return v1.ToolQuota{}, err
	}
	if len(payload.Buckets) == 0 {
		return v1.ToolQuota{}, fmt.Errorf("no quota buckets")
	}
	// Group buckets into representative windows (pro / flash / overall) sorted by lowest remaining.
	sort.Slice(payload.Buckets, func(i, j int) bool {
		li, lj := 1.0, 1.0
		if payload.Buckets[i].RemainingFraction != nil {
			li = *payload.Buckets[i].RemainingFraction
		}
		if payload.Buckets[j].RemainingFraction != nil {
			lj = *payload.Buckets[j].RemainingFraction
		}
		return li < lj
	})
	windows := make([]v1.QuotaWindow, 0, 3)
	for i, bucket := range payload.Buckets {
		if i >= 3 || bucket.RemainingFraction == nil {
			break
		}
		remPct := clampPercent(*bucket.RemainingFraction * 100.0)
		usedPct := clampPercent(100.0 - remPct)
		label := strings.TrimSpace(bucket.ModelID)
		if label == "" {
			label = fmt.Sprintf("bucket_%d", i+1)
		}
		windows = append(windows, percentWindow(label, label, usedPct, bucket.ResetTime, 24*3600))
	}
	return v1.ToolQuota{
		Tool:       string(tool),
		Provider:   "google",
		Kind:       v1.QuotaKindSubscription,
		Plan:       plan,
		Status:     deriveQuotaStatus(windows, nil),
		Windows:    windows,
		Source:     "cloudcode_quota",
		DetectedAt: now,
	}, nil
}

func (q *QuotaDetector) detectCopilot(ctx context.Context, now time.Time) v1.ToolQuota {
	token := firstNonEmptyString(q.env("COPILOT_GITHUB_TOKEN"), q.env("GH_TOKEN"), q.env("GITHUB_TOKEN"))
	if token == "" {
		if home := q.home(); home != "" {
			for _, candidate := range []string{
				filepath.Join(home, ".config", "github-copilot", "hosts.json"),
				filepath.Join(home, ".config", "github-copilot", "apps.json"),
				filepath.Join(home, ".copilot", "config.json"),
			} {
				if raw, err := q.readFile(candidate); err == nil {
					if tok := parseGitHubCopilotToken(raw); tok != "" {
						token = tok
						break
					}
				}
			}
		}
	}
	if token == "" {
		return unconfiguredQuota(string(Copilot), "github", now)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.CopilotUsageURL, nil)
	if err != nil {
		return unavailableQuota(string(Copilot), "github", v1.QuotaKindSubscription, "", "copilot_api", "request_failed", now)
	}
	req.Header.Set("Authorization", "token "+token)
	req.Header.Set("Accept", "application/json")
	body, _, status, err := q.doRequest(req)
	if err != nil || status < 200 || status >= 300 {
		return unavailableQuota(string(Copilot), "github", v1.QuotaKindSubscription, "", "copilot_api", "copilot_probe_failed", now)
	}
	var payload struct {
		CopilotPlan    string `json:"copilot_plan"`
		QuotaResetDate string `json:"quota_reset_date"`
		QuotaSnapshots map[string]struct {
			Entitlement      float64 `json:"entitlement"`
			Remaining        float64 `json:"remaining"`
			PercentRemaining float64 `json:"percent_remaining"`
			Unlimited        bool    `json:"unlimited"`
		} `json:"quota_snapshots"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return unavailableQuota(string(Copilot), "github", v1.QuotaKindSubscription, "", "copilot_api", "invalid_response", now)
	}
	windows := make([]v1.QuotaWindow, 0, 2)
	for _, key := range []string{"premium_interactions", "chat"} {
		snap, ok := payload.QuotaSnapshots[key]
		if !ok || snap.Unlimited {
			continue
		}
		usedPct := clampPercent(100.0 - snap.PercentRemaining)
		label := "Premium"
		if key == "chat" {
			label = "Chat"
		}
		win := percentWindow(key, label, usedPct, payload.QuotaResetDate, 30*24*3600)
		if snap.Entitlement > 0 {
			ent := snap.Entitlement
			rem := snap.Remaining
			used := ent - rem
			if used < 0 {
				used = 0
			}
			win.Limit = &ent
			win.Remaining = &rem
			win.Used = &used
			win.Unit = "requests"
		}
		windows = append(windows, win)
	}
	return v1.ToolQuota{
		Tool:       string(Copilot),
		Provider:   "github",
		Kind:       v1.QuotaKindSubscription,
		Plan:       strings.TrimSpace(payload.CopilotPlan),
		Status:     deriveQuotaStatus(windows, nil),
		Windows:    windows,
		Source:     "copilot_api",
		DetectedAt: now,
	}
}

func parseGitHubCopilotToken(raw []byte) string {
	var top map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil {
		return ""
	}
	if tokRaw, ok := top["oauth_token"]; ok {
		var tok string
		if json.Unmarshal(tokRaw, &tok) == nil && strings.TrimSpace(tok) != "" {
			return strings.TrimSpace(tok)
		}
	}
	for k, v := range top {
		if strings.Contains(k, "github.com") {
			var entry struct {
				OAuthToken string `json:"oauth_token"`
			}
			if json.Unmarshal(v, &entry) == nil && strings.TrimSpace(entry.OAuthToken) != "" {
				return strings.TrimSpace(entry.OAuthToken)
			}
		}
	}
	return ""
}

func (q *QuotaDetector) detectCursor(ctx context.Context, now time.Time) v1.ToolQuota {
	token := q.env("CURSOR_API_KEY")
	if token == "" {
		if home := q.home(); home != "" {
			for _, p := range []string{
				filepath.Join(home, ".cursor", "auth.json"),
				filepath.Join(home, ".config", "cursor", "auth.json"),
			} {
				if raw, err := q.readFile(p); err == nil {
					var doc struct {
						AccessToken string `json:"accessToken"`
						Token       string `json:"token"`
						APIKey      string `json:"apiKey"`
					}
					if json.Unmarshal(raw, &doc) == nil {
						token = firstNonEmptyString(doc.AccessToken, doc.Token, doc.APIKey)
						if token != "" {
							break
						}
					}
				}
			}
		}
	}
	if token == "" {
		return unconfiguredQuota(string(Cursor), "cursor", now)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, q.CursorUsageURL, nil)
	if err != nil {
		return unavailableQuota(string(Cursor), "cursor", v1.QuotaKindSubscription, "", "cursor_api", "request_failed", now)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	body, _, status, err := q.doRequest(req)
	if err != nil || status < 200 || status >= 300 {
		return unavailableQuota(string(Cursor), "cursor", v1.QuotaKindSubscription, "", "cursor_api", "cursor_probe_failed", now)
	}
	var payload struct {
		MembershipType  string `json:"membershipType"`
		BillingCycleEnd string `json:"billingCycleEnd"`
		IndividualUsage *struct {
			Plan *struct {
				Enabled   bool     `json:"enabled"`
				Used      *float64 `json:"used"`
				Limit     *float64 `json:"limit"`
				Remaining *float64 `json:"remaining"`
			} `json:"plan"`
			OnDemand *struct {
				Enabled bool     `json:"enabled"`
				Used    *float64 `json:"used"`
				Limit   *float64 `json:"limit"`
			} `json:"onDemand"`
		} `json:"individualUsage"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return unavailableQuota(string(Cursor), "cursor", v1.QuotaKindSubscription, "", "cursor_api", "invalid_response", now)
	}
	windows := make([]v1.QuotaWindow, 0, 2)
	var balance *v1.QuotaBalance
	if payload.IndividualUsage != nil && payload.IndividualUsage.Plan != nil {
		p := payload.IndividualUsage.Plan
		if p.Limit != nil && *p.Limit > 0 && p.Used != nil {
			usedPct := clampPercent((*p.Used / *p.Limit) * 100.0)
			win := percentWindow("monthly", "Plan", usedPct, payload.BillingCycleEnd, 30*24*3600)
			win.Used = p.Used
			win.Limit = p.Limit
			win.Remaining = p.Remaining
			win.Unit = "cents"
			windows = append(windows, win)
		}
		if payload.IndividualUsage.OnDemand != nil && payload.IndividualUsage.OnDemand.Enabled && payload.IndividualUsage.OnDemand.Limit != nil {
			od := payload.IndividualUsage.OnDemand
			limit := *od.Limit / 100.0
			used := 0.0
			if od.Used != nil {
				used = *od.Used / 100.0
			}
			rem := limit - used
			if rem < 0 {
				rem = 0
			}
			balance = &v1.QuotaBalance{Amount: rem, Limit: &limit, Used: &used, Currency: "USD"}
		}
	}
	return v1.ToolQuota{
		Tool:       string(Cursor),
		Provider:   "cursor",
		Kind:       v1.QuotaKindSubscription,
		Plan:       strings.TrimSpace(payload.MembershipType),
		Status:     deriveQuotaStatus(windows, balance),
		Windows:    windows,
		Balance:    balance,
		Source:     "cursor_api",
		DetectedAt: now,
	}
}
