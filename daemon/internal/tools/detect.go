// Package tools detects installation, version, login state, and capabilities of execution tools (see the descriptor table in registry.go).
//
// Rules (SUPPORT-MATRIX):
//   - Installation, version, and login state come from real executables and the tools' own status commands; these are verified facts.
//   - Capabilities are judged by mechanisms actually exposed by the installed version: mechanism present = supported,
//     mechanism absent or unconfirmed = unsupported.
//   - A probe failure affects only that tool; it does not block other tools or the Daemon.
package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ErrNotInstalled indicates the tool executable does not exist.
var ErrNotInstalled = errors.New("tool binary not installed")

// Tool is an execution tool identifier, matching the control-plane contract.
type Tool string

const (
	ClaudeCode Tool = "claude-code"
	Codex      Tool = "codex"
	Pi         Tool = "pi"
	// Gemini is Gemini CLI (gemini): Agent Client Protocol over stdio.
	Gemini Tool = "gemini"
	// Qoder is Qoder CLI (qodercli): Claude Code-compatible stream-json flags.
	Qoder Tool = "qoder"
	// QoderCN is Qoder CN CLI (qoderclicn): same flags as Qoder, different account and config root.
	QoderCN Tool = "qoderclicn"
	// Cursor is Cursor Agent (cursor-agent): stream-json output, prompt passed as a command-line argument.
	Cursor Tool = "cursor"
	// The following tools are integrated by upstream daemon binary names and skill directories;
	// their structured protocols (mostly ACP) are not wired up yet, so the execution channel is text mode.
	CodeBuddy   Tool = "codebuddy"
	Qwen        Tool = "qwen"
	Kimi        Tool = "kimi"
	Copilot     Tool = "copilot"
	OpenCode    Tool = "opencode"
	DevEco      Tool = "deveco"
	CodeArts    Tool = "codearts"
	OpenClaw    Tool = "openclaw"
	Hermes      Tool = "hermes"
	Reasonix    Tool = "reasonix"
	Kiro        Tool = "kiro"
	TraeCLI     Tool = "traecli"
	Grok        Tool = "grok"
	Antigravity Tool = "antigravity"
	QwenPaw     Tool = "qwenpaw"
	MiniMaxCode Tool = "mcode"
	DSH         Tool = "dsh"
	Dim         Tool = "dim"
	ZeroClaw    Tool = "zeroclaw"
	Cline       Tool = "cline"
	Kilo        Tool = "kilo"
	Goose       Tool = "goose"
	CommandCode Tool = "command-code"
	MistralVibe Tool = "mistral-vibe"
	OpenHands   Tool = "openhands"
)

// All returns all supported tools (order comes from the descriptor table).
func All() []Tool {
	descriptors := Descriptors()
	out := make([]Tool, 0, len(descriptors))
	for _, descriptor := range descriptors {
		out = append(out, descriptor.Tool)
	}
	return out
}

// DefaultBinary returns the tool's default executable name.
func DefaultBinary(tool Tool) string {
	if descriptor, ok := Describe(tool); ok {
		return descriptor.Binary
	}
	return string(tool)
}

// CapabilityName is an agent/execution capability. The name is a stable cross-client identifier; display text comes from language resources.
type CapabilityName string

const (
	CapabilityAppendInput   CapabilityName = "append_input"
	CapabilityResumeSession CapabilityName = "resume_session"
	CapabilityToolEvents    CapabilityName = "tool_events"
	CapabilityUsageReport   CapabilityName = "usage_report"
	CapabilityModelSelect   CapabilityName = "model_select"
	CapabilityMCP           CapabilityName = "mcp"
	CapabilitySkills        CapabilityName = "skills"
)

// CapabilityNames lists all capabilities (used to display the full matrix in the UI).
var CapabilityNames = []CapabilityName{
	CapabilityAppendInput, CapabilityResumeSession, CapabilityToolEvents,
	CapabilityUsageReport, CapabilityModelSelect, CapabilityMCP, CapabilitySkills,
}

// CapabilityStatus is a capability support status.
type CapabilityStatus string

const (
	StatusSupported   CapabilityStatus = "supported"
	StatusUnsupported CapabilityStatus = "unsupported"
)

// Capability is the support verdict for one capability.
type Capability struct {
	Name   CapabilityName   `json:"name"`
	Status CapabilityStatus `json:"status"`
	// Note explains the mechanism or why it is unsupported.
	Note string `json:"note,omitempty"`
}

// Detection is the probe result for a single tool.
type Detection struct {
	Tool      Tool   `json:"tool"`
	Binary    string `json:"binary"`
	Installed bool   `json:"installed"`
	Version   string `json:"version,omitempty"`
	// Authenticated nil means the tool has no login-status query, or the query failed.
	Authenticated *bool  `json:"authenticated,omitempty"`
	AuthNote      string `json:"auth_note,omitempty"`
	// VersionSupported nil means no minimum supported version has been configured.
	VersionSupported *bool        `json:"version_supported"`
	Capabilities     []Capability `json:"capabilities"`
	// Models is the model catalog reported by the tool itself (including thinking levels and fast tiers).
	// Empty when unread: the UI falls back to free-form entry and does not treat "unread" as "unsupported".
	Models []ModelOption `json:"models,omitempty"`
	// Reason gives an actionable cause when the tool is not installed or probing fails.
	Reason string `json:"reason,omitempty"`
	// ProbeDuration is the wall-clock duration of this probe for local diagnostics.
	ProbeDuration time.Duration `json:"-"`
}

// Detector probes tools. Dependencies are injectable for unit tests and control-plane contract tests.
type Detector struct {
	Paths       map[Tool]string
	Timeout     time.Duration
	MinVersions map[string]string
	// LookPath resolves the executable location; by default it checks process PATH → login shell PATH → common install directories.
	LookPath func(string) (string, error)
	// PathResolver supplies the enriched PATH for probe subprocesses; defaults to DefaultPathResolver.
	PathResolver *PathResolver
	Run          func(ctx context.Context, binary string, args ...string) (string, error)
	// RunRPC runs one interactive protocol probe: writes requests line by line to stdin and finishes
	// once every response id in waitFor has been seen, returning captured output. Data a one-shot
	// command cannot read (such as per-model thinking levels) must be asked of the tool this way.
	RunRPC func(ctx context.Context, binary string, args, requests, waitFor []string) (string, error)
	// Env adds variables for every probe, used to keep a host-shipped copy out of the user's own
	// configuration.
	Env []string
	// Only limits DetectAll to these tools; empty probes every supported tool.
	Only []Tool
}

func (d *Detector) pathResolver() *PathResolver {
	if d != nil && d.PathResolver != nil {
		return d.PathResolver
	}
	return DefaultPathResolver()
}

// probeEnv builds the environment for one probe: the tool's own directory first in the
// enriched PATH, followed by the detector's extra variables.
func (d *Detector) probeEnv(binary string) []string {
	return append(EnvWithResolvedPath(d.pathResolver(), binary), d.Env...)
}

// New constructs a Detector.
func New(paths map[Tool]string, minVersions map[string]string, timeout time.Duration) *Detector {
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	detector := &Detector{
		Paths:        paths,
		Timeout:      timeout,
		MinVersions:  minVersions,
		LookPath:     DefaultPathResolver().LookPath,
		PathResolver: DefaultPathResolver(),
	}
	detector.Run = func(ctx context.Context, binary string, args ...string) (string, error) {
		command := exec.CommandContext(ctx, binary, args...)
		// Probes also use an enriched PATH with the tool directory first so scripts and plugins
		// can locate node and other user toolchains.
		command.Env = detector.probeEnv(binary)
		if err := PrepareLaunch(command, append([]string{binary}, args...)); err != nil {
			return "", err
		}
		output := cappedBuffer{limit: maxProbeOutput}
		command.Stdout, command.Stderr = &output, &output
		err := runProbeCommand(ctx, command)
		if output.overflow {
			return "", fmt.Errorf("probe exceeded %d bytes", maxProbeOutput)
		}
		return output.buf.String(), err
	}
	detector.RunRPC = func(ctx context.Context, binary string, args, requests, waitFor []string) (string, error) {
		return runRPCProbe(ctx, binary, args, requests, waitFor, detector.probeEnv(binary))
	}
	return detector
}

const maxProbeOutput = 8 << 20

// runProbeCommand bounds the pipe drain even if a launcher exits before it can
// be assigned to a Windows job and its descendants inherit the output handles.
func runProbeCommand(ctx context.Context, command *exec.Cmd) error {
	command.WaitDelay = time.Second
	if err := command.Start(); err != nil {
		return err
	}
	if release, _ := TrackProcessTree(command); release != nil {
		stop := context.AfterFunc(ctx, release)
		defer release()
		defer stop()
	}
	return command.Wait()
}

// cappedBuffer drains the entire pipe but retains at most limit bytes.
type cappedBuffer struct {
	buf      strings.Builder
	limit    int
	overflow bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	n := min(len(p), b.limit-b.buf.Len())
	if n < len(p) {
		b.overflow = true
	}
	_, _ = b.buf.Write(p[:n])
	return len(p), nil
}

// runRPCProbe is the default interactive protocol probe: keeps stdin open and asks line by line,
// then ends the process as soon as waitFor is complete so the probe does not hang until timeout.
func runRPCProbe(ctx context.Context, binary string, args, requests, waitFor []string, env []string) (string, error) {
	probeCtx, cancel := context.WithCancel(ctx)
	command := exec.CommandContext(probeCtx, binary, args...)
	command.Env = env
	if err := PrepareLaunch(command, append([]string{binary}, args...)); err != nil {
		cancel()
		return "", err
	}
	stdin, err := command.StdinPipe()
	if err != nil {
		cancel()
		return "", err
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		cancel()
		return "", err
	}
	if err := command.Start(); err != nil {
		cancel()
		return "", err
	}
	// On Windows pi.exe and .cmd are launchers. Killing only the launcher can leave
	// Electron/Node running with stdout open, blocking Scan even past the deadline.
	release, _ := TrackProcessTree(command)
	stop := context.AfterFunc(ctx, func() {
		if release != nil {
			release()
		}
		_ = stdout.Close()
	})
	defer func() {
		stop()
		cancel()
		if release != nil {
			release()
		}
		_ = command.Wait()
	}()
	go func() {
		writer := bufio.NewWriter(stdin)
		for _, request := range requests {
			if _, err := writer.WriteString(request + "\n"); err != nil {
				return
			}
			_ = writer.Flush()
		}
		// Do not close stdin: the tool exits immediately on EOF and may not have time to answer.
	}()

	pending := make(map[string]bool, len(waitFor))
	for _, id := range waitFor {
		pending[id] = true
	}
	var captured strings.Builder
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), maxProbeOutput)
	for scanner.Scan() {
		if captured.Len()+len(scanner.Bytes())+1 > maxProbeOutput {
			return "", fmt.Errorf("interactive probe exceeded %d bytes", maxProbeOutput)
		}
		line := scanner.Bytes()
		captured.Write(line)
		captured.WriteByte('\n')
		var frame struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.Unmarshal(line, &frame); err == nil {
			if id := normalizeRPCID(frame.ID); id != "" && pending[id] {
				delete(pending, id)
			}
		}
		if len(pending) == 0 {
			break
		}
	}
	if len(pending) > 0 {
		return captured.String(), fmt.Errorf("interactive probe answered %d/%d requests", len(waitFor)-len(pending), len(waitFor))
	}
	return captured.String(), nil
}

// normalizeRPCID turns either a JSON string ("podgents-models") or integer (1) JSON-RPC id into a string key.
func normalizeRPCID(raw json.RawMessage) string {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return ""
	}
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		return str
	}
	return trimmed
}

var versionPattern = regexp.MustCompile(`(\d+)\.(\d+)\.(\d+)(?:[-+][0-9A-Za-z.\-]+)?`)

// probeTimeout returns the per-command timeout for probing a tool.
func (d *Detector) probeTimeout() time.Duration {
	if d.Timeout > 0 {
		return d.Timeout
	}
	return 30 * time.Second
}

// toolTimeout returns the isolated end-to-end budget for probing a single tool.
func (d *Detector) toolTimeout() time.Duration {
	return 2 * d.probeTimeout()
}

// runWithTimeout runs one probe command under its own bounded timeout derived from ctx.
func (d *Detector) runWithTimeout(ctx context.Context, binary string, args ...string) (string, error) {
	probeCtx, cancel := context.WithTimeout(ctx, d.probeTimeout())
	defer cancel()
	return d.Run(probeCtx, binary, args...)
}

// DetectAll probes all tools concurrently (bounded) while preserving descriptor order.
// Each tool acquires its own timeout budget after entering the concurrency semaphore so slow
// tools cannot starve or cancel probes queued behind them.
func (d *Detector) DetectAll(ctx context.Context) []Detection {
	all := All()
	if len(d.Only) > 0 {
		all = d.Only
	}
	out := make([]Detection, len(all))
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for i, tool := range all {
		wg.Add(1)
		go func(index int, t Tool) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				out[index] = Detection{
					Tool:         t,
					Binary:       DefaultBinary(t),
					Capabilities: unsupportedCapabilities("工具探测已取消"),
					Reason:       "probe_canceled",
				}
				return
			}
			defer func() { <-sem }()
			toolCtx, cancel := context.WithTimeout(ctx, d.toolTimeout())
			defer cancel()
			out[index] = d.Detect(toolCtx, t)
		}(i, tool)
	}
	wg.Wait()
	return out
}

// Detect probes a single tool.
func (d *Detector) Detect(ctx context.Context, tool Tool) (detection Detection) {
	started := time.Now()
	defer func() {
		detection.ProbeDuration = time.Since(started)
	}()
	override := strings.TrimSpace(d.Paths[tool])
	binary := override
	candidates := []string{override}
	if binary == "" {
		binary = DefaultBinary(tool)
		candidates = BinaryCandidates(tool)
	}
	detection = Detection{
		Tool:         tool,
		Binary:       binary,
		Capabilities: unsupportedCapabilities("工具未安装"),
	}
	var (
		path      string
		lookupErr error
	)
	for _, candidate := range candidates {
		resolved, err := d.LookPath(candidate)
		if err == nil {
			path = resolved
			lookupErr = nil
			break
		}
		// Keep a permission/lookup failure over a subsequent ErrNotFound so broken installs stay distinguishable.
		if lookupErr == nil || (errors.Is(lookupErr, exec.ErrNotFound) || errors.Is(lookupErr, os.ErrNotExist)) {
			lookupErr = err
		}
	}
	if lookupErr != nil {
		if errors.Is(lookupErr, exec.ErrNotFound) || errors.Is(lookupErr, os.ErrNotExist) {
			detection.Reason = "not_installed"
		} else {
			// Existing but non-executable files (permissions/ownership) are reported separately from "not installed".
			detection.Reason = "lookup_failed"
		}
		return detection
	}
	detection.Installed = true
	detection.Binary = path
	detection.Capabilities = unsupportedCapabilities("无法识别工具版本")

	output, err := d.runWithTimeout(ctx, path, "--version")
	if err != nil && strings.TrimSpace(output) == "" {
		detection.Reason = "version_probe_failed"
		return detection
	}
	detection.Version = parseVersion(output)
	if detection.Version == "" {
		detection.Reason = "version_unknown"
	}
	if minVersion := strings.TrimSpace(d.MinVersions[string(tool)]); minVersion != "" {
		supported := compareVersions(detection.Version, minVersion) >= 0 && detection.Version != ""
		detection.VersionSupported = &supported
		if !supported {
			detection.Reason = "version_unsupported"
		}
	}

	// When the version is unsupported or undetermined, only version-independent auth probing runs and capabilities stay unsupported.
	// Antigravity shares one `agy models` call for both login state and model catalog so we do not
	// spin up its language server twice during a single detection pass.
	var agyModelsOutput string
	var agyModelsProbed bool
	if tool == Antigravity {
		output, runErr := d.runWithTimeout(ctx, path, "models")
		agyModelsOutput = output
		agyModelsProbed = true
		detection.Authenticated, detection.AuthNote = parseAntigravityAuth(output, runErr)
	} else {
		detection.Authenticated, detection.AuthNote = d.probeAuth(ctx, tool, path)
	}

	if detection.Version == "" || (detection.VersionSupported != nil && !*detection.VersionSupported) {
		return detection
	}
	help := d.probeHelp(ctx, tool, path)
	detection.Capabilities = capabilitiesFor(tool, help, detection.Version, d.probeCodexSkills(ctx, tool, path))
	if tool == Antigravity && agyModelsProbed {
		detection.Models = parseAntigravityModelList(agyModelsOutput)
		if len(detection.Models) > maxCatalogModels {
			detection.Models = detection.Models[:maxCatalogModels]
		}
	} else {
		detection.Models = d.discoverModels(ctx, tool, path, help)
	}
	return detection
}

func (d *Detector) probeHelp(ctx context.Context, tool Tool, path string) string {
	output, _ := d.runWithTimeout(ctx, path, "--help")
	if tool == Codex {
		// Codex exec subcommand flags (--json, resume, -m) appear only in `codex exec --help`.
		execOutput, _ := d.runWithTimeout(ctx, path, "exec", "--help")
		output += "\n" + execOutput
	}
	return output
}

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

// codexSkillProbe is the verification result for Codex's native skills mechanism.
type codexSkillProbe struct {
	installed bool
	supported bool
	note      string
}

// probeCodexSkills checks the skills mechanism through Codex's own app-server protocol schema.
//
// Rationale: Codex exposes skills as app-server protocol capabilities (skills/list, skills/config/write),
// and the schema is generated by the tool itself (`codex app-server generate-json-schema --out <dir>`),
// so "skills/list appears in the schema" means that version truly exposes the native skills mechanism
// rather than a keyword guessed from --help. If generation fails or the schema is unreadable, treat it
// as unsupported instead of claiming support.
func (d *Detector) probeCodexSkills(ctx context.Context, tool Tool, path string) codexSkillProbe {
	if tool != Codex {
		return codexSkillProbe{}
	}
	outDir, err := os.MkdirTemp("", "podgents-codex-schema-")
	if err != nil {
		return codexSkillProbe{installed: true, note: "无法创建临时目录，无法确认技能机制"}
	}
	defer func() { _ = os.RemoveAll(outDir) }()
	if _, err := d.runWithTimeout(ctx, path, "app-server", "generate-json-schema", "--out", outDir); err != nil {
		return codexSkillProbe{installed: true, note: "无法生成 app-server 协议 schema，视为不支持原生技能"}
	}
	data, err := os.ReadFile(filepath.Join(outDir, "ClientRequest.json"))
	if err != nil {
		return codexSkillProbe{installed: true, note: "协议 schema 缺少客户端请求定义，视为不支持原生技能"}
	}
	if !strings.Contains(string(data), `"skills/list"`) {
		return codexSkillProbe{installed: true, note: "app-server 协议未暴露 skills/list，视为不支持原生技能"}
	}
	return codexSkillProbe{
		installed: true,
		supported: true,
		note:      "工程目录 .codex/skills 自动发现；app-server 暴露 skills/list 与 skills/config/write",
	}
}

// capabilitiesFor builds the capability matrix from mechanisms actually exposed by the current version.
// Version numbers in notes refer to the probed version so acceptance records can cite them.
func capabilitiesFor(tool Tool, help, version string, codexSkills codexSkillProbe) []Capability {
	readable := strings.Contains(help, "--") && len(help) > 40
	if !readable {
		return unsupportedCapabilities("无法读取 --help")
	}
	// Text-mode tools: only "single run + plain-text output" is wired up; there are no structured events, usage, or append entry points.
	// These tools still run, but the capability matrix must honestly state what is not wired up and must not infer from strings in --help.
	if descriptor, ok := Describe(tool); ok && descriptor.Protocol == ProtocolACP {
		if (tool == Antigravity || tool == CommandCode || tool == OpenHands) && !strings.Contains(strings.ToLower(help), "acp") {
			return unsupportedCapabilities("当前版本未暴露 acp 子命令")
		}
		// ACP provides structured message/tool/usage notifications and session resume; model selection and in-app injection also go through protocol methods.
		appendCap := Capability{Name: CapabilityAppendInput, Status: StatusUnsupported, Note: "ACP 没有轮次内追加入口（session/prompt 是一次完整轮次）"}
		if tool == Kiro {
			appendCap = Capability{Name: CapabilityAppendInput, Status: StatusSupported, Note: "ACP _session/steer 扩展支持运行中追加"}
		} else if tool == Grok {
			appendCap = Capability{Name: CapabilityAppendInput, Status: StatusSupported, Note: "ACP _x.ai/interject 扩展支持运行中追加"}
		} else if tool == Antigravity {
			appendCap = Capability{Name: CapabilityAppendInput, Status: StatusSupported, Note: "ACP 并发 session/prompt 支持运行中追加"}
		}
		resumeNote := "ACP session/load 续接同一会话"
		switch tool {
		case Kimi, Hermes, Reasonix, ZeroClaw, Antigravity, CommandCode, MistralVibe:
			resumeNote = "ACP session/resume 续接同一会话"
		}
		modelCap := Capability{Name: CapabilityModelSelect, Status: StatusSupported, Note: "ACP session/set_model"}
		switch tool {
		case QwenPaw, MiniMaxCode, ZeroClaw:
			modelCap = Capability{Name: CapabilityModelSelect, Status: StatusUnsupported, Note: "该工具 ACP 实现不支持 session/set_model 动态切模型"}
		case Goose:
			modelCap = Capability{Name: CapabilityModelSelect, Status: StatusSupported, Note: "ACP session/set_config_option（model）"}
		case Antigravity:
			modelCap = Capability{Name: CapabilityModelSelect, Status: StatusSupported, Note: "ACP session/set_config_option（model / thought_level）"}
		case CommandCode:
			modelCap = Capability{Name: CapabilityModelSelect, Status: StatusSupported, Note: "ACP session/set_config_option（model / effort）"}
		case MistralVibe:
			modelCap = Capability{Name: CapabilityModelSelect, Status: StatusUnsupported, Note: "vibe-acp 的 model / thinking 配置会改写用户全局默认配置，暂不支持动态切模型"}
		case OpenHands:
			modelCap = Capability{Name: CapabilityModelSelect, Status: StatusUnsupported, Note: "openhands ACP 当前不支持动态切模型（session/set_model 为空实现）"}
		}
		mcpCap := Capability{Name: CapabilityMCP, Status: StatusSupported, Note: "session/new 的 mcpServers（HTTP 传输）"}
		if tool == ZeroClaw {
			mcpCap = Capability{Name: CapabilityMCP, Status: StatusUnsupported, Note: "zeroclaw ACP 不支持 mcpServers 注入"}
		} else if tool == Cline {
			mcpCap = Capability{Name: CapabilityMCP, Status: StatusUnsupported, Note: "cline ACP 当前未接入 mcpServers 注入"}
		}
		usageCap := Capability{Name: CapabilityUsageReport, Status: StatusSupported, Note: "session/update 的 usage 通知（工具不报时为缺失）"}
		if tool == Cline {
			usageCap = Capability{Name: CapabilityUsageReport, Status: StatusUnsupported, Note: "cline ACP 当前不通过 usage_update 或 PromptResponse 上报 Token 用量"}
		} else if tool == Antigravity || tool == CommandCode || tool == MistralVibe {
			usageCap = Capability{Name: CapabilityUsageReport, Status: StatusSupported, Note: "session/prompt 结果与 usage_update 含用量"}
		} else if tool == OpenHands {
			usageCap = Capability{Name: CapabilityUsageReport, Status: StatusSupported, Note: "session/update 的 _meta openhands.dev/metrics 含累计 Token 用量"}
		}
		skills := Capability{Name: CapabilitySkills, Status: StatusUnsupported, Note: "当前协议未确认原生技能机制"}
		switch tool {
		case Gemini:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 gemini skills；项目 .gemini/skills、全局 ~/.gemini/skills"}
		case Antigravity:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "工作目录 .agents/skills 与全局 ~/.gemini/antigravity-cli/skills 自动发现"}
		case Cline:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 cline skills；项目 .cline/skills、全局 ~/.cline/skills"}
		case Kilo:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 kilo skills；项目 .kilo/skills、全局 ~/.kilo/skills"}
		case Goose:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 goose skills；项目 .agents/skills、全局 ~/.agents/skills"}
		case CommandCode:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 command-code skills；项目 .commandcode/skills、全局 ~/.commandcode/skills"}
		case MistralVibe:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 mistral-vibe skills；项目 .vibe/skills、全局 ~/.vibe/skills"}
		case OpenHands:
			skills = Capability{Name: CapabilitySkills, Status: StatusSupported, Note: "原生 openhands skills；项目 .agents/skills、全局 ~/.agents/skills"}
		}
		return []Capability{
			appendCap,
			{Name: CapabilityResumeSession, Status: StatusSupported, Note: resumeNote},
			{Name: CapabilityToolEvents, Status: StatusSupported, Note: "session/update 的 tool_call / tool_call_update 通知"},
			usageCap,
			modelCap,
			mcpCap,
			skills,
		}
	}
	if descriptor, ok := Describe(tool); ok && descriptor.Protocol == ProtocolOpenCode {
		mcpCap := Capability{Name: CapabilityMCP, Status: StatusSupported, Note: "通过 OPENCODE_CONFIG_CONTENT 注入 HTTP MCP 服务"}
		if tool == DevEco {
			mcpCap = Capability{Name: CapabilityMCP, Status: StatusUnsupported, Note: "DevEco CLI 暂不支持动态 MCP 注入"}
		}
		return []Capability{
			{Name: CapabilityAppendInput, Status: StatusUnsupported, Note: "一次 run 是一条完整轮次，没有运行中追加"},
			{Name: CapabilityResumeSession, Status: StatusSupported, Note: "--session <id> 续接同一会话"},
			{Name: CapabilityToolEvents, Status: StatusSupported, Note: "NDJSON 的 tool_use 事件含调用与状态"},
			{Name: CapabilityUsageReport, Status: StatusSupported, Note: "step_finish 含该步 input/output/cache"},
			{Name: CapabilityModelSelect, Status: StatusSupported, Note: "--model；--variant 控制思考强度"},
			mcpCap,
			{Name: CapabilitySkills, Status: StatusUnsupported, Note: "未接入原生技能控制机制"},
		}
	}
	if descriptor, ok := Describe(tool); ok && descriptor.Protocol == ProtocolOpenClaw {
		return []Capability{
			{Name: CapabilityAppendInput, Status: StatusUnsupported, Note: "单次 agent 调用，无追加入口"},
			{Name: CapabilityResumeSession, Status: StatusSupported, Note: "--session-id 续接"},
			{Name: CapabilityToolEvents, Status: StatusSupported, Note: "支持 tool_use / tool_result 事件解析"},
			{Name: CapabilityUsageReport, Status: StatusSupported, Note: "meta.agentMeta.usage 报告 input/output/cache token"},
			{Name: CapabilityModelSelect, Status: StatusSupported, Note: "--agent <id> 选择预注册 Agent；--thinking 控制思考强度"},
			{Name: CapabilityMCP, Status: StatusUnsupported, Note: "MCP 注入未接入"},
			{Name: CapabilitySkills, Status: StatusUnsupported, Note: "未接入原生技能控制机制"},
		}
	}
	if descriptor, ok := Describe(tool); ok && descriptor.Protocol == ProtocolCopilot {
		return []Capability{
			{Name: CapabilityAppendInput, Status: StatusUnsupported, Note: "单次执行模式，无运行中追加入口"},
			{Name: CapabilityResumeSession, Status: StatusSupported, Note: "--resume <sessionId> 续接同一会话"},
			{Name: CapabilityToolEvents, Status: StatusSupported, Note: "--output-format json 的 toolRequests / tool.execution_complete 事件"},
			{Name: CapabilityUsageReport, Status: StatusSupported, Note: "assistant.usage 事件含 input/output/cache token"},
			{Name: CapabilityModelSelect, Status: StatusSupported, Note: "--model；--reasoning-effort 控制思考强度"},
			{Name: CapabilityMCP, Status: StatusSupported, Note: "--additional-mcp-config 注入受管 MCP 服务"},
			{Name: CapabilitySkills, Status: StatusUnsupported, Note: "未接入原生技能控制机制"},
		}
	}
	if descriptor, ok := Describe(tool); ok && descriptor.Protocol == ProtocolDSH {
		return []Capability{
			{Name: CapabilityAppendInput, Status: StatusUnsupported, Note: "stdio 单轮 execute 请求，无运行中追加入口"},
			{Name: CapabilityResumeSession, Status: StatusSupported, Note: "execute 请求 resume_session_id 续接会话"},
			{Name: CapabilityToolEvents, Status: StatusSupported, Note: "stdio v2 tool_use / tool_result 事件"},
			{Name: CapabilityUsageReport, Status: StatusSupported, Note: "stdio v2 usage / turn_completed 事件含 token 用量"},
			{Name: CapabilityModelSelect, Status: StatusSupported, Note: "execute 请求 model 与 reasoning_effort"},
			{Name: CapabilityMCP, Status: StatusSupported, Note: "execute 请求 mcp_servers 注入"},
			{Name: CapabilitySkills, Status: StatusUnsupported, Note: "未接入原生技能控制机制"},
		}
	}
	if descriptor, ok := Describe(tool); ok && descriptor.Protocol == ProtocolText {
		note := "未接入该工具的结构化协议（多为 ACP）：按单次执行与纯文本输出运行"
		return []Capability{
			{Name: CapabilityAppendInput, Status: StatusUnsupported, Note: note},
			{Name: CapabilityResumeSession, Status: StatusUnsupported, Note: note + "，续接参数未接入"},
			{Name: CapabilityToolEvents, Status: StatusUnsupported, Note: note},
			{Name: CapabilityUsageReport, Status: StatusUnsupported, Note: note},
			{Name: CapabilityModelSelect, Status: StatusUnsupported, Note: note + "，模型参数未接入"},
			{Name: CapabilityMCP, Status: StatusUnsupported, Note: note + "，MCP 注入未接入"},
			{Name: CapabilitySkills, Status: StatusUnsupported, Note: note + "，技能机制未接入"},
		}
	}
	has := func(tokens ...string) bool {
		for _, token := range tokens {
			if !strings.Contains(help, token) {
				return false
			}
		}
		return true
	}
	note := func(value string) string {
		return value + "（核验版本 " + version + "）"
	}
	result := make([]Capability, 0, len(CapabilityNames))
	add := func(name CapabilityName, status CapabilityStatus, detail string) {
		result = append(result, Capability{Name: name, Status: status, Note: detail})
	}
	switch tool {
	case ClaudeCode:
		if has("--input-format", "stream-json") {
			add(CapabilityAppendInput, StatusSupported, note("stream-json 输入，可向运行中会话写入 user 消息"))
		} else {
			add(CapabilityAppendInput, StatusUnsupported, note("当前版本未暴露 --input-format stream-json"))
		}
		if has("--resume") {
			add(CapabilityResumeSession, StatusSupported, note("--resume <session-id>"))
		} else {
			add(CapabilityResumeSession, StatusUnsupported, note("当前版本未暴露 --resume"))
		}
		if has("--output-format", "stream-json") {
			add(CapabilityToolEvents, StatusSupported, note("stream-json 的 assistant/user 事件含 tool_use/tool_result"))
			add(CapabilityUsageReport, StatusSupported, note("stream-json 结果事件含 usage 与 total_cost_usd"))
		} else {
			add(CapabilityToolEvents, StatusUnsupported, note("当前版本未暴露 --output-format stream-json"))
			add(CapabilityUsageReport, StatusUnsupported, note("当前版本未暴露 --output-format stream-json"))
		}
		if has("--model") {
			add(CapabilityModelSelect, StatusSupported, note("--model；--effort 控制思考强度"))
		} else {
			add(CapabilityModelSelect, StatusUnsupported, note("当前版本未暴露 --model"))
		}
		if has("mcp") {
			add(CapabilityMCP, StatusSupported, note("claude mcp 与 --mcp-config"))
		} else {
			add(CapabilityMCP, StatusUnsupported, note("当前版本未暴露 MCP 配置入口"))
		}
		if has("--disable-slash-commands") || has("--plugin-dir") {
			add(CapabilitySkills, StatusSupported, note("工作目录 .claude/skills 自动发现；--disable-slash-commands、--settings skillOverrides 控制启用范围"))
		} else {
			add(CapabilitySkills, StatusUnsupported, note("当前版本未暴露原生 skills 机制"))
		}
	case Codex:
		// app-server (JSON-RPC) is Codex's append entry point: turn/steer appends to a running turn.
		// Headless exec has no equivalent, so only when it is missing does this degrade to "resume queuing".
		if has("app-server") {
			add(CapabilityAppendInput, StatusSupported, note("app-server 的 turn/steer，运行中追加"))
		} else {
			add(CapabilityAppendInput, StatusUnsupported, note("当前版本未暴露 app-server，exec 无法运行中追加"))
		}
		if has("app-server") || has("resume") {
			add(CapabilityResumeSession, StatusSupported, note("thread/resume（app-server）；旧版本用 exec resume"))
		} else {
			add(CapabilityResumeSession, StatusUnsupported, note("当前版本未暴露 resume"))
		}
		if has("app-server") {
			add(CapabilityToolEvents, StatusSupported, note("app-server 的 item 事件含命令、文件变更、MCP 调用与消息"))
			add(CapabilityUsageReport, StatusSupported, note("thread/tokenUsage/updated 给出本轮 input/output 与缓存输入"))
		} else if has("--json") {
			add(CapabilityToolEvents, StatusSupported, note("--json 的 item/turn 事件含命令执行与消息"))
			add(CapabilityUsageReport, StatusSupported, note("turn.completed 含 input/output token（含 cached_input_tokens）"))
		} else {
			add(CapabilityToolEvents, StatusUnsupported, note("当前版本未暴露 --json"))
			add(CapabilityUsageReport, StatusUnsupported, note("当前版本未暴露 --json"))
		}
		if has("--model") || has("-m,") {
			add(CapabilityModelSelect, StatusSupported, note("-m/--model；思考强度经 -c 配置项"))
		} else {
			add(CapabilityModelSelect, StatusUnsupported, note("当前版本未暴露模型参数"))
		}
		if has("mcp") {
			add(CapabilityMCP, StatusSupported, note("codex mcp 子命令"))
		} else {
			add(CapabilityMCP, StatusUnsupported, note("当前版本未暴露 MCP 入口"))
		}
		if codexSkills.supported {
			add(CapabilitySkills, StatusSupported, note(codexSkills.note))
		} else {
			add(CapabilitySkills, StatusUnsupported, note(codexSkills.note))
		}
	case Qoder, QoderCN, CodeBuddy, Qwen:
		// Claude-family CLIs follow Claude Code's stream-json output shape.
		// Qwen Code runs one-shot via stdin prompt (no --input-format stream-json).
		if tool == Qwen {
			add(CapabilityAppendInput, StatusUnsupported, note("单次执行模式，通过 stdin 传入 prompt，无运行中追加入口"))
		} else if has("--input-format", "stream-json") {
			add(CapabilityAppendInput, StatusSupported, note("stream-json 输入，可向运行中会话写入 user 消息"))
		} else {
			add(CapabilityAppendInput, StatusUnsupported, note("当前版本未暴露 --input-format stream-json"))
		}
		if has("--resume") || has("--session-id") {
			add(CapabilityResumeSession, StatusSupported, note("--resume <id> / --session-id"))
		} else {
			add(CapabilityResumeSession, StatusUnsupported, note("当前版本未暴露会话续接参数"))
		}
		if has("--output-format", "stream-json") {
			add(CapabilityToolEvents, StatusSupported, note("stream-json 的 assistant/user 事件含 tool_use/tool_result"))
			add(CapabilityUsageReport, StatusSupported, note("stream-json 结果事件含 usage"))
		} else {
			add(CapabilityToolEvents, StatusUnsupported, note("当前版本未暴露 --output-format stream-json"))
			add(CapabilityUsageReport, StatusUnsupported, note("当前版本未暴露 --output-format stream-json"))
		}
		if has("--model") {
			add(CapabilityModelSelect, StatusSupported, note("--model"))
		} else {
			add(CapabilityModelSelect, StatusUnsupported, note("当前版本未暴露 --model"))
		}
		if has("--mcp-config") {
			add(CapabilityMCP, StatusSupported, note("--mcp-config"))
		} else {
			add(CapabilityMCP, StatusUnsupported, note("当前版本未暴露 --mcp-config"))
		}
		add(CapabilitySkills, StatusUnsupported, note("未接入原生技能控制机制"))
	case Cursor:
		// Cursor Agent only supports one-shot --print execution: the prompt is an argument and there is no append entry point.
		add(CapabilityAppendInput, StatusUnsupported, note("--print 一次性执行，无运行中追加入口"))
		if has("--resume") {
			add(CapabilityResumeSession, StatusSupported, note("--resume <chatId> 续接同一会话"))
		} else {
			add(CapabilityResumeSession, StatusUnsupported, note("当前版本未暴露 --resume"))
		}
		if has("--output-format", "stream-json") {
			add(CapabilityToolEvents, StatusSupported, note("stream-json 事件含工具调用"))
			add(CapabilityUsageReport, StatusSupported, note("stream-json 结果事件含 usage"))
		} else {
			add(CapabilityToolEvents, StatusUnsupported, note("当前版本未暴露 --output-format stream-json"))
			add(CapabilityUsageReport, StatusUnsupported, note("当前版本未暴露 --output-format stream-json"))
		}
		if has("--model") {
			add(CapabilityModelSelect, StatusSupported, note("--model"))
		} else {
			add(CapabilityModelSelect, StatusUnsupported, note("当前版本未暴露 --model"))
		}
		if has("--approve-mcps") || has("mcp") {
			add(CapabilityMCP, StatusSupported, note("mcp 子命令与 --approve-mcps"))
		} else {
			add(CapabilityMCP, StatusUnsupported, note("当前版本未暴露 MCP 入口"))
		}
		add(CapabilitySkills, StatusUnsupported, note("未接入原生技能控制机制"))
	case Pi:
		if has("--mode", "rpc") {
			add(CapabilityAppendInput, StatusSupported, note("RPC 模式 steer 命令，运行中追加"))
		} else {
			add(CapabilityAppendInput, StatusUnsupported, note("当前版本未暴露 RPC 模式"))
		}
		if has("--resume") || has("--session") {
			add(CapabilityResumeSession, StatusSupported, note("--session <id> / --resume"))
		} else {
			add(CapabilityResumeSession, StatusUnsupported, note("当前版本未暴露会话续接参数"))
		}
		if has("--mode") {
			add(CapabilityToolEvents, StatusSupported, note("--mode json/rpc 的 tool_execution_* 事件"))
			add(CapabilityUsageReport, StatusSupported, note("message_end/turn_end 含 usage（input/output/cache）"))
		} else {
			add(CapabilityToolEvents, StatusUnsupported, note("当前版本未暴露结构化输出"))
			add(CapabilityUsageReport, StatusUnsupported, note("当前版本未暴露结构化输出"))
		}
		if has("--model") {
			add(CapabilityModelSelect, StatusSupported, note("--model；--thinking 控制思考等级"))
		} else {
			add(CapabilityModelSelect, StatusUnsupported, note("当前版本未暴露 --model"))
		}
		if has("mcp") {
			add(CapabilityMCP, StatusSupported, note("pi mcp 子命令"))
		} else {
			add(CapabilityMCP, StatusUnsupported, note("当前版本未暴露 MCP 入口"))
		}
		if has("--skill") {
			add(CapabilitySkills, StatusSupported, note("原生 --skill / --no-skills"))
		} else {
			add(CapabilitySkills, StatusUnsupported, note("当前版本未暴露原生 skills 机制"))
		}
	}
	return result
}

// unsupportedCapabilities returns unsupported status for every capability.
func unsupportedCapabilities(reason string) []Capability {
	out := make([]Capability, 0, len(CapabilityNames))
	for _, name := range CapabilityNames {
		out = append(out, Capability{Name: name, Status: StatusUnsupported, Note: reason})
	}
	return out
}

func parseVersion(output string) string {
	if match := versionPattern.FindStringSubmatch(output); match != nil {
		return match[0]
	}
	return ""
}

// compareVersions compares dotted version numbers and returns -1/0/1. Missing segments count as 0.
func compareVersions(left, right string) int {
	leftParts := splitVersion(left)
	rightParts := splitVersion(right)
	for i := 0; i < 3; i++ {
		if leftParts[i] < rightParts[i] {
			return -1
		}
		if leftParts[i] > rightParts[i] {
			return 1
		}
	}
	return 0
}

func splitVersion(version string) [3]int {
	var out [3]int
	trimmed := strings.TrimPrefix(strings.TrimSpace(version), "v")
	if index := strings.IndexAny(trimmed, "-+"); index >= 0 {
		trimmed = trimmed[:index]
	}
	parts := strings.Split(trimmed, ".")
	for i := 0; i < 3 && i < len(parts); i++ {
		value := 0
		for _, char := range parts[i] {
			if char < '0' || char > '9' {
				break
			}
			value = value*10 + int(char-'0')
		}
		out[i] = value
	}
	return out
}

// Summary returns a summary for logging and CLI display (no tokens).
func Summary(detections []Detection) []map[string]any {
	out := make([]map[string]any, 0, len(detections))
	for _, detection := range detections {
		supported := "unknown"
		if detection.VersionSupported != nil {
			if *detection.VersionSupported {
				supported = "yes"
			} else {
				supported = "no"
			}
		}
		authenticated := "unknown"
		if detection.Authenticated != nil {
			if *detection.Authenticated {
				authenticated = "yes"
			} else {
				authenticated = "no"
			}
		}
		out = append(out, map[string]any{
			"tool":              detection.Tool,
			"binary":            detection.Binary,
			"installed":         detection.Installed,
			"version":           detection.Version,
			"version_supported": supported,
			"authenticated":     authenticated,
			"auth_note":         detection.AuthNote,
			"reason":            detection.Reason,
		})
	}
	return out
}
