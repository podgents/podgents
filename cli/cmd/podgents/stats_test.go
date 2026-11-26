package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/podgents/podgents/cli/internal/cli"
)

// statsServer is a test double for stats endpoints: it checks the query string and returns a fixed contract payload.
func statsServer(t *testing.T, captured *[]string, csvBody string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*captured = append(*captured, r.URL.Path+"?"+r.URL.RawQuery)
		switch {
		case r.URL.Path == "/api/v1/auth/session":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"user":{"id":"u1"},"workspaces":[{"id":"ws-1","name":"one","role":"admin","member_count":1}]}`))
		case strings.HasSuffix(r.URL.Path, "/stats/overview"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
			  "generated_at":"2026-11-03T02:45:00Z",
			  "range":{"from":"2026-10-27T02:45:00Z","to":"2026-11-03T02:45:00Z"},
			  "filters":{},
			  "scope":{"runs":"member_visible_topics","delivery":"authorized_apps"},
			  "runs":{"total":1284,"succeeded":1209,"failed":22,"unknown":0,"in_flight":53,"waiting":0,
			          "terminal":1231,"success_rate":98.2,
			          "wait_ms":{"ms":8400,"sample":1231},"run_ms":{"ms":161000,"sample":1200},
			          "no_reply":9,
			          "tokens":{"input_including_cache":18600000,"output":1200000,"total":19800000,
			                    "cache_read":13900000,"cache_creation":null,
			                    "attempts":1300,"usage_samples":1300,"completeness":"complete"},
			          "completeness":"complete"},
			  "releases":{"total":46,"succeeded":42,"partial":1,"failed":1,"in_flight":2,"terminal":44,
			              "rollbacks":2,"retries":1,"success_rate":95.5,
			              "duration_ms":{"ms":60000,"sample":44},"completeness":"complete"},
			  "resources":{"machines_total":5,"machines_online":4,
			               "instances":{"total":18,"healthy":17,"stale":false,"completeness":"complete"},
			               "cpu_cores_used":null,"memory_bytes_used":null,
			               "cpu_unit":"cores","memory_unit":"bytes","sample_stale":false,
			               "sample_reason":"metrics_unavailable","sample_targets_total":3,
			               "sample_targets_sampled":0,"completeness":"partial"},
			  "attention":[{"kind":"release_not_succeeded","code":"release_partial","severity":"warn",
			                "resource_type":"release","resource_id":"rel-1","occurred_at":"2026-11-03T01:00:00Z"}],
			  "completeness":"partial"}`))
		case strings.HasSuffix(r.URL.Path, "/stats/export"):
			w.Header().Set("Content-Type", "text/csv; charset=utf-8")
			w.Header().Set("X-PodGents-Display-Language", "en")
			w.Header().Set("X-PodGents-Display-Timezone", "Asia/Shanghai")
			w.Header().Set("X-PodGents-I18n-Missing", "language@fr")
			_, _ = w.Write([]byte(csvBody))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
}

// captureStdout captures human-readable output from run(); JSON output uses the same channel.
func captureStdout(t *testing.T, action func() int) (string, int) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	original := os.Stdout
	os.Stdout = writer
	code := action()
	os.Stdout = original
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	captured, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	return string(captured), code
}

func writeStatsConfig(t *testing.T, serverURL string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := cli.Config{ControlPlaneURL: serverURL, Token: "tok"}
	if err := cli.SaveConfig(path, cfg); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestStatsOverviewUsesAbsoluteWindow verifies the CLI converts a relative range into an absolute UTC window once
// and passes the display timezone separately without changing the filter range.
func TestStatsOverviewUsesAbsoluteWindow(t *testing.T) {
	var captured []string
	server := statsServer(t, &captured, "")
	defer server.Close()
	configPath := writeStatsConfig(t, server.URL)

	code := run([]string{"stats", "overview", "--config", configPath,
		"--from", "2026-10-27T10:45:00+08:00", "--to", "2026-11-03T10:45:00+08:00",
		"--tz", "Asia/Shanghai", "--lang", "zh-CN", "--output", "json"})
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if len(captured) == 0 {
		t.Fatal("no request captured")
	}
	query := captured[len(captured)-1]
	// Absolute instants are sent in UTC; the timezone is only a display parameter.
	if !strings.Contains(query, "from=2026-10-27T02%3A45%3A00Z") {
		t.Fatalf("from must be sent as UTC instant: %s", query)
	}
	if !strings.Contains(query, "to=2026-11-03T02%3A45%3A00Z") {
		t.Fatalf("to must be sent as UTC instant: %s", query)
	}
	if !strings.Contains(query, "tz=Asia%2FShanghai") {
		t.Fatalf("display timezone must be passed separately: %s", query)
	}
	if !strings.Contains(query, "lang=zh-CN") {
		t.Fatalf("display language must be passed: %s", query)
	}
}

// TestStatsOverviewHumanOutputKeepsMissingDistinct verifies missing values are not treated as zero: 0% and missing must look different.
func TestStatsOverviewHumanOutputKeepsMissingDistinct(t *testing.T) {
	var captured []string
	server := statsServer(t, &captured, "")
	defer server.Close()
	configPath := writeStatsConfig(t, server.URL)

	output, code := captureStdout(t, func() int {
		return run([]string{"stats", "overview", "--config", configPath, "--range", "7d",
			"--tz", "UTC", "--lang", "zh-CN"})
	})
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0 (output %s)", code, output)
	}
	for _, expected := range []string{"1,284", "98.2%", "13,900,000", "未采集", "metrics_unavailable",
		"CPU（核）", "内存（字节）", "partial", "release_partial"} {
		if !strings.Contains(output, expected) {
			t.Fatalf("human output missing %q:\n%s", expected, output)
		}
	}
	if strings.Contains(output, "CPU 0") {
		t.Fatalf("missing CPU sample must not render as 0:\n%s", output)
	}
}

// TestStatsExportWritesFileAndDeclaresLocale covers export: writes the file, declares language and timezone, and records fallback.
func TestStatsExportWritesFileAndDeclaresLocale(t *testing.T) {
	csvBody := "run_id,state,display_language,display_timezone\nr1,succeeded,en,Asia/Shanghai\n"
	var captured []string
	server := statsServer(t, &captured, csvBody)
	defer server.Close()
	configPath := writeStatsConfig(t, server.URL)
	target := filepath.Join(t.TempDir(), "runs.csv")

	output, code := captureStdout(t, func() int {
		return run([]string{"stats", "export", "--config", configPath, "--range", "7d",
			"--dataset", "runs", "--tz", "Asia/Shanghai", "--out", target, "--lang", "en"})
	})
	if code != exitOK {
		t.Fatalf("exit code = %d, want 0 (output %s)", code, output)
	}
	data, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("read export: %v", err)
	}
	if string(data) != csvBody {
		t.Fatalf("export body = %q, want %q", string(data), csvBody)
	}
	if !strings.Contains(output, "Asia/Shanghai") || !strings.Contains(output, "en") {
		t.Fatalf("export summary must declare language and timezone: %s", output)
	}
	if len(captured) == 0 || !strings.Contains(captured[len(captured)-1], "dataset=runs") {
		t.Fatalf("dataset must be sent: %v", captured)
	}
}

// TestStatsWindowResolution covers relative range resolution and invalid input.
func TestStatsWindowResolution(t *testing.T) {
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 3, 10, 45, 0, 0, shanghai)
	from, to, err := resolveStatsWindow("", "", "today", shanghai, now)
	if err != nil {
		t.Fatal(err)
	}
	if !to.Equal(now.UTC()) {
		t.Fatalf("end = %v, want %v", to, now.UTC())
	}
	if from.In(shanghai).Hour() != 0 || from.In(shanghai).Minute() != 0 {
		t.Fatalf("today must start at local midnight, got %v", from.In(shanghai))
	}
	from, to, err = resolveStatsWindow("", "", "7d", shanghai, now)
	if err != nil {
		t.Fatal(err)
	}
	if to.Sub(from) != 7*24*time.Hour {
		t.Fatalf("7d span = %v", to.Sub(from))
	}
	if _, _, err := resolveStatsWindow("", "", "1y", shanghai, now); err == nil {
		t.Fatal("unsupported range must fail")
	}
	if _, _, err := resolveStatsWindow("2026-11-01T00:00:00Z", "", "7d", shanghai, now); err == nil {
		t.Fatal("half-open manual window must fail")
	}
	if _, _, err := resolveStatsWindow("2026-11-02T00:00:00Z", "2026-11-01T00:00:00Z", "", shanghai, now); err == nil {
		t.Fatal("reversed window must fail")
	}
	if _, _, err := resolveStatsWindow("2026-11-01T00:00:00", "2026-11-02T00:00:00", "", shanghai, now); err == nil {
		t.Fatal("offset-less timestamps must fail (no silent local-time assumption)")
	}
}

// TestStatsTimezoneResolution covers timezone resolution: local by default, error for invalid names.
func TestStatsTimezoneResolution(t *testing.T) {
	if loc, err := resolveStatsTimezone(""); err != nil || loc != time.Local {
		t.Fatalf("default timezone = %v err=%v, want local", loc, err)
	}
	if loc, err := resolveStatsTimezone("Asia/Shanghai"); err != nil || loc.String() != "Asia/Shanghai" {
		t.Fatalf("explicit timezone = %v err=%v", loc, err)
	}
	if _, err := resolveStatsTimezone("Mars/Olympus"); err == nil {
		t.Fatal("unknown timezone must fail")
	}
}

// TestPrintResourcesReportsSampleProvenance covers resource lines: real samples show sample time and target count,
// stale samples are marked as not current, and missing samples show a reason code instead of 0.
func TestPrintResourcesReportsSampleProvenance(t *testing.T) {
	messages := cli.NewMessages("zh-CN")
	resources := map[string]any{
		"machines_total": float64(3), "machines_online": float64(2),
		"instances":              map[string]any{"total": float64(4), "healthy": float64(3)},
		"cpu_cores_used":         0.75,
		"memory_bytes_used":      float64(3221225472),
		"sample_sampled_at":      "2026-11-04T09:30:00Z",
		"sample_stale":           false,
		"sample_targets_total":   float64(2),
		"sample_targets_sampled": float64(2),
	}
	output, code := captureStdout(t, func() int {
		printResources(os.Stdout, messages, resources)
		return exitOK
	})
	if code != exitOK {
		t.Fatalf("exit code = %d", code)
	}
	for _, expected := range []string{"0.75", "3,221,225,472", "2026-11-04T09:30:00Z", "2 / 2"} {
		if !strings.Contains(output, expected) {
			t.Fatalf("resource line missing %q:\n%s", expected, output)
		}
	}
	if strings.Contains(output, "缺失原因") {
		t.Fatalf("complete samples must not report a reason:\n%s", output)
	}

	resources["sample_stale"] = true
	resources["sample_reason"] = "stale"
	output, _ = captureStdout(t, func() int {
		printResources(os.Stdout, messages, resources)
		return exitOK
	})
	for _, expected := range []string{"已过期", "不是当前值", "stale"} {
		if !strings.Contains(output, expected) {
			t.Fatalf("stale sample line missing %q:\n%s", expected, output)
		}
	}
}

