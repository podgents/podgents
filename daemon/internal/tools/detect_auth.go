package tools

import (
	"context"
	"encoding/json"
	"strings"
)

// probeAuth reads the tool's own login state. A nil result means the tool has no verifiable query or the query failed.
func (d *Detector) probeAuth(ctx context.Context, tool Tool, path string) (*bool, string) {
	probeCtx, cancel := context.WithTimeout(ctx, d.probeTimeout())
	defer cancel()
	switch tool {
	case ClaudeCode:
		output, err := d.Run(probeCtx, path, "auth", "status")
		if err != nil && strings.TrimSpace(output) == "" {
			return nil, "auth_status_unavailable"
		}
		var status struct {
			LoggedIn   *bool  `json:"loggedIn"`
			AuthMethod string `json:"authMethod"`
		}
		if err := json.Unmarshal([]byte(output), &status); err != nil || status.LoggedIn == nil {
			return nil, "auth_status_unreadable"
		}
		return status.LoggedIn, ""
	case Codex:
		output, err := d.Run(probeCtx, path, "login", "status")
		text := strings.ToLower(output + " " + errorText(err))
		switch {
		case strings.Contains(text, "not logged in"), strings.Contains(text, "no credentials"):
			loggedIn := false
			return &loggedIn, ""
		case strings.Contains(text, "api key configured"), strings.Contains(text, "logged in"),
			strings.Contains(text, "chatgpt"):
			loggedIn := true
			return &loggedIn, ""
		default:
			return nil, "auth_status_unreadable"
		}
	case Pi:
		return d.probePiAuth(probeCtx, path)
	case Qoder, QoderCN:
		// qodercli/qoderclicn have no login-status command of their own; when logged out, --list-models says so,
		// and being able to list models means the current account is usable.
		output, err := d.Run(probeCtx, path, "--list-models")
		text := strings.ToLower(output + " " + errorText(err))
		switch {
		case strings.Contains(text, "not logged in"), strings.Contains(text, "login`"):
			loggedIn := false
			return &loggedIn, ""
		case strings.Contains(text, "error"), strings.TrimSpace(output) == "":
			return nil, "auth_status_unreadable"
		default:
			loggedIn := true
			return &loggedIn, ""
		}
	case Cursor:
		// cursor-agent's status subcommand reports login state; if unreadable, leave it nil.
		output, err := d.Run(probeCtx, path, "status")
		text := strings.ToLower(output + " " + errorText(err))
		switch {
		case strings.Contains(text, "not logged in"), strings.Contains(text, "not authenticated"):
			loggedIn := false
			return &loggedIn, ""
		case strings.Contains(text, "logged in"), strings.Contains(text, "@"), strings.Contains(text, "authenticated"):
			loggedIn := true
			return &loggedIn, ""
		default:
			return nil, "auth_status_unreadable"
		}
	case Antigravity:
		output, err := d.Run(probeCtx, path, "models")
		return parseAntigravityAuth(output, err)
	case CommandCode:
		output, err := d.Run(probeCtx, path, "status", "--json")
		return parseCommandCodeAuth(output, err)
	case MistralVibe:
		return d.probeMistralVibeAuth(probeCtx, path)
	case Crush:
		return d.probeCrushAuth(probeCtx, path)
	default:
		return nil, "auth_status_unsupported"
	}
}

// probeMistralVibeAuth queries `vibe-acp` via ACP initialize + `_auth/status` to determine login readiness.
func (d *Detector) probeMistralVibeAuth(ctx context.Context, path string) (*bool, string) {
	if d.RunRPC == nil {
		return nil, "auth_status_unavailable"
	}
	timeout := min(d.probeTimeout(), acpDiscoveryTimeout)
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	initReq := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientInfo":{"name":"podgents-daemon","version":"1"},"clientCapabilities":{}}}`
	authReq := `{"jsonrpc":"2.0","id":2,"method":"_auth/status","params":{}}`
	output, err := d.RunRPC(probeCtx, path, nil, []string{initReq, authReq}, []string{"1", "2"})
	return parseMistralVibeAuth(output, err)
}

// parseMistralVibeAuth decodes the `_auth/status` ACP response frame (id=2).
func parseMistralVibeAuth(output string, err error) (*bool, string) {
	trimmed := strings.TrimSpace(output)
	if err != nil && trimmed == "" {
		return nil, "auth_status_unavailable"
	}
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var frame struct {
			ID     json.RawMessage `json:"id"`
			Error  json.RawMessage `json:"error"`
			Result struct {
				Authenticated *bool  `json:"authenticated"`
				ConfigError   string `json:"configError"`
			} `json:"result"`
		}
		if jsonErr := json.Unmarshal([]byte(line), &frame); jsonErr != nil {
			continue
		}
		if normalizeRPCID(frame.ID) != "2" {
			continue
		}
		if len(frame.Error) > 0 && strings.TrimSpace(string(frame.Error)) != "null" {
			return nil, "auth_status_unreadable"
		}
		if frame.Result.Authenticated == nil {
			return nil, "auth_status_unreadable"
		}
		if !*frame.Result.Authenticated && strings.TrimSpace(frame.Result.ConfigError) != "" {
			return nil, "auth_status_unreadable"
		}
		return frame.Result.Authenticated, ""
	}
	return nil, "auth_status_unreadable"
}

// probeCrushAuth queries `crush acp` via ACP initialize to check whether a model provider is configured.
func (d *Detector) probeCrushAuth(ctx context.Context, path string) (*bool, string) {
	if d.RunRPC == nil {
		return nil, "auth_status_unavailable"
	}
	timeout := min(d.probeTimeout(), acpDiscoveryTimeout)
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	initReq := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":1,"clientInfo":{"name":"podgents-daemon","version":"1"},"clientCapabilities":{}}}`
	output, err := d.RunRPC(probeCtx, path, []string{"acp"}, []string{initReq}, []string{"1"})
	return parseCrushAuth(output, err)
}

// parseCrushAuth decodes the Crush ACP initialize response: an empty authMethods list confirms a provider is configured,
// while the "crush-login" auth method indicates no provider credentials are set yet.
func parseCrushAuth(output string, err error) (*bool, string) {
	trimmed := strings.TrimSpace(output)
	if err != nil && trimmed == "" {
		return nil, "auth_status_unavailable"
	}
	for _, line := range strings.Split(trimmed, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var frame struct {
			ID     json.RawMessage `json:"id"`
			Error  json.RawMessage `json:"error"`
			Result struct {
				ProtocolVersion int `json:"protocolVersion"`
				AuthMethods     []struct {
					ID string `json:"id"`
				} `json:"authMethods"`
			} `json:"result"`
		}
		if jsonErr := json.Unmarshal([]byte(line), &frame); jsonErr != nil {
			continue
		}
		if normalizeRPCID(frame.ID) != "1" {
			continue
		}
		if len(frame.Error) > 0 && strings.TrimSpace(string(frame.Error)) != "null" {
			return nil, "auth_status_unreadable"
		}
		if frame.Result.ProtocolVersion <= 0 {
			return nil, "auth_status_unreadable"
		}
		for _, method := range frame.Result.AuthMethods {
			if strings.TrimSpace(method.ID) == "crush-login" {
				loggedIn := false
				return &loggedIn, ""
			}
		}
		loggedIn := true
		return &loggedIn, ""
	}
	return nil, "auth_status_unreadable"
}

// parseCommandCodeAuth reads login readiness from `command-code status --json`, falling back to text matching.
func parseCommandCodeAuth(output string, err error) (*bool, string) {
	trimmed := strings.TrimSpace(output)
	if err != nil && trimmed == "" {
		return nil, "auth_status_unavailable"
	}
	if idx := strings.Index(trimmed, "{"); idx >= 0 {
		var status struct {
			Authenticated *bool  `json:"authenticated"`
			Error         string `json:"error"`
		}
		if jsonErr := json.NewDecoder(strings.NewReader(trimmed[idx:])).Decode(&status); jsonErr == nil && status.Authenticated != nil {
			if !*status.Authenticated && strings.TrimSpace(status.Error) != "" {
				return nil, "auth_status_unreadable"
			}
			return status.Authenticated, ""
		}
	}
	text := strings.ToLower(output + " " + errorText(err))
	switch {
	case strings.Contains(text, "not authenticated"),
		strings.Contains(text, "unauthenticated"),
		strings.Contains(text, "not logged in"):
		loggedIn := false
		return &loggedIn, ""
	case strings.Contains(text, "authenticated"), strings.Contains(text, "logged in"):
		loggedIn := true
		return &loggedIn, ""
	default:
		return nil, "auth_status_unreadable"
	}
}

// parseAntigravityAuth derives login readiness from `agy models`: listing available models
// requires an active Antigravity session, so a non-empty model table confirms the account is usable.
func parseAntigravityAuth(output string, err error) (*bool, string) {
	if len(parseAntigravityModelList(output)) > 0 {
		loggedIn := true
		return &loggedIn, ""
	}
	text := strings.ToLower(output + " " + errorText(err))
	switch {
	case strings.Contains(text, "not logged in"),
		strings.Contains(text, "not authenticated"),
		strings.Contains(text, "unauthenticated"),
		strings.Contains(text, "login required"),
		strings.Contains(text, "please sign in"),
		strings.Contains(text, "no credentials"):
		loggedIn := false
		return &loggedIn, ""
	default:
		return nil, "auth_status_unreadable"
	}
}

// probePiAuth discovers providers from pi's own model catalog, then checks readiness for each;
// it reports only an aggregate result and does not store provider credentials or raw output.
func (d *Detector) probePiAuth(ctx context.Context, path string) (*bool, string) {
	output, err := d.Run(ctx, path, "--list-models")
	if err != nil && strings.TrimSpace(output) == "" {
		return nil, "auth_status_unavailable"
	}
	providers := map[string]bool{}
	for index, line := range strings.Split(output, "\n") {
		if index == 0 {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			providers[fields[0]] = true
		}
	}
	if len(providers) == 0 {
		return nil, "auth_status_unreadable"
	}
	ready := false
	checked := 0
	for provider := range providers {
		if checked >= 5 {
			break
		}
		checked++
		checkCtx, cancel := context.WithTimeout(ctx, d.probeTimeout())
		checkOutput, checkErr := d.Run(checkCtx, path, "auth", "check", "--provider", provider, "--json", "--no-refresh")
		cancel()
		if checkErr != nil && strings.TrimSpace(checkOutput) == "" {
			continue
		}
		var status struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal([]byte(checkOutput), &status); err != nil {
			continue
		}
		if status.Status == "ready" || status.Status == "valid" {
			ready = true
			break
		}
	}
	if checked == 0 {
		return nil, "auth_status_unavailable"
	}
	return &ready, ""
}

func errorText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
