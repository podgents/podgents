package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
