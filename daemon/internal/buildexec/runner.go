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
	var wg sync.WaitGroup
	consume := func(reader io.Reader, target *bytes.Buffer) {
		defer wg.Done()
		consumeStream(reader, target, maxCapturedOutputBytes, maxLineBufferBytes, command.Secrets, onLine)
	}
	wg.Add(2)
	go consume(stdout, &stdoutBuf)
	go consume(stderr, &stderrBuf)
	// Drain stdout and stderr pipes completely before Wait closes them.
	wg.Wait()
	waitErr := process.Wait()
	result := CommandResult{
		Stdout:   stdoutBuf.String(),
		Stderr:   stderrBuf.String(),
		ExitCode: process.ProcessState.ExitCode(),
	}
	if waitErr != nil {
		if result.ExitCode == 0 {
			result.ExitCode = -1
		}
		return result, fmt.Errorf("%s: %w", command.Name, waitErr)
	}
	return result, nil
}

// consumeStream captures raw bytes into target up to maxCapturedBytes without inserting synthetic
// newlines, while streaming bounded log lines to onLine (splitting on '\r'/'\n', redacting secrets
// across chunk boundaries, and preserving multibyte UTF-8 runes across read boundaries).
func consumeStream(
	reader io.Reader,
	target *bytes.Buffer,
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
