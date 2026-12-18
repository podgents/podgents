package topic

import (
	"fmt"
	"strings"
)

func validateInteractionPayload(kind string, blk MessageBlock, raw map[string]any) (map[string]any, string, error) {
	switch kind {
	case "form":
		return validateFormSubmission(blk, raw)
	case "confirm":
		return validateConfirmSubmission(blk, raw)
	case "checklist":
		return validateChecklistSubmission(blk, raw)
	default:
		return nil, "", invalid("block_id", "block_not_interactive")
	}
}

func validateFormSubmission(blk MessageBlock, raw map[string]any) (map[string]any, string, error) {
	title := strVal(blk["title"])
	if boolVal(raw["cancelled"]) {
		if !boolVal(blk["allow_cancel"]) {
			return nil, "", invalid("payload.cancelled", "cancel_not_allowed")
		}
		note := trimLimit(strVal(raw["note"]), 500)
		payload := map[string]any{"cancelled": true}
		if note != "" {
			payload["note"] = note
		}
		body := fmt.Sprintf("已跳过「%s」", title)
		if note != "" {
			body += "：" + note
		}
		return payload, body, nil
	}

	values, ok := mapVal(raw["values"])
	if !ok {
		return nil, "", invalid("payload.values", "values_required")
	}
	rawFields, _ := sliceVal(blk["fields"])
	normalizedValues := make(map[string]any, len(rawFields))
	displayLabels := make(map[string]string, len(rawFields))
	lines := make([]string, 0, len(rawFields)+1)
	lines = append(lines, fmt.Sprintf("已回复「%s」：", title))

	for _, rf := range rawFields {
		fm, _ := mapVal(rf)
		name := strVal(fm["name"])
		label := strVal(fm["label"])
		ftype := strVal(fm["type"])
		required := boolVal(fm["required"])
		val, exists := values[name]

		switch ftype {
		case "radio", "option_cards", "select":
			s := strings.TrimSpace(strVal(val))
			if s == "" {
				if required {
					return nil, "", invalid("payload.values."+name, "field_required")
				}
				continue
			}
			optLabel, valid := findOptionLabel(fm["options"], s)
			if !valid {
				return nil, "", invalid("payload.values."+name, "invalid_option")
			}
			normalizedValues[name] = s
			displayLabels[name] = optLabel
			lines = append(lines, fmt.Sprintf("- %s：%s", label, optLabel))

		case "checkbox":
			rawSlice, ok := sliceVal(val)
			if !ok || len(rawSlice) == 0 {
				if required {
					return nil, "", invalid("payload.values."+name, "field_required")
				}
				continue
			}
			selected := make([]string, 0, len(rawSlice))
			selectedLabels := make([]string, 0, len(rawSlice))
			seen := map[string]bool{}
			for _, item := range rawSlice {
				s := strings.TrimSpace(strVal(item))
				if s == "" || seen[s] {
					continue
				}
				optLabel, valid := findOptionLabel(fm["options"], s)
				if !valid {
					return nil, "", invalid("payload.values."+name, "invalid_option")
				}
				seen[s] = true
				selected = append(selected, s)
				selectedLabels = append(selectedLabels, optLabel)
			}
			if len(selected) == 0 {
				if required {
					return nil, "", invalid("payload.values."+name, "field_required")
				}
				continue
			}
			normalizedValues[name] = selected
			displayLabels[name] = strings.Join(selectedLabels, ", ")
			lines = append(lines, fmt.Sprintf("- %s：%s", label, strings.Join(selectedLabels, "、")))

		case "text", "textarea", "date":
			s := trimLimit(strVal(val), 4000)
			if s == "" {
				if required {
					return nil, "", invalid("payload.values."+name, "field_required")
				}
				continue
			}
			normalizedValues[name] = s
			displayLabels[name] = s
			lines = append(lines, fmt.Sprintf("- %s：%s", label, s))

		case "number", "slider":
			if !exists || val == nil || val == "" {
				if required {
					return nil, "", invalid("payload.values."+name, "field_required")
				}
				continue
			}
			n, ok := floatVal(val)
			if !ok {
				return nil, "", invalid("payload.values."+name, "invalid_number")
			}
			if minVal, ok := floatVal(fm["min"]); ok && n < minVal {
				return nil, "", invalid("payload.values."+name, "below_min")
			}
			if maxVal, ok := floatVal(fm["max"]); ok && n > maxVal {
				return nil, "", invalid("payload.values."+name, "above_max")
			}
			normalizedValues[name] = n
			formatted := fmt.Sprintf("%g%s", n, strVal(fm["unit"]))
			displayLabels[name] = formatted
			lines = append(lines, fmt.Sprintf("- %s：%s", label, formatted))

		case "toggle":
			b := boolVal(val)
			normalizedValues[name] = b
			text := "否"
			if b {
				text = "是"
			}
			displayLabels[name] = text
			lines = append(lines, fmt.Sprintf("- %s：%s", label, text))

		case "entity_select":
			if boolVal(fm["multiple"]) {
				rawSlice, ok := sliceVal(val)
				if !ok || len(rawSlice) == 0 {
					if required {
						return nil, "", invalid("payload.values."+name, "field_required")
					}
					continue
				}
				ids := make([]string, 0, len(rawSlice))
				for _, item := range rawSlice {
					s := strings.TrimSpace(strVal(item))
					if s != "" && len(s) <= 128 {
						ids = append(ids, s)
					}
				}
				if len(ids) == 0 {
					if required {
						return nil, "", invalid("payload.values."+name, "field_required")
					}
					continue
				}
				normalizedValues[name] = ids
				disp := extractDisplayLabel(raw["labels"], name, strings.Join(ids, ", "))
				displayLabels[name] = disp
				lines = append(lines, fmt.Sprintf("- %s：%s", label, disp))
			} else {
				s := strings.TrimSpace(strVal(val))
				if s == "" {
					if required {
						return nil, "", invalid("payload.values."+name, "field_required")
					}
					continue
				}
				if len(s) > 128 {
					return nil, "", invalid("payload.values."+name, "invalid_entity_id")
				}
				normalizedValues[name] = s
				disp := extractDisplayLabel(raw["labels"], name, s)
				displayLabels[name] = disp
				lines = append(lines, fmt.Sprintf("- %s：%s", label, disp))
			}
		}
	}

	payload := map[string]any{"values": normalizedValues, "labels": displayLabels}
	if note := trimLimit(strVal(raw["note"]), 500); note != "" {
		payload["note"] = note
		lines = append(lines, fmt.Sprintf("- 补充说明：%s", note))
	}
	return payload, strings.Join(lines, "\n"), nil
}

func validateConfirmSubmission(blk MessageBlock, raw map[string]any) (map[string]any, string, error) {
	decision := strings.TrimSpace(strVal(raw["decision"]))
	if decision != "confirmed" && decision != "cancelled" {
		return nil, "", invalid("payload.decision", "invalid_decision")
	}
	title := strVal(blk["title"])
	if decision == "confirmed" {
		if expected := strings.TrimSpace(strVal(blk["confirm_text"])); expected != "" {
			if strings.TrimSpace(strVal(raw["confirm_text"])) != expected {
				return nil, "", invalid("payload.confirm_text", "confirm_text_mismatch")
			}
		}
	}
	note := trimLimit(strVal(raw["note"]), 500)
	payload := map[string]any{"decision": decision}
	if note != "" {
		payload["note"] = note
	}
	verb := "已确认"
	if decision == "cancelled" {
		verb = "已取消"
	}
	body := fmt.Sprintf("%s「%s」", verb, title)
	if note != "" {
		body += "：" + note
	}
	return payload, body, nil
}

func validateChecklistSubmission(blk MessageBlock, raw map[string]any) (map[string]any, string, error) {
	rawItems, _ := sliceVal(blk["items"])
	itemLabels := make(map[string]string, len(rawItems))
	itemOrder := make([]string, 0, len(rawItems))
	for _, ri := range rawItems {
		im, _ := mapVal(ri)
		itemID := strVal(im["id"])
		itemLabels[itemID] = strVal(im["label"])
		itemOrder = append(itemOrder, itemID)
	}
	checkedSet := map[string]bool{}
	if rawChecked, ok := sliceVal(raw["checked"]); ok {
		for _, item := range rawChecked {
			id := strings.TrimSpace(strVal(item))
			if id == "" {
				continue
			}
			if _, ok := itemLabels[id]; !ok {
				return nil, "", invalid("payload.checked", "invalid_checklist_item")
			}
			checkedSet[id] = true
		}
	}
	checked := make([]string, 0, len(checkedSet))
	for _, id := range itemOrder {
		if checkedSet[id] {
			checked = append(checked, id)
		}
	}
	title := strVal(blk["title"])
	if title == "" {
		title = "清单"
	}
	lines := make([]string, 0, len(itemOrder)+2)
	lines = append(lines, fmt.Sprintf("已提交清单「%s」（%d/%d）：", title, len(checked), len(itemOrder)))
	for _, id := range itemOrder {
		mark := "[ ]"
		if checkedSet[id] {
			mark = "[x]"
		}
		lines = append(lines, fmt.Sprintf("- %s %s", mark, itemLabels[id]))
	}
	payload := map[string]any{"checked": checked, "total": len(itemOrder)}
	if note := trimLimit(strVal(raw["note"]), 500); note != "" {
		payload["note"] = note
		lines = append(lines, fmt.Sprintf("- 备注：%s", note))
	}
	return payload, strings.Join(lines, "\n"), nil
}

func findOptionLabel(rawOptions any, value string) (string, bool) {
	opts, ok := sliceVal(rawOptions)
	if !ok {
		return "", false
	}
	for _, raw := range opts {
		om, ok := mapVal(raw)
		if !ok {
			continue
		}
		if strVal(om["value"]) == value {
			return strVal(om["label"]), true
		}
	}
	return "", false
}

func extractDisplayLabel(rawLabels any, name, fallback string) string {
	if lm, ok := mapVal(rawLabels); ok {
		if v := trimLimit(strVal(lm[name]), 200); v != "" {
			return v
		}
	}
	return fallback
}
