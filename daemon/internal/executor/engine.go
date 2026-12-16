package executor

import (
	"context"
	"errors"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/toolchain"
	"github.com/podgents/podgents/daemon/internal/tools"
)

// ErrAppendUnsupported means this run cannot append input to the running session and must be queued as a resume.
var ErrAppendUnsupported = errors.New("run does not accept appended input")

// StartRequest holds launch parameters for one attempt. The control plane assembles the prompt; the executor does not add platform context itself.
type StartRequest struct {
	Tool  string
	Model string
	// ThinkingLevel is the thinking level for this run; empty means the tool default.
	ThinkingLevel string
	// ServiceTier is the tool tier identifier for fast mode (e.g. Codex priority); empty means the standard tier.
	ServiceTier string
	// LaunchArgs are custom launch args from the agent config, appended item by item to the tool command line.
	LaunchArgs   []string
	Dir          string
	SessionID    string
	Resume       bool
	SystemPrompt string
	Prompt       string
	Timeout      time.Duration
	Env          []string
	// Binary overrides the tool executable for this run (the local runtime uses the app's Pi).
	Binary string
	LogDir string
	// RuntimeSkills toggles the tool's built-in skills for this run.
	RuntimeSkills []v1.RunSkillToggle
	// SkillsDir is where workspace skills are written in the project directory (native tool discovery); empty means the tool lacks this mechanism.
	SkillsDir string
	// NoUserSkills hides the tool's own user-level skills from this run.
	NoUserSkills bool
	// Mcp is the MCP connections injected into this run; McpDir is the per-run private config directory.
	Mcp    []toolchain.McpServer
	McpDir string
	// CLIDir is the directory containing the podgents CLI; when non-empty it is prepended to the tool process PATH,
	// so the agent operates the platform with the same command line as a human (credentials are in env vars).
	CLIDir string
	// ToolsDir is the directory containing managed built-in CLIs; when non-empty it is prepended to PATH.
	ToolsDir string
	// ShimDir is the directory containing the platform git shim; when non-empty it is prepended to the tool process PATH.
	ShimDir string
}

// Event is a visible event forwarded from the executor to the scheduler (hidden reasoning excluded).
type Event struct {
	Kind         string
	Text         string
	ToolCallID   string
	ToolName     string
	ArgsDigest   string
	ResultDigest string
	Status       string
	DurationMS   int64
	Error        string
	// ResultText is the readable, truncated tool result text, used only in the runtime log stream.
	ResultText string
	// Plan carries the normalized checklist snapshot reported by the runtime.
	Plan *toolchain.Plan
}

// Session is a started tool session.
type Session interface {
	// SessionID returns the tool-side session ID; may be empty until the tool reports it.
	SessionID() string
	AppendSupported() bool
	Append(text string) error
	CloseInput() error
	Events() <-chan Event
	Wait() error
	Result() string
	Usage() toolchain.Usage
	PID() int
	// LogPath is the raw tool log file; the control-plane UI uses it to show the last output line.
	LogPath() string
}

// Engine starts a tool execution. Tests can inject a controllable implementation instead of relying on locally installed model tools.
type Engine interface {
	Start(ctx context.Context, request StartRequest) (Session, error)
}

// ToolEngine runs real tools through the toolchain adapter.
type ToolEngine struct {
	Registry *toolchain.Registry
}

// Start implements Engine, choosing Start or Resume based on whether the session can be resumed.
func (e *ToolEngine) Start(ctx context.Context, request StartRequest) (Session, error) {
	if e.Registry == nil {
		return nil, errors.New("tool engine: registry is required")
	}
	tool := tools.Tool(request.Tool)
	req := toolchain.Request{
		SystemPrompt: request.SystemPrompt, Prompt: request.Prompt, Dir: request.Dir, Model: request.Model,
		ThinkingLevel: request.ThinkingLevel, ServiceTier: request.ServiceTier,
		SessionID: request.SessionID, Timeout: request.Timeout, Env: request.Env, Binary: request.Binary,
		ExtraArgs:     request.LaunchArgs,
		RuntimeSkills: runtimeSkillToggles(request.RuntimeSkills),
		SkillsDir:     request.SkillsDir,
		NoUserSkills:  request.NoUserSkills,
		Mcp:           request.Mcp, McpDir: request.McpDir,
		ShimDir: request.ShimDir, ToolsDir: request.ToolsDir, CLIDir: request.CLIDir,
	}
	var (
		run *toolchain.Run
		err error
	)
	if request.Resume {
		run, err = e.Registry.Resume(ctx, tool, request.SessionID, req, request.LogDir)
	} else {
		run, err = e.Registry.Start(ctx, tool, req, request.LogDir)
	}
	if err != nil {
		return nil, err
	}
	return &toolSession{run: run}, nil
}

// runtimeSkillToggles keeps only toggles for the current tool; the server already filters by tool, this is a defensive second pass.
func runtimeSkillToggles(items []v1.RunSkillToggle) []toolchain.RuntimeSkillToggle {
	if len(items) == 0 {
		return nil
	}
	out := make([]toolchain.RuntimeSkillToggle, 0, len(items))
	for _, item := range items {
		out = append(out, toolchain.RuntimeSkillToggle{Name: item.Name, Path: item.Path, Enabled: item.Enabled})
	}
	return out
}

type toolSession struct {
	run *toolchain.Run
}

func (s *toolSession) SessionID() string { return s.run.SessionID() }

func (s *toolSession) AppendSupported() bool { return s.run.AppendSupported }

func (s *toolSession) Append(text string) error {
	if err := s.run.Append(text); err != nil {
		if errors.Is(err, toolchain.ErrAppendUnsupported) || errors.Is(err, toolchain.ErrInputClosed) {
			return ErrAppendUnsupported
		}
		return err
	}
	return nil
}

func (s *toolSession) CloseInput() error { return s.run.CloseInput() }

func (s *toolSession) Events() <-chan Event {
	out := make(chan Event, 32)
	source := s.run.Events()
	go func() {
		defer close(out)
		for item := range source {
			event := Event{Kind: item.Kind, Text: item.Text, Error: item.Error, Plan: item.Plan}
			if item.ToolCall != nil {
				event.ToolCallID = item.ToolCall.ID
				event.ToolName = item.ToolCall.Name
				event.Status = item.ToolCall.Status
				event.DurationMS = item.ToolCall.DurationMS
				event.ArgsDigest = item.ToolCall.ArgsDigest
				event.ResultDigest = item.ToolCall.ResultDigest
				event.ResultText = item.ToolCall.Result
				event.Text = item.ToolCall.Summary
			}
			out <- event
		}
	}()
	return out
}

func (s *toolSession) Wait() error { return s.run.Wait() }

func (s *toolSession) Result() string { return s.run.Result() }

func (s *toolSession) Usage() toolchain.Usage { return s.run.Usage() }

func (s *toolSession) PID() int { return s.run.PID() }

func (s *toolSession) LogPath() string { return s.run.LogPath }

// usagePayload converts tool usage to the contract struct; missing fields stay nil rather than 0.
func usagePayload(usage toolchain.Usage) *v1.Usage {
	completeness := usage.Completeness
	if completeness == "" {
		completeness = toolchain.CompletenessMissing
	}
	input := usage.InputTokens
	output := usage.OutputTokens
	payload := &v1.Usage{Completeness: completeness}
	if completeness != toolchain.CompletenessMissing {
		payload.InputTokens = &input
		payload.OutputTokens = &output
	}
	if usage.CacheReadInputTokens > 0 {
		value := usage.CacheReadInputTokens
		payload.CacheReadTokens = &value
	}
	if usage.CacheWriteInputTokens > 0 {
		value := usage.CacheWriteInputTokens
		payload.CacheCreationTokens = &value
	}
	if usage.ContextTokens > 0 {
		value := usage.ContextTokens
		payload.ContextTokens = &value
	}
	if usage.ContextWindow > 0 {
		value := usage.ContextWindow
		payload.ContextWindow = &value
	}
	if usage.HasInitialSample && usage.InitialInputTokens > 0 {
		initIn := usage.InitialInputTokens
		initRead := usage.InitialCacheReadTokens
		payload.InitialInputTokens = &initIn
		payload.InitialCacheReadTokens = &initRead
	}
	if usage.CacheTTLSeconds > 0 {
		value := usage.CacheTTLSeconds
		payload.CacheTTLSeconds = &value
	}
	return payload
}
