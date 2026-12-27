//go:build windows

package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/podgents/podgents/daemon/internal/tools"
)

// shellProcess is the platform view of one running shell. Windows has no PTY path in this
// daemon: the session still runs, but interactive full-screen programs are not supported.
type shellProcess struct {
	command        *exec.Cmd
	stdin          io.WriteCloser
	stdout         io.Reader
	stderr         io.Reader
	stdoutCloser   io.Closer
	stderrCloser   io.Closer
	master         *os.File
	supportsResize bool

	mu               sync.Mutex
	exited           bool
	releaseJob       func()
	closeReadersOnce sync.Once
}

func machineShell() (string, error) {
	if command := strings.TrimSpace(os.Getenv("COMSPEC")); command != "" {
		return command, nil
	}
	return "cmd.exe", nil
}

func shellArgs(command string) []string {
	if strings.TrimSpace(command) == "" {
		return []string{"/Q"}
	}
	return []string{"/C", command}
}

func startProcess(command *exec.Cmd, tty bool, cols, rows int, env []string) (*shellProcess, error) {
	command.Env = env
	stdin, err := command.StdinPipe()
	if err != nil {
		return nil, err
	}
	// Use explicit os.Pipe pairs so exec.Cmd.Wait can run independently of pipe readers.
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		return nil, err
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		return nil, err
	}
	command.Stdout = stdoutW
	command.Stderr = stderrW
	if err := command.Start(); err != nil {
		_ = stdin.Close()
		_ = stdoutR.Close()
		_ = stdoutW.Close()
		_ = stderrR.Close()
		_ = stderrW.Close()
		return nil, err
	}
	_ = stdoutW.Close()
	_ = stderrW.Close()
	releaseJob, _ := tools.TrackProcessTree(command)
	return &shellProcess{
		command: command, stdin: stdin, stdout: stdoutR, stderr: stderrR,
		stdoutCloser: stdoutR, stderrCloser: stderrR,
		releaseJob: releaseJob,
	}, nil
}

func (p *shellProcess) resize(cols, rows int) {}

func (p *shellProcess) wait() error {
	if p == nil || p.command == nil {
		return nil
	}
	err := p.command.Wait()
	// Closing the Job Object handle kills descendants cleanly without PID-reuse risk.
	p.markExited()
	return err
}

func (p *shellProcess) markExited() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.exited = true
	releaseJob := p.releaseJob
	p.releaseJob = nil
	p.mu.Unlock()
	if releaseJob != nil {
		releaseJob()
	}
}

func (p *shellProcess) closeReaders() {
	if p == nil {
		return
	}
	p.closeReadersOnce.Do(func() {
		if p.stdoutCloser != nil {
			_ = p.stdoutCloser.Close()
		}
		if p.stderrCloser != nil {
			_ = p.stderrCloser.Close()
		}
	})
}

func (p *shellProcess) terminate() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.exited {
		p.mu.Unlock()
		return
	}
	releaseJob := p.releaseJob
	p.releaseJob = nil
	var proc *os.Process
	if p.command != nil {
		proc = p.command.Process
	}
	p.mu.Unlock()
	if releaseJob != nil {
		releaseJob()
	}
	if proc != nil {
		_ = proc.Kill()
	}
}

func (p *shellProcess) close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	releaseJob := p.releaseJob
	p.releaseJob = nil
	stdin := p.stdin
	p.mu.Unlock()
	if releaseJob != nil {
		releaseJob()
	}
	p.closeReaders()
	if stdin != nil {
		_ = stdin.Close()
	}
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if code := exitErr.ExitCode(); code >= 0 {
			return code
		}
	}
	return 1
}
