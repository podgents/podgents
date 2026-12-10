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
)

// Command is a single external command invocation.
type Command struct {
	Name    string
	Args    []string
	Env     []string
	Stdin   string
	Dir     string
	Timeout time.Duration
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
	var stdoutBuf, stderrBuf bytes.Buffer
	var mu sync.Mutex
	var wg sync.WaitGroup
	consume := func(reader io.Reader, target *bytes.Buffer) {
		defer wg.Done()
		buffer := make([]byte, 0, 4096)
		chunk := make([]byte, 1024)
		for {
			n, readErr := reader.Read(chunk)
			if n > 0 {
				buffer = append(buffer, chunk[:n]...)
				for {
					index := bytes.IndexByte(buffer, '\n')
					if index < 0 {
						break
					}
					line := strings.TrimRight(string(buffer[:index]), "\r")
					buffer = buffer[index+1:]
					mu.Lock()
					if target.Len() < 1<<20 {
						target.WriteString(line)
						target.WriteByte('\n')
					}
					mu.Unlock()
					if onLine != nil {
						onLine(line)
					}
				}
			}
			if readErr != nil {
				if len(buffer) > 0 {
					line := strings.TrimRight(string(buffer), "\r")
					mu.Lock()
					if target.Len() < 1<<20 {
						target.WriteString(line)
						target.WriteByte('\n')
					}
					mu.Unlock()
					if onLine != nil {
						onLine(line)
					}
				}
				return
			}
		}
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
