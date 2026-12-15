package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	defaultQuotaTimeout = 5 * time.Second
	maxLocalLogFiles    = 80
	maxLocalLogBytes    = 4 << 20
)

// QuotaDetector probes subscription windows, API balances, and local token usage for installed tools.
type QuotaDetector struct {
	HomeDir      func() (string, error)
	Getenv       func(string) string
	ReadFile     func(string) ([]byte, error)
	KeychainRead func(ctx context.Context, service string) (string, error)
	HTTP         *http.Client
	Now          func() time.Time
	Timeout      time.Duration

	// RunUsageCommand runs a tool's non-interactive usage report; injectable for tests.
	RunUsageCommand func(ctx context.Context, binary string, args ...string) (string, error)
	// PathResolver supplies the enriched PATH for usage probe subprocesses; defaults to DefaultPathResolver.
	PathResolver *PathResolver
	// UsageCacheTTL is how long a CLI usage report is reused; negative disables the cache.
	UsageCacheTTL time.Duration
	// CommandTimeout bounds one CLI usage report; zero falls back to the default.
	CommandTimeout time.Duration

	// usageMu guards usageCache and usageFailed, which keep a tool's CLI report from re-running
	// on every probe, including after a failed run.
	usageMu       sync.Mutex
	usageCache    map[string]usageCacheEntry
	usageFailed   map[string]time.Time
	localLogMu    sync.Mutex
	localLogCache map[string]localLogCacheEntry

	ClaudeUsageURL     string
	CodexUsageURL      string
	GeminiQuotaURL     string
	GeminiLoadURL      string
	CopilotUsageURL    string
	CursorUsageURL     string
	MiniMaxUsageURL    string
	ZaiQuotaURL        string
	OpenRouterCredit   string
	OpenRouterKeyURL   string
	DeepSeekBalanceURL string
	MoonshotBalanceURL string
	SiliconFlowUserURL string
}

// NewQuotaDetector constructs a QuotaDetector with safe defaults and bounded HTTP timeouts.
func NewQuotaDetector() *QuotaDetector {
	return &QuotaDetector{
		HomeDir:            os.UserHomeDir,
		Getenv:             os.Getenv,
		ReadFile:           os.ReadFile,
		KeychainRead:       readMacKeychain,
		HTTP:               &http.Client{Timeout: defaultQuotaTimeout},
		Now:                func() time.Time { return time.Now().UTC() },
		Timeout:            defaultQuotaTimeout,
		UsageCacheTTL:      defaultUsageCacheTTL,
		CommandTimeout:     defaultUsageCommandTimeout,
		ClaudeUsageURL:     "https://api.anthropic.com/api/oauth/usage",
		CodexUsageURL:      "https://chatgpt.com/backend-api/wham/usage",
		GeminiQuotaURL:     "https://cloudcode-pa.googleapis.com/v1internal:retrieveUserQuota",
		GeminiLoadURL:      "https://cloudcode-pa.googleapis.com/v1internal:loadCodeAssist",
		CopilotUsageURL:    "https://api.github.com/copilot_internal/user",
		CursorUsageURL:     "https://cursor.com/api/usage-summary",
		MiniMaxUsageURL:    "https://www.minimaxi.com/v1/api/openplatform/coding_plan/remains",
		ZaiQuotaURL:        "https://api.z.ai/api/monitor/usage/quota/limit",
		OpenRouterCredit:   "https://openrouter.ai/api/v1/credits",
		OpenRouterKeyURL:   "https://openrouter.ai/api/v1/auth/key",
		DeepSeekBalanceURL: "https://api.deepseek.com/user/balance",
		MoonshotBalanceURL: "https://api.moonshot.cn/v1/users/me/balance",
		SiliconFlowUserURL: "https://api.siliconflow.cn/v1/user/info",
	}
}

// DetectInstalled probes quota and usage for all installed tools concurrently.
func (q *QuotaDetector) DetectInstalled(ctx context.Context, detections []Detection) []v1.ToolQuota {
	installed := make([]Detection, 0, len(detections))
	for _, det := range detections {
		if det.Installed {
			installed = append(installed, det)
		}
	}
	if len(installed) == 0 {
		return nil
	}
	out := make([]v1.ToolQuota, len(installed))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, det := range installed {
		wg.Add(1)
		go func(idx int, d Detection) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[idx] = q.detectTool(ctx, d)
		}(i, det)
	}
	wg.Wait()
	return out
}

// DetectTool probes quota, balance, or local session token consumption for one tool.
func (q *QuotaDetector) DetectTool(ctx context.Context, tool Tool) v1.ToolQuota {
	return q.detectTool(ctx, Detection{Tool: tool})
}

func (q *QuotaDetector) detectTool(ctx context.Context, det Detection) v1.ToolQuota {
	tool := det.Tool
	timeout := q.Timeout
	if timeout <= 0 {
		timeout = defaultQuotaTimeout
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	now := q.now()
	switch tool {
	case ClaudeCode:
		return q.detectClaude(probeCtx, now)
	case Codex:
		return q.detectCodex(probeCtx, now)
	case Gemini:
		return q.detectGemini(probeCtx, tool, now)
	case Antigravity:
		if quota, ok := q.detectAgyUsage(ctx, det, now); ok {
			return quota
		}
		return q.detectGemini(probeCtx, tool, now)
	case Copilot:
		return q.detectCopilot(probeCtx, now)
	case Cursor:
		return q.detectCursor(probeCtx, now)
	case MiniMaxCode:
		return q.detectMiniMax(probeCtx, now)
	case Kimi:
		return q.detectKimi(probeCtx, now)
	default:
		return q.detectGeneric(probeCtx, tool, now)
	}
}

func (q *QuotaDetector) now() time.Time {
	if q.Now != nil {
		return q.Now().UTC()
	}
	return time.Now().UTC()
}

func (q *QuotaDetector) home() string {
	if q.HomeDir == nil {
		return ""
	}
	home, err := q.HomeDir()
	if err != nil {
		return ""
	}
	return home
}

func (q *QuotaDetector) env(key string) string {
	if q.Getenv == nil {
		return ""
	}
	return strings.TrimSpace(q.Getenv(key))
}

func (q *QuotaDetector) readFile(path string) ([]byte, error) {
	if q.ReadFile == nil {
		return os.ReadFile(path)
	}
	return q.ReadFile(path)
}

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

type localLogSample struct {
	ts     time.Time
	tokens float64
}

type localLogCacheEntry struct {
	modTimeUnixNano int64
	size            int64
	samples         []localLogSample
}

// scanLocalToolUsage summarizes recent 5h and 7d token consumption from local JSONL session logs.
func (q *QuotaDetector) scanLocalToolUsage(tool, provider string, now time.Time) (v1.ToolQuota, bool) {
	home := q.home()
	if home == "" {
		return v1.ToolQuota{}, false
	}
	var root string
	switch Tool(tool) {
	case ClaudeCode:
		root = filepath.Join(home, ".claude", "projects")
	case Codex:
		root = filepath.Join(home, ".codex", "sessions")
	case Pi:
		root = filepath.Join(home, ".pi", "agent", "sessions")
	case OpenCode:
		root = filepath.Join(home, ".local", "share", "opencode", "storage")
	case Qwen:
		root = filepath.Join(home, ".qwen", "projects")
	default:
		return v1.ToolQuota{}, false
	}
	cutoff7d := now.Add(-7 * 24 * time.Hour)
	cutoff5h := now.Add(-5 * time.Hour)

	type logFile struct {
		path    string
		modTime time.Time
		size    int64
	}
	var files []logFile
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		info, err := d.Info()
		// Skip oversized or stale logs before reading file contents into memory.
		if err != nil || info.ModTime().Before(cutoff7d) || info.Size() <= 0 || info.Size() > maxLocalLogBytes {
			return nil
		}
		files = append(files, logFile{path: path, modTime: info.ModTime(), size: info.Size()})
		return nil
	})
	if len(files) == 0 {
		return v1.ToolQuota{}, false
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modTime.After(files[j].modTime) })
	if len(files) > maxLocalLogFiles {
		files = files[:maxLocalLogFiles]
	}
	var tokens5h, tokens7d float64
	for _, f := range files {
		samples, ok := q.readLocalLogSamples(f.path, f.modTime, f.size, cutoff7d)
		if !ok {
			continue
		}
		for _, sample := range samples {
			if sample.tokens <= 0 || sample.ts.Before(cutoff7d) {
				continue
			}
			tokens7d += sample.tokens
			if !sample.ts.Before(cutoff5h) {
				tokens5h += sample.tokens
			}
		}
	}
	if tokens7d <= 0 {
		return v1.ToolQuota{}, false
	}
	w5 := tokens5h
	w7 := tokens7d
	windows := []v1.QuotaWindow{
		{Key: "local_5h", Label: "5h", Used: &w5, Unit: "tokens", WindowSeconds: 5 * 3600},
		{Key: "local_7d", Label: "7d", Used: &w7, Unit: "tokens", WindowSeconds: 7 * 24 * 3600},
	}
	return v1.ToolQuota{
		Tool:       tool,
		Provider:   provider,
		Kind:       v1.QuotaKindLocalEstimate,
		Status:     v1.QuotaStatusOK,
		Windows:    windows,
		Source:     "local_logs",
		DetectedAt: now,
	}, true
}

func (q *QuotaDetector) readLocalLogSamples(path string, modTime time.Time, size int64, cutoff7d time.Time) ([]localLogSample, bool) {
	modNano := modTime.UnixNano()
	q.localLogMu.Lock()
	if cached, ok := q.localLogCache[path]; ok && cached.modTimeUnixNano == modNano && cached.size == size {
		q.localLogMu.Unlock()
		return cached.samples, true
	}
	q.localLogMu.Unlock()

	raw, err := q.readFile(path)
	if err != nil || len(raw) > maxLocalLogBytes {
		return nil, false
	}
	var samples []localLogSample
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 16*1024), 1024*1024)
	for scanner.Scan() {
		ts, total := extractLogLineUsage(scanner.Bytes(), modTime)
		if total <= 0 || ts.Before(cutoff7d) {
			continue
		}
		samples = append(samples, localLogSample{ts: ts, tokens: total})
	}

	q.localLogMu.Lock()
	if q.localLogCache == nil {
		q.localLogCache = make(map[string]localLogCacheEntry)
	}
	if len(q.localLogCache) > maxLocalLogFiles*4 {
		clear(q.localLogCache)
	}
	q.localLogCache[path] = localLogCacheEntry{
		modTimeUnixNano: modNano,
		size:            size,
		samples:         samples,
	}
	q.localLogMu.Unlock()
	return samples, true
}

func extractLogLineUsage(line []byte, fallbackTime time.Time) (time.Time, float64) {
	var raw map[string]json.RawMessage
	if json.Unmarshal(line, &raw) != nil {
		return time.Time{}, 0
	}
	ts := fallbackTime
	for _, key := range []string{"timestamp", "created_at", "time"} {
		if v, ok := raw[key]; ok {
			var s string
			if json.Unmarshal(v, &s) == nil {
				if parsed, err := time.Parse(time.RFC3339Nano, s); err == nil {
					ts = parsed.UTC()
					break
				}
			}
		}
	}
	// Check direct usage object or message.usage
	if u, ok := raw["usage"]; ok {
		if total := sumUsageFields(u); total > 0 {
			return ts, total
		}
	}
	if m, ok := raw["message"]; ok {
		var msg struct {
			Usage json.RawMessage `json:"usage"`
		}
		if json.Unmarshal(m, &msg) == nil && len(msg.Usage) > 0 {
			if total := sumUsageFields(msg.Usage); total > 0 {
				return ts, total
			}
		}
	}
	return ts, 0
}

func sumUsageFields(raw json.RawMessage) float64 {
	var u struct {
		InputTokens              float64 `json:"input_tokens"`
		OutputTokens             float64 `json:"output_tokens"`
		CacheReadInputTokens     float64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens float64 `json:"cache_creation_input_tokens"`
		TotalTokens              float64 `json:"total_tokens"`
	}
	if json.Unmarshal(raw, &u) != nil {
		return 0
	}
	if u.TotalTokens > 0 {
		return u.TotalTokens
	}
	return u.InputTokens + u.OutputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
}

func (q *QuotaDetector) readKeyFromJSON(relPath string, keys ...string) string {
	home := q.home()
	if home == "" {
		return ""
	}
	raw, err := q.readFile(filepath.Join(home, relPath))
	if err != nil {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	for _, key := range keys {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (q *QuotaDetector) doRequest(req *http.Request) ([]byte, http.Header, int, error) {
	client := q.HTTP
	if client == nil {
		client = &http.Client{Timeout: defaultQuotaTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512*1024))
	return body, resp.Header, resp.StatusCode, err
}

func percentWindow(key, label string, usedPercent float64, resetsRaw string, span int64) v1.QuotaWindow {
	used := clampPercent(usedPercent)
	rem := clampPercent(100.0 - used)
	var resetsAt *time.Time
	if trimmed := strings.TrimSpace(resetsRaw); trimmed != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, trimmed); err == nil {
			utc := parsed.UTC()
			resetsAt = &utc
		}
	}
	return v1.QuotaWindow{
		Key:              key,
		Label:            label,
		UsedPercent:      &used,
		RemainingPercent: &rem,
		Unit:             "percent",
		ResetsAt:         resetsAt,
		WindowSeconds:    span,
	}
}

func percentWindowFromUnix(key, label string, usedPercent float64, resetUnix, span int64) v1.QuotaWindow {
	win := percentWindow(key, label, usedPercent, "", span)
	if resetUnix > 0 {
		t := time.Unix(resetUnix, 0).UTC()
		win.ResetsAt = &t
	}
	return win
}

func clampPercent(value float64) float64 {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

func deriveQuotaStatus(windows []v1.QuotaWindow, balance *v1.QuotaBalance) string {
	maxUsed := -1.0
	for _, w := range windows {
		if w.UsedPercent != nil && *w.UsedPercent > maxUsed {
			maxUsed = *w.UsedPercent
		}
	}
	if maxUsed >= 100 {
		return v1.QuotaStatusExhausted
	}
	if balance != nil && !balance.Unlimited && balance.Amount <= 0 && (balance.Limit == nil || *balance.Limit > 0) {
		return v1.QuotaStatusExhausted
	}
	if maxUsed >= 85 {
		return v1.QuotaStatusWarning
	}
	return v1.QuotaStatusOK
}

func unconfiguredQuota(tool, provider string, now time.Time) v1.ToolQuota {
	return v1.ToolQuota{
		Tool:       tool,
		Provider:   provider,
		Kind:       v1.QuotaKindUnknown,
		Status:     v1.QuotaStatusUnconfigured,
		Windows:    []v1.QuotaWindow{},
		DetectedAt: now,
	}
}

func unavailableQuota(tool, provider, kind, plan, source, detail string, now time.Time) v1.ToolQuota {
	return v1.ToolQuota{
		Tool:       tool,
		Provider:   provider,
		Kind:       kind,
		Plan:       plan,
		Status:     v1.QuotaStatusUnavailable,
		Windows:    []v1.QuotaWindow{},
		Source:     source,
		Detail:     detail,
		DetectedAt: now,
	}
}

func configuredAPIQuota(tool, provider, source string, now time.Time) v1.ToolQuota {
	return v1.ToolQuota{
		Tool:       tool,
		Provider:   provider,
		Kind:       v1.QuotaKindAPICredit,
		Status:     v1.QuotaStatusOK,
		Windows:    []v1.QuotaWindow{},
		Source:     source,
		DetectedAt: now,
	}
}

func inferProviderFromBase(base, keyEnv string) string {
	lower := strings.ToLower(base)
	switch {
	case strings.Contains(lower, "openrouter"):
		return "openrouter"
	case strings.Contains(lower, "deepseek"):
		return "deepseek"
	case strings.Contains(lower, "anthropic"):
		return "anthropic"
	case strings.Contains(lower, "openai"):
		return "openai"
	case strings.Contains(keyEnv, "ANTHROPIC"):
		return "anthropic"
	case strings.Contains(keyEnv, "OPENAI"):
		return "openai"
	default:
		return "custom"
	}
}

func firstNonEmptyString(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func readMacKeychain(ctx context.Context, service string) (string, error) {
	if runtime.GOOS != "darwin" {
		return "", fmt.Errorf("keychain unsupported")
	}
	cmd := exec.CommandContext(ctx, "security", "find-generic-password", "-s", service, "-w")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}
