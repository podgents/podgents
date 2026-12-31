//go:build !windows

package terminal

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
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
	stdoutCloser   io.Closer
	stderrCloser   io.Closer
	master         *os.File
	supportsResize bool
	pgid           int

	mu               sync.Mutex
	exited           bool
	done             chan struct{}
	terminateOnce    sync.Once
	closeReadersOnce sync.Once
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
			pgid: command.Process.Pid,
			done: make(chan struct{}),
		}, nil
	}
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
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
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
	return &shellProcess{
		command: command, stdin: stdin, stdout: stdoutR, stderr: stderrR,
		stdoutCloser: stdoutR, stderrCloser: stderrR,
		pgid: command.Process.Pid,
		done: make(chan struct{}),
	}, nil
}

func (p *shellProcess) resize(cols, rows int) {
	if p.master == nil {
		return
	}
	_ = pty.Setsize(p.master, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// wait observes the primary shell exiting, terminates any lingering descendants in its process
// group and disables further signaling in the SAME critical section BEFORE calling Wait() to reap,
// guaranteeing PGID ownership and preventing any signal from reaching a reused PID after reap.
func (p *shellProcess) wait() error {
	if p == nil || p.command == nil {
		return nil
	}
	if p.pgid > 0 && waitExitBeforeReap(p.pgid) {
		p.mu.Lock()
		if !p.exited {
			_ = syscall.Kill(-p.pgid, syscall.SIGKILL)
			p.exited = true
			if p.done != nil {
				close(p.done)
			}
		}
		p.mu.Unlock()
	}
	err := p.command.Wait()
	p.markExited()
	return err
}

// markExited records that the shell process has been reaped so deferred signals never hit a reused PID.
func (p *shellProcess) markExited() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if !p.exited {
		p.exited = true
		if p.done != nil {
			close(p.done)
		}
	}
	p.mu.Unlock()
}

// closeReaders closes local pipe/PTY read descriptors without signaling any process group.
func (p *shellProcess) closeReaders() {
	if p == nil {
		return
	}
	p.closeReadersOnce.Do(func() {
		if p.master != nil {
			_ = p.master.Close()
		}
		if p.stdoutCloser != nil {
			_ = p.stdoutCloser.Close()
		}
		if p.stderrCloser != nil {
			_ = p.stderrCloser.Close()
		}
	})
}

// terminate stops the whole process group: the shell and anything it started.
func (p *shellProcess) terminate() {
	if p == nil || p.command == nil || p.command.Process == nil {
		return
	}
	p.terminateOnce.Do(func() {
		p.mu.Lock()
		if p.exited {
			p.mu.Unlock()
			return
		}
		pid := p.command.Process.Pid
		done := p.done
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		p.mu.Unlock()

		go func() {
			timer := time.NewTimer(2 * time.Second)
			defer timer.Stop()
			select {
			case <-done:
				return
			case <-timer.C:
			}
			p.mu.Lock()
			if !p.exited {
				_ = syscall.Kill(-pid, syscall.SIGKILL)
			}
			p.mu.Unlock()
		}()
	})
}

func (p *shellProcess) close() {
	if p == nil {
		return
	}
	p.closeReaders()
	if p.master == nil && p.stdin != nil {
		_ = p.stdin.Close()
	}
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
