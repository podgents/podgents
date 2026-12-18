package monitoring

import (
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

func normalizeDashboardInput(in DashboardInput) (DashboardInput, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > 120 {
		return DashboardInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "name"})
	}
	desc := truncateRunes(strings.TrimSpace(in.Description), 500)
	timeRange := normalizeDashboardRange(in.TimeRange, false)
	refresh := in.RefreshSeconds
	if refresh < 0 || refresh > 3600 {
		return DashboardInput{}, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "refresh_seconds"})
	}
	panels, err := normalizeDashboardPanels(in.Panels)
	if err != nil {
		return DashboardInput{}, err
	}
	return DashboardInput{
		Name:           name,
		Description:    desc,
		TimeRange:      timeRange,
		RefreshSeconds: refresh,
		IsDefault:      in.IsDefault,
		Filters:        normalizeDashboardFilters(in.Filters),
		Panels:         panels,
	}, nil
}

func normalizeDashboardFilters(in DashboardFilters) DashboardFilters {
	return DashboardFilters{
		ClusterIDs:     mergeUniqueStrings("", in.ClusterIDs, 100),
		EnvironmentIDs: mergeUniqueStrings("", in.EnvironmentIDs, 100),
		MachineIDs:     mergeUniqueStrings("", in.MachineIDs, 100),
		AppIDs:         mergeUniqueStrings("", in.AppIDs, 100),
		Labels:         normalizePanelLabels(in.Labels),
	}
}

func normalizePanelLabels(raw map[string][]string) map[string][]string {
	if len(raw) == 0 {
		return nil
	}
	keys := make([]string, 0, len(raw))
	for k := range raw {
		trimmed := strings.TrimSpace(k)
		if trimmed != "" {
			keys = append(keys, trimmed)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	sort.Strings(keys)
	out := make(map[string][]string, len(keys))
	for _, key := range keys {
		if utf8.RuneCountInString(key) > 128 {
			continue
		}
		cleaned := mergeUniqueStrings("", raw[key], 50)
		if len(cleaned) > 0 {
			out[key] = cleaned
			if len(out) >= 20 {
				break
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizeDashboardPanels(panels []DashboardPanel) ([]DashboardPanel, error) {
	if len(panels) > maxDashboardPanels {
		return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "panels", "reason": "too_many_panels"})
	}
	out := make([]DashboardPanel, 0, len(panels))
	seen := make(map[string]bool, len(panels))
	for i, p := range panels {
		id := strings.TrimSpace(p.ID)
		if id == "" || seen[id] {
			id = fmt.Sprintf("panel_%d_%s", i+1, uuid.NewString()[:8])
		}
		seen[id] = true

		title := strings.TrimSpace(p.Title)
		if title == "" {
			title = strings.TrimSpace(p.Metric)
		}
		if title == "" || utf8.RuneCountInString(title) > 120 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": fmt.Sprintf("panels[%d].title", i)})
		}

		metric := strings.TrimSpace(p.Metric)
		if metric == "" || utf8.RuneCountInString(metric) > 160 {
			return nil, v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": fmt.Sprintf("panels[%d].metric", i)})
		}

		colSpan := p.ColSpan
		if colSpan < 2 {
			colSpan = 6
		} else if colSpan > 12 {
			colSpan = 12
		}
		rowSpan := p.RowSpan
		if rowSpan < 1 {
			rowSpan = 2
		} else if rowSpan > 4 {
			rowSpan = 4
		}
		seriesLimit := min(max(p.SeriesLimit, 0), 50)
		refreshSecs := min(max(p.RefreshSeconds, 0), 3600)

		targetIDs := mergeUniqueStrings(p.TargetID, p.TargetIDs, 100)
		targetID := ""
		if len(targetIDs) == 1 {
			targetID = targetIDs[0]
		}
		var normalizedTargetIDs []string
		if len(targetIDs) > 0 {
			normalizedTargetIDs = targetIDs
		}

		out = append(out, DashboardPanel{
			ID:             id,
			PresetID:       strings.TrimSpace(p.PresetID),
			Title:          title,
			Viz:            normalizePanelViz(p.Viz),
			Metric:         metric,
			TargetKind:     normalizePanelTargetKind(p.TargetKind),
			TargetID:       targetID,
			TargetIDs:      normalizedTargetIDs,
			Labels:         normalizePanelLabels(p.Labels),
			Plugin:         strings.TrimSpace(p.Plugin),
			Agg:            normalizeAggregation(p.Agg),
			Range:          normalizeDashboardRange(p.Range, true),
			Unit:           normalizePanelUnit(p.Unit),
			Decimals:       p.Decimals,
			Min:            p.Min,
			Max:            p.Max,
			WarnThreshold:  p.WarnThreshold,
			CritThreshold:  p.CritThreshold,
			Legend:         p.Legend,
			SeriesLimit:    seriesLimit,
			RefreshSeconds: refreshSecs,
			ColorScheme:    normalizePanelColor(p.ColorScheme),
			ColSpan:        colSpan,
			RowSpan:        rowSpan,
		})
	}
	return out, nil
}

func normalizePanelViz(raw string) string {
	switch v := strings.ToLower(strings.TrimSpace(raw)); v {
	case "line", "area", "bar", "stat", "gauge", "table":
		return v
	default:
		return "line"
	}
}

func normalizePanelTargetKind(raw string) string {
	switch v := strings.ToLower(strings.TrimSpace(raw)); v {
	case "machine", "cluster", "environment", "app", "system", "container", "custom":
		return v
	default:
		return "all"
	}
}

func normalizeDashboardRange(raw string, allowInherit bool) string {
	switch v := strings.TrimSpace(raw); v {
	case "15m", "1h", "6h", "24h", "7d":
		return v
	default:
		if allowInherit {
			return "inherit"
		}
		return "1h"
	}
}

func normalizePanelUnit(raw string) string {
	switch v := strings.ToLower(strings.TrimSpace(raw)); v {
	case "auto", "percent", "bytes", "millicores", "seconds", "ms", "rps", "number":
		return v
	default:
		return "auto"
	}
}

func normalizePanelColor(raw string) string {
	switch v := strings.ToLower(strings.TrimSpace(raw)); v {
	case "default", "emerald", "sky", "amber", "terra", "plum":
		return v
	default:
		return "default"
	}
}
