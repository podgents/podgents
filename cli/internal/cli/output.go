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

const (
	ExitOK        = 0
	ExitLocal     = 1
	ExitUsage     = 2
	ExitRejected  = 3
	ExitConflict  = 4
	ExitMissing   = 5
	ExitRemote    = 6
	ExitTruncated = 7
)

// ExitCodeFor maps HTTP status codes to stable CLI exit codes.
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

// Output writes structured JSON or human-readable output and maps errors to exit codes.
type Output struct {
	Format   string
	Messages *Messages
	Out, Err io.Writer
}

func NewOutput(format string, messages *Messages, out, errOut io.Writer) *Output {
	return &Output{Format: format, Messages: messages, Out: out, Err: errOut}
}

// JSON encodes a single JSON document using a pooled buffer.
func (o *Output) JSON(value any) {
	buf := acquireBuffer()
	defer releaseBuffer(buf)
	enc := json.NewEncoder(buf)
	enc.SetIndent("", "  ")
	if enc.Encode(value) == nil {
		_, _ = o.Out.Write(buf.Bytes())
	}
}

func (o *Output) List(items any, nextCursor string, truncated bool) {
	o.JSON(struct {
		Items      any    `json:"items"`
		NextCursor string `json:"next_cursor,omitempty"`
		Truncated  bool   `json:"truncated"`
	}{items, nextCursor, truncated})
}

func (o *Output) Text(format string, args ...any)     { _, _ = fmt.Fprintf(o.Out, format, args...) }
func (o *Output) TextLine(format string, args ...any) { o.Text(format+"\n", args...) }

// Error emits structured error output and returns the corresponding exit code.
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
		if o.Format == "json" {
			o.JSON(map[string]any{"error": serverErr.APIError()})
		}
		o.diagnose(err)
		return ExitCodeFor(serverErr.Status)
	}
	code := "cli.transport"
	var configErr *ConfigError
	var pathErr *ConfigPathError
	if errors.As(err, &configErr) || errors.As(err, &pathErr) {
		code = "cli.config"
	}
	if o.Format == "json" {
		o.JSON(map[string]any{"error": localAPIError(code, nil)})
	}
	o.diagnose(err)
	return ExitLocal
}

type ConfigError struct{ Err error }

func (e *ConfigError) Error() string { return e.Err.Error() }
func (e *ConfigError) Unwrap() error { return e.Err }

type LocalError struct{ Err error }

func (e *LocalError) Error() string { return e.Err.Error() }
func (e *LocalError) Unwrap() error { return e.Err }

func localAPIError(code string, details map[string]any) v1.APIError {
	return v1.APIError{Code: v1.ErrorCode(code), MessageKey: "error." + strings.TrimPrefix(code, "cli."), SchemaVersion: v1.SchemaVersion, Details: details}
}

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

func (o *Output) ConfirmationError(command, flag string) int {
	return o.UsageError(usageError("cli.confirmation_required", "confirmation_required", map[string]any{"command": command, "flag": flag}))
}

func (o *Output) Truncated(failOnTruncated bool) int {
	if failOnTruncated {
		return ExitTruncated
	}
	return ExitOK
}

func (o *Output) diagnose(err error) {
	if msg := err.Error(); msg != "" {
		_, _ = fmt.Fprintf(o.Err, "podgents: %s\n", msg)
	}
}
