// Package tools detects installation, version, login state, and capabilities of execution tools (see the descriptor table in registry.go).
//
// Rules (SUPPORT-MATRIX):
//   - Installation, version, and login state come from real executables and the tools' own status commands; these are verified facts.
//   - Capabilities are judged by mechanisms actually exposed by the installed version: mechanism present = supported,
//     mechanism absent or unconfirmed = unsupported.
//   - A probe failure affects only that tool; it does not block other tools or the Daemon.
package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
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
	Crush       Tool = "crush"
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

// DetectAll probes all tools concurrently (bounded) while preserving descriptor order.
// Each tool acquires its own timeout budget after entering the concurrency semaphore so slow
// tools cannot starve or cancel probes queued behind them.
func (d *Detector) DetectAll(ctx context.Context) []Detection {
	all := All()
	if len(d.Only) > 0 {
		all = d.Only
	}
	out := make([]Detection, len(all))
	sem := make(chan struct{}, 12)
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
	versionUsable := detection.Version != "" && (detection.VersionSupported == nil || *detection.VersionSupported)
	if !versionUsable {
		if tool == Antigravity {
			output, runErr := d.runWithTimeout(ctx, path, "models")
			detection.Authenticated, detection.AuthNote = parseAntigravityAuth(output, runErr)
		} else {
			detection.Authenticated, detection.AuthNote = d.probeAuth(ctx, tool, path)
		}
		return detection
	}

	// Run auth, --help, and Codex skill probes concurrently to cut per-tool probe latency.
	var (
		agyModelsOutput string
		agyModelsProbed bool
		help            string
		codexSkills     codexSkillProbe
		wg              sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		if tool == Antigravity {
			output, runErr := d.runWithTimeout(ctx, path, "models")
			agyModelsOutput = output
			agyModelsProbed = true
			detection.Authenticated, detection.AuthNote = parseAntigravityAuth(output, runErr)
		} else {
			detection.Authenticated, detection.AuthNote = d.probeAuth(ctx, tool, path)
		}
	}()
	go func() {
		defer wg.Done()
		help = d.probeHelp(ctx, tool, path)
	}()
	if tool == Codex {
		wg.Add(1)
		go func() {
			defer wg.Done()
			codexSkills = d.probeCodexSkills(ctx, tool, path)
		}()
	}
	wg.Wait()

	detection.Capabilities = capabilitiesFor(tool, help, detection.Version, codexSkills)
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
	if tool != Codex {
		output, _ := d.runWithTimeout(ctx, path, "--help")
		return output
	}
	// Codex exec subcommand flags (--json, resume, -m) appear only in `codex exec --help`.
	var mainOut, execOut string
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		mainOut, _ = d.runWithTimeout(ctx, path, "--help")
	}()
	go func() {
		defer wg.Done()
		execOut, _ = d.runWithTimeout(ctx, path, "exec", "--help")
	}()
	wg.Wait()
	return mainOut + "\n" + execOut
}
