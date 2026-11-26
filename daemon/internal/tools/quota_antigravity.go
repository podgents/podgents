package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	defaultUsageCommandTimeout = 25 * time.Second
	defaultUsageCacheTTL       = 10 * time.Minute
	maxUsageCommandOutput      = 1 << 20
	// usageFailureCacheTTL keeps a failed report from starting the CLI on every refresh.
	usageFailureCacheTTL = 2 * time.Minute
	// antigravityUsageMinVersion is the first agy release that prints a non-interactive /usage report.
	antigravityUsageMinVersion = "1.1.11"
)

// usageCacheEntry is one cached CLI usage report; the report is reused until UsageCacheTTL elapses.
type usageCacheEntry struct {
	quota v1.ToolQuota
	at    time.Time
}

// agyUsageReport mirrors the JSON that `agy -p /usage --output-format json` prints.
type agyUsageReport struct {
	Status  string `json:"status"`
	Command struct {
		Data struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					ID                string   `json:"id"`
					Window            string   `json:"window"`
					RemainingFraction *float64 `json:"remaining_fraction"`
					ResetTime         string   `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

// detectAgyUsage asks the signed-in Antigravity CLI for its quota report, so subscription windows
// come from the tool itself instead of the Gemini CLI credential file Antigravity never writes.
func (q *QuotaDetector) detectAgyUsage(ctx context.Context, det Detection, now time.Time) (v1.ToolQuota, bool) {
	if det.Binary == "" {
		return v1.ToolQuota{}, false
	}
	if det.Authenticated != nil && !*det.Authenticated {
		return v1.ToolQuota{}, false
	}
	if det.Version != "" && compareVersions(det.Version, antigravityUsageMinVersion) < 0 {
		return v1.ToolQuota{}, false
	}
	if cached, ok := q.cachedUsage(det.Binary, now); ok {
		return cached, true
	}
	if q.usageRecentlyFailed(det.Binary, now) {
		return v1.ToolQuota{}, false
	}

	cmdCtx, cancel := context.WithTimeout(ctx, q.commandTimeout())
	defer cancel()
	out, err := q.runUsageCommand(cmdCtx, det.Binary, "-p", "/usage", "--output-format", "json")
	if err != nil {
		q.markUsageFailure(det.Binary, now)
		return v1.ToolQuota{}, false
	}
	quota, ok := parseAgyUsageReport([]byte(out), now)
	if !ok {
		q.markUsageFailure(det.Binary, now)
		return v1.ToolQuota{}, false
	}
	q.storeUsage(det.Binary, quota, now)
	return quota, true
}

func parseAgyUsageReport(raw []byte, now time.Time) (v1.ToolQuota, bool) {
	var report agyUsageReport
	if json.Unmarshal(raw, &report) != nil {
		return v1.ToolQuota{}, false
	}
	if !strings.EqualFold(strings.TrimSpace(report.Status), "success") {
		return v1.ToolQuota{}, false
	}
	windows := make([]v1.QuotaWindow, 0, 4)
	for _, group := range report.Command.Data.Groups {
		for _, bucket := range group.Buckets {
			if bucket.RemainingFraction == nil {
				continue
			}
			label := agyWindowLabel(group.Name, bucket.Window)
			key := strings.TrimSpace(bucket.ID)
			if key == "" {
				key = label
			}
			if key == "" {
				continue
			}
			used := clampPercent((1.0 - *bucket.RemainingFraction) * 100.0)
			windows = append(windows, percentWindow(key, label, used, bucket.ResetTime, agyWindowSeconds(bucket.Window)))
		}
	}
	if len(windows) == 0 {
		return v1.ToolQuota{}, false
	}
	return v1.ToolQuota{
		Tool:       string(Antigravity),
		Provider:   "google",
		Kind:       v1.QuotaKindSubscription,
		Status:     deriveQuotaStatus(windows, nil),
		Windows:    windows,
		Source:     "agy_usage",
		DetectedAt: now,
	}, true
}

// agyWindowLabel names a quota group and its window ("Gemini Models 7d", "Gemini 4 Argon 7d").
func agyWindowLabel(group, window string) string {
	span := strings.TrimSpace(window)
	switch span {
	case "weekly":
		span = "7d"
	case "5h":
		span = "5h"
	case "daily":
		span = "24h"
	}
	name := strings.TrimSpace(group)
	if name == "" {
		return span
	}
	if span == "" {
		return name
	}
	return name + " " + span
}

func agyWindowSeconds(window string) int64 {
	switch strings.TrimSpace(window) {
	case "weekly":
		return 7 * 24 * 3600
	case "5h":
		return 5 * 3600
	case "daily":
		return 24 * 3600
	default:
		return 0
	}
}

func (q *QuotaDetector) commandTimeout() time.Duration {
	if q.CommandTimeout > 0 {
		return q.CommandTimeout
	}
	return defaultUsageCommandTimeout
}

func (q *QuotaDetector) usageCacheTTL() time.Duration {
	if q.UsageCacheTTL > 0 {
		return q.UsageCacheTTL
	}
	return defaultUsageCacheTTL
}

func (q *QuotaDetector) cachedUsage(binary string, now time.Time) (v1.ToolQuota, bool) {
	if q.UsageCacheTTL < 0 {
		return v1.ToolQuota{}, false
	}
	q.usageMu.Lock()
	defer q.usageMu.Unlock()
	entry, ok := q.usageCache[binary]
	if !ok || now.Sub(entry.at) >= q.usageCacheTTL() {
		return v1.ToolQuota{}, false
	}
	quota := entry.quota
	quota.DetectedAt = now
	return quota, true
}

func (q *QuotaDetector) storeUsage(binary string, quota v1.ToolQuota, now time.Time) {
	if q.UsageCacheTTL < 0 {
		return
	}
	q.usageMu.Lock()
	defer q.usageMu.Unlock()
	if q.usageCache == nil {
		q.usageCache = make(map[string]usageCacheEntry)
	}
	q.usageCache[binary] = usageCacheEntry{quota: quota, at: now}
	delete(q.usageFailed, binary)
}

// usageRecentlyFailed reports whether the last command failed inside the short failure window,
// so an unreadable report does not start the CLI on every quota refresh.
func (q *QuotaDetector) usageRecentlyFailed(binary string, now time.Time) bool {
	if q.UsageCacheTTL < 0 {
		return false
	}
	q.usageMu.Lock()
	defer q.usageMu.Unlock()
	at, ok := q.usageFailed[binary]
	return ok && now.Sub(at) < usageFailureCacheTTL
}

func (q *QuotaDetector) markUsageFailure(binary string, now time.Time) {
	if q.UsageCacheTTL < 0 {
		return
	}
	q.usageMu.Lock()
	defer q.usageMu.Unlock()
	if q.usageFailed == nil {
		q.usageFailed = make(map[string]time.Time)
	}
	q.usageFailed[binary] = now
}

func (q *QuotaDetector) runUsageCommand(ctx context.Context, binary string, args ...string) (string, error) {
	if q.RunUsageCommand != nil {
		return q.RunUsageCommand(ctx, binary, args...)
	}
	// The probe runs silently as the user, so it works in a private directory with the browser
	// launchers replaced: no project config from a shared temp dir, no sign-in window. When that
	// directory cannot be created the probe is skipped instead of running in both unwanted states.
	dir, cleanup, err := privateProbeDir()
	if err != nil {
		return "", err
	}
	defer cleanup()

	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = dir
	env := append(EnvWithBinaryPath(binary), "AGY_CLI_DISABLE_AUTO_UPDATE=true")
	if runtime.GOOS != "windows" {
		env = PrependPath(env, dir)
		env = append(env, "BROWSER="+filepath.Join(dir, "open"))
	}
	cmd.Env = env
	if err := PrepareLaunch(cmd, append([]string{binary}, args...)); err != nil {
		return "", err
	}
	var out cappedBuffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", err
	}
	if out.overflow {
		return "", fmt.Errorf("usage report exceeded %d bytes", maxUsageCommandOutput)
	}
	return out.String(), nil
}

// privateProbeDir creates a private working directory for one probe and fills it with failing
// open/xdg-open shims, so a silent probe never opens a browser sign-in when the login expired.
func privateProbeDir() (string, func(), error) {
	dir, err := os.MkdirTemp("", "agy-usage-*")
	if err != nil {
		return "", func() {}, err
	}
	if runtime.GOOS == "windows" {
		return dir, func() { _ = os.RemoveAll(dir) }, nil
	}
	for _, name := range []string{"open", "xdg-open"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
			_ = os.RemoveAll(dir)
			return "", func() {}, err
		}
	}
	return dir, func() { _ = os.RemoveAll(dir) }, nil
}

// cappedBuffer keeps a noisy usage report from growing without bound.
type cappedBuffer struct {
	bytes.Buffer
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	remaining := maxUsageCommandOutput - b.Len()
	if remaining <= 0 {
		b.overflow = true
		return len(p), nil
	}
	if len(p) > remaining {
		_, _ = b.Buffer.Write(p[:remaining])
		b.overflow = true
		return len(p), nil
	}
	return b.Buffer.Write(p)
}
