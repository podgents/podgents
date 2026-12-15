package topic

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	maxMessageBlocks     = 16
	maxMessageBlocksSize = 128 * 1024
)

var (
	blockIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

	validEntityCardKinds = map[string]bool{
		"app": true, "agent": true, "topic": true, "automation": true,
		"machine": true, "cluster": true, "environment": true, "project": true, "group": true,
	}
	validFormEntityKinds = map[string]bool{
		"app": true, "environment": true, "cluster": true, "machine": true,
		"agent": true, "project": true, "group": true, "member": true,
	}
	validFormFieldTypes = map[string]bool{
		"radio": true, "option_cards": true, "checkbox": true, "select": true,
		"text": true, "textarea": true, "number": true, "slider": true,
		"toggle": true, "date": true, "entity_select": true,
	}
	validChartTypes = map[string]bool{
		"line": true, "area": true, "bar": true, "rank": true, "donut": true,
	}
	validSemanticTones = map[string]bool{
		"neutral": true, "ok": true, "warn": true, "err": true, "run": true,
	}
	validCalloutTones = map[string]bool{
		"info": true, "success": true, "warn": true, "error": true,
	}
	validChecklistStatuses = map[string]bool{
		"done": true, "active": true, "pending": true, "failed": true, "skipped": true,
	}
)

// MessageBlock is a structured rich content block attached to a topic message.
type MessageBlock map[string]any

// NormalizeBlocks validates and canonicalizes message blocks before persistence.
func NormalizeBlocks(blocks []MessageBlock) ([]MessageBlock, error) {
	if len(blocks) == 0 {
		return nil, nil
	}
	if len(blocks) > maxMessageBlocks {
		return nil, invalid("blocks", "too_many_blocks")
	}
	rawBytes, err := json.Marshal(blocks)
	if err != nil {
		return nil, invalid("blocks", "invalid_blocks_json")
	}
	if len(rawBytes) > maxMessageBlocksSize {
		return nil, invalid("blocks", "blocks_too_large")
	}

	usedIDs := make(map[string]bool, len(blocks))
	out := make([]MessageBlock, 0, len(blocks))
	for i, blk := range blocks {
		if blk == nil {
			return nil, invalid(fmt.Sprintf("blocks[%d]", i), "block_required")
		}
		id := strings.TrimSpace(strVal(blk["id"]))
		if id == "" {
			for n := i + 1; ; n++ {
				candidate := fmt.Sprintf("blk_%d", n)
				if !usedIDs[candidate] {
					id = candidate
					break
				}
			}
		} else if !blockIDPattern.MatchString(id) {
			return nil, invalid(fmt.Sprintf("blocks[%d].id", i), "invalid_block_id")
		}
		if usedIDs[id] {
			return nil, invalid(fmt.Sprintf("blocks[%d].id", i), "duplicate_block_id")
		}
		usedIDs[id] = true

		blockType := strings.TrimSpace(strVal(blk["type"]))
		normalized, err := normalizeSingleBlock(i, id, blockType, blk)
		if err != nil {
			return nil, err
		}
		out = append(out, normalized)
	}
	return out, nil
}

func normalizeSingleBlock(index int, id, blockType string, blk MessageBlock) (MessageBlock, error) {
	prefix := fmt.Sprintf("blocks[%d]", index)
	switch blockType {
	case "entity_card":
		return normalizeEntityCardBlock(prefix, id, blk)
	case "card_grid":
		return normalizeCardGridBlock(prefix, id, blk)
	case "monitoring":
		return normalizeMonitoringBlock(prefix, id, blk)
	case "stats":
		return normalizeStatsBlock(prefix, id, blk)
	case "form":
		return normalizeFormBlock(prefix, id, blk)
	case "confirm":
		return normalizeConfirmBlock(prefix, id, blk)
	case "actions":
		return normalizeActionsBlock(prefix, id, blk)
	case "metrics":
		return normalizeMetricsBlock(prefix, id, blk)
	case "chart":
		return normalizeChartBlock(prefix, id, blk)
	case "callout":
		return normalizeCalloutBlock(prefix, id, blk)
	case "key_value":
		return normalizeKeyValueBlock(prefix, id, blk)
	case "checklist":
		return normalizeChecklistBlock(prefix, id, blk)
	case "timeline":
		return normalizeTimelineBlock(prefix, id, blk)
	case "diff":
		return normalizeDiffBlock(prefix, id, blk)
	case "collapsible":
		return normalizeCollapsibleBlock(prefix, id, blk)
	case "tabs":
		return normalizeTabsBlock(prefix, id, blk)
	default:
		return nil, invalid(prefix+".type", "unsupported_block_type")
	}
}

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
	out := MessageBlock{
		"id":      id,
		"type":    "card_grid",
		"columns": columns,
		"items":   items,
	}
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
	out := MessageBlock{
		"id":   id,
		"type": "monitoring",
		"size": size,
		"mode": mode,
	}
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
	return MessageBlock{
		"id":    id,
		"type":  "stats",
		"size":  size,
		"range": rng,
	}, nil
}

func normalizeFormBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	title := trimLimit(strVal(blk["title"]), 160)
	if title == "" {
		return nil, invalid(prefix+".title", "title_required")
	}
	respondent := strings.TrimSpace(strVal(blk["respondent"]))
	if respondent == "" {
		respondent = "anyone"
	}
	if respondent != "anyone" && respondent != "owner" {
		return nil, invalid(prefix+".respondent", "invalid_respondent")
	}
	rawFields, ok := sliceVal(blk["fields"])
	if !ok || len(rawFields) == 0 || len(rawFields) > 15 {
		return nil, invalid(prefix+".fields", "invalid_fields_count")
	}
	seenNames := make(map[string]bool, len(rawFields))
	fields := make([]map[string]any, 0, len(rawFields))
	for i, raw := range rawFields {
		fPrefix := fmt.Sprintf("%s.fields[%d]", prefix, i)
		m, ok := mapVal(raw)
		if !ok {
			return nil, invalid(fPrefix, "invalid_field")
		}
		name := strings.TrimSpace(strVal(m["name"]))
		if !blockIDPattern.MatchString(name) {
			return nil, invalid(fPrefix+".name", "invalid_field_name")
		}
		if seenNames[name] {
			return nil, invalid(fPrefix+".name", "duplicate_field_name")
		}
		seenNames[name] = true
		label := trimLimit(strVal(m["label"]), 120)
		if label == "" {
			return nil, invalid(fPrefix+".label", "label_required")
		}
		fieldType := strings.TrimSpace(strVal(m["type"]))
		if !validFormFieldTypes[fieldType] {
			return nil, invalid(fPrefix+".type", "invalid_field_type")
		}
		field := map[string]any{
			"name":  name,
			"label": label,
			"type":  fieldType,
		}
		if boolVal(m["required"]) {
			field["required"] = true
		}
		if ph := trimLimit(strVal(m["placeholder"]), 160); ph != "" {
			field["placeholder"] = ph
		}
		if def, exists := m["default"]; exists && def != nil {
			field["default"] = def
		}
		switch fieldType {
		case "radio", "option_cards", "checkbox", "select":
			rawOpts, ok := sliceVal(m["options"])
			if !ok || len(rawOpts) == 0 || len(rawOpts) > 30 {
				return nil, invalid(fPrefix+".options", "options_required")
			}
			opts := make([]map[string]any, 0, len(rawOpts))
			seenVals := map[string]bool{}
			for j, rawOpt := range rawOpts {
				om, ok := mapVal(rawOpt)
				if !ok {
					if s := strings.TrimSpace(strVal(rawOpt)); s != "" {
						om = map[string]any{"value": s, "label": s}
					} else {
						return nil, invalid(fmt.Sprintf("%s.options[%d]", fPrefix, j), "invalid_option")
					}
				}
				val := trimLimit(strVal(om["value"]), 120)
				optLabel := trimLimit(strVal(om["label"]), 120)
				if val == "" {
					val = optLabel
				}
				if optLabel == "" {
					optLabel = val
				}
				if val == "" || seenVals[val] {
					return nil, invalid(fmt.Sprintf("%s.options[%d].value", fPrefix, j), "invalid_option_value")
				}
				seenVals[val] = true
				opt := map[string]any{"value": val, "label": optLabel}
				if desc := trimLimit(strVal(om["description"]), 200); desc != "" {
					opt["description"] = desc
				}
				if boolVal(om["recommended"]) {
					opt["recommended"] = true
				}
				opts = append(opts, opt)
			}
			field["options"] = opts
		case "entity_select":
			entityKind := strings.TrimSpace(strVal(m["entity_kind"]))
			if !validFormEntityKinds[entityKind] {
				return nil, invalid(fPrefix+".entity_kind", "invalid_entity_kind")
			}
			field["entity_kind"] = entityKind
			if boolVal(m["multiple"]) {
				field["multiple"] = true
			}
		case "number", "slider":
			minVal, hasMin := floatVal(m["min"])
			maxVal, hasMax := floatVal(m["max"])
			if hasMin && hasMax && minVal > maxVal {
				return nil, invalid(fPrefix+".min", "min_exceeds_max")
			}
			if hasMin {
				field["min"] = minVal
			}
			if hasMax {
				field["max"] = maxVal
			}
			if stepVal, hasStep := floatVal(m["step"]); hasStep && stepVal > 0 {
				field["step"] = stepVal
			}
			if unit := trimLimit(strVal(m["unit"]), 24); unit != "" {
				field["unit"] = unit
			}
		}
		fields = append(fields, field)
	}
	out := MessageBlock{
		"id":         id,
		"type":       "form",
		"title":      title,
		"respondent": respondent,
		"fields":     fields,
	}
	if desc := trimLimit(strVal(blk["description"]), 400); desc != "" {
		out["description"] = desc
	}
	if label := trimLimit(strVal(blk["submit_label"]), 48); label != "" {
		out["submit_label"] = label
	}
	if boolVal(blk["allow_cancel"]) {
		out["allow_cancel"] = true
		if cl := trimLimit(strVal(blk["cancel_label"]), 48); cl != "" {
			out["cancel_label"] = cl
		}
	}
	return out, nil
}

func normalizeConfirmBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	title := trimLimit(strVal(blk["title"]), 160)
	if title == "" {
		return nil, invalid(prefix+".title", "title_required")
	}
	severity := strings.TrimSpace(strVal(blk["severity"]))
	if severity == "" {
		severity = "warn"
	}
	if severity != "default" && severity != "warn" && severity != "danger" {
		return nil, invalid(prefix+".severity", "invalid_severity")
	}
	respondent := strings.TrimSpace(strVal(blk["respondent"]))
	if respondent == "" {
		respondent = "anyone"
	}
	if respondent != "anyone" && respondent != "owner" {
		return nil, invalid(prefix+".respondent", "invalid_respondent")
	}
	out := MessageBlock{
		"id":         id,
		"type":       "confirm",
		"title":      title,
		"severity":   severity,
		"respondent": respondent,
	}
	if desc := trimLimit(strVal(blk["description"]), 500); desc != "" {
		out["description"] = desc
	}
	if rawDetails, ok := sliceVal(blk["details"]); ok && len(rawDetails) > 0 {
		if len(rawDetails) > 10 {
			return nil, invalid(prefix+".details", "too_many_details")
		}
		details := make([]map[string]any, 0, len(rawDetails))
		for i, raw := range rawDetails {
			dm, ok := mapVal(raw)
			if !ok {
				return nil, invalid(fmt.Sprintf("%s.details[%d]", prefix, i), "invalid_detail")
			}
			dl := trimLimit(strVal(dm["label"]), 80)
			dv := trimLimit(strVal(dm["value"]), 240)
			if dl == "" || dv == "" {
				return nil, invalid(fmt.Sprintf("%s.details[%d]", prefix, i), "detail_required")
			}
			entry := map[string]any{"label": dl, "value": dv}
			if boolVal(dm["mono"]) {
				entry["mono"] = true
			}
			details = append(details, entry)
		}
		out["details"] = details
	}
	if cl := trimLimit(strVal(blk["confirm_label"]), 48); cl != "" {
		out["confirm_label"] = cl
	}
	if cl := trimLimit(strVal(blk["cancel_label"]), 48); cl != "" {
		out["cancel_label"] = cl
	}
	if ct := trimLimit(strVal(blk["confirm_text"]), 80); ct != "" {
		out["confirm_text"] = ct
	}
	return out, nil
}

func normalizeActionsBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	rawItems, ok := sliceVal(blk["items"])
	if !ok || len(rawItems) == 0 || len(rawItems) > 6 {
		return nil, invalid(prefix+".items", "invalid_items_count")
	}
	items := make([]map[string]any, 0, len(rawItems))
	for i, raw := range rawItems {
		m, ok := mapVal(raw)
		if !ok {
			return nil, invalid(fmt.Sprintf("%s.items[%d]", prefix, i), "invalid_action")
		}
		label := trimLimit(strVal(m["label"]), 64)
		if label == "" {
			return nil, invalid(fmt.Sprintf("%s.items[%d].label", prefix, i), "label_required")
		}
		kind := strings.TrimSpace(strVal(m["kind"]))
		if kind == "" {
			kind = "reply"
		}
		if kind != "reply" && kind != "link" {
			return nil, invalid(fmt.Sprintf("%s.items[%d].kind", prefix, i), "invalid_action_kind")
		}
		style := strings.TrimSpace(strVal(m["style"]))
		if style == "" {
			style = "default"
		}
		if style != "default" && style != "primary" && style != "danger" {
			return nil, invalid(fmt.Sprintf("%s.items[%d].style", prefix, i), "invalid_action_style")
		}
		entry := map[string]any{
			"id":    fmt.Sprintf("act_%d", i+1),
			"label": label,
			"kind":  kind,
			"style": style,
		}
		if customID := strings.TrimSpace(strVal(m["id"])); customID != "" && blockIDPattern.MatchString(customID) {
			entry["id"] = customID
		}
		if kind == "link" {
			u := strings.TrimSpace(strVal(m["url"]))
			if !isSafeBlockURL(u) {
				return nil, invalid(fmt.Sprintf("%s.items[%d].url", prefix, i), "invalid_url")
			}
			entry["url"] = u
		} else {
			replyText := trimLimit(strVal(m["reply_text"]), 500)
			if replyText == "" {
				replyText = label
			}
			entry["reply_text"] = replyText
		}
		items = append(items, entry)
	}
	return MessageBlock{
		"id":    id,
		"type":  "actions",
		"items": items,
	}, nil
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
	out := MessageBlock{
		"id":    id,
		"type":  "metrics",
		"items": items,
	}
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
	out := MessageBlock{
		"id":         id,
		"type":       "chart",
		"title":      title,
		"chart_type": chartType,
	}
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

func normalizeCalloutBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	tone := strings.TrimSpace(strVal(blk["tone"]))
	if tone == "" {
		tone = "info"
	}
	if !validCalloutTones[tone] {
		return nil, invalid(prefix+".tone", "invalid_tone")
	}
	body := trimLimit(strVal(blk["body"]), 4000)
	if body == "" {
		return nil, invalid(prefix+".body", "body_required")
	}
	out := MessageBlock{
		"id":   id,
		"type": "callout",
		"tone": tone,
		"body": body,
	}
	if title := trimLimit(strVal(blk["title"]), 160); title != "" {
		out["title"] = title
	}
	if link, ok := mapVal(blk["link"]); ok {
		label := trimLimit(strVal(link["label"]), 64)
		u := strings.TrimSpace(strVal(link["url"]))
		if label != "" || u != "" {
			if label == "" || !isSafeBlockURL(u) {
				return nil, invalid(prefix+".link", "invalid_link")
			}
			out["link"] = map[string]any{"label": label, "url": u}
		}
	}
	return out, nil
}

func normalizeKeyValueBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	rawItems, ok := sliceVal(blk["items"])
	if !ok || len(rawItems) == 0 || len(rawItems) > 20 {
		return nil, invalid(prefix+".items", "invalid_items_count")
	}
	columns := 2
	if c, ok := intVal(blk["columns"]); ok {
		if c != 1 && c != 2 {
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
		label := trimLimit(strVal(m["label"]), 80)
		value := trimLimit(strVal(m["value"]), 320)
		if label == "" || value == "" {
			return nil, invalid(fmt.Sprintf("%s.items[%d]", prefix, i), "item_required")
		}
		entry := map[string]any{"label": label, "value": value}
		if boolVal(m["mono"]) {
			entry["mono"] = true
		}
		if boolVal(m["copyable"]) {
			entry["copyable"] = true
		}
		if tone := strings.TrimSpace(strVal(m["tone"])); tone != "" {
			if !validSemanticTones[tone] {
				return nil, invalid(fmt.Sprintf("%s.items[%d].tone", prefix, i), "invalid_tone")
			}
			entry["tone"] = tone
		}
		items = append(items, entry)
	}
	out := MessageBlock{
		"id":      id,
		"type":    "key_value",
		"columns": columns,
		"items":   items,
	}
	if title := trimLimit(strVal(blk["title"]), 120); title != "" {
		out["title"] = title
	}
	return out, nil
}

func normalizeChecklistBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	rawItems, ok := sliceVal(blk["items"])
	if !ok || len(rawItems) == 0 || len(rawItems) > 30 {
		return nil, invalid(prefix+".items", "invalid_items_count")
	}
	interactive := boolVal(blk["interactive"])
	respondent := strings.TrimSpace(strVal(blk["respondent"]))
	if respondent == "" {
		respondent = "anyone"
	}
	if respondent != "anyone" && respondent != "owner" {
		return nil, invalid(prefix+".respondent", "invalid_respondent")
	}
	seenIDs := map[string]bool{}
	items := make([]map[string]any, 0, len(rawItems))
	for i, raw := range rawItems {
		m, ok := mapVal(raw)
		if !ok {
			return nil, invalid(fmt.Sprintf("%s.items[%d]", prefix, i), "invalid_item")
		}
		label := trimLimit(strVal(m["label"]), 200)
		if label == "" {
			return nil, invalid(fmt.Sprintf("%s.items[%d].label", prefix, i), "label_required")
		}
		itemID := strings.TrimSpace(strVal(m["id"]))
		if itemID == "" {
			itemID = fmt.Sprintf("item_%d", i+1)
		} else if !blockIDPattern.MatchString(itemID) {
			return nil, invalid(fmt.Sprintf("%s.items[%d].id", prefix, i), "invalid_item_id")
		}
		if seenIDs[itemID] {
			return nil, invalid(fmt.Sprintf("%s.items[%d].id", prefix, i), "duplicate_item_id")
		}
		seenIDs[itemID] = true
		entry := map[string]any{"id": itemID, "label": label}
		if detail := trimLimit(strVal(m["detail"]), 240); detail != "" {
			entry["detail"] = detail
		}
		if status := strings.TrimSpace(strVal(m["status"])); status != "" {
			if !validChecklistStatuses[status] {
				return nil, invalid(fmt.Sprintf("%s.items[%d].status", prefix, i), "invalid_status")
			}
			entry["status"] = status
		} else if boolVal(m["checked"]) {
			entry["status"] = "done"
		} else {
			entry["status"] = "pending"
		}
		if boolVal(m["checked"]) || entry["status"] == "done" {
			entry["checked"] = true
		}
		items = append(items, entry)
	}
	out := MessageBlock{
		"id":          id,
		"type":        "checklist",
		"interactive": interactive,
		"items":       items,
	}
	if interactive {
		out["respondent"] = respondent
		if sl := trimLimit(strVal(blk["submit_label"]), 48); sl != "" {
			out["submit_label"] = sl
		}
	}
	if title := trimLimit(strVal(blk["title"]), 120); title != "" {
		out["title"] = title
	}
	return out, nil
}

func normalizeTimelineBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	rawItems, ok := sliceVal(blk["items"])
	if !ok || len(rawItems) == 0 || len(rawItems) > 20 {
		return nil, invalid(prefix+".items", "invalid_items_count")
	}
	items := make([]map[string]any, 0, len(rawItems))
	for i, raw := range rawItems {
		m, ok := mapVal(raw)
		if !ok {
			return nil, invalid(fmt.Sprintf("%s.items[%d]", prefix, i), "invalid_item")
		}
		title := trimLimit(strVal(m["title"]), 160)
		if title == "" {
			return nil, invalid(fmt.Sprintf("%s.items[%d].title", prefix, i), "title_required")
		}
		entry := map[string]any{"title": title}
		if ts := trimLimit(strVal(m["time"]), 48); ts != "" {
			entry["time"] = ts
		}
		if detail := trimLimit(strVal(m["detail"]), 400); detail != "" {
			entry["detail"] = detail
		}
		if tone := strings.TrimSpace(strVal(m["tone"])); tone != "" {
			if !validSemanticTones[tone] {
				return nil, invalid(fmt.Sprintf("%s.items[%d].tone", prefix, i), "invalid_tone")
			}
			entry["tone"] = tone
		}
		items = append(items, entry)
	}
	out := MessageBlock{
		"id":    id,
		"type":  "timeline",
		"items": items,
	}
	if title := trimLimit(strVal(blk["title"]), 120); title != "" {
		out["title"] = title
	}
	return out, nil
}

func normalizeDiffBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	rawFiles, ok := sliceVal(blk["files"])
	if !ok || len(rawFiles) == 0 || len(rawFiles) > 15 {
		return nil, invalid(prefix+".files", "invalid_files_count")
	}
	files := make([]map[string]any, 0, len(rawFiles))
	for i, raw := range rawFiles {
		m, ok := mapVal(raw)
		if !ok {
			return nil, invalid(fmt.Sprintf("%s.files[%d]", prefix, i), "invalid_file")
		}
		path := trimLimit(strVal(m["path"]), 260)
		patch := strVal(m["patch"])
		if path == "" || strings.TrimSpace(patch) == "" {
			return nil, invalid(fmt.Sprintf("%s.files[%d]", prefix, i), "diff_file_required")
		}
		if utf8.RuneCountInString(patch) > 16000 {
			patch = truncateWithEllipsis(patch, 16000)
		}
		entry := map[string]any{"path": path, "patch": patch}
		if added, ok := intVal(m["added"]); ok && added >= 0 {
			entry["added"] = added
		}
		if removed, ok := intVal(m["removed"]); ok && removed >= 0 {
			entry["removed"] = removed
		}
		if boolVal(m["collapsed"]) {
			entry["collapsed"] = true
		}
		files = append(files, entry)
	}
	out := MessageBlock{
		"id":    id,
		"type":  "diff",
		"files": files,
	}
	if title := trimLimit(strVal(blk["title"]), 120); title != "" {
		out["title"] = title
	}
	return out, nil
}

func normalizeCollapsibleBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	title := trimLimit(strVal(blk["title"]), 160)
	body := strVal(blk["body"])
	if title == "" {
		return nil, invalid(prefix+".title", "title_required")
	}
	if strings.TrimSpace(body) == "" {
		return nil, invalid(prefix+".body", "body_required")
	}
	if utf8.RuneCountInString(body) > 16000 {
		body = truncateWithEllipsis(body, 16000)
	}
	out := MessageBlock{
		"id":    id,
		"type":  "collapsible",
		"title": title,
		"body":  body,
	}
	if badge := trimLimit(strVal(blk["badge"]), 48); badge != "" {
		out["badge"] = badge
	}
	if boolVal(blk["default_open"]) {
		out["default_open"] = true
	}
	return out, nil
}

func normalizeTabsBlock(prefix, id string, blk MessageBlock) (MessageBlock, error) {
	rawItems, ok := sliceVal(blk["items"])
	if !ok || len(rawItems) < 2 || len(rawItems) > 8 {
		return nil, invalid(prefix+".items", "invalid_tabs_count")
	}
	items := make([]map[string]any, 0, len(rawItems))
	for i, raw := range rawItems {
		m, ok := mapVal(raw)
		if !ok {
			return nil, invalid(fmt.Sprintf("%s.items[%d]", prefix, i), "invalid_tab")
		}
		label := trimLimit(strVal(m["label"]), 64)
		body := strVal(m["body"])
		if label == "" || strings.TrimSpace(body) == "" {
			return nil, invalid(fmt.Sprintf("%s.items[%d]", prefix, i), "tab_required")
		}
		if utf8.RuneCountInString(body) > 12000 {
			body = truncateWithEllipsis(body, 12000)
		}
		tabID := strings.TrimSpace(strVal(m["id"]))
		if tabID == "" || !blockIDPattern.MatchString(tabID) {
			tabID = fmt.Sprintf("tab_%d", i+1)
		}
		items = append(items, map[string]any{
			"id":    tabID,
			"label": label,
			"body":  body,
		})
	}
	return MessageBlock{
		"id":    id,
		"type":  "tabs",
		"items": items,
	}, nil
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

// SummarizeBlocksExcerpt builds a concise single-line preview when a message carries only blocks.
func SummarizeBlocksExcerpt(blocks []MessageBlock) string {
	if len(blocks) == 0 {
		return ""
	}
	parts := make([]string, 0, min(len(blocks), 2))
	for _, blk := range blocks {
		if len(parts) >= 2 {
			break
		}
		t := strVal(blk["type"])
		title := strings.TrimSpace(strVal(blk["title"]))
		switch t {
		case "form":
			parts = append(parts, formatExcerptTag("Form", title))
		case "confirm":
			parts = append(parts, formatExcerptTag("Confirm", title))
		case "entity_card":
			label := strVal(blk["kind"])
			if snap, ok := mapVal(blk["snapshot"]); ok && strVal(snap["title"]) != "" {
				label = strVal(snap["title"])
			}
			parts = append(parts, formatExcerptTag("Card", label))
		case "card_grid":
			parts = append(parts, formatExcerptTag("Cards", title))
		case "monitoring":
			if panel, ok := mapVal(blk["panel"]); ok && title == "" {
				title = strVal(panel["title"])
			}
			if title == "" {
				title = strVal(blk["preset_id"])
			}
			parts = append(parts, formatExcerptTag("Monitoring", title))
		case "stats":
			parts = append(parts, formatExcerptTag("Stats", strVal(blk["range"])))
		case "chart":
			parts = append(parts, formatExcerptTag("Chart", title))
		case "metrics":
			parts = append(parts, formatExcerptTag("Metrics", title))
		case "diff":
			parts = append(parts, formatExcerptTag("Diff", title))
		case "checklist":
			parts = append(parts, formatExcerptTag("Checklist", title))
		case "timeline":
			parts = append(parts, formatExcerptTag("Timeline", title))
		case "callout":
			if title == "" {
				title = trimLimit(strVal(blk["body"]), 60)
			}
			parts = append(parts, formatExcerptTag("Notice", title))
		case "actions":
			parts = append(parts, "[Actions]")
		case "key_value":
			parts = append(parts, formatExcerptTag("Details", title))
		case "collapsible":
			parts = append(parts, formatExcerptTag("Section", title))
		case "tabs":
			parts = append(parts, "[Tabs]")
		}
	}
	return truncateWithEllipsis(strings.Join(parts, " "), 200)
}

func formatExcerptTag(tag, detail string) string {
	detail = strings.TrimSpace(detail)
	if detail == "" {
		return "[" + tag + "]"
	}
	return "[" + tag + "] " + detail
}

// SummarizeBlocksForPrompt builds a compact plain-text representation of message blocks
// so agents see what cards, forms, and charts were sent without raw JSON bloat.
func SummarizeBlocksForPrompt(rawBlocks []byte) string {
	if len(rawBlocks) == 0 || string(rawBlocks) == "[]" {
		return ""
	}
	var blocks []MessageBlock
	if err := json.Unmarshal(rawBlocks, &blocks); err != nil || len(blocks) == 0 {
		return ""
	}
	lines := make([]string, 0, len(blocks))
	for _, blk := range blocks {
		t := strVal(blk["type"])
		id := strVal(blk["id"])
		title := strVal(blk["title"])
		switch t {
		case "entity_card":
			lines = append(lines, fmt.Sprintf("  - [卡片 %s] %s:%s", id, strVal(blk["kind"]), strVal(blk["target_id"])))
		case "card_grid":
			items, _ := sliceVal(blk["items"])
			refs := make([]string, 0, len(items))
			for _, raw := range items {
				if m, ok := mapVal(raw); ok {
					refs = append(refs, strVal(m["kind"])+":"+strVal(m["target_id"]))
				}
			}
			lines = append(lines, fmt.Sprintf("  - [卡片组 %s] %s (%s)", id, title, strings.Join(refs, ", ")))
		case "monitoring":
			label := strVal(blk["preset_id"])
			if panel, ok := mapVal(blk["panel"]); ok && strVal(panel["title"]) != "" {
				label = strVal(panel["title"])
			}
			lines = append(lines, fmt.Sprintf("  - [监控卡 %s] %s (%s)", id, label, strVal(blk["mode"])))
		case "stats":
			lines = append(lines, fmt.Sprintf("  - [统计卡 %s] range=%s", id, strVal(blk["range"])))
		case "form":
			fields, _ := sliceVal(blk["fields"])
			names := make([]string, 0, len(fields))
			for _, raw := range fields {
				if m, ok := mapVal(raw); ok {
					names = append(names, strVal(m["name"]))
				}
			}
			lines = append(lines, fmt.Sprintf("  - [交互表单 %s] %s（字段：%s）", id, title, strings.Join(names, ", ")))
		case "confirm":
			lines = append(lines, fmt.Sprintf("  - [确认卡 %s] %s（级别：%s）", id, title, strVal(blk["severity"])))
		case "actions":
			items, _ := sliceVal(blk["items"])
			labels := make([]string, 0, len(items))
			for _, raw := range items {
				if m, ok := mapVal(raw); ok {
					labels = append(labels, strVal(m["label"]))
				}
			}
			lines = append(lines, fmt.Sprintf("  - [快捷按钮 %s] %s", id, strings.Join(labels, " / ")))
		case "metrics":
			items, _ := sliceVal(blk["items"])
			pairs := make([]string, 0, len(items))
			for _, raw := range items {
				if m, ok := mapVal(raw); ok {
					pairs = append(pairs, strVal(m["label"])+"="+strVal(m["value"]))
				}
			}
			lines = append(lines, fmt.Sprintf("  - [指标卡 %s] %s", id, strings.Join(pairs, ", ")))
		case "chart":
			lines = append(lines, fmt.Sprintf("  - [图表 %s] %s (%s)", id, title, strVal(blk["chart_type"])))
		case "callout":
			lines = append(lines, fmt.Sprintf("  - [提示 %s] %s: %s", id, strVal(blk["tone"]), trimLimit(strVal(blk["body"]), 120)))
		case "key_value":
			items, _ := sliceVal(blk["items"])
			pairs := make([]string, 0, min(len(items), 6))
			for _, raw := range items {
				if len(pairs) >= 6 {
					break
				}
				if m, ok := mapVal(raw); ok {
					pairs = append(pairs, strVal(m["label"])+"="+trimLimit(strVal(m["value"]), 40))
				}
			}
			lines = append(lines, fmt.Sprintf("  - [属性卡 %s] %s", id, strings.Join(pairs, ", ")))
		case "checklist":
			items, _ := sliceVal(blk["items"])
			lines = append(lines, fmt.Sprintf("  - [清单 %s] %s（%d 项）", id, title, len(items)))
		case "timeline":
			items, _ := sliceVal(blk["items"])
			lines = append(lines, fmt.Sprintf("  - [时间线 %s] %s（%d 步）", id, title, len(items)))
		case "diff":
			files, _ := sliceVal(blk["files"])
			lines = append(lines, fmt.Sprintf("  - [代码变更 %s] %s（%d 文件）", id, title, len(files)))
		case "collapsible":
			lines = append(lines, fmt.Sprintf("  - [折叠块 %s] %s", id, title))
		case "tabs":
			items, _ := sliceVal(blk["items"])
			labels := make([]string, 0, len(items))
			for _, raw := range items {
				if m, ok := mapVal(raw); ok {
					labels = append(labels, strVal(m["label"]))
				}
			}
			lines = append(lines, fmt.Sprintf("  - [多标签 %s] %s", id, strings.Join(labels, " | ")))
		}
	}
	return strings.Join(lines, "\n")
}

func isSafeBlockURL(u string) bool {
	if u == "" || len(u) > 2048 || hasControlChars(u) {
		return false
	}
	return strings.HasPrefix(u, "https://") || strings.HasPrefix(u, "http://") || strings.HasPrefix(u, "#/")
}

func strVal(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case fmt.Stringer:
		return s.String()
	default:
		return ""
	}
}

func boolVal(v any) bool {
	b, _ := v.(bool)
	return b
}

func intVal(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case int64:
		return int(n), true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n {
			return 0, false
		}
		return int(n), true
	case json.Number:
		parsed, err := strconv.Atoi(string(n))
		return parsed, err == nil
	default:
		return 0, false
	}
}

func floatVal(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		parsed, err := n.Float64()
		if err != nil || math.IsNaN(parsed) || math.IsInf(parsed, 0) {
			return 0, false
		}
		return parsed, true
	default:
		return 0, false
	}
}

func floatSliceVal(v any) ([]float64, bool) {
	raw, ok := sliceVal(v)
	if !ok {
		return nil, false
	}
	out := make([]float64, 0, len(raw))
	for _, item := range raw {
		n, ok := floatVal(item)
		if !ok {
			return nil, false
		}
		out = append(out, n)
	}
	return out, true
}

func sliceVal(v any) ([]any, bool) {
	if v == nil {
		return nil, false
	}
	switch s := v.(type) {
	case []any:
		return s, true
	case []map[string]any:
		out := make([]any, len(s))
		for i, item := range s {
			out[i] = item
		}
		return out, true
	case []string:
		out := make([]any, len(s))
		for i, item := range s {
			out[i] = item
		}
		return out, true
	default:
		return nil, false
	}
}

func mapVal(v any) (map[string]any, bool) {
	if v == nil {
		return nil, false
	}
	switch m := v.(type) {
	case map[string]any:
		return m, true
	case MessageBlock:
		return map[string]any(m), true
	default:
		return nil, false
	}
}

func trimLimit(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	return truncateWithEllipsis(s, maxRunes)
}

// formatOrderedKeys returns map keys in deterministic order.
func formatOrderedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
