package vdesktop

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// DockerBackend runs the isolated Linux virtual desktop inside a single persistent Docker container.
type DockerBackend struct {
	DataDir       string
	InstanceKey   string
	StateRootDir  string
	Labels        map[string]string
	GOOS          string
	GOARCH        string
	LookPath      func(string) (string, error)
	InstallerURL  string
	HTTPClient    *http.Client
	ReadyTimeout  time.Duration
	SwitchTimeout time.Duration
	PollInterval  time.Duration
	hostImpl      dockerHost
}

func (b *DockerBackend) Name() string { return v1.VirtualDesktopBackendDocker }

func (b *DockerBackend) goos() string {
	if b.GOOS != "" {
		return b.GOOS
	}
	return runtime.GOOS
}

func (b *DockerBackend) goarch() string {
	if b.GOARCH != "" {
		return b.GOARCH
	}
	return runtime.GOARCH
}

func (b *DockerBackend) host() dockerHost {
	if b.hostImpl != nil {
		return b.hostImpl
	}
	return &osDockerHost{lookPathFn: b.LookPath}
}

func (b *DockerBackend) readyTimeout() time.Duration {
	if b.ReadyTimeout > 0 {
		return b.ReadyTimeout
	}
	return defaultDockerReadyTimeout
}

func (b *DockerBackend) switchTimeout() time.Duration {
	if b.SwitchTimeout > 0 {
		return b.SwitchTimeout
	}
	return defaultDockerSwitchTimeout
}

func (b *DockerBackend) pollInterval() time.Duration {
	if b.PollInterval > 0 {
		return b.PollInterval
	}
	return defaultDockerPollInterval
}

func joinOSPath(base string, elems ...string) string {
	if strings.Contains(base, `\`) {
		parts := append([]string{strings.TrimRight(base, `\`)}, elems...)
		return strings.Join(parts, `\`)
	}
	return filepath.Join(append([]string{base}, elems...)...)
}

func (b *DockerBackend) windowsDockerDirs(info windowsHostInfo) []string {
	h := b.host()
	var dirs []string
	if d := strings.TrimSpace(info.DockerAppPath); d != "" {
		dirs = append(dirs, d)
	}
	if pf := strings.TrimSpace(h.ProgramFilesDir()); pf != "" {
		dirs = append(dirs, joinOSPath(pf, "Docker", "Docker"))
	}
	if la := strings.TrimSpace(h.LocalAppDataDir()); la != "" {
		dirs = append(dirs,
			joinOSPath(la, "Programs", "Docker", "Docker"),
			joinOSPath(la, "Docker", "Docker"),
		)
	}
	return dirs
}

func (b *DockerBackend) resolveDockerBinary(info windowsHostInfo) (string, bool) {
	h := b.host()
	if p, err := h.LookPath("docker"); err == nil && p != "" {
		return p, true
	}
	if b.goos() == "windows" {
		if p, err := h.LookPath("docker.exe"); err == nil && p != "" {
			return p, true
		}
		for _, dir := range b.windowsDockerDirs(info) {
			cand := joinOSPath(dir, "resources", "bin", "docker.exe")
			if h.FileExists(cand) {
				return cand, true
			}
		}
	}
	return "", false
}

func (b *DockerBackend) resolveWindowsDockerDesktopExe(info windowsHostInfo) string {
	h := b.host()
	for _, dir := range b.windowsDockerDirs(info) {
		cand := joinOSPath(dir, "Docker Desktop.exe")
		if h.FileExists(cand) {
			return cand
		}
	}
	return ""
}

func (b *DockerBackend) resolveWindowsDockerCliExe(info windowsHostInfo) string {
	h := b.host()
	for _, dir := range b.windowsDockerDirs(info) {
		cand := joinOSPath(dir, "DockerCli.exe")
		if h.FileExists(cand) {
			return cand
		}
	}
	return ""
}

func (b *DockerBackend) hasMacDockerApp() bool {
	if b.goos() != "darwin" {
		return false
	}
	return b.host().FileExists("/Applications/Docker.app/Contents/MacOS/Docker")
}

func (b *DockerBackend) canStartDocker(info windowsHostInfo) bool {
	switch b.goos() {
	case "windows":
		return b.resolveWindowsDockerDesktopExe(info) != ""
	case "darwin":
		return b.hasMacDockerApp()
	default:
		return false
	}
}

func (b *DockerBackend) runDockerInfo(ctx context.Context, bin, contextName string) ([]byte, int, error) {
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	args := []string{"info", "--format", "{{json .}}"}
	if contextName != "" {
		args = append([]string{"--context", contextName}, args...)
	}
	return b.host().Run(probeCtx, bin, args...)
}

func (b *DockerBackend) findWorkingDockerContext(ctx context.Context, bin string) string {
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	raw, code, err := b.host().Run(probeCtx, bin, "context", "show")
	if err != nil || code != 0 {
		return ""
	}
	current := strings.TrimSpace(string(raw))
	for _, cand := range []string{"desktop-linux", "default"} {
		if cand == current {
			continue
		}
		if _, cCode, cErr := b.runDockerInfo(ctx, bin, cand); cErr == nil && cCode == 0 {
			return cand
		}
	}
	return ""
}

func (b *DockerBackend) lookPathDocker() (string, error) {
	var info windowsHostInfo
	if b.goos() == "windows" {
		info = b.host().InspectWindows(context.Background())
	}
	if bin, ok := b.resolveDockerBinary(info); ok {
		return bin, nil
	}
	return "", fmt.Errorf("docker CLI not found")
}

func (b *DockerBackend) slug() string {
	if trimmed := strings.TrimSpace(b.InstanceKey); trimmed != "" {
		return trimmed
	}
	return instanceSlug(b.DataDir)
}

func (b *DockerBackend) rootDir() string {
	if trimmed := strings.TrimSpace(b.StateRootDir); trimmed != "" {
		return trimmed
	}
	return RootDir(b.DataDir)
}

func (b *DockerBackend) containerName() string {
	return "podgents-vdesktop-" + b.slug()
}

func (b *DockerBackend) volumeName() string {
	return "podgents-vdesktop-data-" + b.slug()
}

func (b *DockerBackend) Probe(ctx context.Context) ProbeResult {
	h := b.host()
	isWin := b.goos() == "windows"
	var info windowsHostInfo
	if isWin {
		info = h.InspectWindows(ctx)
	}

	marker, hasMarker := readPendingDockerSetup(b.DataDir)
	if hasMarker && !markerStillActive(marker, info) {
		clearPendingDockerSetup(b.DataDir)
		hasMarker = false
	}

	bin, hasBin := b.resolveDockerBinary(info)
	if hasBin {
		raw, code, err := b.runDockerInfo(ctx, bin, "")
		if err == nil && code == 0 {
			if snap, ok := parseDockerInfoJSON(raw); ok {
				if strings.EqualFold(snap.OSType, "windows") {
					return ProbeResult{
						Backend:       b.Name(),
						Supported:     true,
						Available:     false,
						CanSetup:      isWin && b.resolveWindowsDockerCliExe(info) != "",
						MissingReason: v1.VirtualDesktopReasonDockerWindowsContainers,
						Detail:        "Docker is configured for Windows containers instead of Linux containers",
					}
				}
				if snap.ServerVersion != "" && compareSemver(snap.ServerVersion, MinDockerServerVersion) < 0 {
					return ProbeResult{
						Backend:       b.Name(),
						Supported:     true,
						Available:     false,
						CanSetup:      isWin,
						MissingReason: v1.VirtualDesktopReasonDockerOutdated,
						Detail:        fmt.Sprintf("Docker Engine %s is older than %s", snap.ServerVersion, MinDockerServerVersion),
					}
				}
			}
			clearPendingDockerSetup(b.DataDir)
			return ProbeResult{Backend: b.Name(), Supported: true, Available: true}
		}

		outText := strings.TrimSpace(string(raw))
		if isDockerPermissionError(outText) {
			if hasMarker && marker.Reason == v1.VirtualDesktopReasonDockerReloginRequired {
				return ProbeResult{
					Backend:       b.Name(),
					Supported:     true,
					Available:     false,
					CanSetup:      false,
					MissingReason: v1.VirtualDesktopReasonDockerReloginRequired,
					Detail:        "sign out and sign back in to apply docker-users group membership",
				}
			}
			return ProbeResult{
				Backend:       b.Name(),
				Supported:     true,
				Available:     false,
				CanSetup:      isWin,
				MissingReason: v1.VirtualDesktopReasonDockerPermissionDenied,
				Detail:        "current user lacks permission to access Docker daemon",
			}
		}
		if hasMarker && marker.Reason == v1.VirtualDesktopReasonDockerRestartRequired {
			return ProbeResult{
				Backend:       b.Name(),
				Supported:     true,
				Available:     false,
				CanSetup:      false,
				MissingReason: v1.VirtualDesktopReasonDockerRestartRequired,
				Detail:        "restart Windows to finish Docker setup",
			}
		}
		if corrupt := findCorruptDockerDaemonJSON(dockerDaemonConfigCandidates(b.goos(), h)); corrupt != "" {
			return ProbeResult{
				Backend:       b.Name(),
				Supported:     true,
				Available:     false,
				CanSetup:      true,
				MissingReason: v1.VirtualDesktopReasonDockerConfigCorrupt,
				Detail:        "Docker daemon.json contains invalid JSON or a UTF-8 BOM",
			}
		}
		if b.findWorkingDockerContext(ctx, bin) != "" {
			return ProbeResult{
				Backend:       b.Name(),
				Supported:     true,
				Available:     false,
				CanSetup:      true,
				MissingReason: v1.VirtualDesktopReasonDockerContextInvalid,
				Detail:        "active Docker context is unreachable while local engine context is healthy",
			}
		}
		if isWin && isDockerWSLError(outText) {
			return ProbeResult{
				Backend:       b.Name(),
				Supported:     true,
				Available:     false,
				CanSetup:      true,
				MissingReason: v1.VirtualDesktopReasonDockerWSLRequired,
				Detail:        "WSL 2 requires installation or kernel update",
			}
		}
		if isWin && info.virtualizationDisabled() {
			return ProbeResult{
				Backend:       b.Name(),
				Supported:     true,
				Available:     false,
				CanSetup:      false,
				MissingReason: v1.VirtualDesktopReasonDockerVirtDisabled,
				Detail:        "hardware virtualization (VT-x / AMD-V) is disabled in BIOS/UEFI",
			}
		}
		return ProbeResult{
			Backend:       b.Name(),
			Supported:     true,
			Available:     false,
			CanSetup:      b.canStartDocker(info),
			MissingReason: v1.VirtualDesktopReasonDockerNotRunning,
			Detail:        "docker daemon is not running",
		}
	}

	if isWin {
		if hasMarker && marker.Reason == v1.VirtualDesktopReasonDockerRestartRequired {
			return ProbeResult{
				Backend:       b.Name(),
				Supported:     true,
				Available:     false,
				CanSetup:      false,
				MissingReason: v1.VirtualDesktopReasonDockerRestartRequired,
				Detail:        "restart Windows to continue Docker setup",
			}
		}
		if b.resolveWindowsDockerDesktopExe(info) != "" {
			return ProbeResult{
				Backend:       b.Name(),
				Supported:     true,
				Available:     false,
				CanSetup:      true,
				MissingReason: v1.VirtualDesktopReasonDockerNotRunning,
				Detail:        "Docker Desktop is installed but not running",
			}
		}
		if b.goarch() == "386" || (info.Probed && ((info.Build > 0 && info.Build < minWindowsBuildForDocker) || info.isServerEdition())) {
			return ProbeResult{
				Backend:       b.Name(),
				Supported:     true,
				Available:     false,
				CanSetup:      false,
				MissingReason: v1.VirtualDesktopReasonDockerOSUnsupported,
				Detail:        "Docker Desktop requires 64-bit Windows 10 (build 19041+) or Windows 11",
			}
		}
		if info.virtualizationDisabled() {
			return ProbeResult{
				Backend:       b.Name(),
				Supported:     true,
				Available:     false,
				CanSetup:      false,
				MissingReason: v1.VirtualDesktopReasonDockerVirtDisabled,
				Detail:        "hardware virtualization (VT-x / AMD-V) is disabled in BIOS/UEFI",
			}
		}
		if free, ok := h.FreeDiskBytes(b.DataDir); ok && free < minDockerFreeDiskBytes {
			return ProbeResult{
				Backend:       b.Name(),
				Supported:     true,
				Available:     false,
				CanSetup:      false,
				MissingReason: v1.VirtualDesktopReasonDockerLowDisk,
				Detail:        "at least 2 GB free disk space required",
			}
		}
		return ProbeResult{
			Backend:       b.Name(),
			Supported:     true,
			Available:     false,
			CanSetup:      true,
			MissingReason: v1.VirtualDesktopReasonDockerRequired,
			Detail:        "Docker Desktop is not installed",
		}
	}

	if b.hasMacDockerApp() {
		return ProbeResult{
			Backend:       b.Name(),
			Supported:     true,
			Available:     false,
			CanSetup:      true,
			MissingReason: v1.VirtualDesktopReasonDockerNotRunning,
			Detail:        "Docker Desktop is installed but not running",
		}
	}

	return ProbeResult{
		Backend:       b.Name(),
		Supported:     true,
		Available:     false,
		CanSetup:      false,
		MissingReason: v1.VirtualDesktopReasonDockerRequired,
		Detail:        "docker CLI not found on PATH",
	}
}

func (b *DockerBackend) EnsurePrepared(ctx context.Context, spec Spec, onProgress func(Progress)) error {
	bin, err := b.lookPathDocker()
	if err != nil {
		return fmt.Errorf("docker_required: %w", err)
	}
	if !spec.ForcePull {
		inspectCmd := exec.CommandContext(ctx, bin, "image", "inspect", spec.Image)
		configureHiddenWindow(inspectCmd)
		if inspectCmd.Run() == nil {
			if onProgress != nil {
				onProgress(Progress{Phase: "ready", Percent: 100})
			}
			return nil
		}
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "image", Percent: 10, Detail: spec.Image})
	}
	cmd := exec.CommandContext(ctx, bin, "pull", spec.Image)
	configureHiddenWindow(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("docker pull start: %w", err)
	}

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
		detail := strings.Join(strings.Fields(stderrBuf.String()), " ")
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
	bin, err := b.lookPathDocker()
	if err != nil {
		return Instance{}, fmt.Errorf("docker_required: %w", err)
	}
	name := b.containerName()
	vol := b.volumeName()

	// Recreate container wrapper on start so resolution, CPU/memory, port, token, and workspace mount
	// always reflect the latest settings while preserving the persistent user home volume.
	rmCmd := exec.CommandContext(ctx, bin, "rm", "-f", name)
	configureHiddenWindow(rmCmd)
	_ = rmCmd.Run()

	port, err := allocateLoopbackPort()
	if err != nil {
		return Instance{}, err
	}
	token, err := GenerateStreamToken()
	if err != nil {
		return Instance{}, err
	}

	runDir := filepath.Join(b.rootDir(), "run")
	if err := os.MkdirAll(runDir, 0o700); err != nil {
		return Instance{}, err
	}
	envFile := filepath.Join(runDir, "docker.env")
	envContent := fmt.Sprintf("VDESKTOP_RESOLUTION=%s\nVDESKTOP_STREAM_TOKEN=%s\n", spec.Resolution, token)
	if err := os.WriteFile(envFile, []byte(envContent), 0o600); err != nil {
		return Instance{}, err
	}
	defer os.Remove(envFile)

	shmMiB := spec.ShmSizeMiB
	if shmMiB <= 0 {
		shmMiB = v1.DefaultVirtualDesktopShmSizeMiB
	}
	args := []string{
		"run", "-d",
		"--name", name,
		"--init",
		"--shm-size", fmt.Sprintf("%dm", shmMiB),
		"--cpus", fmt.Sprintf("%d", spec.CPUs),
		"--memory", fmt.Sprintf("%dm", spec.MemoryMiB),
		"--security-opt", "no-new-privileges:true",
		"--env-file", envFile,
		"-p", fmt.Sprintf("127.0.0.1:%d:%d", port, DefaultGuestStreamPort),
		"-v", vol + ":/home/podgents",
	}
	if spec.PidsLimit > 0 {
		args = append(args, "--pids-limit", fmt.Sprintf("%d", spec.PidsLimit))
	}
	if len(b.Labels) > 0 {
		keys := make([]string, 0, len(b.Labels))
		for k := range b.Labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			args = append(args, "--label", k+"="+b.Labels[k])
		}
	}
	if spec.MountWorkspace && strings.TrimSpace(workspaceMount) != "" {
		args = append(args, "-v", filepath.Clean(workspaceMount)+":/workspace")
	}
	args = append(args, spec.Image)

	runCmd := exec.CommandContext(ctx, bin, args...)
	configureHiddenWindow(runCmd)
	out, err := runCmd.CombinedOutput()
	if err != nil {
		return Instance{}, fmt.Errorf("docker run failed: %s", strings.TrimSpace(string(out)))
	}
	containerID := strings.TrimSpace(string(out))

	if err := waitForStreamHealth(ctx, port, 25*time.Second); err != nil {
		cleanupCmd := exec.CommandContext(context.Background(), bin, "rm", "-f", name)
		configureHiddenWindow(cleanupCmd)
		_ = cleanupCmd.Run()
		return Instance{}, err
	}
	imageDigest := b.inspectImageDigest(ctx, bin, spec.Image)
	return Instance{
		Backend:        b.Name(),
		StreamPort:     port,
		StreamToken:    token,
		Display:        DefaultGuestDisplay,
		InstanceID:     containerID,
		ImageDigest:    imageDigest,
		WorkspaceMount: workspaceMount,
	}, nil
}

// inspectImageDigest reads the resolved local image ID for diagnostics and change tracking.
func (b *DockerBackend) inspectImageDigest(ctx context.Context, bin, image string) string {
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, bin, "image", "inspect", "--format", "{{.Id}}", image)
	configureHiddenWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (b *DockerBackend) Stop(ctx context.Context, _ State) error {
	bin, err := b.lookPathDocker()
	if err != nil {
		return nil
	}
	stopCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stopCmd := exec.CommandContext(stopCtx, bin, "stop", "-t", "3", b.containerName())
	configureHiddenWindow(stopCmd)
	_ = stopCmd.Run()
	rmCmd := exec.CommandContext(stopCtx, bin, "rm", "-f", b.containerName())
	configureHiddenWindow(rmCmd)
	_ = rmCmd.Run()
	return nil
}

func (b *DockerBackend) Reset(ctx context.Context, st State) error {
	_ = b.Stop(ctx, st)
	bin, err := b.lookPathDocker()
	if err != nil {
		return nil
	}
	volCmd := exec.CommandContext(ctx, bin, "volume", "rm", "-f", b.volumeName())
	configureHiddenWindow(volCmd)
	_ = volCmd.Run()
	return nil
}

func (b *DockerBackend) IsRunning(ctx context.Context, st State) bool {
	bin, err := b.lookPathDocker()
	if err != nil {
		return false
	}
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	inspectCmd := exec.CommandContext(probeCtx, bin, "inspect", "-f", "{{.State.Running}}", b.containerName())
	configureHiddenWindow(inspectCmd)
	out, err := inspectCmd.Output()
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
	bin, err := b.lookPathDocker()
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
	configureHiddenWindow(cmd)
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
	bin, err := b.lookPathDocker()
	if err != nil {
		return fmt.Errorf("docker_required: %w", err)
	}
	cpCmd := exec.CommandContext(ctx, bin, "cp", hostPath, b.containerName()+":"+guestPath)
	configureHiddenWindow(cpCmd)
	out, err := cpCmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker cp in: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

func (b *DockerBackend) CopyOut(ctx context.Context, _ State, guestPath, hostPath string) error {
	bin, err := b.lookPathDocker()
	if err != nil {
		return fmt.Errorf("docker_required: %w", err)
	}
	cpCmd := exec.CommandContext(ctx, bin, "cp", b.containerName()+":"+guestPath, hostPath)
	configureHiddenWindow(cpCmd)
	out, err := cpCmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker cp out: %s", strings.TrimSpace(string(out)))
	}
	return nil
}
