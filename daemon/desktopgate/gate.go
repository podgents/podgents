// Package desktopgate intercepts foreground-requiring agent-desktop commands on the agent PATH
// and coordinates approval, window switching, and automatic focus restore through the desktop
// shell's loopback approval bridge.
package desktopgate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

const (
	EnvURL            = "PODGENTS_FOREGROUND_URL"
	EnvToken          = "PODGENTS_FOREGROUND_TOKEN"
	EnvOwner          = "PODGENTS_FOREGROUND_OWNER"
	EnvAgentID        = "PODGENTS_FOREGROUND_AGENT_ID"
	EnvAgentName      = "PODGENTS_FOREGROUND_AGENT"
	EnvTopicID        = "PODGENTS_FOREGROUND_TOPIC_ID"
	EnvTopicTitle     = "PODGENTS_FOREGROUND_TOPIC_TITLE"
	EnvLease          = "PODGENTS_FOREGROUND_LEASE"
	EnvRealBin        = "PODGENTS_REAL_AGENT_DESKTOP"
	EnvRealBrowserBin = "PODGENTS_REAL_AGENT_BROWSER"

	defaultAcquireTimeout = 120 * time.Second
	defaultLeaseTTL       = 90 * time.Second
	heartbeatInterval     = 20 * time.Second
	releaseTimeout        = 5 * time.Second
	maxResponseBytes      = 64 * 1024
	maxRefmapBytes        = 4 * 1024 * 1024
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

// CommandAnalysis describes whether an agent-desktop invocation needs foreground focus.
type CommandAnalysis struct {
	Command            string
	AppName            string
	WindowID           string
	WindowTitle        string
	SessionID          string
	Ref                string
	SnapshotID         string
	Reason             string
	Headed             bool
	RequiresForeground bool
}

// AcquireRequest asks the desktop shell to approve and focus a target native application.
type AcquireRequest struct {
	App         string `json:"app,omitempty"`
	WindowID    string `json:"window_id,omitempty"`
	WindowTitle string `json:"window_title,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Command     string `json:"command,omitempty"`
	OwnerID     string `json:"owner_id,omitempty"`
	AgentID     string `json:"agent_id,omitempty"`
	AgentName   string `json:"agent_name,omitempty"`
	TopicID     string `json:"topic_id,omitempty"`
	TopicTitle  string `json:"topic_title,omitempty"`
	TimeoutMs   int64  `json:"timeout_ms,omitempty"`
	TTLMs       int64  `json:"ttl_ms,omitempty"`
}

// CheckRequest verifies whether an existing foreground lease covers a target command/window.
type CheckRequest struct {
	LeaseID     string `json:"lease_id,omitempty"`
	OwnerID     string `json:"owner_id,omitempty"`
	App         string `json:"app,omitempty"`
	WindowID    string `json:"window_id,omitempty"`
	WindowTitle string `json:"window_title,omitempty"`
	Command     string `json:"command,omitempty"`
	Reason      string `json:"reason,omitempty"`
	Heartbeat   bool   `json:"heartbeat"`
}

// AcquireResponse mirrors the loopback bridge's approval result.
type AcquireResponse struct {
	OK          bool   `json:"ok"`
	Status      string `json:"status"`
	LeaseID     string `json:"lease_id,omitempty"`
	Reused      bool   `json:"reused,omitempty"`
	TargetApp   string `json:"target_app,omitempty"`
	WindowID    string `json:"window_id,omitempty"`
	PreviousApp string `json:"previous_app,omitempty"`
	Focused     bool   `json:"focused,omitempty"`
	ExpiresAt   int64  `json:"expires_at,omitempty"`
	Code        string `json:"code,omitempty"`
	Message     string `json:"message,omitempty"`
}

// CheckResponse reports whether an existing foreground lease is still active or revoked.
type CheckResponse struct {
	OK        bool   `json:"ok"`
	Active    bool   `json:"active"`
	Revoked   bool   `json:"revoked"`
	LeaseID   string `json:"lease_id,omitempty"`
	TargetApp string `json:"target_app,omitempty"`
	ExpiresAt int64  `json:"expires_at,omitempty"`
}

// ReleaseRequest ends a foreground lease (or all requests for an owner) and restores focus.
type ReleaseRequest struct {
	LeaseID string `json:"lease_id,omitempty"`
	OwnerID string `json:"owner_id,omitempty"`
	Restore *bool  `json:"restore,omitempty"`
}

// ReleaseResponse reports whether focus returned to the user's previous window.
type ReleaseResponse struct {
	OK          bool   `json:"ok"`
	Status      string `json:"status"`
	Restored    bool   `json:"restored"`
	PreviousApp string `json:"previous_app,omitempty"`
}

// StatusResponse exposes the current gate configuration and active/pending state.
type StatusResponse struct {
	OK              bool           `json:"ok"`
	RequireApproval bool           `json:"require_approval"`
	State           map[string]any `json:"state,omitempty"`
}

// Client talks to the desktop shell's loopback foreground approval bridge.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// IsShimInvocation reports whether argv0 addresses the agent-desktop shim.
func IsShimInvocation(argv0 string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(argv0)))
	return base == "agent-desktop" || base == "agent-desktop.exe"
}

// EnsureShim places an agent-desktop link in dir pointing at the current podgents executable.
// On Windows it falls back to a hard link or copy when unprivileged symlinks are unavailable.
func EnsureShim(dir, executable string) (string, error) {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(executable) == "" {
		return "", errors.New("shim directory and executable are required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := "agent-desktop"
	if runtime.GOOS == "windows" {
		name = "agent-desktop.exe"
	}
	target := filepath.Join(dir, name)
	if executableInfo, err := os.Stat(executable); err == nil {
		if targetInfo, targetErr := os.Stat(target); targetErr == nil && os.SameFile(executableInfo, targetInfo) {
			return dir, nil
		}
	}
	_ = os.Remove(target)
	if runtime.GOOS == "windows" {
		if err := os.Link(executable, target); err == nil {
			return dir, nil
		}
		return dir, copyExecutable(executable, target)
	}
	if err := os.Symlink(executable, target); err != nil {
		return "", err
	}
	return dir, nil
}

// ClientFromEnv constructs a loopback client from environment variables, or returns nil when unconfigured.
func ClientFromEnv(getenv func(string) string) (*Client, error) {
	if getenv == nil {
		getenv = os.Getenv
	}
	rawURL := strings.TrimRight(strings.TrimSpace(getenv(EnvURL)), "/")
	token := strings.TrimSpace(getenv(EnvToken))
	if rawURL == "" || token == "" {
		return nil, nil
	}
	if err := validateLoopbackURL(rawURL); err != nil {
		return nil, err
	}
	return &Client{
		baseURL: rawURL,
		token:   token,
		http:    &http.Client{},
	}, nil
}

// ReleaseOwnerFromEnv best-effort releases any foreground leases or pending requests held by ownerID.
func ReleaseOwnerFromEnv(ownerID string) {
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return
	}
	client, err := ClientFromEnv(os.Getenv)
	if err != nil || client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), releaseTimeout)
	defer cancel()
	restore := true
	_, _ = client.Release(ctx, ReleaseRequest{OwnerID: ownerID, Restore: &restore})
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

// ResolveRefTarget fills missing AppName/WindowTitle from an agent-desktop snapshot refmap on disk.
func ResolveRefTarget(analysis *CommandAnalysis, getenv func(string) string) {
	if analysis == nil || analysis.SnapshotID == "" {
		return
	}
	if analysis.AppName != "" && analysis.WindowTitle != "" {
		return
	}
	if getenv == nil {
		getenv = os.Getenv
	}
	home := strings.TrimSpace(getenv("AGENT_DESKTOP_HOME"))
	if home == "" {
		if userHome, err := os.UserHomeDir(); err == nil {
			home = filepath.Join(userHome, ".agent-desktop")
		}
	}
	if home == "" {
		return
	}
	sessionsRoot := filepath.Join(home, "sessions")
	var candidatePaths []string
	if isSafeIdentifier(analysis.SessionID) {
		candidatePaths = append(candidatePaths, filepath.Join(sessionsRoot, analysis.SessionID, "snapshots", analysis.SnapshotID, "refmap.json"))
	} else if entries, err := os.ReadDir(sessionsRoot); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() || !isSafeIdentifier(entry.Name()) {
				continue
			}
			candidatePaths = append(candidatePaths, filepath.Join(sessionsRoot, entry.Name(), "snapshots", analysis.SnapshotID, "refmap.json"))
		}
	}
	for _, refmapPath := range candidatePaths {
		app, title := readRefmapTarget(refmapPath, analysis.Ref)
		if app != "" || title != "" {
			if analysis.AppName == "" && app != "" {
				analysis.AppName = app
			}
			if analysis.WindowTitle == "" && title != "" {
				analysis.WindowTitle = title
			}
			return
		}
	}
}

func readRefmapTarget(refmapPath, ref string) (string, string) {
	info, err := os.Stat(refmapPath)
	if err != nil || info.IsDir() || info.Size() <= 0 || info.Size() > maxRefmapBytes {
		return "", ""
	}
	raw, err := os.ReadFile(refmapPath)
	if err != nil {
		return "", ""
	}
	var doc struct {
		Inner map[string]struct {
			SourceApp         string `json:"source_app"`
			SourceWindowTitle string `json:"source_window_title"`
			SourceSurface     string `json:"source_surface"`
		} `json:"inner"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Inner) == 0 {
		return "", ""
	}
	clean := func(s string) string {
		s = strings.TrimSpace(s)
		if s == "" || strings.EqualFold(s, "[redacted]") {
			return ""
		}
		return s
	}
	if ref != "" {
		if entry, ok := doc.Inner[ref]; ok {
			if app, title := clean(entry.SourceApp), clean(entry.SourceWindowTitle); app != "" || title != "" {
				return app, title
			}
		}
		if trimmed := strings.TrimPrefix(ref, "@"); trimmed != ref {
			if entry, ok := doc.Inner[trimmed]; ok {
				if app, title := clean(entry.SourceApp), clean(entry.SourceWindowTitle); app != "" || title != "" {
					return app, title
				}
			}
		}
	}
	var app, title, fallbackApp string
	for _, entry := range doc.Inner {
		eApp := clean(entry.SourceApp)
		eTitle := clean(entry.SourceWindowTitle)
		surface := strings.ToLower(strings.TrimSpace(entry.SourceSurface))
		if surface != "menu" && surface != "menubar" && surface != "popover" && surface != "notification" && surface != "system" {
			if eApp != "" && (app == "" || (eTitle != "" && title == "")) {
				app = eApp
			}
			if eTitle != "" && title == "" {
				title = eTitle
			}
			if app != "" && title != "" {
				return app, title
			}
		} else if fallbackApp == "" && eApp != "" {
			fallbackApp = eApp
		}
	}
	if app == "" {
		app = fallbackApp
	}
	return app, title
}

// Acquire requests approval from the desktop shell and waits until resolved or ctx cancels.
func (c *Client) Acquire(ctx context.Context, req AcquireRequest) (AcquireResponse, error) {
	var resp AcquireResponse
	status, err := c.doJSON(ctx, http.MethodPost, "/v1/foreground/acquire", req, &resp)
	if err != nil {
		return resp, err
	}
	if status == http.StatusUnauthorized {
		return resp, errors.New("foreground bridge rejected bearer token")
	}
	if resp.Status == "" && status >= 400 {
		return resp, fmt.Errorf("foreground bridge returned HTTP %d", status)
	}
	return resp, nil
}

// Check verifies whether a lease or owner still holds foreground access and optionally extends its TTL.
func (c *Client) Check(ctx context.Context, leaseID, ownerID, app string, heartbeat bool) (CheckResponse, error) {
	return c.CheckTarget(ctx, CheckRequest{
		LeaseID:   leaseID,
		OwnerID:   ownerID,
		App:       app,
		Heartbeat: heartbeat,
	})
}

// CheckTarget verifies whether an active foreground lease covers the specific target app/window
// and reports live command telemetry to the desktop shell.
func (c *Client) CheckTarget(ctx context.Context, req CheckRequest) (CheckResponse, error) {
	payload := CheckRequest{
		LeaseID:     strings.TrimSpace(req.LeaseID),
		OwnerID:     strings.TrimSpace(req.OwnerID),
		App:         strings.TrimSpace(req.App),
		WindowID:    strings.TrimSpace(req.WindowID),
		WindowTitle: strings.TrimSpace(req.WindowTitle),
		Command:     strings.TrimSpace(req.Command),
		Reason:      strings.TrimSpace(req.Reason),
		Heartbeat:   req.Heartbeat,
	}
	var resp CheckResponse
	status, err := c.doJSON(ctx, http.MethodPost, "/v1/foreground/check", payload, &resp)
	if err != nil {
		return resp, err
	}
	if status == http.StatusUnauthorized {
		return resp, errors.New("foreground bridge rejected bearer token")
	}
	return resp, nil
}

// Release releases a foreground lease and restores the user's previous window when requested.
func (c *Client) Release(ctx context.Context, req ReleaseRequest) (ReleaseResponse, error) {
	var resp ReleaseResponse
	status, err := c.doJSON(ctx, http.MethodPost, "/v1/foreground/release", req, &resp)
	if err != nil {
		return resp, err
	}
	if status == http.StatusUnauthorized {
		return resp, errors.New("foreground bridge rejected bearer token")
	}
	return resp, nil
}

// Status returns the current bridge configuration and active/pending state.
func (c *Client) Status(ctx context.Context) (StatusResponse, error) {
	var resp StatusResponse
	status, err := c.doJSON(ctx, http.MethodGet, "/v1/foreground/status", nil, &resp)
	if err != nil {
		return resp, err
	}
	if status >= 400 {
		return resp, fmt.Errorf("foreground bridge returned HTTP %d", status)
	}
	return resp, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		reader = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return resp.StatusCode, err
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		_ = json.Unmarshal(raw, out)
	}
	return resp.StatusCode, nil
}

// RunShim executes the intercepted `agent-desktop` invocation and returns its exit code.
func RunShim(args []string) int {
	realBin, err := ResolveRealBinary(os.Getenv(EnvRealBin), os.Getenv("PATH"))
	if err != nil {
		writeEnvelopeError(os.Stdout, "", "BINARY_NOT_FOUND", err.Error())
		return 1
	}

	client, err := ClientFromEnv(os.Getenv)
	if err != nil || client == nil {
		return execReal(realBin, args)
	}

	analysis := AnalyzeArgsWithEnv(args, os.Getenv)
	if !analysis.RequiresForeground {
		return execReal(realBin, args)
	}
	ResolveRefTarget(&analysis, os.Getenv)

	ownerID := strings.TrimSpace(os.Getenv(EnvOwner))
	leaseID := strings.TrimSpace(os.Getenv(EnvLease))
	agentID := firstEnv(os.Getenv, EnvAgentID, "PODGENTS_AGENT_ID")
	agentName := firstEnv(os.Getenv, EnvAgentName, "PODGENTS_AGENT_NAME")
	topicID := firstEnv(os.Getenv, EnvTopicID, "PODGENTS_TOPIC_ID")
	topicTitle := firstEnv(os.Getenv, EnvTopicTitle, "PODGENTS_TOPIC_TITLE")

	sigCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	if leaseID != "" || ownerID != "" {
		checkCtx, cancel := context.WithTimeout(sigCtx, 4*time.Second)
		checked, checkErr := client.CheckTarget(checkCtx, CheckRequest{
			LeaseID:     leaseID,
			OwnerID:     ownerID,
			App:         analysis.AppName,
			WindowID:    analysis.WindowID,
			WindowTitle: analysis.WindowTitle,
			Command:     analysis.Command,
			Reason:      analysis.Reason,
			Heartbeat:   true,
		})
		cancel()
		if checkErr == nil {
			if checked.Revoked {
				writeEnvelopeError(os.Stdout, analysis.Command, "FOREGROUND_REVOKED",
					"Foreground control was reclaimed by the user. Pause and ask before requesting foreground access again.")
				return 1
			}
			if checked.Active {
				return runWithHeartbeat(sigCtx, client, checked.LeaseID, ownerID, realBin, args)
			}
		}
	}

	acqCtx, cancelAcq := context.WithTimeout(sigCtx, defaultAcquireTimeout+10*time.Second)
	defer cancelAcq()
	acq, acqErr := client.Acquire(acqCtx, AcquireRequest{
		App:         analysis.AppName,
		WindowID:    analysis.WindowID,
		WindowTitle: analysis.WindowTitle,
		Reason:      analysis.Reason,
		Command:     analysis.Command,
		OwnerID:     ownerID,
		AgentID:     agentID,
		AgentName:   agentName,
		TopicID:     topicID,
		TopicTitle:  topicTitle,
		TimeoutMs:   defaultAcquireTimeout.Milliseconds(),
		TTLMs:       defaultLeaseTTL.Milliseconds(),
	})
	if acqErr != nil {
		// If the bridge became unreachable because the desktop shell restarted, refuse foreground theft.
		writeEnvelopeError(os.Stdout, analysis.Command, "FOREGROUND_UNAVAILABLE",
			fmt.Sprintf("Unable to request foreground approval: %v", acqErr))
		return 1
	}
	if !acq.OK {
		code := acq.Code
		if code == "" {
			code = "FOREGROUND_DENIED"
		}
		msg := acq.Message
		if msg == "" {
			msg = "Foreground request was not approved."
		}
		writeEnvelopeError(os.Stdout, analysis.Command, code, msg)
		return 1
	}

	if !acq.Reused && acq.LeaseID != "" {
		defer func() {
			relCtx, cancelRel := context.WithTimeout(context.Background(), releaseTimeout)
			defer cancelRel()
			restore := true
			_, _ = client.Release(relCtx, ReleaseRequest{LeaseID: acq.LeaseID, Restore: &restore})
		}()
	}

	return runWithHeartbeat(sigCtx, client, acq.LeaseID, ownerID, realBin, args)
}

func firstEnv(getenv func(string) string, keys ...string) string {
	for _, key := range keys {
		if val := strings.TrimSpace(getenv(key)); val != "" {
			return val
		}
	}
	return ""
}

func runWithHeartbeat(ctx context.Context, client *Client, leaseID, ownerID, realBin string, args []string) int {
	if leaseID == "" {
		return execReal(realBin, args)
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(heartbeatInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				hbCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				_, _ = client.Check(hbCtx, leaseID, ownerID, "", true)
				cancel()
			}
		}
	}()
	return execReal(realBin, args)
}

// ResolveRealBinary finds the real agent-desktop binary while refusing to recurse into the shim itself.
func ResolveRealBinary(explicit, pathEnv string) (string, error) {
	selfPath, _ := os.Executable()
	selfInfo, _ := os.Stat(selfPath)
	isSelf := func(candidate string) bool {
		if candidate == "" {
			return true
		}
		info, err := os.Stat(candidate)
		if err != nil {
			return false
		}
		if info.IsDir() {
			return true
		}
		if selfInfo != nil && os.SameFile(selfInfo, info) {
			return true
		}
		return false
	}

	if trimmed := strings.TrimSpace(explicit); trimmed != "" {
		if !filepath.IsAbs(trimmed) {
			return "", errors.New("PODGENTS_REAL_AGENT_DESKTOP must be an absolute path")
		}
		if isSelf(trimmed) {
			return "", errors.New("PODGENTS_REAL_AGENT_DESKTOP resolves to the shim itself")
		}
		if _, err := os.Stat(trimmed); err != nil {
			return "", fmt.Errorf("agent-desktop binary missing at %s", trimmed)
		}
		return trimmed, nil
	}

	names := []string{"agent-desktop"}
	if runtime.GOOS == "windows" {
		names = []string{"agent-desktop.exe", "agent-desktop"}
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		for _, name := range names {
			candidate := filepath.Join(dir, name)
			info, err := os.Stat(candidate)
			if err != nil || info.IsDir() || isSelf(candidate) {
				continue
			}
			if runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
				continue
			}
			return candidate, nil
		}
	}
	return "", errors.New("real agent-desktop binary not found on PATH")
}

func execReal(realBin string, args []string) int {
	cmd := exec.Command(realBin, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode()
		}
		fmt.Fprintf(os.Stderr, "agent-desktop shim: %v\n", err)
		return 1
	}
	return 0
}

func writeEnvelopeError(w io.Writer, command, code, message string) {
	envelope := map[string]any{
		"ok":      false,
		"command": command,
		"error": map[string]any{
			"code":    code,
			"message": message,
		},
	}
	encoded, _ := json.Marshal(envelope)
	_, _ = fmt.Fprintln(w, string(encoded))
}

func validateLoopbackURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid foreground bridge URL: %w", err)
	}
	if parsed.Scheme != "http" {
		return errors.New("foreground bridge URL must use http")
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("foreground bridge URL must target loopback")
	}
	return nil
}

func copyExecutable(source, target string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(target)
		return err
	}
	return out.Close()
}
