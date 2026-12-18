package desktopgate

import (
	"encoding/json"
	"strings"
)

// globalValueFlags consume the next argument token before or after the subcommand.
var globalValueFlags = map[string]bool{
	"--session": true, "--agent-id": true, "--trace": true, "--screenshot": true,
	"--wait-for": true, "-w": true, "--wait-for-gone": true, "--wait-timeout": true,
	"--timeout": true, "--timeout-ms": true, "--cwd": true, "--env": true,
	"--direction": true, "--amount": true, "--root": true, "--surface": true,
}

// physicalCommands always require foreground focus or physical pointer/keyboard delivery.
var physicalCommands = map[string]bool{
	"focus-window":        true,
	"double-click":        true,
	"triple-click":        true,
	"hover":               true,
	"drag":                true,
	"mouse-move":          true,
	"mouse-click":         true,
	"mouse-down":          true,
	"mouse-up":            true,
	"mouse-wheel":         true,
	"open-system-surface": true,
	"key-down":            true,
	"key-up":              true,
	"restore":             true,
	"maximize":            true,
}

// AnalyzeArgs inspects agent-desktop CLI arguments to determine whether foreground focus is needed.
func AnalyzeArgs(args []string) CommandAnalysis {
	return AnalyzeArgsWithEnv(args, nil)
}

// AnalyzeArgsWithEnv inspects agent-desktop CLI arguments and environment overrides to determine
// whether foreground focus is required.
func AnalyzeArgsWithEnv(args []string, getenv func(string) string) CommandAnalysis {
	var out CommandAnalysis
	var positionals []string
	activate := false
	noAttach := false
	hasLaunchArg := false
	guide := false
	headedExplicit := false
	afterDoubleDash := false

	for i := 0; i < len(args); i++ {
		arg := args[i]
		if afterDoubleDash {
			positionals = append(positionals, arg)
			continue
		}
		if arg == "--" {
			afterDoubleDash = true
			continue
		}
		if arg == "-h" || arg == "--help" || arg == "-V" || arg == "--version" {
			return CommandAnalysis{Command: out.Command}
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			if out.Command == "" {
				out.Command = strings.TrimSpace(arg)
			} else {
				positionals = append(positionals, arg)
			}
			continue
		}

		name, value, inline := strings.Cut(arg, "=")
		switch name {
		case "--headed":
			headedExplicit = true
			if inline {
				out.Headed = parseTruthyFlag(value)
			} else {
				out.Headed = true
			}
			continue
		case "--activate":
			activate = !inline || parseTruthyFlag(value)
			continue
		case "--no-attach":
			noAttach = !inline || parseTruthyFlag(value)
			continue
		case "--guide":
			guide = !inline || parseTruthyFlag(value)
			continue
		case "--arg":
			hasLaunchArg = true
			if !inline && i+1 < len(args) {
				i++
			}
			continue
		case "--session":
			if inline {
				out.SessionID = strings.TrimSpace(value)
			} else if i+1 < len(args) {
				i++
				out.SessionID = strings.TrimSpace(args[i])
			}
			continue
		case "--app":
			if inline {
				out.AppName = strings.TrimSpace(value)
			} else if i+1 < len(args) {
				i++
				out.AppName = strings.TrimSpace(args[i])
			}
			continue
		case "--window-id":
			if inline {
				out.WindowID = strings.TrimSpace(value)
			} else if i+1 < len(args) {
				i++
				out.WindowID = strings.TrimSpace(args[i])
			}
			continue
		case "--title":
			if inline {
				out.WindowTitle = strings.TrimSpace(value)
			} else if i+1 < len(args) {
				i++
				out.WindowTitle = strings.TrimSpace(args[i])
			}
			continue
		}
		if globalValueFlags[name] && !inline && i+1 < len(args) {
			i++
		}
	}

	if getenv != nil {
		if !headedExplicit && parseTruthyFlag(getenv("AGENT_DESKTOP_HEADED")) {
			out.Headed = true
		}
		if out.SessionID == "" {
			out.SessionID = strings.TrimSpace(getenv("AGENT_DESKTOP_SESSION"))
		}
	}

	for _, pos := range positionals {
		if snapID := extractSnapshotIDFromRef(pos); snapID != "" {
			out.Ref = strings.TrimSpace(pos)
			out.SnapshotID = snapID
			break
		}
	}

	if out.Command == "help" || out.Command == "version" || out.Command == "status" || out.Command == "skills" {
		return out
	}
	if out.Command == "permissions" {
		if guide {
			out.RequiresForeground = true
			out.AppName = "System Settings"
		}
		return out
	}

	if out.Command == "launch" && out.AppName == "" && len(positionals) > 0 {
		out.AppName = strings.TrimSpace(positionals[0])
	}
	if out.Command == "open-system-surface" && out.AppName == "" && len(positionals) > 0 {
		out.AppName = strings.TrimSpace(positionals[0])
	}

	switch {
	case out.Headed:
		out.RequiresForeground = true
	case physicalCommands[out.Command]:
		out.RequiresForeground = true
	case out.Command == "press" && out.AppName == "" && out.WindowID == "":
		out.RequiresForeground = true
	case out.Command == "launch" && (activate || noAttach || hasLaunchArg):
		out.RequiresForeground = true
	case out.Command == "batch" && len(positionals) > 0:
		if batchNeedsForeground(positionals[0], &out) {
			out.RequiresForeground = true
		}
	}
	return out
}

func batchNeedsForeground(raw string, out *CommandAnalysis) bool {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "[") {
		return false
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(trimmed), &items); err != nil {
		return false
	}
	for _, item := range items {
		cmd := firstNonEmptyString(item["command"], item["cmd"])
		argsMap, _ := item["args"].(map[string]any)
		headed := readBoolField(item, argsMap, "headed")
		activate := readBoolField(item, argsMap, "activate")
		noAttach := readBoolField(item, argsMap, "no_attach", "no-attach")
		guide := readBoolField(item, argsMap, "guide")
		hasLaunchArgs := hasNonEmptySliceOrString(item, argsMap, "args", "arg")
		app := readStringField(item, argsMap, "app", "app_name", "application")
		if app == "" && cmd == "open-system-surface" {
			app = readStringField(item, argsMap, "surface")
		}
		windowID := readStringField(item, argsMap, "window_id", "window-id")
		windowTitle := readStringField(item, argsMap, "title", "window_title")
		ref := readStringField(item, argsMap, "ref", "ref_id", "target", "from", "to")

		requires := headed ||
			physicalCommands[cmd] ||
			(cmd == "launch" && (activate || noAttach || hasLaunchArgs)) ||
			(cmd == "press" && app == "" && windowID == "") ||
			(cmd == "permissions" && guide)

		if requires {
			if out.AppName == "" && app != "" {
				out.AppName = app
			}
			if out.WindowID == "" && windowID != "" {
				out.WindowID = windowID
			}
			if out.WindowTitle == "" && windowTitle != "" {
				out.WindowTitle = windowTitle
			}
			if out.SnapshotID == "" && ref != "" {
				if snapID := extractSnapshotIDFromRef(ref); snapID != "" {
					out.Ref = ref
					out.SnapshotID = snapID
				}
			}
			return true
		}
	}
	return false
}

func parseTruthyFlag(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func firstNonEmptyString(values ...any) string {
	for _, v := range values {
		if s, ok := v.(string); ok {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func readBoolField(top, nested map[string]any, keys ...string) bool {
	for _, key := range keys {
		if v, ok := top[key]; ok {
			if b, ok := v.(bool); ok && b {
				return true
			}
			if s, ok := v.(string); ok && parseTruthyFlag(s) {
				return true
			}
		}
		if nested != nil {
			if v, ok := nested[key]; ok {
				if b, ok := v.(bool); ok && b {
					return true
				}
				if s, ok := v.(string); ok && parseTruthyFlag(s) {
					return true
				}
			}
		}
	}
	return false
}

func readStringField(top, nested map[string]any, keys ...string) string {
	for _, key := range keys {
		if nested != nil {
			if s, ok := nested[key].(string); ok {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					return trimmed
				}
			}
		}
		if s, ok := top[key].(string); ok {
			if trimmed := strings.TrimSpace(s); trimmed != "" {
				return trimmed
			}
		}
	}
	return ""
}

func hasNonEmptySliceOrString(top, nested map[string]any, keys ...string) bool {
	hasValue := func(v any) bool {
		if arr, ok := v.([]any); ok && len(arr) > 0 {
			return true
		}
		if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
			return true
		}
		return false
	}
	for _, key := range keys {
		if nested != nil && hasValue(nested[key]) {
			return true
		}
		if hasValue(top[key]) {
			return true
		}
	}
	return false
}

func extractSnapshotIDFromRef(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "@") {
		return ""
	}
	rest := trimmed[1:]
	snapID, elemID, ok := strings.Cut(rest, ":")
	if !ok || !isSafeIdentifier(snapID) || strings.TrimSpace(elemID) == "" {
		return ""
	}
	return snapID
}

func isSafeIdentifier(raw string) bool {
	if len(raw) == 0 || len(raw) > 128 {
		return false
	}
	for _, ch := range raw {
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-') {
			return false
		}
	}
	return true
}
