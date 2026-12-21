package tools

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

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
