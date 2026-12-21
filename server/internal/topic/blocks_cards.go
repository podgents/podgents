package topic

import (
	"fmt"
	"strings"
)

func normalizeEntityCardBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	kind := strings.TrimSpace(strVal(blk["kind"]))
	if !validEntityCardKinds[kind] {
		return nil, invalid(prefix+".kind", "invalid_entity_kind")
	}
	targetID := strings.TrimSpace(strVal(blk["target_id"]))
	if targetID == "" || len(targetID) > 128 {
		return nil, invalid(prefix+".target_id", "invalid_target_id")
	}
	size := strings.TrimSpace(strVal(blk["size"]))
	if size == "" {
		size = "standard"
	}
	if size != "compact" && size != "standard" {
		return nil, invalid(prefix+".size", "invalid_card_size")
	}
	out := MessageBlock{
		"id":        id,
		"type":      "entity_card",
		"kind":      kind,
		"target_id": targetID,
		"size":      size,
	}
	if snap := normalizeSnapshot(blk["snapshot"]); len(snap) > 0 {
		out["snapshot"] = snap
	}
	return out, nil
}

func normalizeCardGridBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	rawItems, ok := sliceVal(blk["items"])
	if !ok || len(rawItems) == 0 || len(rawItems) > 8 {
		return nil, invalid(prefix+".items", "invalid_items_count")
	}
	columns := 2
	if c, ok := intVal(blk["columns"]); ok {
		if c != 2 && c != 3 {
			return nil, invalid(prefix+".columns", "invalid_columns")
		}
		columns = c
	}
	items := make([]map[string]any, 0, len(rawItems))
	for i, raw := range rawItems {
		m, ok := mapVal(raw)
		if !ok {
			return nil, invalid(fmt.Sprintf("%s.items[%d]", prefix, i), "invalid_item")
		}
		kind := strings.TrimSpace(strVal(m["kind"]))
		if !validEntityCardKinds[kind] {
			return nil, invalid(fmt.Sprintf("%s.items[%d].kind", prefix, i), "invalid_entity_kind")
		}
		targetID := strings.TrimSpace(strVal(m["target_id"]))
		if targetID == "" || len(targetID) > 128 {
			return nil, invalid(fmt.Sprintf("%s.items[%d].target_id", prefix, i), "invalid_target_id")
		}
		entry := map[string]any{"kind": kind, "target_id": targetID}
		if snap := normalizeSnapshot(m["snapshot"]); len(snap) > 0 {
			entry["snapshot"] = snap
		}
		items = append(items, entry)
	}
	out := MessageBlock{"id": id, "type": "card_grid", "columns": columns, "items": items}
	if title := trimLimit(strVal(blk["title"]), 120); title != "" {
		out["title"] = title
	}
	return out, nil
}

func normalizeMonitoringBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	size := strings.TrimSpace(strVal(blk["size"]))
	if size == "" {
		size = "wide"
	}
	if size != "compact" && size != "wide" {
		return nil, invalid(prefix+".size", "invalid_card_size")
	}
	mode := strings.TrimSpace(strVal(blk["mode"]))
	if mode == "" {
		mode = "live"
	}
	if mode != "live" && mode != "snapshot" {
		return nil, invalid(prefix+".mode", "invalid_monitoring_mode")
	}
	presetID := strings.TrimSpace(strVal(blk["preset_id"]))
	panel, hasPanel := mapVal(blk["panel"])
	if presetID == "" && (!hasPanel || len(panel) == 0) {
		return nil, invalid(prefix, "monitoring_preset_or_panel_required")
	}
	out := MessageBlock{"id": id, "type": "monitoring", "size": size, "mode": mode}
	if presetID != "" {
		out["preset_id"] = trimLimit(presetID, 120)
	}
	if hasPanel && len(panel) > 0 {
		out["panel"] = panel
	}
	if series, ok := sliceVal(blk["snapshot_series"]); ok && len(series) > 0 {
		out["snapshot_series"] = series
	}
	return out, nil
}

func normalizeStatsBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	size := strings.TrimSpace(strVal(blk["size"]))
	if size == "" {
		size = "wide"
	}
	if size != "compact" && size != "wide" {
		return nil, invalid(prefix+".size", "invalid_card_size")
	}
	rng := strings.TrimSpace(strVal(blk["range"]))
	if rng == "" {
		rng = "7d"
	}
	if rng != "today" && rng != "7d" && rng != "30d" {
		return nil, invalid(prefix+".range", "invalid_stats_range")
	}
	return MessageBlock{"id": id, "type": "stats", "size": size, "range": rng}, nil
}

func normalizeMetricsBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	rawItems, ok := sliceVal(blk["items"])
	if !ok || len(rawItems) == 0 || len(rawItems) > 8 {
		return nil, invalid(prefix+".items", "invalid_items_count")
	}
	items := make([]map[string]any, 0, len(rawItems))
	for i, raw := range rawItems {
		m, ok := mapVal(raw)
		if !ok {
			return nil, invalid(fmt.Sprintf("%s.items[%d]", prefix, i), "invalid_metric")
		}
		label := trimLimit(strVal(m["label"]), 80)
		value := trimLimit(strVal(m["value"]), 64)
		if label == "" || value == "" {
			return nil, invalid(fmt.Sprintf("%s.items[%d]", prefix, i), "metric_required")
		}
		entry := map[string]any{"label": label, "value": value}
		if delta := trimLimit(strVal(m["delta"]), 32); delta != "" {
			entry["delta"] = delta
		}
		if tone := strings.TrimSpace(strVal(m["tone"])); tone != "" {
			if !validSemanticTones[tone] {
				return nil, invalid(fmt.Sprintf("%s.items[%d].tone", prefix, i), "invalid_tone")
			}
			entry["tone"] = tone
		}
		if spark, ok := floatSliceVal(m["sparkline"]); ok && len(spark) > 1 {
			if len(spark) > 60 {
				spark = spark[len(spark)-60:]
			}
			entry["sparkline"] = spark
		}
		items = append(items, entry)
	}
	out := MessageBlock{"id": id, "type": "metrics", "items": items}
	if title := trimLimit(strVal(blk["title"]), 120); title != "" {
		out["title"] = title
	}
	return out, nil
}

func normalizeChartBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	title := trimLimit(strVal(blk["title"]), 120)
	if title == "" {
		return nil, invalid(prefix+".title", "title_required")
	}
	chartType := strings.TrimSpace(strVal(blk["chart_type"]))
	if !validChartTypes[chartType] {
		return nil, invalid(prefix+".chart_type", "invalid_chart_type")
	}
	out := MessageBlock{"id": id, "type": "chart", "title": title, "chart_type": chartType}
	if unit := trimLimit(strVal(blk["unit"]), 24); unit != "" {
		out["unit"] = unit
	}
	if rawLabels, ok := sliceVal(blk["labels"]); ok && len(rawLabels) > 0 {
		if len(rawLabels) > 100 {
			return nil, invalid(prefix+".labels", "too_many_labels")
		}
		labels := make([]string, 0, len(rawLabels))
		for _, item := range rawLabels {
			labels = append(labels, trimLimit(strVal(item), 64))
		}
		out["labels"] = labels
	}
	if rawSeries, ok := sliceVal(blk["series"]); ok && len(rawSeries) > 0 {
		if len(rawSeries) > 8 {
			return nil, invalid(prefix+".series", "too_many_series")
		}
		series := make([]map[string]any, 0, len(rawSeries))
		for i, raw := range rawSeries {
			sm, ok := mapVal(raw)
			if !ok {
				return nil, invalid(fmt.Sprintf("%s.series[%d]", prefix, i), "invalid_series")
			}
			name := trimLimit(strVal(sm["name"]), 64)
			vals, ok := floatSliceVal(sm["values"])
			if !ok || len(vals) == 0 || len(vals) > 100 {
				return nil, invalid(fmt.Sprintf("%s.series[%d].values", prefix, i), "invalid_series_values")
			}
			entry := map[string]any{"name": name, "values": vals}
			if color := trimLimit(strVal(sm["color"]), 32); color != "" {
				entry["color"] = color
			}
			series = append(series, entry)
		}
		out["series"] = series
	}
	if rawItems, ok := sliceVal(blk["items"]); ok && len(rawItems) > 0 {
		if len(rawItems) > 24 {
			return nil, invalid(prefix+".items", "too_many_items")
		}
		items := make([]map[string]any, 0, len(rawItems))
		for i, raw := range rawItems {
			im, ok := mapVal(raw)
			if !ok {
				return nil, invalid(fmt.Sprintf("%s.items[%d]", prefix, i), "invalid_item")
			}
			label := trimLimit(strVal(im["label"]), 80)
			val, ok := floatVal(im["value"])
			if label == "" || !ok {
				return nil, invalid(fmt.Sprintf("%s.items[%d]", prefix, i), "item_required")
			}
			entry := map[string]any{"label": label, "value": val}
			if disp := trimLimit(strVal(im["display"]), 48); disp != "" {
				entry["display"] = disp
			}
			if color := trimLimit(strVal(im["color"]), 32); color != "" {
				entry["color"] = color
			}
			items = append(items, entry)
		}
		out["items"] = items
	}
	_, hasSeries := out["series"]
	_, hasItems := out["items"]
	if !hasSeries && !hasItems {
		return nil, invalid(prefix, "chart_data_required")
	}
	return out, nil
}

func normalizeSnapshot(raw any) map[string]any {
	m, ok := mapVal(raw)
	if !ok {
		return nil
	}
	snap := map[string]any{}
	if v := trimLimit(strVal(m["title"]), 120); v != "" {
		snap["title"] = v
	}
	if v := trimLimit(strVal(m["subtitle"]), 180); v != "" {
		snap["subtitle"] = v
	}
	if v := trimLimit(strVal(m["status"]), 48); v != "" {
		snap["status"] = v
	}
	if v := trimLimit(strVal(m["meta"]), 120); v != "" {
		snap["meta"] = v
	}
	return snap
}
