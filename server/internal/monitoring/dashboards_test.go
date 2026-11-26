package monitoring

import "testing"

func TestNormalizeDashboardInput(t *testing.T) {
	valid, err := normalizeDashboardInput(DashboardInput{
		Name:           "  Host Overview  ",
		TimeRange:      "6h",
		RefreshSeconds: 30,
		IsDefault:      true,
		Filters: DashboardFilters{
			ClusterIDs: []string{" c1 ", "c1", "c2"},
			MachineIDs: []string{"m1"},
			Labels:     map[string][]string{"node": {" w1 ", "w2", "w1"}, "": {"ignored"}},
		},
		Panels: []DashboardPanel{
			{
				ID:         "p1",
				Title:      "CPU Usage",
				Viz:        "gauge",
				Metric:     "cpu_usage_active",
				TargetKind: "machine",
				TargetIDs:  []string{"m1", "m2", "m1"},
				Labels:     map[string][]string{"cpu": {"cpu-total"}},
				Agg:        "max",
				Range:      "inherit",
				Unit:       "percent",
				ColSpan:    4,
				RowSpan:    2,
			},
			{
				Title:   "",
				Viz:     "unknown",
				Metric:  "mem_used_percent",
				ColSpan: 1,
				RowSpan: 9,
			},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if valid.Name != "Host Overview" {
		t.Fatalf("name = %q, want Host Overview", valid.Name)
	}
	if len(valid.Panels) != 2 {
		t.Fatalf("panels len = %d, want 2", len(valid.Panels))
	}
	if valid.Panels[0].Viz != "gauge" || valid.Panels[0].Agg != "max" || valid.Panels[0].ColSpan != 4 {
		t.Fatalf("unexpected panel[0]: %+v", valid.Panels[0])
	}
	if len(valid.Filters.ClusterIDs) != 2 || len(valid.Filters.Labels["node"]) != 2 {
		t.Fatalf("unexpected normalized dashboard filters: %+v", valid.Filters)
	}
	if len(valid.Panels[0].TargetIDs) != 2 || valid.Panels[0].TargetID != "" || len(valid.Panels[0].Labels["cpu"]) != 1 {
		t.Fatalf("expected deduplicated multi-target and label filters on panel[0]: %+v", valid.Panels[0])
	}
	if valid.Panels[1].Title != "mem_used_percent" || valid.Panels[1].Viz != "line" {
		t.Fatalf("expected fallback title & viz on panel[1]: %+v", valid.Panels[1])
	}
	if valid.Panels[1].ColSpan != 6 || valid.Panels[1].RowSpan != 4 {
		t.Fatalf("expected clamped col/row span on panel[1]: %+v", valid.Panels[1])
	}
	if valid.Panels[1].ID == "" || valid.Panels[1].ID == valid.Panels[0].ID {
		t.Fatalf("expected generated unique panel ID: %+v", valid.Panels[1])
	}
}

func TestNormalizeDashboardInputRejectsInvalid(t *testing.T) {
	if _, err := normalizeDashboardInput(DashboardInput{Name: "   "}); err == nil {
		t.Fatal("expected error for blank dashboard name")
	}
	if _, err := normalizeDashboardInput(DashboardInput{
		Name:   "Bad Panel",
		Panels: []DashboardPanel{{Title: "No Metric"}},
	}); err == nil {
		t.Fatal("expected error for missing panel metric")
	}
	if _, err := normalizeDashboardInput(DashboardInput{
		Name:           "Bad Refresh",
		RefreshSeconds: 9999,
	}); err == nil {
		t.Fatal("expected error for out-of-range refresh_seconds")
	}
}
