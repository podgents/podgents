package vdesktop

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// DockerBackend runs the isolated Linux virtual desktop inside a single persistent Docker container.
type DockerBackend struct {
	DataDir  string
	LookPath func(string) (string, error)
}

func (b *DockerBackend) Name() string { return v1.VirtualDesktopBackendDocker }

func (b *DockerBackend) lookPath(name string) (string, error) {
	if b.LookPath != nil {
		return b.LookPath(name)
	}
	return exec.LookPath(name)
}

func (b *DockerBackend) containerName() string {
	return "podgents-vdesktop-" + instanceSlug(b.DataDir)
}

func (b *DockerBackend) volumeName() string {
	return "podgents-vdesktop-data-" + instanceSlug(b.DataDir)
}

func (b *DockerBackend) Probe(ctx context.Context) ProbeResult {
	bin, err := b.lookPath("docker")
	if err != nil {
		return ProbeResult{
			Backend:       b.Name(),
			Supported:     true,
			Available:     false,
			MissingReason: "docker_required",
			Detail:        "docker CLI not found on PATH",
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := exec.CommandContext(probeCtx, bin, "info", "--format", "{{.ServerVersion}}").Run(); err != nil {
		return ProbeResult{
			Backend:       b.Name(),
			Supported:     true,
			Available:     false,
			MissingReason: "docker_required",
			Detail:        "docker daemon is not running",
		}
	}
	return ProbeResult{Backend: b.Name(), Supported: true, Available: true}
}

func (b *DockerBackend) EnsurePrepared(ctx context.Context, spec Spec, onProgress func(Progress)) error {
	bin, err := b.lookPath("docker")
	if err != nil {
		return fmt.Errorf("docker_required: %w", err)
	}
	if exec.CommandContext(ctx, bin, "image", "inspect", spec.Image).Run() == nil {
		if onProgress != nil {
			onProgress(Progress{Phase: "ready", Percent: 100})
		}
		return nil
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "image", Percent: 10, Detail: spec.Image})
	}
	cmd := exec.CommandContext(ctx, bin, "pull", spec.Image)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("docker pull start: %w", err)
	}

	var errLines []string
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			errLines = append(errLines, sc.Text())
		}
	}()

	seenLayers := map[string]bool{}
	doneLayers := map[string]bool{}
	sc := bufio.NewScanner(stdout)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		id, status, ok := strings.Cut(line, ":")
		if !ok || len(id) < 6 || len(id) > 16 || strings.Contains(id, " ") {
			continue
		}
		seenLayers[id] = true
		lower := strings.ToLower(status)
		if strings.Contains(lower, "pull complete") || strings.Contains(lower, "already exists") {
			doneLayers[id] = true
		}
		if onProgress != nil && len(seenLayers) > 0 {
			pct := 15 + (len(doneLayers)*80)/len(seenLayers)
			if pct > 95 {
				pct = 95
			}
			onProgress(Progress{Phase: "image", Percent: pct, Detail: spec.Image})
		}
	}
	if err := cmd.Wait(); err != nil {
		detail := strings.TrimSpace(strings.Join(errLines, " "))
		if detail != "" {
			return fmt.Errorf("docker pull %s: %s", spec.Image, detail)
		}
		return fmt.Errorf("docker pull %s: %w", spec.Image, err)
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "ready", Percent: 100})
	}
	return nil
}

func (b *DockerBackend) Start(ctx context.Context, spec Spec, workspaceMount string) (Instance, error) {
	bin, err := b.lookPath("docker")
	if err != nil {
		return Instance{}, fmt.Errorf("docker_required: %w", err)
	}
	name := b.containerName()
	vol := b.volumeName()

	// Recreate container wrapper on start so resolution, CPU/memory, port, token, and workspace mount
	// always reflect the latest settings while preserving the persistent user home volume.
	_ = exec.CommandContext(ctx, bin, "rm", "-f", name).Run()

	port, err := allocateLoopbackPort()
	if err != nil {
		return Instance{}, err
	}
	token, err := GenerateStreamToken()
	if err != nil {
		return Instance{}, err
	}

	runDir := filepath.Join(RootDir(b.DataDir), "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		return Instance{}, err
	}
	envFile := filepath.Join(runDir, "docker.env")
	envContent := fmt.Sprintf("VDESKTOP_RESOLUTION=%s\nVDESKTOP_STREAM_TOKEN=%s\n", spec.Resolution, token)
	if err := os.WriteFile(envFile, []byte(envContent), 0o600); err != nil {
		return Instance{}, err
	}
	defer os.Remove(envFile)

	args := []string{
		"run", "-d",
		"--name", name,
		"--init",
		"--shm-size", "512m",
		"--cpus", fmt.Sprintf("%d", spec.CPUs),
		"--memory", fmt.Sprintf("%dm", spec.MemoryMiB),
		"--security-opt", "no-new-privileges:true",
		"--env-file", envFile,
		"-p", fmt.Sprintf("127.0.0.1:%d:%d", port, DefaultGuestStreamPort),
		"-v", vol + ":/home/podgents",
	}
	if spec.MountWorkspace && strings.TrimSpace(workspaceMount) != "" {
		args = append(args, "-v", workspaceMount+":/workspace")
	}
	args = append(args, spec.Image)

	out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	if err != nil {
		return Instance{}, fmt.Errorf("docker run failed: %s", strings.TrimSpace(string(out)))
	}
	containerID := strings.TrimSpace(string(out))

	if err := waitForStreamHealth(ctx, port, 25*time.Second); err != nil {
		_ = exec.CommandContext(context.Background(), bin, "rm", "-f", name).Run()
		return Instance{}, err
	}
	return Instance{
		Backend:        b.Name(),
		StreamPort:     port,
		StreamToken:    token,
		Display:        DefaultGuestDisplay,
		InstanceID:     containerID,
		WorkspaceMount: workspaceMount,
	}, nil
}

func (b *DockerBackend) Stop(ctx context.Context, _ State) error {
	bin, err := b.lookPath("docker")
	if err != nil {
		return nil
	}
	stopCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_ = exec.CommandContext(stopCtx, bin, "stop", "-t", "3", b.containerName()).Run()
	_ = exec.CommandContext(stopCtx, bin, "rm", "-f", b.containerName()).Run()
	return nil
}

func (b *DockerBackend) Reset(ctx context.Context, st State) error {
	_ = b.Stop(ctx, st)
	bin, err := b.lookPath("docker")
	if err != nil {
		return nil
	}
	_ = exec.CommandContext(ctx, bin, "volume", "rm", "-f", b.volumeName()).Run()
	return nil
}

func (b *DockerBackend) IsRunning(ctx context.Context, st State) bool {
	bin, err := b.lookPath("docker")
	if err != nil {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(probeCtx, bin, "inspect", "-f", "{{.State.Running}}", b.containerName()).Output()
	if err != nil || strings.TrimSpace(string(out)) != "true" {
		return false
	}
	_, ok := ProbeStreamHealth(ctx, st.StreamPort)
	return ok
}

func (b *DockerBackend) Exec(ctx context.Context, st State, argv []string, opts ExecOptions) (ExecResult, error) {
	if len(argv) == 0 {
		return ExecResult{ExitCode: 2}, errors.New("command required")
	}
	bin, err := b.lookPath("docker")
	if err != nil {
		return ExecResult{ExitCode: 1}, fmt.Errorf("docker_required: %w", err)
	}
	args := []string{"exec"}
	if opts.Stdin != nil {
		args = append(args, "-i")
	}
	workDir := "/workspace"
	if st.WorkspaceMount == "" {
		workDir = "/home/podgents"
	}
	if strings.TrimSpace(opts.WorkDir) != "" && strings.HasPrefix(opts.WorkDir, "/") {
		workDir = opts.WorkDir
	}
	args = append(args,
		"-w", workDir,
		"-e", "DISPLAY="+DefaultGuestDisplay,
		"-e", "HOME=/home/podgents",
		"-e", "XDG_RUNTIME_DIR=/tmp/podgents-runtime",
		"-e", "AGENT_DESKTOP_HOME=/home/podgents/.agent-desktop",
		"-e", "AGENT_BROWSER_NAMESPACE=podgents-vdesktop",
		"-e", "GTK_MODULES=gail:atk-bridge",
		"-e", "QT_ACCESSIBILITY=1",
		"-e", "ACCESSIBILITY_ENABLED=1",
	)
	for _, entry := range opts.Env {
		args = append(args, "-e", entry)
	}
	// Wrap through the container's session env helper so DBUS_SESSION_BUS_ADDRESS matches the live desktop.
	args = append(args, b.containerName(), "/usr/local/bin/vdesktop-env")
	args = append(args, argv...)

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdin = opts.Stdin
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	err = cmd.Run()
	if err == nil {
		return ExecResult{ExitCode: 0}, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return ExecResult{ExitCode: exitErr.ExitCode()}, nil
	}
	return ExecResult{ExitCode: 1}, err
}

func (b *DockerBackend) CopyIn(ctx context.Context, _ State, hostPath, guestPath string) error {
	bin, err := b.lookPath("docker")
	if err != nil {
		return fmt.Errorf("docker_required: %w", err)
	}
	out, err := exec.CommandContext(ctx, bin, "cp", hostPath, b.containerName()+":"+guestPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker cp in: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (b *DockerBackend) CopyOut(ctx context.Context, _ State, guestPath, hostPath string) error {
	bin, err := b.lookPath("docker")
	if err != nil {
		return fmt.Errorf("docker_required: %w", err)
	}
	out, err := exec.CommandContext(ctx, bin, "cp", b.containerName()+":"+guestPath, hostPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker cp out: %s", strings.TrimSpace(string(out)))
	}
	return nil
}
