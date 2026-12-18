package alerting

import (
	"strings"
	"testing"
	"time"

	"github.com/podgents/podgents/server/internal/monitoring"
)

func TestCompileVisualPromQL(t *testing.T) {
	got := CompileVisualPromQL("cpu_usage_active", "avg", 300, []LabelMatcher{{Key: "cpu", Op: "=", Value: "cpu-total"}}, ">=", 90)
	want := `avg_over_time(cpu_usage_active{cpu="cpu-total"}[5m]) >= 90`
	if got != want {
		t.Fatalf("CompileVisualPromQL = %q, want %q", got, want)
	}

	gotLast := CompileVisualPromQL("cluster_reachable", "last", 60, nil, "==", 0)
	if gotLast != `cluster_reachable == 0` {
		t.Fatalf("CompileVisualPromQL(last) = %q, want %q", gotLast, `cluster_reachable == 0`)
	}
}

func TestValidatePromQLAndPrimaryMetric(t *testing.T) {
	validCases := []struct {
		expr   string
		metric string
	}{
		{`cpu_usage_active > 90`, "cpu_usage_active"},
		{`avg_over_time(mem_used_percent{host=~"prod-.*"}[5m]) >= 85`, "mem_used_percent"},
		{`(app_pods_total - app_pods_ready) > 0`, "app_pods_total"},
		{`app_pods_total > 0 and app_pods_ready == 0`, "app_pods_total"},
		{`sum by (cluster_id) (rate(net_bytes_recv[5m])) > 1048576`, "net_bytes_recv"},
		{`increase(app_container_restarts[15m]) >= 3`, "app_container_restarts"},
		{`absent(cluster_reachable{cluster_name="prod"})`, "cluster_reachable"},
		{`topk(3, max_over_time(cpu_usage_active[10m])) > 80`, "cpu_usage_active"},
	}
	for _, tc := range validCases {
		if err := ValidatePromQL(tc.expr); err != nil {
			t.Fatalf("ValidatePromQL(%q) unexpected error: %v", tc.expr, err)
		}
		if m := ExtractPrimaryMetric(tc.expr); m != tc.metric {
			t.Fatalf("ExtractPrimaryMetric(%q) = %q, want %q", tc.expr, m, tc.metric)
		}
	}

	invalidCases := []string{
		"",
		"cpu_usage_active{cpu=",
		"rate(cpu_usage_active[5x])",
		"sum by (host (cpu_usage_active)",
		"cpu_usage_active{host=~\"[invalid\"}",
		`cpu_usage_active{host=~"foo)(bar"}`,
		`cpu_usage_active{host=~"a)|^(b"}`,
	}
	for _, expr := range invalidCases {
		if err := ValidatePromQL(expr); err == nil {
			t.Fatalf("ValidatePromQL(%q) expected error, got nil", expr)
		}
	}
}

func TestComputeRangeAggregationAndCounterReset(t *testing.T) {
	base := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	pts := []monitoring.QueryPoint{
		{Timestamp: base.UnixMilli(), Value: 10},
		{Timestamp: base.Add(30 * time.Second).UnixMilli(), Value: 25},
		{Timestamp: base.Add(60 * time.Second).UnixMilli(), Value: 5}, // counter reset
		{Timestamp: base.Add(90 * time.Second).UnixMilli(), Value: 20},
	}
	inc, ok := computeRangeAggregation("increase", pts)
	if !ok || inc != 35 {
		t.Fatalf("increase with counter reset = %v (ok=%v), want 35", inc, ok)
	}
	avg, _ := computeRangeAggregation("avg", pts)
	if avg != 15 {
		t.Fatalf("avg = %v, want 15", avg)
	}
	maxV, _ := computeRangeAggregation("max", pts)
	if maxV != 25 {
		t.Fatalf("max = %v, want 25", maxV)
	}
}

func TestMatchLabelsAndSilence(t *testing.T) {
	labels := map[string]string{"env": "prod", "pod": "orders-api-1", "region": "cn-hangzhou"}
	matchers := []LabelMatcher{
		{Key: "env", Op: "=", Value: "prod"},
		{Key: "pod", Op: "=~", Value: "orders-.*"},
		{Key: "region", Op: "!=", Value: "us-east"},
	}
	if !MatchLabels(labels, matchers) {
		t.Fatalf("expected labels to match")
	}
	if MatchLabels(labels, []LabelMatcher{{Key: "pod", Op: "!~", Value: "orders-.*"}}) {
		t.Fatalf("expected negative regex to reject")
	}
	if MatchLabels(map[string]string{"pod": "axxx"}, []LabelMatcher{{Key: "pod", Op: "=~", Value: "a)|^(b"}}) {
		t.Fatalf("expected unbalanced regex to fail anchored matching")
	}

	now := time.Now().UTC()
	silences := []Silence{{
		ID:        "s1",
		ScopeKind: ScopeApp,
		ScopeID:   "app-1",
		Severity:  SeverityWarning,
		Matchers:  []LabelMatcher{{Key: "env", Op: "=", Value: "prod"}},
		StartsAt:  now.Add(-10 * time.Minute),
		EndsAt:    now.Add(50 * time.Minute),
	}}
	rule := Rule{ID: "r1", ScopeKind: ScopeApp, Severity: SeverityWarning}
	if got := matchActiveSilence(silences, rule, "app-1", labels, now); got != "s1" {
		t.Fatalf("matchActiveSilence = %q, want s1", got)
	}
	if got := matchActiveSilence(silences, rule, "app-2", labels, now); got != "" {
		t.Fatalf("matchActiveSilence wrong scope = %q, want empty", got)
	}
}

func TestRulePresetsIntegrity(t *testing.T) {
	seenIDs := map[string]bool{}
	seenKeys := map[string]bool{}
	forbiddenMetrics := map[string]bool{
		"http_response_http_response_code": true,
		"mysql_threads_running":            true,
	}

	for _, preset := range ListRulePresets() {
		if seenIDs[preset.ID] {
			t.Fatalf("duplicate preset id %q", preset.ID)
		}
		seenIDs[preset.ID] = true

		if preset.BuiltinKey != "" {
			if seenKeys[preset.BuiltinKey] {
				t.Fatalf("duplicate builtin_key %q", preset.BuiltinKey)
			}
			seenKeys[preset.BuiltinKey] = true
		}

		if forbiddenMetrics[preset.MetricName] {
			t.Fatalf("preset %q references invalid metric %q", preset.ID, preset.MetricName)
		}

		expr := preset.PromQLExpr
		if preset.QueryMode == QueryModeVisual {
			expr = CompileVisualPromQL(preset.MetricName, preset.Aggregation, preset.WindowSeconds, preset.LabelMatchers, preset.Operator, preset.Threshold)
		}
		if err := ValidatePromQL(expr); err != nil {
			t.Fatalf("preset %q invalid PromQL %q: %v", preset.ID, expr, err)
		}
	}

	if cpuTpl, ok := BuiltinTemplateByKey("machine.cpu_high"); !ok {
		t.Fatal("missing machine.cpu_high")
	} else {
		hasCPUTotal := false
		for _, m := range cpuTpl.LabelMatchers {
			if m.Key == "cpu" && m.Op == "=" && m.Value == "cpu-total" {
				hasCPUTotal = true
			}
		}
		if !hasCPUTotal {
			t.Fatalf("machine.cpu_high must scope to cpu=cpu-total, got %+v", cpuTpl.LabelMatchers)
		}
	}

	if memHigh, ok := BuiltinTemplateByKey("cluster.mem_high"); !ok {
		t.Fatal("missing cluster.mem_high")
	} else if memHigh.QueryMode != QueryModeVisual || memHigh.PromQLExpr != "" {
		// A ranged PromQL rule would silently lose its upper bound when resaved from the visual editor.
		t.Fatalf("cluster.mem_high must stay visual, got mode %q expr %q", memHigh.QueryMode, memHigh.PromQLExpr)
	}

	for _, preset := range ListRulePresets() {
		if preset.ID != "preset-machine-disk-inodes" {
			continue
		}
		// Categraf only reports raw inode counts, so the preset derives the usage ratio itself.
		if !strings.Contains(preset.PromQLExpr, "disk_inodes_used") || !strings.Contains(preset.PromQLExpr, "disk_inodes_free") {
			t.Fatalf("inode preset must derive usage from raw inode counts, got %q", preset.PromQLExpr)
		}
		if !strings.Contains(preset.PromQLExpr, "fstype!~") || !strings.Contains(preset.PromQLExpr, `mode!="ro"`) {
			t.Fatalf("inode preset must exclude virtual and read-only filesystems, got %q", preset.PromQLExpr)
		}
		node, err := parsePromQL(preset.PromQLExpr)
		if err != nil {
			t.Fatalf("parse inode preset: %v", err)
		}
		var firstSel *selectorNode
		var walk func(promNode)
		walk = func(n promNode) {
			if firstSel != nil {
				return
			}
			switch v := n.(type) {
			case *selectorNode:
				firstSel = v
			case *binaryNode:
				walk(v.lhs)
				walk(v.rhs)
			}
		}
		walk(node)
		if firstSel == nil {
			t.Fatal("inode preset missing selector")
		}
		if !MatchLabels(map[string]string{"fstype": "ext4", "mode": "rw"}, firstSel.matchers) {
			t.Fatal("inode preset should match writable ext4 mounts")
		}
		if MatchLabels(map[string]string{"fstype": "tmpfs", "mode": "rw"}, firstSel.matchers) {
			t.Fatal("inode preset should exclude tmpfs mounts")
		}
		if MatchLabels(map[string]string{"fstype": "overlay", "mode": "rw"}, firstSel.matchers) {
			t.Fatal("inode preset should exclude overlay mounts")
		}
		if got := ExtractPrimaryMetric(preset.PromQLExpr); got != "disk_inodes_used" {
			t.Fatalf("inode preset primary metric = %q", got)
		}
	}

	for _, key := range []string{"cluster.node_not_ready", "environment.cluster_unhealthy"} {
		tpl, ok := BuiltinTemplateByKey(key)
		if !ok {
			t.Fatalf("missing %s", key)
		}
		if tpl.Aggregation == "max" {
			t.Fatalf("%s must not use max aggregation across a window", key)
		}
	}
}

func BenchmarkParsePromQL(b *testing.B) {
	expr := `sum by (cluster_id, env) (rate(net_bytes_recv{env="prod", pod=~"orders-.*", region!="us-east"}[5m])) / 1024 > 512`
	b.ReportAllocs()
	for b.Loop() {
		if _, err := parsePromQL(expr); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParsePromQLUncached(b *testing.B) {
	expr := `sum by (cluster_id, env) (rate(net_bytes_recv{env="prod", pod=~"orders-.*", region!="us-east"}[5m])) / 1024 > 512`
	b.ReportAllocs()
	for b.Loop() {
		if _, err := parsePromQLUncached(expr); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAggregateSamples(b *testing.B) {
	samples := make([]EvalSample, 200)
	for i := range samples {
		samples[i] = EvalSample{
			MetricName: "http_requests_total",
			TargetKind: "app",
			TargetID:   "app-1",
			Labels: map[string]string{
				"env":      "prod",
				"cluster":  "c-" + string(rune('a'+i%5)),
				"instance": "inst-" + string(rune('0'+i%10)),
			},
			Value: float64(i + 1),
		}
	}
	node := &aggNode{
		op:       "sum",
		grouping: []string{"env", "cluster"},
		groupSet: map[string]struct{}{"env": {}, "cluster": {}},
	}
	b.ReportAllocs()
	for b.Loop() {
		res := aggregateSamples(node, samples, "", "")
		if len(res) != 5 {
			b.Fatalf("expected 5 groups, got %d", len(res))
		}
	}
}

func BenchmarkLexPromQL(b *testing.B) {
	expr := `sum by (cluster_id, env) (rate(net_bytes_recv{env="prod", pod=~"orders-.*", region!="us-east"}[5m])) / 1024 > 512`
	b.ReportAllocs()
	for b.Loop() {
		if _, err := lexPromQL(expr); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMatchLabels(b *testing.B) {
	labels := map[string]string{"env": "prod", "pod": "orders-api-1", "region": "cn-hangzhou", "cluster_id": "c-1"}
	matchers := []LabelMatcher{
		{Key: "env", Op: "=", Value: "prod"},
		{Key: "pod", Op: "=~", Value: "orders-.*"},
		{Key: "region", Op: "!=", Value: "us-east"},
	}
	b.ReportAllocs()
	for b.Loop() {
		if !MatchLabels(labels, matchers) {
			b.Fatal("expected match")
		}
	}
}

func BenchmarkLabelSignature(b *testing.B) {
	labels := map[string]string{"env": "prod", "pod": "orders-api-1", "region": "cn-hangzhou", "cluster_id": "c-1"}
	b.ReportAllocs()
	for b.Loop() {
		if labelSignature(labels) == "" {
			b.Fatal("empty signature")
		}
	}
}

func BenchmarkProjectLabels(b *testing.B) {
	labels := map[string]string{"env": "prod", "cluster": "c-a", "instance": "inst-0", "region": "cn-hangzhou"}
	grouping := []string{"env", "cluster"}
	b.ReportAllocs()
	for b.Loop() {
		out := projectLabels(labels, grouping, false)
		if len(out) != 2 {
			b.Fatal("unexpected projected labels")
		}
	}
}
