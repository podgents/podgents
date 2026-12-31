package executor

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/toolchain"
	"github.com/podgents/podgents/daemon/internal/tools"
)

func applyToolEvent(event Event, toolCalls *[]v1.RunToolCall, errorText *string) {
	switch event.Kind {
	case toolchain.EventToolStarted:
		*toolCalls = append(*toolCalls, v1.RunToolCall{
			ID: event.ToolCallID, Name: event.ToolName, Status: "started",
			ArgsDigest: event.ArgsDigest, Summary: trim(event.Text, 200),
		})
	case toolchain.EventToolFinished:
		for index := range *toolCalls {
			if (*toolCalls)[index].ID == event.ToolCallID && event.ToolCallID != "" {
				(*toolCalls)[index].Status = firstNonEmpty(event.Status, "finished")
				(*toolCalls)[index].DurationMS = event.DurationMS
				(*toolCalls)[index].ResultDigest = event.ResultDigest
				return
			}
		}
		*toolCalls = append(*toolCalls, v1.RunToolCall{
			ID: event.ToolCallID, Name: event.ToolName, Status: firstNonEmpty(event.Status, "finished"),
			DurationMS: event.DurationMS, ResultDigest: event.ResultDigest,
		})
	case toolchain.EventError:
		*errorText = firstNonEmpty(event.Error, event.Text)
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}

func trim(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}

func isMissingTool(err error) bool {
	return errors.Is(err, tools.ErrNotInstalled)
}

// classifyStartFailure maps pre-start and start failures to stable reason codes.
// Only failures that will not heal on their own are non-retryable, avoiding pointless fast
// retries. An empty continueKey means no continue entry: a deterministic failure repeats.
func classifyStartFailure(err error) (reason, stage, continueKey string, retryable bool) {
	switch {
	case errors.Is(err, toolchain.ErrWorkdirTooLong):
		return ReasonWorkdirTooLong, "spawn", "", false
	case errors.Is(err, toolchain.ErrMcpUnauthorized):
		// Auth failure is deterministic: retrying only yields 401/403 again.
		return ReasonMcpUnauthorized, "spawn", "", false
	case errors.Is(err, toolchain.ErrMcpTransportUnsupported):
		return ReasonMcpTransportUnsupported, "spawn", "", false
	case errors.Is(err, toolchain.ErrMcpEndpointInvalid):
		return ReasonMcpEndpointInvalid, "spawn", "", false
	case errors.Is(err, toolchain.ErrMcpConfigConflict):
		return ReasonMcpConfigConflict, "spawn", "", false
	case errors.Is(err, tools.ErrUnsafeBatchArgument):
		// cmd.exe would reinterpret the argument, so repeating the launch yields the same
		// altered command line; the operator must install a native executable instead.
		return ReasonToolStartFailed, "spawn", "", false
	case errors.Is(err, toolchain.ErrMcpUnreachable):
		return ReasonMcpUnreachable, "spawn", "", true
	case errors.Is(err, toolchain.ErrMcpUnavailable):
		return ReasonMcpUnavailable, "spawn", "", true
	case isMissingTool(err):
		return ReasonToolNotAvailable, "auth", ReasonToolNotAvailable, false
	default:
		return ReasonToolStartFailed, "spawn", ReasonToolStartFailed, true
	}
}

// classifyToolFailure maps tool process exits to stable reason codes.
// Deterministic errors like path length and permissions must not be retried, or they repeat.
func classifyToolFailure(waitErr error, errorText string, resumed bool) (reason, stage string, retryable bool, continueKey string) {
	message := waitErr.Error() + "\n" + errorText
	lower := strings.ToLower(message)
	switch {
	case errors.Is(waitErr, context.DeadlineExceeded) || strings.Contains(lower, "timed out"):
		return ReasonToolTimeout, "tool", true, "retry_run"
	case strings.Contains(message, "ENAMETOOLONG") || errors.Is(waitErr, toolchain.ErrWorkdirTooLong):
		return ReasonWorkdirTooLong, "tool", false, ""
	case isContextOverflowMessage(lower):
		return ReasonContextOverflow, "context", true, "rotate_session"
	case resumed && isStaleSessionMessage(lower):
		return ReasonStaleSession, "context", true, "rotate_session"
	case strings.Contains(lower, "usage_limit_reached") ||
		strings.Contains(lower, "insufficient_quota") ||
		strings.Contains(lower, "quota exceeded") ||
		strings.Contains(lower, "credit balance is too low") ||
		strings.Contains(lower, "billing hard limit"):
		return ReasonQuotaExceeded, "tool", true, "retry_run"
	case strings.Contains(lower, "rate_limit") ||
		strings.Contains(lower, "rate limit") ||
		strings.Contains(lower, "too many requests") ||
		strings.Contains(lower, "http 429") ||
		strings.Contains(lower, "status 429") ||
		strings.Contains(lower, "error 429"):
		return ReasonRateLimited, "tool", true, "retry_run"
	case strings.Contains(lower, "authentication_error") ||
		strings.Contains(lower, "invalid_api_key") ||
		strings.Contains(lower, "token expired") ||
		strings.Contains(lower, "not logged in") ||
		strings.Contains(lower, "unauthorized") ||
		strings.Contains(lower, "http 401"):
		return ReasonAuthExpired, "tool", true, "retry_run"
	case isInvalidModelMessage(lower):
		return ReasonToolStartFailed, "spawn", false, ReasonToolStartFailed
	case isTransientModelInitMessage(lower):
		return ReasonToolStartFailed, "spawn", true, "retry_run"
	default:
		return ReasonToolExited, "tool", true, "retry_run"
	}
}

func isInvalidModelMessage(lower string) bool {
	return strings.Contains(lower, "acp invalid model")
}

var (
	transientModelInitPatterns = []string{
		"acp model catalog unavailable",
		"acp model unavailable",
		"acp model selection failed",
		"failed to construct executor: plan model not specified",
		"tls handshake timeout",
	}
	contextOverflowPatterns = []string{
		"context_length_exceeded",
		"context length exceeded",
		"maximum context length",
		"prompt is too long",
		"prompt too long",
		"input is too long",
		"exceeds the context window",
		"exceeds context window",
		"context window exceeded",
		"context_window_exceeded",
		"token limit exceeded",
		"too many tokens",
		"max_tokens_exceeded",
		"request_too_large",
	}
	staleSessionPatterns = []string{
		"session not found",
		"no conversation found",
		"conversation not found",
		"unknown session",
		"invalid session",
		"session does not exist",
		"session expired",
		"thread not found",
		"no rollout found for thread",
		"failed to resume session",
		"cannot resume session",
		"could not resume",
	}
)

func isTransientModelInitMessage(lower string) bool {
	for _, p := range transientModelInitPatterns {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

func isContextOverflowMessage(lower string) bool {
	for _, p := range contextOverflowPatterns {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

func isStaleSessionMessage(lower string) bool {
	for _, p := range staleSessionPatterns {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// Failure text may contain tokens and env vars: keep only diagnostic content before recording it.
var (
	bearerTokenPattern = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/-]{8,}=*`)
	secretPairPattern  = regexp.MustCompile(`(?i)((?:api[_-]?key|access[_-]?token|token|password|passwd|secret)\s*[=:]\s*)[^\s,;"']+`)
	apiKeyPattern      = regexp.MustCompile(`sk-[A-Za-z0-9_-]{8,}`)
)

// redactFailureDetail redacts failure text and limits its length; empty input returns empty.
func redactFailureDetail(text string) string {
	cleaned := strings.TrimSpace(text)
	if cleaned == "" {
		return ""
	}
	cleaned = bearerTokenPattern.ReplaceAllString(cleaned, "${1}<redacted>")
	cleaned = secretPairPattern.ReplaceAllString(cleaned, "${1}<redacted>")
	cleaned = apiKeyPattern.ReplaceAllString(cleaned, "sk-<redacted>")
	return trim(cleaned, 500)
}

func sortStrings(values []string) {
	slices.Sort(values)
}

// executionRuntimeSkills returns the lease's runtime skill toggles; without a snapshot, tool defaults apply.
func executionRuntimeSkills(lease *v1.RunLease) []v1.RunSkillToggle {
	if lease == nil || lease.Execution == nil {
		return nil
	}
	return lease.Execution.RuntimeSkills
}

// runtimeSkills returns the toggles this Executor passes to the tool. A desktop run loads only the
// workspace skills bound to the agent, so toggles for skills discovered in the user's directories are dropped.
func (e *Executor) runtimeSkills(lease *v1.RunLease) []v1.RunSkillToggle {
	if e.opts.NoUserSkills {
		return nil
	}
	return executionRuntimeSkills(lease)
}

// executionLaunchArgs reads the launch-arg snapshot in effect for this run. Empty for old
// leases that lack the field; never fall back to current config, since an in-flight run always
// executes with the version captured at start.
func executionLaunchArgs(lease *v1.RunLease) []string {
	if lease == nil || lease.Execution == nil {
		return nil
	}
	return lease.Execution.LaunchArgs
}
