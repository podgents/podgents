package monitoring

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// RenderTOML compiles structured plugin form values into native Categraf TOML.
func RenderTOML(plugin string, interval int, labels map[string]string, values map[string]any) (string, error) {
	schema, ok := PluginByID(plugin)
	if !ok {
		return "", fmt.Errorf("unsupported plugin %q", plugin)
	}
	if interval < 5 || interval > 3600 {
		return "", fmt.Errorf("interval must be between 5 and 3600 seconds")
	}
	if values == nil {
		values = map[string]any{}
	}

	var b strings.Builder
	fmt.Fprintf(&b, "interval = %d\n", interval)

	if !schema.InstanceWrapper {
		if err := writeFieldsTOML(&b, schema.Fields, values); err != nil {
			return "", err
		}
		writeLabelsTable(&b, "labels", labels)
		return b.String(), nil
	}

	b.WriteString("\n[[instances]]\n")
	if err := writeFieldsTOML(&b, schema.Fields, values); err != nil {
		return "", err
	}
	writeLabelsTable(&b, "instances.labels", labels)
	return b.String(), nil
}

func writeFieldsTOML(b *strings.Builder, fields []PluginField, values map[string]any) error {
	for _, field := range fields {
		raw, present := values[field.Key]
		if !present || raw == nil {
			raw = field.Default
		}
		switch field.Type {
		case "string", "select", "duration", "secret":
			s := strings.TrimSpace(fmt.Sprint(raw))
			if raw == nil || s == "" {
				if field.Required {
					return fmt.Errorf("field %s is required", field.Key)
				}
				continue
			}
			if field.Type == "duration" {
				if _, err := time.ParseDuration(s); err != nil {
					return fmt.Errorf("field %s must be a valid duration: %w", field.Key, err)
				}
			}
			if field.Type == "select" && len(field.Options) > 0 && !containsStr(field.Options, s) {
				return fmt.Errorf("field %s must be one of %v", field.Key, field.Options)
			}
			fmt.Fprintf(b, "%s = %s\n", field.Key, strconv.Quote(s))
		case "number":
			if raw == nil || raw == "" {
				if field.Required {
					return fmt.Errorf("field %s is required", field.Key)
				}
				continue
			}
			num, ok := toNumber(raw)
			if !ok {
				return fmt.Errorf("field %s must be a number", field.Key)
			}
			if num == float64(int64(num)) {
				fmt.Fprintf(b, "%s = %d\n", field.Key, int64(num))
			} else {
				fmt.Fprintf(b, "%s = %g\n", field.Key, num)
			}
		case "boolean":
			if raw == nil {
				continue
			}
			boolVal, ok := toBool(raw)
			if !ok {
				return fmt.Errorf("field %s must be a boolean", field.Key)
			}
			fmt.Fprintf(b, "%s = %t\n", field.Key, boolVal)
		case "string_list":
			items := toStringSlice(raw)
			if len(items) == 0 {
				if field.Required {
					return fmt.Errorf("field %s requires at least one entry", field.Key)
				}
				continue
			}
			quoted := make([]string, len(items))
			for i, item := range items {
				quoted[i] = strconv.Quote(item)
			}
			fmt.Fprintf(b, "%s = [%s]\n", field.Key, strings.Join(quoted, ", "))
		case "key_value":
			kv := toStringMap(raw)
			if len(kv) == 0 {
				if field.Required {
					return fmt.Errorf("field %s requires at least one entry", field.Key)
				}
				continue
			}
			keys := make([]string, 0, len(kv))
			for k := range kv {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			// Categraf HTTP headers use alternating [key, value, ...] string slices.
			pairs := make([]string, 0, len(keys)*2)
			for _, k := range keys {
				pairs = append(pairs, strconv.Quote(k), strconv.Quote(kv[k]))
			}
			fmt.Fprintf(b, "%s = [%s]\n", field.Key, strings.Join(pairs, ", "))
		}
	}
	return nil
}

func writeLabelsTable(b *strings.Builder, table string, labels map[string]string) {
	if len(labels) == 0 {
		return
	}
	keys := make([]string, 0, len(labels))
	for k, v := range labels {
		if strings.TrimSpace(k) != "" && strings.TrimSpace(v) != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 {
		return
	}
	sort.Strings(keys)
	fmt.Fprintf(b, "\n[%s]\n", table)
	for _, k := range keys {
		fmt.Fprintf(b, "%s = %s\n", strconv.Quote(k), strconv.Quote(labels[k]))
	}
}

// ValidateConfig validates either a schema-driven form configuration or a native Categraf TOML document.
// Returns the effective Categraf TOML text ready for daemon execution.
func ValidateConfig(plugin, mode string, interval int, labels map[string]string, formValues map[string]any, rawTOML string) (string, error) {
	plugin = strings.TrimSpace(plugin)
	if plugin == "" {
		return "", fmt.Errorf("plugin is required")
	}
	if _, ok := PluginByID(plugin); !ok {
		return "", fmt.Errorf("unsupported Categraf plugin %q", plugin)
	}
	if interval < 5 || interval > 3600 {
		return "", fmt.Errorf("interval_seconds must be between 5 and 3600")
	}
	if mode == "" {
		mode = "form"
	}
	if mode != "form" && mode != "raw" {
		return "", fmt.Errorf("mode must be form or raw")
	}

	effective := rawTOML
	if mode == "form" {
		rendered, err := RenderTOML(plugin, interval, labels, formValues)
		if err != nil {
			return "", err
		}
		effective = rendered
	} else {
		effective = strings.TrimSpace(rawTOML)
		if effective == "" {
			return "", fmt.Errorf("raw_toml is required in raw mode")
		}
		if len(effective) > 64*1024 {
			return "", fmt.Errorf("raw_toml exceeds 64KB limit")
		}
	}

	var parsed map[string]any
	if _, err := toml.Decode(effective, &parsed); err != nil {
		return "", fmt.Errorf("invalid TOML syntax: %w", err)
	}
	for k := range parsed {
		if forbiddenCategrafKeys[strings.ToLower(k)] {
			return "", fmt.Errorf("unsupported Categraf directive %q", k)
		}
	}
	return effective, nil
}

func containsStr(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}

func toNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return parsed, err == nil
	default:
		return 0, false
	}
}

func toBool(v any) (bool, bool) {
	switch b := v.(type) {
	case bool:
		return b, true
	case string:
		parsed, err := strconv.ParseBool(strings.TrimSpace(b))
		return parsed, err == nil
	default:
		return false, false
	}
}

func toStringSlice(v any) []string {
	if v == nil {
		return nil
	}
	switch s := v.(type) {
	case []string:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if trimmed := strings.TrimSpace(item); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	case []any:
		out := make([]string, 0, len(s))
		for _, item := range s {
			if trimmed := strings.TrimSpace(fmt.Sprint(item)); trimmed != "" {
				out = append(out, trimmed)
			}
		}
		return out
	case string:
		lines := strings.Split(s, "\n")
		out := make([]string, 0, len(lines))
		for _, line := range lines {
			for _, part := range strings.Split(line, ",") {
				if trimmed := strings.TrimSpace(part); trimmed != "" {
					out = append(out, trimmed)
				}
			}
		}
		return out
	default:
		return nil
	}
}

func toStringMap(v any) map[string]string {
	out := map[string]string{}
	if v == nil {
		return out
	}
	switch m := v.(type) {
	case map[string]string:
		for k, val := range m {
			if strings.TrimSpace(k) != "" {
				out[strings.TrimSpace(k)] = strings.TrimSpace(val)
			}
		}
	case map[string]any:
		for k, val := range m {
			if strings.TrimSpace(k) != "" && val != nil {
				out[strings.TrimSpace(k)] = strings.TrimSpace(fmt.Sprint(val))
			}
		}
	}
	return out
}
