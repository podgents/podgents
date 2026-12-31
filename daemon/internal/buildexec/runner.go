// Package buildexec executes application builds dispatched by the control plane
// on user-connected machines (AP-02, AP-04, AP-05).
//
// Boundaries:
//   - Builds run on the user-connected machine; the control plane only queues, freezes
//     parameters, and records stages/logs and results.
//   - Source builds pin a Commit: when only a branch is given, this executor resolves the
//     Commit at build start and reports it immediately, then checks out only that Commit;
//     when a Commit is given, it checks out that Commit directly and verifies it.
//   - Success is reported only when the build succeeds and an image digest is obtained;
//     every failure carries a stage and a stable reason, never a fake success.
//   - Git/registry credentials come only from the current claim response and are used only
//     for this command; they are never logged or written to disk (the askpass script reads
//     only environment variables).
package buildexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	// maxCapturedOutputBytes caps stored stdout/stderr returned in CommandResult.
	maxCapturedOutputBytes = 1 << 20
	// maxLineBufferBytes caps a single unterminated line (such as progress output) in memory.
	maxLineBufferBytes = 64 << 10
	// maxDiagnosticTailBytes caps the redacted-before-truncation failure diagnostic tail per stream.
	maxDiagnosticTailBytes = 8 << 10
)

// Command is a single external command invocation.
type Command struct {
	Name    string
	Args    []string
	Env     []string
	Stdin   string
	Dir     string
	Timeout time.Duration
	// Secrets are redacted across chunk boundaries before oversized log lines are split.
	Secrets []string
}

// CommandResult is the result of a command.
type CommandResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
	// HasDiag indicates DiagStdout/DiagStderr were captured via streaming redact-before-truncate.
	HasDiag    bool
	DiagStdout string
	DiagStderr string
}

// LineHandler receives one line of command output (newline stripped). Implementations handle throttling and redaction.
type LineHandler func(line string)

// Runner executes external commands; tests inject fakes to verify stage ordering and failure handling.
type Runner interface {
	Run(ctx context.Context, command Command, onLine LineHandler) (CommandResult, error)
}

// HostFS is the minimal filesystem operations builds need; tests use an in-memory implementation.
type HostFS interface {
	WriteFile(path string, data []byte, perm os.FileMode) error
	MkdirAll(path string, perm os.FileMode) error
	RemoveAll(path string) error
	Exists(path string) bool
}

// execRunner is the production Runner: output is capped so a single build cannot exhaust memory.
type execRunner struct{}

func (execRunner) Run(ctx context.Context, command Command, onLine LineHandler) (CommandResult, error) {
	if strings.TrimSpace(command.Name) == "" {
		return CommandResult{}, errors.New("command name is required")
	}
	runCtx := ctx
	cancel := func() {}
	if command.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, command.Timeout)
	}
	defer cancel()

	process := exec.CommandContext(runCtx, command.Name, command.Args...)
	configureCommand(process)
	process.Dir = command.Dir
	process.Env = append(os.Environ(), command.Env...)
	if command.Stdin != "" {
		process.Stdin = strings.NewReader(command.Stdin)
	}
	stdout, err := process.StdoutPipe()
	if err != nil {
		return CommandResult{}, err
	}
	stderr, err := process.StderrPipe()
	if err != nil {
		return CommandResult{}, err
	}
	if err := process.Start(); err != nil {
		return CommandResult{}, err
	}
	releaseTree := trackStartedCommand(process)
	defer releaseTree()
	watchDone := make(chan struct{})
	go func() {
		select {
		case <-runCtx.Done():
			releaseTree()
		case <-watchDone:
		}
	}()
	defer close(watchDone)

	var stdoutBuf, stderrBuf bytes.Buffer
	stdoutDiag := newRedactedTailBuffer(command.Secrets, maxDiagnosticTailBytes)
	stderrDiag := newRedactedTailBuffer(command.Secrets, maxDiagnosticTailBytes)
	var wg sync.WaitGroup
	consume := func(reader io.Reader, target *bytes.Buffer, diag *redactedTailBuffer) {
		defer wg.Done()
		consumeStream(reader, target, diag, maxCapturedOutputBytes, maxLineBufferBytes, command.Secrets, onLine)
	}
	wg.Add(2)
	go consume(stdout, &stdoutBuf, stdoutDiag)
	go consume(stderr, &stderrBuf, stderrDiag)
	// Drain stdout and stderr pipes completely before Wait closes them.
	wg.Wait()
	waitErr := process.Wait()
	result := CommandResult{
		Stdout:     stdoutBuf.String(),
		Stderr:     stderrBuf.String(),
		ExitCode:   process.ProcessState.ExitCode(),
		HasDiag:    true,
		DiagStdout: stdoutDiag.Finish(),
		DiagStderr: stderrDiag.Finish(),
	}
	if waitErr != nil {
		if result.ExitCode == 0 {
			result.ExitCode = -1
		}
		return result, fmt.Errorf("%s: %w", command.Name, waitErr)
	}
	return result, nil
}

// redactedTailBuffer redacts secrets across streaming read boundaries before retaining only the
// trailing maxTail bytes, preventing a secret spanning the 1 MiB raw cap from leaking in errors.
type redactedTailBuffer struct {
	secrets [][]byte
	overlap int
	maxTail int
	pending []byte
	tail    []byte
}

func newRedactedTailBuffer(secrets []string, maxTail int) *redactedTailBuffer {
	if maxTail <= 0 {
		maxTail = maxDiagnosticTailBytes
	}
	rawSecrets := make([][]byte, 0, len(secrets))
	maxLen := 0
	for _, s := range secrets {
		if s == "" {
			continue
		}
		b := []byte(s)
		rawSecrets = append(rawSecrets, b)
		if len(b) > maxLen {
			maxLen = len(b)
		}
	}
	overlap := 0
	if maxLen > 1 {
		overlap = maxLen - 1
	}
	return &redactedTailBuffer{
		secrets: rawSecrets,
		overlap: overlap,
		maxTail: maxTail,
	}
}

func (b *redactedTailBuffer) Write(data []byte) {
	if len(data) == 0 {
		return
	}
	if len(b.secrets) == 0 {
		b.appendTail(data)
		return
	}
	b.pending = append(b.pending, data...)
	b.pending = redactBytes(b.pending, b.secrets)
	commit := len(b.pending) - b.overlap
	if commit <= 0 {
		return
	}
	b.appendTail(b.pending[:commit])
	remaining := len(b.pending) - commit
	copy(b.pending, b.pending[commit:])
	b.pending = b.pending[:remaining]
}

func (b *redactedTailBuffer) Finish() string {
	if len(b.pending) > 0 {
		b.appendTail(redactBytes(b.pending, b.secrets))
		b.pending = nil
	}
	b.trimTail(b.maxTail)
	return string(b.tail)
}

func (b *redactedTailBuffer) appendTail(data []byte) {
	b.tail = append(b.tail, data...)
	if len(b.tail) > b.maxTail*2 {
		b.trimTail(b.maxTail)
	}
}

func (b *redactedTailBuffer) trimTail(limit int) {
	if len(b.tail) <= limit {
		return
	}
	start := len(b.tail) - limit
	for start < len(b.tail) && !utf8.RuneStart(b.tail[start]) {
		start++
	}
	remaining := len(b.tail) - start
	copy(b.tail, b.tail[start:])
	b.tail = b.tail[:remaining]
}

// consumeStream captures raw bytes into target up to maxCapturedBytes without inserting synthetic
// newlines, updates diag with redacted-before-truncated tail output, and streams bounded log lines
// to onLine (splitting on '\r'/'\n', redacting across chunk boundaries, and preserving UTF-8 runes).
func consumeStream(
	reader io.Reader,
	target *bytes.Buffer,
	diag *redactedTailBuffer,
	maxCapturedBytes int,
	maxLineBytes int,
	secrets []string,
	onLine LineHandler,
) {
	if maxLineBytes <= 0 {
		maxLineBytes = maxLineBufferBytes
	}
	secretBytes := make([][]byte, 0, len(secrets))
	maxSecretLen := 0
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		raw := []byte(secret)
		secretBytes = append(secretBytes, raw)
		if len(raw) > maxSecretLen {
			maxSecretLen = len(raw)
		}
	}
	overlap := 0
	if maxSecretLen > 1 {
		overlap = maxSecretLen - 1
	}
	flushAt := maxLineBytes
	if overlap > 0 && flushAt < overlap*2 {
		flushAt = overlap * 2
	}

	var buffer []byte
	if onLine != nil {
		buffer = make([]byte, 0, min(4096, flushAt))
	}
	chunk := make([]byte, 1024)
	skipLF := false

	shift := func(consumed int) {
		remaining := len(buffer) - consumed
		if remaining > 0 {
			copy(buffer, buffer[consumed:])
		}
		buffer = buffer[:remaining]
	}

	for {
		n, readErr := reader.Read(chunk)
		if n > 0 {
			data := chunk[:n]
			if diag != nil {
				diag.Write(data)
			}
			if target != nil && maxCapturedBytes > 0 {
				if remaining := maxCapturedBytes - target.Len(); remaining > 0 {
					if len(data) > remaining {
						target.Write(data[:remaining])
					} else {
						target.Write(data)
					}
				}
			}
			if onLine != nil {
				if skipLF {
					skipLF = false
					if data[0] == '\n' {
						data = data[1:]
					}
				}
				buffer = append(buffer, data...)
				for len(buffer) > 0 {
					index := bytes.IndexAny(buffer, "\r\n")
					if index >= 0 {
						delim := buffer[index]
						lineBytes := redactBytes(buffer[:index], secretBytes)
						line := string(lineBytes)
						consumed := index + 1
						if delim == '\r' {
							if consumed < len(buffer) {
								if buffer[consumed] == '\n' {
									consumed++
								}
							} else {
								skipLF = true
							}
						}
						shift(consumed)
						onLine(line)
						continue
					}
					if len(buffer) < flushAt {
						break
					}
					if len(secretBytes) > 0 {
						buffer = redactBytes(buffer, secretBytes)
					}
					if len(buffer) < flushAt {
						break
					}
					safeEnd := len(buffer) - overlap
					if safeEnd > maxLineBytes {
						safeEnd = maxLineBytes
					}
					cut := utf8SafeCut(buffer, safeEnd)
					if cut <= 0 {
						break
					}
					line := string(buffer[:cut])
					shift(cut)
					onLine(line)
				}
			}
		}
		if readErr != nil {
			if onLine != nil && len(buffer) > 0 {
				onLine(string(redactBytes(buffer, secretBytes)))
			}
			return
		}
	}
}

func redactBytes(data []byte, secrets [][]byte) []byte {
	if len(secrets) == 0 || len(data) == 0 {
		return data
	}
	out := data
	for _, secret := range secrets {
		if bytes.Contains(out, secret) {
			out = bytes.ReplaceAll(out, secret, []byte("***"))
		}
	}
	return out
}

// utf8SafeCut returns the largest cut <= limit that ends on a complete UTF-8 rune boundary,
// keeping any trailing incomplete multibyte sequence buffered for the next read.
func utf8SafeCut(data []byte, limit int) int {
	if limit > len(data) {
		limit = len(data)
	}
	if limit <= 0 {
		return 0
	}
	start := limit - 1
	for start > 0 && limit-start < utf8.UTFMax && !utf8.RuneStart(data[start]) {
		start--
	}
	if !utf8.FullRune(data[start:limit]) {
		if start > 0 {
			return start
		}
		return limit
	}
	return limit
}

// osFS is the production HostFS implementation.
type osFS struct{}

func (osFS) WriteFile(path string, data []byte, perm os.FileMode) error {
	return os.WriteFile(path, data, perm)
}

func (osFS) MkdirAll(path string, perm os.FileMode) error { return os.MkdirAll(path, perm) }

func (osFS) RemoveAll(path string) error { return os.RemoveAll(path) }

func (osFS) Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
