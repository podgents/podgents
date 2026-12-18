package monitoring

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// volatileDisplayLabels are display-only labels excluded from series fingerprints
// so renaming an app, cluster, environment, or workspace does not split the time series.
var volatileDisplayLabels = map[string]bool{
	"app_name":         true,
	"cluster_name":     true,
	"environment_name": true,
	"workspace_name":   true,
}

func seriesFingerprint(name, targetKind, targetID, plugin string, labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for k := range labels {
		if volatileDisplayLabels[k] {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	h := sha256.New()
	_, _ = fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s", name, targetKind, targetID, plugin)
	for _, k := range keys {
		_, _ = fmt.Fprintf(h, "\x00%s=%s", k, labels[k])
	}
	return hex.EncodeToString(h.Sum(nil))
}

func normalizeTargetKind(kind string, labels map[string]string) string {
	k := strings.ToLower(strings.TrimSpace(kind))
	if k == "" && labels != nil {
		k = strings.ToLower(strings.TrimSpace(labels["podgents_target_kind"]))
	}
	switch k {
	case "machine", "cluster", "environment", "app", "system", "container", "custom":
		return k
	default:
		return "machine"
	}
}

func firstLabel(labels map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := strings.TrimSpace(labels[k]); v != "" {
			return v
		}
	}
	return ""
}

func sanitizeLabels(labels map[string]string) map[string]string {
	out := make(map[string]string, len(labels))
	for k, v := range labels {
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if k == "" || k == "__name__" || v == "" {
			continue
		}
		out[truncateRunes(k, 128)] = truncateRunes(v, 512)
	}
	return out
}

// truncateRunes truncates s to at most maxRunes valid UTF-8 runes.
func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	return string(runes[:maxRunes])
}

func autoStepSeconds(span time.Duration) int {
	switch {
	case span <= 30*time.Minute:
		return 15
	case span <= 2*time.Hour:
		return 30
	case span <= 6*time.Hour:
		return 60
	case span <= 24*time.Hour:
		return 300
	case span <= 72*time.Hour:
		return 900
	default:
		return 1800
	}
}

func normalizeAggregation(agg string) string {
	switch v := strings.ToLower(strings.TrimSpace(agg)); v {
	case "max", "min", "sum", "last":
		return v
	default:
		return "avg"
	}
}

func bytesToStrings(items [][]byte) []string {
	out := make([]string, len(items))
	for i, b := range items {
		out[i] = string(b)
	}
	return out
}

func normalizeQueryTargetKinds(single string, many []string) []string {
	raw := mergeUniqueStrings(single, many, 16)
	if len(raw) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(raw)+1)
	out := make([]string, 0, len(raw)+1)
	add := func(kind string) {
		k := strings.ToLower(strings.TrimSpace(kind))
		if k == "" || k == "all" || seen[k] {
			return
		}
		seen[k] = true
		out = append(out, k)
	}
	for _, item := range raw {
		k := strings.ToLower(strings.TrimSpace(item))
		add(k)
		// Container metrics from Kubernetes are stored under target_kind='app'.
		if k == "container" {
			add("app")
		}
	}
	return out
}

func mergeUniqueStrings(single string, many []string, limit int) []string {
	seen := make(map[string]bool, len(many)+1)
	out := make([]string, 0, len(many)+1)
	appendItem := func(val string) {
		trimmed := strings.TrimSpace(val)
		if trimmed == "" || seen[trimmed] {
			return
		}
		if limit > 0 && len(out) >= limit {
			return
		}
		seen[trimmed] = true
		out = append(out, trimmed)
	}
	if single != "" {
		for _, part := range strings.Split(single, ",") {
			appendItem(part)
		}
	}
	for _, item := range many {
		for _, part := range strings.Split(item, ",") {
			appendItem(part)
		}
	}
	return out
}

func mergeLabelFilters(exact map[string]string, multi map[string][]string) map[string][]string {
	if len(exact) == 0 && len(multi) == 0 {
		return nil
	}
	out := make(map[string][]string, len(exact)+len(multi))
	for k, vals := range multi {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		cleaned := mergeUniqueStrings("", vals, 50)
		if len(cleaned) > 0 {
			out[key] = cleaned
		}
	}
	for k, v := range exact {
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		if key == "" || val == "" {
			continue
		}
		out[key] = mergeUniqueStrings(val, out[key], 50)
	}
	return out
}
