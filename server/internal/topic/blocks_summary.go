package topic

import (
	"encoding/json"
	"fmt"
	"strings"
)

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
