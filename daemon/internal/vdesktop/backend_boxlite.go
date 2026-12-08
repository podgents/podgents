package vdesktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// BoxLiteBackend runs the isolated Linux virtual desktop in an Apache-2.0 BoxLite microVM
// (Hypervisor.framework on Apple Silicon macOS, KVM on Linux) without requiring Docker.
type BoxLiteBackend struct {
	DataDir  string
	GOOS     string
	GOARCH   string
	LookPath func(string) (string, error)
}

func (b *BoxLiteBackend) Name() string { return v1.VirtualDesktopBackendBoxLite }

func (b *BoxLiteBackend) goos() string {
	if b.GOOS != "" {
		return b.GOOS
	}
	return runtime.GOOS
}

func (b *BoxLiteBackend) goarch() string {
	if b.GOARCH != "" {
		return b.GOARCH
	}
	return runtime.GOARCH
}

func (b *BoxLiteBackend) lookPath(name string) (string, error) {
	if b.LookPath != nil {
		return b.LookPath(name)
	}
	return exec.LookPath(name)
}

func (b *BoxLiteBackend) boxName() string {
	return "podgents-vdesktop-" + instanceSlug(b.DataDir)
}

func (b *BoxLiteBackend) homeVolumeDir() string {
	return filepath.Join(RootDir(b.DataDir), "box-home")
}

func (b *BoxLiteBackend) secretsDir() string {
	return filepath.Join(RootDir(b.DataDir), "box-run")
}

func (b *BoxLiteBackend) resolveBinary() (string, bool) {
	if existing, err := b.lookPath("boxlite"); err == nil && existing != "" {
		return existing, true
	}
	managed := ManagedBoxLitePath(b.DataDir)
	if info, err := os.Stat(managed); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
		return managed, true
	}
	return "", false
}

func (b *BoxLiteBackend) Probe(_ context.Context) ProbeResult {
	if !BoxLiteSupported(b.goos(), b.goarch()) {
		return ProbeResult{Backend: b.Name(), Supported: false}
	}
	if b.goos() == "linux" {
		if _, err := os.Stat("/dev/kvm"); err != nil {
			return ProbeResult{
				Backend:       b.Name(),
				Supported:     true,
				Available:     false,
				MissingReason: "kvm_required",
				Detail:        "/dev/kvm is not accessible",
			}
		}
	}
	if _, ok := b.resolveBinary(); ok {
		return ProbeResult{Backend: b.Name(), Supported: true, Available: true}
	}
	return ProbeResult{
		Backend:       b.Name(),
		Supported:     true,
		Available:     false,
		NeedsDownload: true,
	}
}

func (b *BoxLiteBackend) EnsurePrepared(ctx context.Context, spec Spec, onProgress func(Progress)) error {
	bin, err := EnsureBoxLite(ctx, BoxLiteProvisionConfig{
		DataDir:  b.DataDir,
		Version:  spec.BoxLiteVersion,
		GOOS:     b.goos(),
		GOARCH:   b.goarch(),
		LookPath: b.lookPath,
	}, onProgress)
	if err != nil {
		return err
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "image", Percent: 45, Detail: spec.Image})
	}
	out, err := exec.CommandContext(ctx, bin, "pull", spec.Image).CombinedOutput()
	if err != nil {
		return fmt.Errorf("boxlite pull %s: %s", spec.Image, strings.TrimSpace(string(out)))
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "ready", Percent: 100})
	}
	return nil
}

func (b *BoxLiteBackend) Start(ctx context.Context, spec Spec, workspaceMount string) (Instance, error) {
	bin, ok := b.resolveBinary()
	if !ok {
		return Instance{}, errors.New("boxlite runtime is not prepared")
	}
	name := b.boxName()
	_ = exec.CommandContext(ctx, bin, "stop", name).Run()
	_ = exec.CommandContext(ctx, bin, "rm", "-f", name).Run()

	port, err := allocateLoopbackPort()
	if err != nil {
		return Instance{}, err
	}
	token, err := GenerateStreamToken()
	if err != nil {
		return Instance{}, err
	}

	homeDir := b.homeVolumeDir()
	secDir := b.secretsDir()
	for _, dir := range []string{homeDir, secDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return Instance{}, err
		}
	}
	// Pass the stream token through a 0600 mounted file rather than command-line flags.
	// Remove any prior path first so a symlink inside the mounted directory cannot redirect writes.
	tokenPath := filepath.Join(secDir, "stream.token")
	_ = os.Remove(tokenPath)
	if err := os.WriteFile(tokenPath, []byte(token), 0o600); err != nil {
		return Instance{}, err
	}

	// BoxLite -p accepts hostPort:boxPort without a bind-IP prefix, and auto-idmaps
	// writable bind mounts so the non-root guest user can read the 0600 stream token.
	args := []string{
		"run", "-d",
		"--name", name,
		"--cpus", fmt.Sprintf("%d", spec.CPUs),
		"--memory", fmt.Sprintf("%d", spec.MemoryMiB),
		"-e", "VDESKTOP_RESOLUTION=" + spec.Resolution,
		"-e", "VDESKTOP_STREAM_TOKEN_FILE=/run/podgents/stream.token",
		"-p", fmt.Sprintf("%d:%d", port, DefaultGuestStreamPort),
		"-v", homeDir + ":/home/podgents",
		"-v", secDir + ":/run/podgents",
	}
	if spec.MountWorkspace && strings.TrimSpace(workspaceMount) != "" {
		args = append(args, "-v", filepath.Clean(workspaceMount)+":/workspace")
	}
	args = append(args, spec.Image)

	out, err := exec.CommandContext(ctx, bin, args...).CombinedOutput()
	if err != nil {
		_ = os.Remove(tokenPath)
		return Instance{}, fmt.Errorf("boxlite run failed: %s", strings.TrimSpace(string(out)))
	}
	cleanupBox := func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = exec.CommandContext(cleanupCtx, bin, "stop", name).Run()
		_ = exec.CommandContext(cleanupCtx, bin, "rm", "-f", name).Run()
		_ = os.Remove(tokenPath)
	}
	// Detached boxlite runs can cancel the async container start RPC on CLI exit,
	// leaving the OCI container in Created state; a no-op exec ensures it transitions to Running.
	if bootOut, err := exec.CommandContext(ctx, bin, "exec", name, "--", "true").CombinedOutput(); err != nil {
		cleanupBox()
		return Instance{}, fmt.Errorf("boxlite start container failed: %s", strings.TrimSpace(string(bootOut)))
	}
	if err := waitForStreamHealth(ctx, port, 35*time.Second); err != nil {
		cleanupBox()
		return Instance{}, err
	}
	return Instance{
		Backend:        b.Name(),
		StreamPort:     port,
		StreamToken:    token,
		Display:        DefaultGuestDisplay,
		InstanceID:     name,
		HomeDir:        homeDir,
		WorkspaceMount: workspaceMount,
	}, nil
}

func (b *BoxLiteBackend) Stop(ctx context.Context, _ State) error {
	bin, ok := b.resolveBinary()
	if !ok {
		return nil
	}
	stopCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	_ = exec.CommandContext(stopCtx, bin, "stop", b.boxName()).Run()
	_ = exec.CommandContext(stopCtx, bin, "rm", "-f", b.boxName()).Run()
	_ = os.Remove(filepath.Join(b.secretsDir(), "stream.token"))
	return nil
}

func (b *BoxLiteBackend) Reset(ctx context.Context, st State) error {
	_ = b.Stop(ctx, st)
	_ = os.RemoveAll(b.homeVolumeDir())
	_ = os.RemoveAll(b.secretsDir())
	return nil
}

func (b *BoxLiteBackend) IsRunning(ctx context.Context, st State) bool {
	if _, ok := b.resolveBinary(); !ok {
		return false
	}
	_, ok := ProbeStreamHealth(ctx, st.StreamPort)
	return ok
}

func (b *BoxLiteBackend) Exec(ctx context.Context, st State, argv []string, opts ExecOptions) (ExecResult, error) {
	if len(argv) == 0 {
		return ExecResult{ExitCode: 2}, errors.New("command required")
	}
	bin, ok := b.resolveBinary()
	if !ok {
		return ExecResult{ExitCode: 1}, errors.New("boxlite runtime is not prepared")
	}
	workDir := "/workspace"
	if st.WorkspaceMount == "" {
		workDir = "/home/podgents"
	}
	if strings.TrimSpace(opts.WorkDir) != "" && strings.HasPrefix(opts.WorkDir, "/") {
		workDir = opts.WorkDir
	}
	args := []string{"exec", "-w", workDir}
	if opts.Stdin != nil {
		args = append(args, "-i")
	}
	for _, entry := range opts.Env {
		args = append(args, "-e", entry)
	}
	args = append(args, b.boxName(), "--", "/usr/local/bin/vdesktop-env")
	args = append(args, argv...)

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdin = opts.Stdin
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	err := cmd.Run()
	if err == nil {
		return ExecResult{ExitCode: 0}, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return ExecResult{ExitCode: exitErr.ExitCode()}, nil
	}
	return ExecResult{ExitCode: 1}, err
}

func (b *BoxLiteBackend) CopyIn(ctx context.Context, _ State, hostPath, guestPath string) error {
	bin, ok := b.resolveBinary()
	if !ok {
		return errors.New("boxlite runtime is not prepared")
	}
	out, err := exec.CommandContext(ctx, bin, "cp", hostPath, b.boxName()+":"+guestPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("boxlite cp in: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (b *BoxLiteBackend) CopyOut(ctx context.Context, _ State, guestPath, hostPath string) error {
	bin, ok := b.resolveBinary()
	if !ok {
		return errors.New("boxlite runtime is not prepared")
	}
	out, err := exec.CommandContext(ctx, bin, "cp", b.boxName()+":"+guestPath, hostPath).CombinedOutput()
	if err != nil {
		return fmt.Errorf("boxlite cp out: %s", strings.TrimSpace(string(out)))
	}
	return nil
}
