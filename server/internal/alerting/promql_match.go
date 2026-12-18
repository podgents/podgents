package alerting

import (
	"math"
	"regexp"
	"regexp/syntax"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/podgents/podgents/server/internal/monitoring"
)

func (e *evalContext) fetchInstant(metric string, matchers []LabelMatcher, lookback time.Duration) ([]EvalSample, error) {
	if e.store == nil {
		return nil, nil
	}
	eqLabels := exactMatchersMap(matchers)
	targetKind, targetID := e.queryTargetFilter()
	res, err := e.store.QueryRange(e.ctx, monitoring.QueryRequest{
		WorkspaceID: e.workspaceID,
		MetricName:  metric,
		TargetKind:  targetKind,
		TargetID:    targetID,
		Labels:      eqLabels,
		From:        e.now.Add(-lookback),
		To:          e.now,
		StepSeconds: 15,
		Aggregation: "last",
		Limit:       2000,
	})
	if err != nil {
		return nil, err
	}
	out := make([]EvalSample, 0, len(res.Series))
	for _, s := range res.Series {
		if !MatchLabels(s.Labels, matchers) || len(s.Points) == 0 {
			continue
		}
		out = append(out, EvalSample{
			MetricName: s.MetricName,
			TargetKind: s.TargetKind,
			TargetID:   s.TargetID,
			Labels:     s.Labels,
			Value:      s.Points[len(s.Points)-1].Value,
		})
	}
	return out, nil
}

func (e *evalContext) fetchRangeAgg(metric string, matchers []LabelMatcher, window time.Duration, agg string) ([]EvalSample, error) {
	if e.store == nil {
		return nil, nil
	}
	if window < 15*time.Second {
		window = 15 * time.Second
	}
	eqLabels := exactMatchersMap(matchers)
	targetKind, targetID := e.queryTargetFilter()
	res, err := e.store.QueryRawRange(e.ctx, monitoring.QueryRequest{
		WorkspaceID: e.workspaceID,
		MetricName:  metric,
		TargetKind:  targetKind,
		TargetID:    targetID,
		Labels:      eqLabels,
		From:        e.now.Add(-window),
		To:          e.now,
		Limit:       2000,
	})
	if err != nil {
		return nil, err
	}
	out := make([]EvalSample, 0, len(res.Series))
	for _, s := range res.Series {
		if !MatchLabels(s.Labels, matchers) || len(s.Points) == 0 {
			continue
		}
		val, ok := computeRangeAggregation(agg, s.Points)
		if !ok {
			continue
		}
		out = append(out, EvalSample{
			MetricName: s.MetricName,
			TargetKind: s.TargetKind,
			TargetID:   s.TargetID,
			Labels:     s.Labels,
			Value:      val,
		})
	}
	return out, nil
}

func (e *evalContext) queryTargetFilter() (string, string) {
	if e.scopeID != "" {
		return e.scopeKind, e.scopeID
	}
	if e.scopeKind != "" {
		return e.scopeKind, ""
	}
	return "", ""
}

func computeRangeAggregation(agg string, pts []monitoring.QueryPoint) (float64, bool) {
	if len(pts) == 0 {
		return 0, false
	}
	switch agg {
	case "last":
		return pts[len(pts)-1].Value, true
	case "count":
		return float64(len(pts)), true
	case "avg":
		var sum float64
		for _, p := range pts {
			sum += p.Value
		}
		return sum / float64(len(pts)), true
	case "sum":
		var sum float64
		for _, p := range pts {
			sum += p.Value
		}
		return sum, true
	case "min":
		m := pts[0].Value
		for _, p := range pts[1:] {
			if p.Value < m {
				m = p.Value
			}
		}
		return m, true
	case "max":
		m := pts[0].Value
		for _, p := range pts[1:] {
			if p.Value > m {
				m = p.Value
			}
		}
		return m, true
	case "delta":
		if len(pts) < 2 {
			return 0, false
		}
		return pts[len(pts)-1].Value - pts[0].Value, true
	case "increase":
		if len(pts) < 2 {
			return 0, false
		}
		var total float64
		for i := 1; i < len(pts); i++ {
			diff := pts[i].Value - pts[i-1].Value
			if diff >= 0 {
				total += diff
			} else {
				total += pts[i].Value
			}
		}
		return total, true
	case "rate":
		if len(pts) < 2 {
			return 0, false
		}
		dt := float64(pts[len(pts)-1].Timestamp-pts[0].Timestamp) / 1000.0
		if dt <= 0 {
			return 0, false
		}
		inc, ok := computeRangeAggregation("increase", pts)
		if !ok {
			return 0, false
		}
		return inc / dt, true
	case "irate":
		if len(pts) < 2 {
			return 0, false
		}
		prev, last := pts[len(pts)-2], pts[len(pts)-1]
		dt := float64(last.Timestamp-prev.Timestamp) / 1000.0
		if dt <= 0 {
			return 0, false
		}
		diff := last.Value - prev.Value
		if diff < 0 {
			diff = last.Value
		}
		return diff / dt, true
	default:
		return pts[len(pts)-1].Value, true
	}
}

// CompareFloat evaluates a comparison operator against two floats.
func CompareFloat(lhs float64, op string, rhs float64) bool {
	if math.IsNaN(lhs) || math.IsNaN(rhs) {
		return false
	}
	switch op {
	case ">":
		return lhs > rhs
	case ">=":
		return lhs >= rhs
	case "<":
		return lhs < rhs
	case "<=":
		return lhs <= rhs
	case "==":
		return math.Abs(lhs-rhs) < 1e-9
	case "!=":
		return math.Abs(lhs-rhs) >= 1e-9
	default:
		return false
	}
}

func applyArith(lhs float64, op string, rhs float64) (float64, bool) {
	switch op {
	case "+":
		return lhs + rhs, true
	case "-":
		return lhs - rhs, true
	case "*":
		return lhs * rhs, true
	case "/":
		if rhs == 0 {
			return 0, false
		}
		return lhs / rhs, true
	case "%":
		if rhs == 0 {
			return 0, false
		}
		return math.Mod(lhs, rhs), true
	default:
		return 0, false
	}
}

const matchRegexCacheMaxEntries = 512

var (
	matchRegexCacheMu sync.RWMutex
	matchRegexCache   = make(map[string]*regexp.Regexp, 32)
)

func compileAnchoredRegex(pattern string) (*regexp.Regexp, error) {
	matchRegexCacheMu.RLock()
	cached, ok := matchRegexCache[pattern]
	matchRegexCacheMu.RUnlock()
	if ok {
		return cached, nil
	}
	if _, err := syntax.Parse(pattern, syntax.Perl); err != nil {
		return nil, err
	}
	re, err := regexp.Compile("^(?:" + pattern + ")$")
	if err != nil {
		return nil, err
	}
	matchRegexCacheMu.Lock()
	if len(matchRegexCache) >= matchRegexCacheMaxEntries {
		clear(matchRegexCache)
	}
	matchRegexCache[pattern] = re
	matchRegexCacheMu.Unlock()
	return re, nil
}

// MatchLabels reports whether a label set satisfies all provided label matchers.
func MatchLabels(labels map[string]string, matchers []LabelMatcher) bool {
	for _, m := range matchers {
		v := ""
		if labels != nil {
			v = labels[m.Key]
		}
		switch m.Op {
		case "=":
			if v != m.Value {
				return false
			}
		case "!=":
			if v == m.Value {
				return false
			}
		case "=~":
			re, err := compileAnchoredRegex(m.Value)
			if err != nil || !re.MatchString(v) {
				return false
			}
		case "!~":
			re, err := compileAnchoredRegex(m.Value)
			if err != nil || re.MatchString(v) {
				return false
			}
		}
	}
	return true
}

func exactMatchersMap(matchers []LabelMatcher) map[string]string {
	out := make(map[string]string, len(matchers))
	for _, m := range matchers {
		if m.Op == "=" {
			if k := strings.TrimSpace(m.Key); k != "" {
				out[k] = m.Value
			}
		}
	}
	return out
}

func projectLabels(labels map[string]string, grouping []string, without bool) map[string]string {
	if len(grouping) == 0 {
		return projectLabelsWithSet(labels, nil, without)
	}
	set := make(map[string]struct{}, len(grouping))
	for _, g := range grouping {
		set[g] = struct{}{}
	}
	return projectLabelsWithSet(labels, set, without)
}

func projectLabelsWithSet(labels map[string]string, set map[string]struct{}, without bool) map[string]string {
	if len(set) == 0 {
		if !without || len(labels) == 0 {
			return map[string]string{}
		}
		out := make(map[string]string, len(labels))
		for k, v := range labels {
			out[k] = v
		}
		return out
	}
	capHint := len(set)
	if without && len(labels) > len(set) {
		capHint = len(labels) - len(set)
	}
	out := make(map[string]string, capHint)
	if without {
		for k, v := range labels {
			if _, excluded := set[k]; !excluded {
				out[k] = v
			}
		}
		return out
	}
	for k := range set {
		if v, ok := labels[k]; ok {
			out[k] = v
		}
	}
	return out
}

func labelSignature(labels map[string]string) string {
	n := len(labels)
	if n == 0 {
		return ""
	}
	if n == 1 {
		for k, v := range labels {
			return k + "=" + v
		}
	}
	var stack [8]string
	var keys []string
	if n <= len(stack) {
		keys = stack[:0]
	} else {
		keys = make([]string, 0, n)
	}
	totalLen := n - 1
	for k, v := range labels {
		keys = append(keys, k)
		totalLen += len(k) + 1 + len(v)
	}
	slices.Sort(keys)
	var b strings.Builder
	b.Grow(totalLen)
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('\x00')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(labels[k])
	}
	return b.String()
}

func seriesMatchKey(s EvalSample) string {
	return s.TargetKind + "\x01" + s.TargetID + "\x01" + labelSignature(s.Labels)
}
