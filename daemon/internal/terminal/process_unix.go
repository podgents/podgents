//go:build !windows

package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// shellProcess is the platform view of one running shell: stdin, output streams and control.
type shellProcess struct {
	command        *exec.Cmd
	stdin          io.WriteCloser
	stdout         io.Reader
	stderr         io.Reader
	master         *os.File
	supportsResize bool
}

// machineShell picks a usable login shell. Service accounts often have nologin as their shell,
// so the candidate list falls through to /bin/sh instead of failing to start a session.
func machineShell() (string, error) {
	candidates := []string{os.Getenv("SHELL"), "/bin/bash", "/bin/sh", "/bin/zsh"}
	for _, candidate := range candidates {
		base := strings.ToLower(strings.TrimSpace(candidate))
		if base == "" || strings.HasSuffix(base, "nologin") || strings.HasSuffix(base, "/false") {
			continue
		}
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return candidate, nil
		}
	}
	return "", errNoShell
}

func shellArgs(command string) []string {
	if strings.TrimSpace(command) == "" {
		return []string{"-l"}
	}
	return []string{"-lc", command}
}

// startProcess starts the shell, allocating a PTY when the client asked for one. A PTY is what
// makes interactive programs and window changes work; without it commands still get pipes.
func startProcess(command *exec.Cmd, tty bool, cols, rows int, env []string) (*shellProcess, error) {
	command.Env = env
	if tty {
		if cols <= 0 {
			cols = 80
		}
		if rows <= 0 {
			rows = 24
		}
		window := &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}
		master, err := pty.StartWithSize(command, window)
		if err != nil {
			return nil, err
		}
		return &shellProcess{
			command: command, stdin: master, stdout: master, master: master, supportsResize: true,
		}, nil
	}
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
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := command.Start(); err != nil {
		return nil, err
	}
	return &shellProcess{command: command, stdin: stdin, stdout: stdout, stderr: stderr}, nil
}

func (p *shellProcess) resize(cols, rows int) {
	if p.master == nil {
		return
	}
	_ = pty.Setsize(p.master, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// terminate stops the whole process group: the shell and anything it started.
func (p *shellProcess) terminate() {
	if p == nil || p.command == nil || p.command.Process == nil {
		return
	}
	pid := p.command.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	go func() {
		time.Sleep(2 * time.Second)
		_ = syscall.Kill(-pid, syscall.SIGKILL)
	}()
}

func (p *shellProcess) close() {
	if p.master != nil {
		_ = p.master.Close()
		return
	}
	_ = p.stdin.Close()
}

// exitCode maps the wait error to a process exit status; a signal is reported as 128+signal.
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return 128 + int(status.Signal())
		}
		if code := exitErr.ExitCode(); code >= 0 {
			return code
		}
	}
	// Starting failed or the status is unknown; keep a non-zero result without inventing details.
	return 1
}
