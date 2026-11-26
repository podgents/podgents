// Package infraexec runs control-plane infrastructure steps (IF-02 create cluster,
// IF-03 node join, IF-04 destroy) on supported Linux machines.
//
// Boundaries:
//   - Only explicitly supported step names run; unknown steps fail instead of defaulting to success.
//   - Install actions must not overwrite existing components: fail precheck if Kubernetes components already exist, and check again before installing.
//   - Root is required: k3s install/uninstall and port binding are privileged; report missing privileges during precheck rather than failing midway or faking success.
//   - External command output goes only to local logs (0600); only structured results and phase messages are reported to the control plane.
package infraexec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Command is a single external command invocation.
type Command struct {
	Name    string
	Args    []string
	Env     []string
	Stdin   string
	Timeout time.Duration
}

// CommandResult is the command result. A non-zero ExitCode also returns an error; callers judge by phase.
type CommandResult struct {
	Stdout   string
	Stderr   string
	ExitCode int
}

// Runner executes external commands; tests inject a fake to verify step order and failure handling.
type Runner interface {
	Run(ctx context.Context, command Command) (CommandResult, error)
}

// HostFS is the minimal filesystem operations steps need; tests use an in-memory implementation to avoid writing to real system directories.
type HostFS interface {
	ReadFile(path string) ([]byte, error)
	WriteFile(path string, data []byte, perm os.FileMode) error
	MkdirAll(path string, perm os.FileMode) error
	Remove(path string) error
	RemoveAll(path string) error
	Exists(path string) bool
}

// Downloader fetches the install script; failures keep their cause and never fall back silently to a local cache.
type Downloader interface {
	Download(ctx context.Context, url string) ([]byte, error)
}

// execRunner is the production Runner: output is capped so one install cannot exhaust memory.
type execRunner struct{}

func (execRunner) Run(ctx context.Context, command Command) (CommandResult, error) {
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
	process.Env = append(os.Environ(), command.Env...)
	if command.Stdin != "" {
		process.Stdin = strings.NewReader(command.Stdin)
	}
	var stdout, stderr limitedBuffer
	process.Stdout = &stdout
	process.Stderr = &stderr
	err := process.Run()
	result := CommandResult{Stdout: stdout.String(), Stderr: stderr.String()}
	if err == nil {
		return result, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		result.ExitCode = exitErr.ExitCode()
		return result, fmt.Errorf("%s exited with code %d", filepath.Base(command.Name), result.ExitCode)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return result, fmt.Errorf("%s timed out after %s", filepath.Base(command.Name), command.Timeout)
	}
	return result, err
}

// limitedBuffer keeps only the first 256 KiB of output.
type limitedBuffer struct {
	buffer bytes.Buffer
}

func (b *limitedBuffer) Write(payload []byte) (int, error) {
	if b.buffer.Len() >= 256*1024 {
		return len(payload), nil
	}
	remaining := 256*1024 - b.buffer.Len()
	if len(payload) > remaining {
		payload = payload[:remaining]
	}
	return b.buffer.Write(payload)
}

func (b *limitedBuffer) String() string { return b.buffer.String() }

// osFS is the production HostFS.
type osFS struct{}

func (osFS) ReadFile(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(io.LimitReader(file, 4<<20))
}

func (osFS) WriteFile(path string, data []byte, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, data, perm)
}

func (osFS) MkdirAll(path string, perm os.FileMode) error { return os.MkdirAll(path, perm) }

func (osFS) Remove(path string) error { return os.Remove(path) }

func (osFS) RemoveAll(path string) error { return os.RemoveAll(path) }

func (osFS) Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
