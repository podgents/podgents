package topic

import (
	"fmt"
	"strings"
)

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
		field := map[string]any{"name": name, "label": label, "type": fieldType}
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
			opts, err := normalizeFormOptions(fPrefix, m["options"])
			if err != nil {
				return nil, err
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
		"id": id, "type": "form", "title": title, "respondent": respondent, "fields": fields,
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

func normalizeFormOptions(fPrefix string, raw any) ([]map[string]any, error) {
	rawOpts, ok := sliceVal(raw)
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
	return opts, nil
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
		"id": id, "type": "confirm", "title": title, "severity": severity, "respondent": respondent,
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
		entry := map[string]any{"id": fmt.Sprintf("act_%d", i+1), "label": label, "kind": kind, "style": style}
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
	return MessageBlock{"id": id, "type": "actions", "items": items}, nil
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
	out := MessageBlock{"id": id, "type": "checklist", "interactive": interactive, "items": items}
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
