// Package toolchain is the unified execution adapter layer for Claude Code, Codex, and Pi.
//
// Boundaries:
//   - Convert only the structured events tools actually emit into stable events; never fabricate
//     reasoning and never flush all tool output into a topic.
//   - Raw stdout/stderr goes only to local 0600 logs; events and ledgers keep only digests and digest fingerprints.
//   - Appending follows each tool's real mechanism: Claude Code uses stream-json input, Pi uses RPC steer;
//     Codex has no equivalent headless append, so it returns ErrAppendUnsupported and callers fall back to resuming.
//   - Session resume uses the tool's own session identifier; never guess reuse across tools or directories.
package toolchain

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/podgents/podgents/daemon/internal/tools"
)

// ErrAppendUnsupported indicates the tool (or this launch mode) cannot append input to a running session.
var ErrAppendUnsupported = errors.New("tool does not support appending input to a running session")

// ErrInputClosed indicates this run no longer accepts appended input.
var ErrInputClosed = errors.New("tool run input is closed")

// ErrWorkdirTooLong indicates the platform-generated working directory exceeds the path length the tool accepts,
// so the tool cannot run.
//
// This is a deterministic failure: retrying only yields the same ENAMETOOLONG, so the scheduler must not retry it.
// Callers should report the stable reason workdir_too_long and suggest shortening data_dir/workspace_root.
var ErrWorkdirTooLong = errors.New("workdir_too_long")

// Event types are stable cross-client identifiers; UI copy is not translated here.
const (
	EventStarted          = "run.started"
	EventProgress         = "run.progress"
	EventToolStarted      = "tool.call.started"
	EventToolFinished     = "tool.call.finished"
	EventPlanUpdated      = "plan.updated"
	EventAssistantMessage = "assistant.message"
	// EventNotice is a notice worth writing to the run log but that does not change run state
	// (automatic tool-side retry, rate-limit queuing, etc.).
	EventNotice = "run.notice"
	// EventToolIdle indicates the tool explicitly declared itself idle waiting on background work;
	// executors forward it as a diagnostic signal without refreshing liveness timers.
	EventToolIdle      = "tool.idle"
	EventTurnCompleted = "run.turn.completed"
	EventUsage         = "usage.reported"
	EventError         = "run.error"
	EventFinished      = "run.finished"
)

// Usage is normalized token usage. Conventions (CONTRACTS §6):
//   - Input includes cached input; output is reported separately.
//   - Cache reads/writes are input sub-items and are not added again.
//   - Raw fields are kept alongside completeness; missing is not treated as 0.
type Usage struct {
	InputTokens            int64          `json:"input_tokens"`
	OutputTokens           int64          `json:"output_tokens"`
	CacheReadInputTokens   int64          `json:"cache_read_input_tokens,omitempty"`
	CacheWriteInputTokens  int64          `json:"cache_write_input_tokens,omitempty"`
	ContextTokens          int64          `json:"context_tokens,omitempty"`
	ContextWindow          int64          `json:"context_window,omitempty"`
	InitialInputTokens     int64          `json:"initial_input_tokens,omitempty"`
	InitialCacheReadTokens int64          `json:"initial_cache_read_tokens,omitempty"`
	HasInitialSample       bool           `json:"-"`
	CacheTTLSeconds        int64          `json:"cache_ttl_seconds,omitempty"`
	TotalTokens            int64          `json:"total_tokens"`
	Completeness           string         `json:"completeness"`
	Raw                    map[string]any `json:"raw,omitempty"`
}

// Completeness values.
const (
	CompletenessComplete = "complete"
	CompletenessPartial  = "partial"
	CompletenessMissing  = "missing"
)

// ToolCall is a summary of one tool call, without the full output.
type ToolCall struct {
	ID           string `json:"id,omitempty"`
	Name         string `json:"name"`
	Status       string `json:"status"`
	DurationMS   int64  `json:"duration_ms,omitempty"`
	ArgsDigest   string `json:"args_digest,omitempty"`
	ResultDigest string `json:"result_digest,omitempty"`
	// Result is the readable tool result text (already truncated): used only in the run log stream, never in chat messages.
	Result  string `json:"result,omitempty"`
	Summary string `json:"summary,omitempty"`
}

// Event is a normalized execution event.
type Event struct {
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Text     string    `json:"text,omitempty"`
	ToolCall *ToolCall `json:"tool_call,omitempty"`
	Plan     *Plan     `json:"plan,omitempty"`
	Usage    *Usage    `json:"usage,omitempty"`
	Error    string    `json:"error,omitempty"`
	// RawType is the tool's own event type, for diagnostics only; it does not drive UI state.
	RawType string `json:"raw_type,omitempty"`
}

// RuntimeSkillToggle is the on/off state of the tool's built-in skills for this run.
//
// Runtime skills are discovered by the tool itself; the platform only passes the enabled scope.
// When a tool does not support per-item control, only the whole set can be toggled.
type RuntimeSkillToggle struct {
	Name    string
	Path    string
	Enabled bool
}

// MaxInlineSystemPromptBytes caps system prompts passed inline via CLI flags so commands stay
// safely below OS command-line limits; oversized prompts fall back to the user prompt channel.
const MaxInlineSystemPromptBytes = 24 * 1024

// SupportsNativeSystemPrompt reports whether the tool adapter delivers SystemPrompt through a
// native system-prompt channel rather than prepending it to the user message.
func SupportsNativeSystemPrompt(tool tools.Tool, prompt string) bool {
	if strings.TrimSpace(prompt) == "" {
		return false
	}
	switch tool {
	case tools.Pi:
		return true
	case tools.ClaudeCode:
		return len(prompt) <= MaxInlineSystemPromptBytes
	default:
		return false
	}
}

// Request is one launch request.
type Request struct {
	SystemPrompt string
	Prompt       string
	Dir          string
	Model        string
	// ThinkingLevel is the thinking level; ServiceTier is the fast-mode tier identifier. Empty means the tool default.
	ThinkingLevel string
	ServiceTier   string
	SessionID     string
	Timeout       time.Duration
	ExtraArgs     []string
	// Env is the environment injected for this run (from run variables and MCP connection secrets). It appears
	// only in the child process environment and is never written to logs, ledgers, or events.
	Env []string
	// Binary overrides the tool executable for this run. The desktop app uses it to run the Pi it
	// ships for the local runtime while other runs keep the user's own installation.
	Binary string
	// RuntimeSkills are the runtime skill toggles to pass to the tool for this run; empty means keep tool defaults.
	RuntimeSkills []RuntimeSkillToggle
	// SkillsDir is where workspace skills are written in the project directory (native discovery); empty means no skill root for this run.
	SkillsDir string
	// NoUserSkills turns off the tool's own user-level skill discovery for this run, so only
	// SkillsDir and the enabled runtime skills load.
	NoUserSkills bool
	// Mcp is the MCP connections to inject for this run, already normalized by ResolveMcp (stable names and env var names).
	Mcp []McpServer
	// McpDir is the private MCP config directory for this run (0700); file-based tools write their config here.
	McpDir string
	// CLIDir is the directory containing the podgents CLI; when non-empty it is placed first in the tool process PATH,
	// so the agent uses the same command line as humans.
	CLIDir string
	// ToolsDir is the directory containing managed built-in CLIs such as agent-browser and agent-desktop.
	ToolsDir string
	// ShimDir is the directory containing the platform git shim; when non-empty it is placed first in the tool process PATH,
	// so the agent's plain `git clone` goes through the workspace repository cache.
	ShimDir string
	// mcpFile is the path of the MCP config file written before launch; adapters only build arguments.
	mcpFile string
	// skillSettingsFile is the private Claude skill toggle config file for this run; empty means nothing is disabled.
	skillSettingsFile string
	// systemPromptFile is the temporary file holding SystemPrompt for file-backed tools (Pi).
	systemPromptFile string
}

// DefaultLogDir returns the raw log directory for this run; the caller creates it.
func DefaultLogDir(dataDir string) string { return filepath.Join(dataDir, "logs") }

// Run is one tool execution. It may support appending input to a running session (Append), or only one-shot execution.
type Run struct {
	ID              string
	Tool            tools.Tool
	Dir             string
	LogPath         string
	StartedAt       time.Time
	AppendSupported bool

	events  chan Event
	done    chan struct{}
	queue   *eventQueue
	state   *runState
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	logFile *os.File
	// cleanup removes injected artifacts (config files) for this run; runs on process exit or launch failure.
	cleanup func()
	// releaseTree closes the Windows job object holding the tool and its descendants; nil elsewhere.
	releaseTree func()

	writeInitial func(io.Writer, string) error
	writeAppend  func(io.Writer, string) error
	closer       func(io.WriteCloser) error

	mu       sync.Mutex
	stdinMu  sync.Mutex
	closed   bool
	finalErr error
	// sessionState is adapter-private session state (e.g. app-server thread/turn IDs);
	// only tools implementing protocolAdapter use it.
	sessionState any
}

func (r *Run) setProtocolState(state any) {
	r.mu.Lock()
	r.sessionState = state
	r.mu.Unlock()
}

func (r *Run) protocolState() any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sessionState
}

// Events returns the event stream; closed after the process exits.
func (r *Run) Events() <-chan Event { return r.events }

// PID returns the tool process ID; 0 when not started. Used to reconcile state after a daemon restart.
func (r *Run) PID() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cmd == nil || r.cmd.Process == nil {
		return 0
	}
	return r.cmd.Process.Pid
}

// SessionID returns the tool-side session identifier; empty until seen in tool output.
func (r *Run) SessionID() string { return r.sessionID() }

// Result returns the last assistant result text.
func (r *Run) Result() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == nil {
		return ""
	}
	return r.state.result.String()
}

// Usage returns the current cumulative usage (as reported by the tool).
func (r *Run) Usage() Usage {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.state == nil {
		return Usage{Completeness: CompletenessMissing}
	}
	return r.state.usage
}

// Wait waits for the process to exit; returns the exit error (including timeout/cancel). The event stream is closed.
func (r *Run) Wait() error {
	<-r.done
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.finalErr
}

// Append appends one user input to the running session. Returns ErrAppendUnsupported when unsupported.
func (r *Run) Append(text string) error {
	if !r.AppendSupported || r.writeAppend == nil {
		return ErrAppendUnsupported
	}
	if strings.TrimSpace(text) == "" {
		return fmt.Errorf("append input is empty")
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return ErrInputClosed
	}
	stdin := r.stdin
	writer := r.writeAppend
	r.mu.Unlock()
	if stdin == nil {
		return ErrInputClosed
	}
	// Serialize stdin writes so concurrent appends don't interleave JSONL frames.
	r.stdinMu.Lock()
	defer r.stdinMu.Unlock()
	if err := writer(stdin, text); err != nil {
		return fmt.Errorf("append input: %w", err)
	}
	return nil
}

// CloseInput ends input so the tool exits after finishing current work; a no-op for one-shot tools.
func (r *Run) CloseInput() error {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.closed = true
	stdin := r.stdin
	closer := r.closer
	r.mu.Unlock()
	if stdin == nil || closer == nil {
		return nil
	}
	r.stdinMu.Lock()
	defer r.stdinMu.Unlock()
	return closer(stdin)
}

// Adapter is the adapter for a single tool.
type Adapter interface {
	Tool() tools.Tool
	// command builds the launch command; when resume is true, uses sessionID.
	command(req Request, sessionID string, resume bool, binary string) ([]string, error)
	// stdinDriven means the prompt is sent over stdin and the process stays alive until CloseInput.
	stdinDriven() bool
	// writeInitial writes the first user input.
	writeInitial(w io.Writer, text string) error
	// writeAppend writes appended input for a running session.
	writeAppend(w io.Writer, text string) error
	// parse parses one line of tool output and returns the events to append; may update the run's session/result/usage.
	parse(line string, run *Run) []Event
}

// protocolAdapter is implemented by adapters that need a bidirectional JSON-RPC handshake (Codex app-server):
// the prompt is not on the command line, and session setup and appends advance via protocol responses.
type protocolAdapter interface {
	// prepareSession loads the request (directory, model, resume target) into session state.
	prepareSession(req Request, sessionID string, resume bool, run *Run)
	// writeSessionInitial sends the handshake; subsequent steps are driven by responses.
	writeSessionInitial(run *Run, w io.Writer, text string) error
	// writeSessionAppend appends input to a running turn (returns ErrAppendUnsupported when unsupported).
	writeSessionAppend(run *Run, w io.Writer, text string) error
}

// startupProber is implemented by adapters that must read back the effective config from the tool at startup:
// options passed down may be clamped by the tool to its own capabilities, and reading them back
// lets the difference be written to the run log.
type startupProber interface {
	probeStartup(req Request, run *Run, w io.Writer) error
}

// preflighter is implemented by adapters with hard constraints on the working directory: reject executions
// that are bound to fail before launch, instead of reporting a generic failure after the tool process exits.
type preflighter interface {
	preflight(req Request) error
}

// launchGuard is implemented by adapters whose tool decides tool-call approval outside the launch
// command line, so the adapter can only verify it: OpenClaw derives it from the local config plus
// a host approvals file. The guard runs once per launch, before any config or stdin work, and can
// reject the run instead of letting every tool call be denied silently.
type launchGuard interface {
	guardLaunch(ctx context.Context, binary string) error
}

// oneShotStdinPrompter is implemented by one-shot adapters that deliver their initial prompt or request
// payload over stdin and immediately close stdin (EOF) rather than keeping stdin open for mid-run appends.
type oneShotStdinPrompter interface {
	oneShotStdin(req Request, sessionID string, resume bool) (payload string, ok bool, err error)
}

// appendCapabilityReporter can override whether a stdin-driven protocol adapter supports mid-run Append.
type appendCapabilityReporter interface {
	appendSupported() bool
}

// Registry resolves adapters and executables by tool.
type Registry struct {
	paths        map[tools.Tool]string
	adapters     map[tools.Tool]Adapter
	lookPath     func(string) (string, error)
	pathResolver *tools.PathResolver
}

// NewRegistry builds from config; empty binary means the tool's default name.
func NewRegistry(paths map[tools.Tool]string) *Registry {
	registry := &Registry{
		paths:        map[tools.Tool]string{},
		adapters:     map[tools.Tool]Adapter{},
		lookPath:     tools.DefaultPathResolver().LookPath,
		pathResolver: tools.DefaultPathResolver(),
	}
	for _, tool := range tools.All() {
		registry.paths[tool] = strings.TrimSpace(paths[tool])
		if registry.paths[tool] == "" {
			registry.paths[tool] = tools.DefaultBinary(tool)
		}
	}
	for _, descriptor := range tools.Descriptors() {
		switch descriptor.Protocol {
		case tools.ProtocolClaude:
			// Claude Code shares one adapter with CLIs using the same arguments (e.g. qodercli).
			registry.adapters[descriptor.Tool] = claudeFamilyAdapter{tool: descriptor.Tool}
		case tools.ProtocolCodex:
			registry.adapters[descriptor.Tool] = codexAdapter{}
		case tools.ProtocolPi:
			registry.adapters[descriptor.Tool] = piAdapter{}
		case tools.ProtocolCursor:
			registry.adapters[descriptor.Tool] = cursorAdapter{}
		case tools.ProtocolACP:
			registry.adapters[descriptor.Tool] = acpAdapter{tool: descriptor.Tool, args: descriptor.LaunchArgs}
		case tools.ProtocolOpenCode:
			registry.adapters[descriptor.Tool] = opencodeAdapter{tool: descriptor.Tool, args: descriptor.LaunchArgs}
		case tools.ProtocolOpenClaw:
			registry.adapters[descriptor.Tool] = openclawAdapter{}
		case tools.ProtocolCopilot:
			registry.adapters[descriptor.Tool] = copilotAdapter{}
		case tools.ProtocolDSH:
			registry.adapters[descriptor.Tool] = dshAdapter{args: descriptor.LaunchArgs}
		case tools.ProtocolText:
			registry.adapters[descriptor.Tool] = textAdapter{tool: descriptor.Tool}
		}
	}
	return registry
}

// SetLookPath overrides executable resolution, so a host can keep its own launcher directory out
// of the tools a user selects.
func (r *Registry) SetLookPath(fn func(string) (string, error)) {
	if fn != nil {
		r.lookPath = fn
	}
}

// SetPathResolver overrides the PathResolver used to enrich child process PATH values.
func (r *Registry) SetPathResolver(resolver *tools.PathResolver) {
	if resolver != nil {
		r.pathResolver = resolver
	}
}

func (r *Registry) resolver() *tools.PathResolver {
	if r != nil && r.pathResolver != nil {
		return r.pathResolver
	}
	return tools.DefaultPathResolver()
}

// Binary returns the tool executable path; returns a readable reason when not installed.
func (r *Registry) Binary(tool tools.Tool) (string, error) {
	adapter, ok := r.adapters[tool]
	if !ok {
		return "", fmt.Errorf("unknown tool %q", tool)
	}
	_ = adapter
	configured := strings.TrimSpace(r.paths[tool])
	candidates := []string{configured}
	if configured == "" || configured == tools.DefaultBinary(tool) {
		candidates = tools.BinaryCandidates(tool)
	}
	for _, candidate := range candidates {
		if path, err := r.lookPath(candidate); err == nil {
			return path, nil
		}
	}
	return "", fmt.Errorf("%w: %s", tools.ErrNotInstalled, r.paths[tool])
}

// Start launches a new tool session. A run-level binary override is resolved through the same
// lookup as the configured path, so an unusable override fails before any process starts.
func (r *Registry) Start(ctx context.Context, tool tools.Tool, req Request, logDir string) (*Run, error) {
	return r.start(ctx, tool, req, "", false, logDir)
}

// Resume continues an existing session. When the session is unavailable, the caller decides how to rebuild
// context; never silently switch directories.
func (r *Registry) Resume(ctx context.Context, tool tools.Tool, sessionID string, req Request, logDir string) (*Run, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, fmt.Errorf("resume requires a session id")
	}
	return r.start(ctx, tool, req, sessionID, true, logDir)
}
