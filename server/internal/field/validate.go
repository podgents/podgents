package field

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/server/internal/sqlkit"
)

var allowedKinds = map[string]bool{
	"topic": true, "subtopic": true,
}

var allowedTypes = map[string]bool{"text": true, "number": true, "date": true, "select": true}

var keyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)

func validateWrite(in *Write) error {
	if !allowedKinds[in.ResourceKind] {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "resource_kind"})
	}
	if !keyPattern.MatchString(in.Key) {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "key"})
	}
	if !allowedTypes[in.FieldType] {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "field_type"})
	}
	in.Label = strings.TrimSpace(in.Label)
	if in.Label == "" || len([]rune(in.Label)) > 80 {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "label"})
	}
	in.Options = normalizeOptions(in.Options)
	return validateOptions(in.FieldType, in.Options)
}

func validateOptions(fieldType string, options []string) error {
	if fieldType != "select" {
		if len(options) > 0 {
			return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "options", "reason": "not_a_select_field"})
		}
		return nil
	}
	if len(options) == 0 {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "options", "reason": "select_requires_options"})
	}
	if len(options) > 100 {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{"field": "options"})
	}
	return nil
}

func normalizeOptions(options []string) []string {
	seen := make(map[string]bool, len(options))
	out := make([]string, 0, len(options))
	for _, option := range options {
		option = strings.TrimSpace(option)
		if option == "" || len([]rune(option)) > 80 || seen[option] {
			continue
		}
		seen[option] = true
		out = append(out, option)
	}
	return out
}

// validateValue validates a single value against its definition and returns normalized JSON.
func validateValue(definition Definition, raw json.RawMessage) (json.RawMessage, error) {
	invalid := func(reason string) error {
		return v1.NewAPIError(v1.ErrInvalidArgument, map[string]any{
			"field": definition.Key, "reason": reason,
		})
	}
	switch definition.FieldType {
	case "text":
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, invalid("expected_string")
		}
		if len([]rune(value)) > 2000 {
			return nil, invalid("too_long")
		}
		return raw, nil
	case "number":
		trimmed := strings.TrimSpace(string(raw))
		if trimmed == "" || (trimmed[0] != '-' && (trimmed[0] < '0' || trimmed[0] > '9')) {
			return nil, invalid("expected_number")
		}
		decoder := json.NewDecoder(strings.NewReader(trimmed))
		decoder.UseNumber()
		var number json.Number
		if err := decoder.Decode(&number); err != nil {
			return nil, invalid("expected_number")
		}
		if _, err := number.Float64(); err != nil {
			return nil, invalid("expected_number")
		}
		return raw, nil
	case "date":
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, invalid("expected_date")
		}
		if _, err := time.Parse("2006-01-02", value); err != nil {
			return nil, invalid("expected_iso_date")
		}
		return raw, nil
	case "select":
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			return nil, invalid("expected_option")
		}
		for _, option := range definition.Options {
			if option == value {
				return raw, nil
			}
		}
		return nil, invalid("option_not_allowed")
	default:
		return nil, fmt.Errorf("unsupported field type %q", definition.FieldType)
	}
}

func decodeOptions(raw []byte) []string {
	out := sqlkit.UnmarshalJSONOr[[]string](raw, nil)
	if out == nil {
		return []string{}
	}
	return out
}
