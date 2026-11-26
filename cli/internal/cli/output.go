package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// Stable exit codes. Scripts rely on them to distinguish usage errors from
// server rejections, so they do not change with wording or implementation details.
const (
	ExitOK        = 0
	ExitLocal     = 1 // Local/transport failure: config, DNS/TLS, timeout, stream interruption, download validation
	ExitUsage     = 2 // Usage/confirmation error: unknown command or flag, missing required, mutually exclusive, missing --yes
	ExitRejected  = 3 // Server rejected: 400/401/403/405/415/422/429…
	ExitConflict  = 4 // State conflict/version expired: 409/412
	ExitMissing   = 5 // Not found/gone: 404/410
	ExitRemote    = 6 // Server failure: 5xx
	ExitTruncated = 7 // Result truncated (only with --fail-on-truncated)
)

// ExitCodeFor maps HTTP status to stable exit codes. 410 counts as gone (5), 409/412 as conflict (4).
func ExitCodeFor(status int) int {
	switch {
	case status == http.StatusNotFound || status == http.StatusGone:
		return ExitMissing
	case status == http.StatusConflict || status == http.StatusPreconditionFailed:
		return ExitConflict
	case status >= 500:
		return ExitRemote
	case status >= 400:
		return ExitRejected
	default:
		return ExitOK
	}
}

// Output is the sole exit for command output: JSON mode writes a single document,
// human mode writes a summary. All commands share it so they do not each decide
// where errors go and which exit code to use.
type Output struct {
	Format   string // table | json
	Messages *Messages
	Out      io.Writer
	Err      io.Writer
}

// NewOutput builds the output writer; Format only accepts table/json (validated by the main entry point).
func NewOutput(format string, messages *Messages, out, errOut io.Writer) *Output {
	return &Output{Format: format, Messages: messages, Out: out, Err: errOut}
}

// JSON outputs a single JSON document.
func (o *Output) JSON(value any) {
	encoder := json.NewEncoder(o.Out)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(value)
}

// List outputs the unified list shape `{items,next_cursor,truncated}`: even when
// the server returns an array, the CLI normalizes it so agents do not need to
// remember two shapes per command.
func (o *Output) List(items any, nextCursor string, truncated bool) {
	payload := map[string]any{"items": items, "truncated": truncated}
	if nextCursor != "" {
		payload["next_cursor"] = nextCursor
	}
	o.JSON(payload)
}

// Text outputs a human-readable summary.
func (o *Output) Text(format string, args ...any) {
	_, _ = fmt.Fprintf(o.Out, format, args...)
}

// TextLine outputs a human-readable summary line.
func (o *Output) TextLine(format string, args ...any) {
	o.Text(format+"\n", args...)
}

// Error outputs the error and returns the exit code. With `--output json`, stdout
// contains only the error document; human diagnostics go to stderr and never mix with JSON.
func (o *Output) Error(err error) int {
	var usageErr *UsageError
	if errors.As(err, &usageErr) {
		return o.UsageError(usageErr)
	}
	var secretErr *SecretError
	if errors.As(err, &secretErr) {
		return o.UsageError(secretErr.Usage)
	}
	var serverErr *ServerError
	if errors.As(err, &serverErr) {
		apiErr := serverErr.APIError()
		if o.Format == "json" {
			o.JSON(map[string]any{"error": apiErr})
		}
		o.diagnose(err)
		return ExitCodeFor(serverErr.Status)
	}
	// Local/transport failures use cli.* local codes rather than posing as server
	// error codes. Config faults use cli.config (the user should fix the config);
	// other local failures use cli.transport (retryable).
	code := "cli.transport"
	var configErr *ConfigError
	if errors.As(err, &configErr) {
		code = "cli.config"
	}
	var pathErr *ConfigPathError
	if errors.As(err, &pathErr) {
		code = "cli.config"
	}
	apiErr := localAPIError(code, nil)
	if o.Format == "json" {
		o.JSON(map[string]any{"error": apiErr})
	}
	o.diagnose(err)
	return ExitLocal
}

// ConfigError indicates a config read/write failure (path, permissions, format, symlinks).
type ConfigError struct{ Err error }

func (e *ConfigError) Error() string { return e.Err.Error() }
func (e *ConfigError) Unwrap() error { return e.Err }

// LocalError is a local/transport fault (DNS/TLS, timeout, stream interruption, local file IO).
// It shares exit code 1 with config errors but uses a different error code so scripts
// can tell whether to fix the config or retry.
type LocalError struct{ Err error }

func (e *LocalError) Error() string { return e.Err.Error() }
func (e *LocalError) Unwrap() error { return e.Err }

// localAPIError builds a `cli.*` local error document. These codes are not part of
// the server ErrorCode enum (the server never returns them), so they are built
// directly and NewAPIError does not fall back to internal_error.
func localAPIError(code string, details map[string]any) v1.APIError {
	return v1.APIError{
		Code:          v1.ErrorCode(code),
		MessageKey:    "error." + strings.TrimPrefix(code, "cli."),
		SchemaVersion: v1.SchemaVersion,
		Retryable:     false,
		Details:       details,
	}
}

// UsageError outputs a usage error and returns exit code 2.
func (o *Output) UsageError(err *UsageError) int {
	apiErr := localAPIError(err.Code, err.Details)
	if err.Message != "" {
		apiErr.Message = err.Message
	}
	if o.Format == "json" {
		o.JSON(map[string]any{"error": apiErr})
	} else if err.Message != "" {
		o.TextLine("podgents: %s", err.Message)
	} else {
		o.TextLine("podgents: %s", o.Messages.Msg("cli.usage.hint"))
	}
	return ExitUsage
}

// ConfirmationError is the confirmation error for a missing `--yes`/`--confirm-name`: no request is sent, exit 2.
func (o *Output) ConfirmationError(command, flag string) int {
	details := map[string]any{"command": command, "flag": flag}
	return o.UsageError(usageError("cli.confirmation_required", "confirmation_required", details))
}

// Truncated decides the exit code when the result is truncated: 0 by default with an
// explicit marker; only `--fail-on-truncated` exits 7.
func (o *Output) Truncated(failOnTruncated bool) int {
	if failOnTruncated {
		return ExitTruncated
	}
	return ExitOK
}

// diagnose writes human diagnostics to stderr: in JSON mode stdout may contain only a single document.
func (o *Output) diagnose(err error) {
	if message := err.Error(); message != "" {
		_, _ = fmt.Fprintf(o.Err, "podgents: %s\n", message)
	}
}
