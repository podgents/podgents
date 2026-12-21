package topic

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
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
