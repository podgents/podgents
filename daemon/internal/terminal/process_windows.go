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
	master         *os.File
	supportsResize bool

	mu         sync.Mutex
	exited     bool
	releaseJob func()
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
	stdout, err := command.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := command.StderrPipe()
	if err != nil {
		return nil, err
	}
	if err := command.Start(); err != nil {
		return nil, err
	}
	releaseJob, _ := tools.TrackProcessTree(command)
	return &shellProcess{
		command: command, stdin: stdin, stdout: stdout, stderr: stderr,
		releaseJob: releaseJob,
	}, nil
}

func (p *shellProcess) resize(cols, rows int) {}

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
