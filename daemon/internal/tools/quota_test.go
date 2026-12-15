package tools

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func TestQuotaDetectorClaudeOAuthAndSecretIsolation(t *testing.T) {
	const secretToken = "sk-ant-oat01-super-secret-token"
	var gotAuth, gotBeta string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotBeta = r.Header.Get("anthropic-beta")
		_, _ = w.Write([]byte(`{
			"five_hour": {"utilization": 42.5, "resets_at": "2026-11-20T12:00:00Z"},
			"seven_day": {"utilization": 88.0, "resets_at": "2026-11-24T08:00:00Z"},
			"extra_usage": {"is_enabled": true, "monthly_limit": 2000, "used_credits": 500}
		}`))
	}))
	defer srv.Close()

	home := t.TempDir()
	credsDir := filepath.Join(home, ".claude")
	if err := os.MkdirAll(credsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(credsDir, ".credentials.json"), []byte(`{
		"claudeAiOauth": {"accessToken": "`+secretToken+`", "subscriptionType": "max"}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	detector := NewQuotaDetector()
	detector.HomeDir = func() (string, error) { return home, nil }
	detector.Getenv = func(string) string { return "" }
	detector.KeychainRead = nil
	detector.ClaudeUsageURL = srv.URL
	detector.Now = func() time.Time { return time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC) }

	got := detector.DetectTool(context.Background(), ClaudeCode)
	if gotAuth != "Bearer "+secretToken {
		t.Fatalf("unexpected auth header: %q", gotAuth)
	}
	if gotBeta != "oauth-2025-04-20" {
		t.Fatalf("unexpected beta header: %q", gotBeta)
	}
	if got.Kind != v1.QuotaKindSubscription || got.Plan != "max" || got.Status != v1.QuotaStatusWarning {
		t.Fatalf("unexpected quota summary: %+v", got)
	}
	if len(got.Windows) != 2 || *got.Windows[0].UsedPercent != 42.5 || *got.Windows[1].RemainingPercent != 12.0 {
		t.Fatalf("unexpected windows: %+v", got.Windows)
	}
	if got.Balance == nil || got.Balance.Amount != 15.0 {
		t.Fatalf("unexpected extra usage balance: %+v", got.Balance)
	}
	if strings.Contains(got.Detail, secretToken) {
		t.Fatal("secret leaked into quota detail")
	}
}

func TestQuotaDetectorCodexWhamAndExhausted(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("ChatGPT-Account-Id") != "acct-1" {
			t.Fatalf("missing account id header")
		}
		_, _ = w.Write([]byte(`{
			"plan_type": "plus",
			"rate_limit": {
				"primary_window": {"used_percent": 100, "limit_window_seconds": 18000, "reset_at": 1795180800},
				"secondary_window": {"used_percent": 35, "limit_window_seconds": 604800, "reset_at": 1795600000}
			},
			"credits": {"has_credits": true, "unlimited": false, "balance": 12.5}
		}`))
	}))
	defer srv.Close()

	home := t.TempDir()
	codexDir := filepath.Join(home, ".codex")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codexDir, "auth.json"), []byte(`{
		"tokens": {"access_token": "tok-123", "account_id": "acct-1"}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	detector := NewQuotaDetector()
	detector.HomeDir = func() (string, error) { return home, nil }
	detector.Getenv = func(string) string { return "" }
	detector.KeychainRead = nil
	detector.CodexUsageURL = srv.URL

	got := detector.DetectTool(context.Background(), Codex)
	if got.Status != v1.QuotaStatusExhausted || got.Plan != "plus" || len(got.Windows) != 2 {
		t.Fatalf("unexpected codex quota: %+v", got)
	}
	if got.Windows[0].Key != "5h" || got.Windows[1].Key != "7d" {
		t.Fatalf("unexpected window keys: %+v", got.Windows)
	}
}

func TestQuotaDetectorMultiProvidersAndLocalLogs(t *testing.T) {
	openRouterSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":{"total_credits":50,"total_usage":12.5}}`))
	}))
	defer openRouterSrv.Close()

	miniMaxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"model_remains":[{"model_name":"MiniMax-M2.5","current_interval_total_count":100,"current_interval_usage_count":25,"remains_time":3600000}]}`))
	}))
	defer miniMaxSrv.Close()

	home := t.TempDir()
	claudeLogs := filepath.Join(home, ".claude", "projects", "demo")
	if err := os.MkdirAll(claudeLogs, 0o755); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	if err := os.WriteFile(filepath.Join(claudeLogs, "session.jsonl"), []byte(
		`{"timestamp":"2026-11-20T06:00:00Z","message":{"usage":{"input_tokens":1000,"output_tokens":500}}}`+"\n"+
			`{"timestamp":"2026-11-18T06:00:00Z","message":{"usage":{"input_tokens":2000,"output_tokens":1000}}}`+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}

	detector := NewQuotaDetector()
	detector.HomeDir = func() (string, error) { return home, nil }
	detector.KeychainRead = nil
	detector.Now = func() time.Time { return now }
	detector.OpenRouterCredit = openRouterSrv.URL
	detector.MiniMaxUsageURL = miniMaxSrv.URL

	// Local log estimate when Claude has no OAuth credentials.
	detector.Getenv = func(string) string { return "" }
	localQuota := detector.DetectTool(context.Background(), ClaudeCode)
	if localQuota.Kind != v1.QuotaKindLocalEstimate || len(localQuota.Windows) != 2 {
		t.Fatalf("expected local estimate quota, got %+v", localQuota)
	}
	if *localQuota.Windows[0].Used != 1500 || *localQuota.Windows[1].Used != 4500 {
		t.Fatalf("unexpected local token sums: %+v", localQuota.Windows)
	}

	// OpenRouter credit balance.
	detector.Getenv = func(k string) string {
		if k == "OPENROUTER_API_KEY" {
			return "or-key"
		}
		if k == "MINIMAX_CODING_API_KEY" {
			return "mm-key"
		}
		return ""
	}
	orQuota := detector.DetectTool(context.Background(), OpenCode)
	if orQuota.Kind != v1.QuotaKindAPICredit || orQuota.Balance == nil || orQuota.Balance.Amount != 37.5 {
		t.Fatalf("unexpected openrouter quota: %+v", orQuota)
	}
	mmQuota := detector.DetectTool(context.Background(), MiniMaxCode)
	if mmQuota.Kind != v1.QuotaKindSubscription || len(mmQuota.Windows) != 1 || *mmQuota.Windows[0].UsedPercent != 75 {
		t.Fatalf("unexpected minimax quota: %+v", mmQuota)
	}
}

func TestQuotaDetectorAntigravityUsageReport(t *testing.T) {
	const report = `{"status":"SUCCESS","response":"Gemini Models\tWeekly Limit Remaining\t71%\t2026-11-30T03:10:55Z","command":{"data":{"groups":[
		{"name":"Gemini Models","buckets":[
			{"id":"gemini-weekly","name":"Weekly Limit Remaining","window":"weekly","remaining_fraction":0.71,"reset_time":"2026-11-30T03:10:55Z"},
			{"id":"gemini-5h","name":"Five Hour Limit Remaining","window":"5h","remaining_fraction":1,"reset_time":"2026-11-23T13:10:55Z"}]},
		{"name":"Claude and GPT models","buckets":[
			{"id":"3p-weekly","window":"weekly","remaining_fraction":0.53,"reset_time":"2026-11-26T09:12:22Z"}]},
		{"name":"Gemini 4 Argon","buckets":[
			{"id":"gemini-argon-wtu-weekly","window":"weekly","remaining_fraction":0.01}]}]}}}`

	detector := NewQuotaDetector()
	detector.Getenv = func(string) string { return "" }
	detector.Now = func() time.Time { return time.Date(2026, 11, 23, 8, 0, 0, 0, time.UTC) }
	detector.UsageCacheTTL = -1
	var gotBinary string
	var gotArgs []string
	detector.RunUsageCommand = func(_ context.Context, binary string, args ...string) (string, error) {
		gotBinary = binary
		gotArgs = append([]string(nil), args...)
		return report, nil
	}

	quotas := detector.DetectInstalled(context.Background(), []Detection{
		{Tool: Antigravity, Binary: "/opt/agy", Installed: true, Version: "1.5.14"},
	})
	if gotBinary != "/opt/agy" || strings.Join(gotArgs, " ") != "-p /usage --output-format json" {
		t.Fatalf("unexpected usage command: %q %v", gotBinary, gotArgs)
	}
	if len(quotas) != 1 {
		t.Fatalf("quotas = %+v", quotas)
	}
	got := quotas[0]
	if got.Kind != v1.QuotaKindSubscription || got.Source != "agy_usage" || got.Status != v1.QuotaStatusWarning {
		t.Fatalf("unexpected quota: %+v", got)
	}
	if len(got.Windows) != 4 {
		t.Fatalf("windows = %+v", got.Windows)
	}
	if got.Windows[0].Key != "gemini-weekly" || got.Windows[0].Label != "Gemini Models 7d" || got.Windows[0].WindowSeconds != 7*24*3600 {
		t.Fatalf("unexpected first window: %+v", got.Windows[0])
	}
	if used := *got.Windows[0].UsedPercent; used < 28.9 || used > 29.1 {
		t.Fatalf("used percent = %v", used)
	}
	if got.Windows[0].ResetsAt == nil || !got.Windows[0].ResetsAt.Equal(time.Date(2026, 11, 30, 3, 10, 55, 0, time.UTC)) {
		t.Fatalf("resets_at = %v", got.Windows[0].ResetsAt)
	}
	if got.Windows[3].Key != "gemini-argon-wtu-weekly" || got.Windows[3].Label != "Gemini 4 Argon 7d" || got.Windows[3].ResetsAt != nil {
		t.Fatalf("unexpected last window: %+v", got.Windows[3])
	}
}

func TestQuotaDetectorAntigravitySkipsUnusableSources(t *testing.T) {
	cases := []struct {
		name      string
		detection Detection
	}{
		{"legacy version", Detection{Tool: Antigravity, Binary: "/opt/agy", Installed: true, Version: "1.0.9"}},
		{"signed out", Detection{Tool: Antigravity, Binary: "/opt/agy", Installed: true, Version: "1.5.14", Authenticated: boolPtr(false)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			detector := NewQuotaDetector()
			detector.HomeDir = func() (string, error) { return t.TempDir(), nil }
			detector.Getenv = func(string) string { return "" }
			detector.KeychainRead = nil
			detector.UsageCacheTTL = -1
			called := false
			detector.RunUsageCommand = func(_ context.Context, _ string, _ ...string) (string, error) {
				called = true
				return "", nil
			}
			quotas := detector.DetectInstalled(context.Background(), []Detection{tc.detection})
			if called {
				t.Fatal("usage command must not run without a usable source")
			}
			if len(quotas) != 1 || quotas[0].Status != v1.QuotaStatusUnconfigured {
				t.Fatalf("quotas = %+v", quotas)
			}
		})
	}
}

func TestQuotaDetectorAntigravityFallsBackWhenReportFails(t *testing.T) {
	now := time.Date(2026, 11, 23, 8, 0, 0, 0, time.UTC)
	detector := NewQuotaDetector()
	detector.HomeDir = func() (string, error) { return t.TempDir(), nil }
	detector.Getenv = func(string) string { return "" }
	detector.KeychainRead = nil
	detector.Now = func() time.Time { return now }
	runs := 0
	detector.RunUsageCommand = func(_ context.Context, _ string, _ ...string) (string, error) {
		runs++
		return "", errors.New("not logged in")
	}
	det := Detection{Tool: Antigravity, Binary: "/opt/agy", Installed: true, Version: "1.5.14"}
	quotas := detector.DetectInstalled(context.Background(), []Detection{det})
	if len(quotas) != 1 || quotas[0].Status != v1.QuotaStatusUnconfigured {
		t.Fatalf("quotas = %+v", quotas)
	}
	_ = detector.DetectInstalled(context.Background(), []Detection{det})
	if runs != 1 {
		t.Fatalf("runs within the failure window = %d, want 1", runs)
	}
	now = now.Add(usageFailureCacheTTL + time.Minute)
	_ = detector.DetectInstalled(context.Background(), []Detection{det})
	if runs != 2 {
		t.Fatalf("runs after the failure window = %d, want 2", runs)
	}
}

func TestQuotaDetectorAntigravityCachesReport(t *testing.T) {
	now := time.Date(2026, 11, 23, 8, 0, 0, 0, time.UTC)
	detector := NewQuotaDetector()
	detector.Now = func() time.Time { return now }
	detector.UsageCacheTTL = 10 * time.Minute
	runs := 0
	detector.RunUsageCommand = func(_ context.Context, _ string, _ ...string) (string, error) {
		runs++
		return `{"status":"SUCCESS","command":{"data":{"groups":[{"name":"Gemini Models","buckets":[{"id":"gemini-weekly","window":"weekly","remaining_fraction":0.5}]}]}}}`, nil
	}
	det := Detection{Tool: Antigravity, Binary: "/opt/agy", Installed: true, Version: "1.5.14"}
	_ = detector.DetectInstalled(context.Background(), []Detection{det})
	_ = detector.DetectInstalled(context.Background(), []Detection{det})
	if runs != 1 {
		t.Fatalf("runs = %d, want 1", runs)
	}
	now = now.Add(11 * time.Minute)
	_ = detector.DetectInstalled(context.Background(), []Detection{det})
	if runs != 2 {
		t.Fatalf("runs after expiry = %d, want 2", runs)
	}
}

func boolPtr(value bool) *bool { return &value }

func TestScanLocalToolUsageSkipsOversizedAndCachesUnchanged(t *testing.T) {
	home := t.TempDir()
	now := time.Now().UTC()
	dir := filepath.Join(home, ".claude", "projects", "demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	smallPath := filepath.Join(dir, "small.jsonl")
	line := `{"timestamp":"` + now.Format(time.RFC3339) + `","usage":{"input_tokens":120,"output_tokens":30}}` + "\n"
	if err := os.WriteFile(smallPath, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	hugePath := filepath.Join(dir, "huge.jsonl")
	if err := os.WriteFile(hugePath, make([]byte, maxLocalLogBytes+1024), 0o600); err != nil {
		t.Fatal(err)
	}

	reads := map[string]int{}
	detector := NewQuotaDetector()
	detector.HomeDir = func() (string, error) { return home, nil }
	detector.ReadFile = func(path string) ([]byte, error) {
		reads[path]++
		return os.ReadFile(path)
	}

	q1, ok := detector.scanLocalToolUsage(string(ClaudeCode), "anthropic", now)
	if !ok || len(q1.Windows) != 2 {
		t.Fatalf("first scan = (%+v, %v), want ok", q1, ok)
	}
	if reads[hugePath] != 0 {
		t.Fatalf("oversized log must be skipped before ReadFile, got %d reads", reads[hugePath])
	}
	if reads[smallPath] != 1 {
		t.Fatalf("small log reads = %d, want 1", reads[smallPath])
	}

	// Second scan with unchanged mtime/size must hit the cache with zero ReadFile calls.
	q2, ok := detector.scanLocalToolUsage(string(ClaudeCode), "anthropic", now)
	if !ok || *q2.Windows[0].Used != 150 {
		t.Fatalf("cached scan = (%+v, %v), want 150 tokens", q2, ok)
	}
	if reads[smallPath] != 1 {
		t.Fatalf("cached small log reads = %d, want 1", reads[smallPath])
	}
}
