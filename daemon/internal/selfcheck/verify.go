// Package selfcheck runs one real start, append, and resume through a real tool,
// producing verifiable capability evidence.
//
// It is not a replacement for unit tests: it makes real model calls and incurs
// cost, so it only runs with an explicit --verify. Results record only event
// counts, tool call counts, usage, and session IDs, never full output.
package selfcheck

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/podgents/podgents/daemon/internal/toolchain"
	"github.com/podgents/podgents/daemon/internal/tools"
)

// Evidence is the real verification result for a single tool.
type Evidence struct {
	Tool              string           `json:"tool"`
	Version           string           `json:"version,omitempty"`
	Authenticated     *bool            `json:"authenticated,omitempty"`
	StartOK           bool             `json:"start_ok"`
	SessionID         string           `json:"session_id,omitempty"`
	FirstResult       string           `json:"first_result,omitempty"`
	AppendSupported   bool             `json:"append_supported"`
	AppendOK          bool             `json:"append_ok"`
	ResumeSessionID   string           `json:"resume_session_id,omitempty"`
	ResumeOK          bool             `json:"resume_ok"`
	ResumeSameSession bool             `json:"resume_same_session"`
	ToolCalls         int              `json:"tool_calls"`
	Events            int              `json:"events"`
	Usage             *toolchain.Usage `json:"usage,omitempty"`
	DurationMS        int64            `json:"duration_ms"`
	LogPath           string           `json:"log_path,omitempty"`
	Error             string           `json:"error,omitempty"`
	Note              string           `json:"note,omitempty"`
}

// Verify runs start, append (when supported), and resume against an installed tool.
func Verify(ctx context.Context, registry *toolchain.Registry, detection tools.Detection,
	model string, workRoot, logDir string, timeout time.Duration) (result Evidence) {
	result = Evidence{
		Tool:            string(detection.Tool),
		Version:         detection.Version,
		Authenticated:   detection.Authenticated,
		AppendSupported: capabilityStatus(detection, tools.CapabilityAppendInput) == tools.StatusSupported,
	}
	started := time.Now()
	dir := filepath.Join(workRoot, string(detection.Tool)+"-"+started.Format("20060102T150405"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		result.Error = "create verification dir: " + err.Error()
		return result
	}
	defer func() {
		result.DurationMS = time.Since(started).Milliseconds()
	}()

	// Keep the verification prompt multiline like a real run: argv-prompt tools behind a batch
	// shim must fail here for the same reason they fail in production, not pass and then break.
	firstPrompt := "Run the bash command `sleep 2`, then reply with exactly: PODGENTS_OK\n\nThis is a tool capability check."
	request := toolchain.Request{
		Prompt:    firstPrompt,
		Dir:       dir,
		Model:     model,
		Timeout:   timeout,
		ExtraArgs: appendArgs(detection.Tool),
	}
	run, err := registry.Start(ctx, detection.Tool, request, logDir)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.LogPath = run.LogPath

	// Append must be sent while the first turn is still running (during the sleep tool call) to count as an in-flight append.
	appendPrompt := "Also include the word APPEND_OK in your final reply."
	appendDone := make(chan error, 1)
	if result.AppendSupported {
		go func() {
			select {
			case <-ctx.Done():
				appendDone <- ctx.Err()
			case <-time.After(1500 * time.Millisecond):
				appendDone <- run.Append(appendPrompt)
			}
		}()
	} else {
		appendDone <- toolchain.ErrAppendUnsupported
	}

	first, firstErr := waitForTurn(ctx, run, firstPrompt, 2*time.Minute)
	result.Events += first.events
	result.ToolCalls += first.toolCalls
	if first.usage != nil {
		result.Usage = first.usage
	}
	result.SessionID = first.sessionID
	if firstErr != nil {
		result.Error = "start turn: " + firstErr.Error()
		_ = run.CloseInput()
		_ = run.Wait()
		return result
	}
	result.StartOK = true
	result.FirstResult = first.result

	appendErr := <-appendDone
	if result.AppendSupported && appendErr == nil {
		if strings.Contains(first.result, "APPEND_OK") {
			result.AppendOK = true
		} else {
			// Some tools handle the appended message as a following turn; wait for that turn to confirm the append was actually executed.
			second, secondErr := waitForTurn(ctx, run, appendPrompt, 90*time.Second)
			result.Events += second.events
			result.ToolCalls += second.toolCalls
			if second.usage != nil {
				result.Usage = second.usage
			}
			if secondErr == nil && strings.Contains(second.result, "APPEND_OK") {
				result.AppendOK = true
			}
		}
	} else if result.AppendSupported && appendErr != nil {
		result.Note = appendNote(result.Note, "append: "+appendErr.Error())
	}

	if err := run.CloseInput(); err != nil {
		result.Note = appendNote(result.Note, "close input: "+err.Error())
	}
	if err := run.Wait(); err != nil && result.Error == "" {
		result.Note = appendNote(result.Note, "process: "+err.Error())
	}

	resumePrompt := "What word did I ask you to reply first? Reply with just that word."
	resume, err := registry.Resume(ctx, detection.Tool, result.SessionID, toolchain.Request{
		Prompt:    resumePrompt,
		Dir:       dir,
		Model:     model,
		Timeout:   timeout,
		ExtraArgs: appendArgs(detection.Tool),
	}, logDir)
	if err != nil {
		result.Note = appendNote(result.Note, "resume: "+err.Error())
		return result
	}
	evidence, resumeErr := waitForTurn(ctx, resume, resumePrompt, 2*time.Minute)
	result.Events += evidence.events
	result.ToolCalls += evidence.toolCalls
	if evidence.usage != nil {
		result.Usage = evidence.usage
	}
	result.ResumeSessionID = evidence.sessionID
	if resumeErr == nil {
		result.ResumeOK = true
		result.ResumeSameSession = evidence.sessionID == result.SessionID
	} else {
		result.Note = appendNote(result.Note, "resume turn: "+resumeErr.Error())
	}
	_ = resume.CloseInput()
	_ = resume.Wait()
	return result
}

type turnOutcome struct {
	events    int
	toolCalls int
	sessionID string
	result    string
	usage     *toolchain.Usage
}

// waitForTurn reads events until the turn completes, the process exits, or the timeout fires.
// It does not close input early, so it can observe turns produced by appended input.
func waitForTurn(ctx context.Context, run *toolchain.Run, prompt string, timeout time.Duration) (turnOutcome, error) {
	var outcome turnOutcome
	outcome.sessionID = run.SessionID()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	var lastError string
	for {
		select {
		case <-ctx.Done():
			return outcome, ctx.Err()
		case <-timer.C:
			return outcome, fmt.Errorf("timed out waiting for turn result (prompt %q)", truncate(prompt, 40))
		case event, ok := <-run.Events():
			if !ok {
				if lastError != "" {
					return outcome, fmt.Errorf("%s", lastError)
				}
				return outcome, fmt.Errorf("tool exited before reporting a completed turn")
			}
			outcome.events++
			switch event.Kind {
			case toolchain.EventToolStarted:
				outcome.toolCalls++
			case toolchain.EventAssistantMessage:
				outcome.result = event.Text
			case toolchain.EventError:
				lastError = event.Error
				if lastError != "" {
					return outcome, fmt.Errorf("%s", lastError)
				}
			case toolchain.EventTurnCompleted:
				if event.Text != "" {
					outcome.result = event.Text
				} else if res := run.Result(); res != "" {
					outcome.result = res
				}
				if event.Usage != nil {
					outcome.usage = event.Usage
				}
				if session := run.SessionID(); session != "" {
					outcome.sessionID = session
				}
				return outcome, nil
			}
		}
	}
}

func capabilityStatus(detection tools.Detection, name tools.CapabilityName) tools.CapabilityStatus {
	for _, capability := range detection.Capabilities {
		if capability.Name == name {
			return capability.Status
		}
	}
	return tools.StatusUnsupported
}

func appendArgs(tool tools.Tool) []string {
	switch tool {
	case tools.ClaudeCode:
		return []string{"--allowedTools", "Bash(sleep *)"}
	default:
		return nil
	}
}

func appendNote(existing, note string) string {
	if existing == "" {
		return note
	}
	return existing + "; " + note
}

func truncate(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	return text[:limit] + "…"
}
