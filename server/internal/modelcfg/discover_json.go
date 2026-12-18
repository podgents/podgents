package modelcfg

import (
	"encoding/json"
	"strconv"
	"strings"
)

// reasoningCapability reads a capability encoded as a boolean or an object with supported/effort fields.
func reasoningCapability(raw json.RawMessage) (bool, []string) {
	if len(raw) == 0 {
		return false, nil
	}
	var flag bool
	if json.Unmarshal(raw, &flag) == nil {
		return flag, nil
	}
	fields, ok := objectField(raw)
	if !ok {
		return false, nil
	}
	supported := false
	if value := fields["supported"]; len(value) > 0 {
		_ = json.Unmarshal(value, &supported)
	}
	return supported, stringList(fields["effort"])
}

// limitValues accepts {"context","output"}, a single number, or a numeric string for the context window.
func limitValues(raw json.RawMessage) (int, int) {
	if fields, ok := objectField(raw); ok {
		return intValue(fields["context"]), intValue(fields["output"])
	}
	return intValue(raw), 0
}

// textValue accepts a JSON string or number as text; other types are ignored.
func textValue(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		return number.String()
	}
	return ""
}

// intValue accepts JSON numbers and numeric strings; anything else counts as unreported.
func intValue(raw json.RawMessage) int {
	if len(raw) == 0 {
		return 0
	}
	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		if parsed, err := number.Int64(); err == nil {
			return int(parsed)
		}
		if parsed, err := number.Float64(); err == nil {
			return int(parsed)
		}
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		trimmed := strings.TrimSpace(text)
		if parsed, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
			return int(parsed)
		}
		if parsed, err := strconv.ParseFloat(trimmed, 64); err == nil {
			return int(parsed)
		}
	}
	return 0
}

// stringList accepts a list of strings or a single comma-separated string.
func stringList(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var values []string
	if json.Unmarshal(raw, &values) == nil {
		return values
	}
	var single string
	if json.Unmarshal(raw, &single) != nil {
		return nil
	}
	parts := strings.Split(single, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// objectField decodes a JSON object; non-objects report ok=false.
func objectField(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil, false
	}
	return fields, true
}

func containsFold(values []string, want string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), want) {
			return true
		}
	}
	return false
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func firstPositive(values ...int) int {
	for _, value := range values {
		if value > 0 {
			return value
		}
	}
	return 0
}
