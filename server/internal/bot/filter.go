package bot

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// NormalizeStringList trims, deduplicates (case-insensitively), and validates a filter list.
func NormalizeStringList(field string, values []string, maxItems, maxRunes int) ([]string, error) {
	if len(values) == 0 {
		return []string{}, nil
	}
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, raw := range values {
		item := strings.TrimSpace(raw)
		if item == "" {
			continue
		}
		if utf8.RuneCountInString(item) > maxRunes {
			return nil, invalid(field, "item_too_long")
		}
		key := strings.ToLower(item)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, item)
		if len(out) > maxItems {
			return nil, invalid(field, "too_many_items")
		}
	}
	return out, nil
}

// NormalizeFieldFilters validates dotted JSON path filters and operators.
func NormalizeFieldFilters(field string, filters []FieldFilter) ([]FieldFilter, error) {
	if len(filters) == 0 {
		return []FieldFilter{}, nil
	}
	if len(filters) > MaxFilterItems {
		return nil, invalid(field, "too_many_items")
	}
	out := make([]FieldFilter, 0, len(filters))
	for _, f := range filters {
		path := strings.TrimSpace(f.Path)
		op := strings.ToLower(strings.TrimSpace(f.Op))
		if op == "" {
			op = FilterOpEquals
		}
		val := strings.TrimSpace(f.Value)
		if path == "" || len(path) > MaxFilterPathLength || strings.ContainsAny(path, "\r\n\x00") {
			return nil, invalid(field, "invalid_path")
		}
		segments := strings.Split(path, ".")
		for _, seg := range segments {
			if strings.TrimSpace(seg) == "" {
				return nil, invalid(field, "invalid_path")
			}
		}
		if op != FilterOpEquals && op != FilterOpContains {
			return nil, invalid(field, "invalid_operator")
		}
		if utf8.RuneCountInString(val) > MaxFilterValueRunes {
			return nil, invalid(field, "value_too_long")
		}
		out = append(out, FieldFilter{Path: path, Op: op, Value: val})
	}
	return out, nil
}

// NormalizeWatcherFilter validates keyword and JSON field rules on a watcher.
func NormalizeWatcherFilter(in WatcherFilter) (WatcherFilter, error) {
	keywords, err := NormalizeStringList("filter.keywords", in.Keywords, MaxFilterItems, MaxFilterValueRunes)
	if err != nil {
		return WatcherFilter{}, err
	}
	fields, err := NormalizeFieldFilters("filter.field_filters", in.FieldFilters)
	if err != nil {
		return WatcherFilter{}, err
	}
	return WatcherFilter{
		Keywords:     keywords,
		FieldFilters: fields,
	}, nil
}

// MatchEventType checks whether eventType is allowed by the whitelist (empty allows all).
func MatchEventType(eventType string, whitelist []string) bool {
	if len(whitelist) == 0 {
		return true
	}
	actual := strings.TrimSpace(eventType)
	if actual == "" {
		return false
	}
	for _, allowed := range whitelist {
		if strings.EqualFold(actual, strings.TrimSpace(allowed)) {
			return true
		}
	}
	return false
}

// MatchKeywords reports whether text contains at least one keyword case-insensitively (empty allows all).
func MatchKeywords(text string, keywords []string) bool {
	if len(keywords) == 0 {
		return true
	}
	lower := strings.ToLower(text)
	for _, kw := range keywords {
		needle := strings.ToLower(strings.TrimSpace(kw))
		if needle != "" && strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

// MatchFieldFilters reports whether rawBody is valid JSON satisfying every field filter.
func MatchFieldFilters(rawBody []byte, filters []FieldFilter) bool {
	if len(filters) == 0 {
		return true
	}
	dec := json.NewDecoder(bytes.NewReader(rawBody))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return false
	}
	for _, f := range filters {
		val, ok := lookupJSONPath(doc, f.Path)
		if !ok {
			return false
		}
		actual, ok := formatJSONScalar(val)
		if !ok {
			return false
		}
		switch f.Op {
		case FilterOpEquals:
			if actual != f.Value {
				return false
			}
		case FilterOpContains:
			if !strings.Contains(strings.ToLower(actual), strings.ToLower(f.Value)) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// MatchWebhookFilters evaluates event type whitelist, keywords, and JSON field filters in order.
// Returns (true, "") on match, or (false, reason) on mismatch.
func MatchWebhookFilters(eventType string, rawBody []byte, eventTypes, keywords []string, fieldFilters []FieldFilter) (bool, string) {
	if !MatchEventType(eventType, eventTypes) {
		return false, "event_type_filtered"
	}
	if !MatchKeywords(string(rawBody), keywords) {
		return false, "keyword_filtered"
	}
	if !MatchFieldFilters(rawBody, fieldFilters) {
		return false, "field_filtered"
	}
	return true, ""
}

// MatchWatcherFilter evaluates optional watcher keywords (against full body or diff) and JSON fields.
func MatchWatcherFilter(rawBody []byte, diff string, filter WatcherFilter) (bool, string) {
	if len(filter.Keywords) > 0 {
		if !MatchKeywords(string(rawBody), filter.Keywords) && !MatchKeywords(diff, filter.Keywords) {
			return false, "keyword_filtered"
		}
	}
	if !MatchFieldFilters(rawBody, filter.FieldFilters) {
		return false, "field_filtered"
	}
	return true, ""
}

func extractJSONEventType(rawBody []byte) string {
	var top map[string]any
	if err := json.Unmarshal(rawBody, &top); err != nil {
		return ""
	}
	for _, key := range []string{"type", "event"} {
		if v, ok := top[key].(string); ok {
			if trimmed := strings.TrimSpace(v); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func lookupJSONPath(doc any, path string) (any, bool) {
	cur := doc
	for _, segment := range strings.Split(path, ".") {
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[segment]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(segment)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			cur = node[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

func formatJSONScalar(v any) (string, bool) {
	switch val := v.(type) {
	case string:
		return val, true
	case json.Number:
		return val.String(), true
	case float64:
		return strconv.FormatFloat(val, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(val), true
	case nil:
		return "null", true
	default:
		raw, err := json.Marshal(val)
		if err != nil {
			return "", false
		}
		return string(raw), true
	}
}

const maxLCSLines = 256

// ComputeCompactDiff builds a bounded line-level diff between prev and next snapshots.
func ComputeCompactDiff(prev, next string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = MaxWatcherDiffBytes
	}
	normPrev := strings.ReplaceAll(prev, "\r\n", "\n")
	normNext := strings.ReplaceAll(next, "\r\n", "\n")
	if normPrev == normNext {
		return ""
	}
	a := splitLines(normPrev)
	b := splitLines(normNext)

	prefix := 0
	for prefix < len(a) && prefix < len(b) && a[prefix] == b[prefix] {
		prefix++
	}
	aEnd := len(a)
	bEnd := len(b)
	for aEnd > prefix && bEnd > prefix && a[aEnd-1] == b[bEnd-1] {
		aEnd--
		bEnd--
	}
	aMid := a[prefix:aEnd]
	bMid := b[prefix:bEnd]

	var out strings.Builder
	fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", prefix+1, len(aMid), prefix+1, len(bMid))

	if len(aMid) <= maxLCSLines && len(bMid) <= maxLCSLines {
		writeLCSDiff(&out, aMid, bMid, maxBytes)
	} else {
		for _, line := range aMid {
			out.WriteString("- ")
			out.WriteString(line)
			out.WriteByte('\n')
			if out.Len() > maxBytes {
				break
			}
		}
		for _, line := range bMid {
			if out.Len() > maxBytes {
				break
			}
			out.WriteString("+ ")
			out.WriteString(line)
			out.WriteByte('\n')
		}
	}
	return truncateUTF8Bytes(strings.TrimRight(out.String(), "\n"), maxBytes)
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	if s == "" {
		return []string{""}
	}
	return strings.Split(s, "\n")
}

func writeLCSDiff(out *strings.Builder, a, b []string, maxBytes int) {
	m, n := len(a), len(b)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	i, j := 0, 0
	for i < m || j < n {
		if out.Len() > maxBytes {
			return
		}
		if i < m && j < n && a[i] == b[j] {
			i++
			j++
			continue
		}
		if i < m && (j == n || dp[i+1][j] >= dp[i][j+1]) {
			out.WriteString("- ")
			out.WriteString(a[i])
			out.WriteByte('\n')
			i++
		} else {
			out.WriteString("+ ")
			out.WriteString(b[j])
			out.WriteByte('\n')
			j++
		}
	}
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	const suffix = "\n...(truncated)"
	limit := maxBytes - len(suffix)
	if limit <= 0 {
		limit = maxBytes
		for limit > 0 && !utf8.RuneStart(s[limit]) {
			limit--
		}
		return s[:limit]
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit] + suffix
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	const suffix = "…"
	limit := maxRunes - 1
	if limit < 0 {
		return ""
	}
	count := 0
	for idx := range s {
		if count == limit {
			return s[:idx] + suffix
		}
		count++
	}
	return s
}

func sanitizeSnapshotUTF8(raw []byte, maxBytes int) string {
	text := string(raw)
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "\uFFFD")
	}
	text = strings.ReplaceAll(text, "\x00", "")
	return truncateUTF8Bytes(text, maxBytes)
}
