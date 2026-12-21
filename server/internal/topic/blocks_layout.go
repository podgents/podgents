package topic

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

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
	out := MessageBlock{"id": id, "type": "callout", "tone": tone, "body": body}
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
	out := MessageBlock{"id": id, "type": "key_value", "columns": columns, "items": items}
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
	out := MessageBlock{"id": id, "type": "timeline", "items": items}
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
	out := MessageBlock{"id": id, "type": "diff", "files": files}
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
	out := MessageBlock{"id": id, "type": "collapsible", "title": title, "body": body}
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
		items = append(items, map[string]any{"id": tabID, "label": label, "body": body})
	}
	return MessageBlock{"id": id, "type": "tabs", "items": items}, nil
}
