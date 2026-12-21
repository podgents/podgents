package officialruntime

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// supervise starts the child Daemon and restarts it with exponential backoff after exits.
func (h *Host) supervise(ctx context.Context) {
	backoff := h.opts.RestartDelay
	for {
		if ctx.Err() != nil {
			return
		}
		startedAt, err := h.runProcess(ctx)
		if ctx.Err() != nil {
			return
		}
		h.setRunning(false)
		if err != nil {
			h.setError(err.Error())
			h.opts.Logger.Error("official_runtime_exited", "error", err.Error())
		} else {
			h.setError("official runtime exited")
			h.opts.Logger.Warn("official_runtime_exited_cleanly")
		}
		if time.Since(startedAt) > 2*time.Minute {
			backoff = h.opts.RestartDelay
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if backoff < time.Minute {
			backoff *= 2
		}
	}
}

func (h *Host) runProcess(ctx context.Context) (time.Time, error) {
	binary, args, err := h.command()
	if err != nil {
		return time.Time{}, err
	}
	cmd := exec.Command(binary, args...)
	cmd.Dir = h.opts.DataDir
	cmd.Env = h.childEnv()
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return time.Time{}, fmt.Errorf("start %s: %w", binary, err)
	}
	startedAt := time.Now()
	h.setRunning(true)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case <-ctx.Done():
		_ = cmd.Process.Signal(os.Interrupt)
		timer := time.NewTimer(15 * time.Second)
		select {
		case <-done:
			timer.Stop()
		case <-timer.C:
			_ = cmd.Process.Kill()
			<-done
		}
		return startedAt, nil
	case err := <-done:
		return startedAt, err
	}
}

// command resolves the Daemon executable and its arguments.
func (h *Host) command() (string, []string, error) {
	binary := strings.TrimSpace(h.opts.Binary)
	if binary == "" {
		binary = h.resolveBinary()
	}
	if binary == "" {
		return "", nil, errors.New("daemon binary not found")
	}
	args := []string{"daemon", "run", "--data-dir", h.opts.DataDir}
	if strings.Contains(filepath.Base(binary), "daemon") {
		args = []string{"run", "--data-dir", h.opts.DataDir}
	}
	return binary, args, nil
}

// resolveBinary searches alongside the running control plane binary and falls back to PATH.
func (h *Host) resolveBinary() string {
	if h.binPath != "" {
		return h.binPath
	}
	candidates := []string{"podgents-daemon", "podgents"}
	if self, err := os.Executable(); err == nil {
		dir := filepath.Dir(self)
		for _, name := range candidates {
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err == nil && !info.IsDir() {
				h.binPath = path
				return path
			}
		}
	}
	for _, name := range candidates {
		if path, err := exec.LookPath(name); err == nil {
			h.binPath = path
			return path
		}
	}
	return ""
}

// childEnv builds an allowlisted environment so control-plane secrets never reach agent tools.
func (h *Host) childEnv() []string {
	env := []string{
		"HOME=" + h.opts.DataDir,
		"TMPDIR=" + filepath.Join(h.opts.DataDir, "tmp"),
		"PODGENTS_DAEMON_DATA_DIR=" + h.opts.DataDir,
		"PODGENTS_DAEMON_CAPACITY=" + strconv.Itoa(h.opts.Capacity),
		"PODGENTS_DAEMON_OFFICIAL=1",
	}
	for _, name := range []string{"PATH", "LANG", "LC_ALL", "TZ", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"} {
		if value := os.Getenv(name); value != "" {
			env = append(env, name+"="+value)
		}
	}
	_ = os.MkdirAll(filepath.Join(h.opts.DataDir, "tmp"), 0o700)
	return env
}
