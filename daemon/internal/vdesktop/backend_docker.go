package vdesktop

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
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
	Logger        *slog.Logger
	hostImpl      dockerHost
	waitHealthFn  func(ctx context.Context, port int, timeout time.Duration) error
	numCPUFn      func() int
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

func (b *DockerBackend) logger() *slog.Logger {
	if b.Logger != nil {
		return b.Logger
	}
	return slog.Default()
}

func (b *DockerBackend) numCPU() int {
	if b.numCPUFn != nil {
		return b.numCPUFn()
	}
	return runtime.NumCPU()
}

func (b *DockerBackend) waitHealth(ctx context.Context, port int, timeout time.Duration) error {
	if b.waitHealthFn != nil {
		return b.waitHealthFn(ctx, port, timeout)
	}
	return waitForStreamHealth(ctx, port, timeout)
}

func (b *DockerBackend) runDockerSplit(ctx context.Context, bin string, args ...string) ([]byte, []byte, int, error) {
	h := b.host()
	if sr, ok := h.(dockerSplitRunner); ok {
		return sr.RunSplit(ctx, bin, args...)
	}
	out, code, err := h.Run(ctx, bin, args...)
	return out, nil, code, err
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
		info.DockerAppPath = b.host().DockerAppPath()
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

// windowsInventory is shared only by heartbeats serialized by the pool's probe gate.
// Cache PowerShell/CIM diagnostics, not Docker's installation path or engine state.
type windowsInventory struct {
	info    windowsHostInfo
	expires time.Time
}

func (b *DockerBackend) Probe(ctx context.Context) ProbeResult {
	return b.probe(ctx, nil)
}

func (b *DockerBackend) probe(ctx context.Context, inventory *windowsInventory) ProbeResult {
	h := b.host()
	isWin := b.goos() == "windows"
	marker, hasMarker := readPendingDockerSetup(b.DataDir)
	var info windowsHostInfo
	// Full host diagnostics launch PowerShell and several CIM queries. Only a pending
	// setup or failed discovery needs them, not a healthy engine or a path lookup.
	inspect := sync.OnceValue(func() windowsHostInfo {
		if inventory == nil || hasMarker {
			return h.InspectWindows(ctx)
		}
		if h.Now().Before(inventory.expires) {
			return inventory.info
		}
		fresh := h.InspectWindows(ctx)
		if ctx.Err() == nil {
			inventory.info = fresh
			inventory.expires = h.Now().Add(2 * time.Minute)
		}
		return fresh
	})
	if isWin {
		if hasMarker {
			info = inspect()
		} else {
			info.DockerAppPath = h.DockerAppPath()
		}
	}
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
		if isWin && inspect().virtualizationDisabled() {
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
		info = inspect()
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

type dockerHostLimits struct {
	HostCPUs      int
	SwapLimit     *bool
	CgroupVersion string
}

// disableSwap reports whether container swap should be explicitly disabled via --memory-swap.
// It returns true unless the Docker engine explicitly reports that swap limit accounting is unavailable.
func (l dockerHostLimits) disableSwap() bool {
	return l.SwapLimit == nil || *l.SwapLimit
}

func (b *DockerBackend) inspectDockerHostLimits(ctx context.Context, bin string) dockerHostLimits {
	var limits dockerHostLimits
	if raw, code, err := b.runDockerInfo(ctx, bin, ""); err == nil && code == 0 {
		if snap, ok := parseDockerInfoJSON(raw); ok {
			limits.HostCPUs = snap.NCPU
			limits.SwapLimit = snap.SwapLimit
			limits.CgroupVersion = snap.CgroupVersion
		}
	}
	if limits.HostCPUs <= 0 && b.goos() == "linux" {
		limits.HostCPUs = b.numCPU()
	}
	return limits
}

// maxDockerContainerCPUs reserves host CPU headroom (25% of host cores, up to 1 full core)
// so a single container cannot saturate all host CPUs.
func maxDockerContainerCPUs(hostCPUs int) float64 {
	if hostCPUs <= 0 {
		return 0
	}
	reserve := float64(hostCPUs) * 0.25
	if reserve > 1.0 {
		reserve = 1.0
	}
	capCPUs := float64(hostCPUs) - reserve
	if capCPUs < 0.25 {
		capCPUs = 0.25
	}
	return capCPUs
}

// effectiveDockerCPUs resolves the container CPU quota clamped to host headroom when known.
func effectiveDockerCPUs(requestedCPUs int, hostCPUs int) float64 {
	if requestedCPUs <= 0 {
		requestedCPUs = v1.DefaultVirtualDesktopCPUs
	}
	req := float64(requestedCPUs)
	if capCPUs := maxDockerContainerCPUs(hostCPUs); capCPUs > 0 && req > capCPUs {
		return capCPUs
	}
	return req
}

// formatDockerCPUs formats a fractional or whole CPU limit for Docker's --cpus flag.
func formatDockerCPUs(cpus float64) string {
	rounded := math.Round(cpus*100) / 100
	return strconv.FormatFloat(rounded, 'f', -1, 64)
}

type dockerRunParams struct {
	Name           string
	Volume         string
	EnvFile        string
	Port           int
	Spec           Spec
	Labels         map[string]string
	WorkspaceMount string
	EffectiveCPUs  float64
	DisableSwap    bool
}

// buildDockerRunArgs constructs the `docker run` argument list for a virtual desktop container.
func buildDockerRunArgs(p dockerRunParams) []string {
	shmMiB := p.Spec.ShmSizeMiB
	if shmMiB <= 0 {
		shmMiB = v1.DefaultVirtualDesktopShmSizeMiB
	}
	memMiB := p.Spec.MemoryMiB
	if memMiB <= 0 {
		memMiB = v1.DefaultVirtualDesktopMemoryMiB
	}
	cpus := p.EffectiveCPUs
	if cpus <= 0 {
		cpus = effectiveDockerCPUs(p.Spec.CPUs, 0)
	}
	memLimit := fmt.Sprintf("%dm", memMiB)

	args := []string{
		"run", "-d",
		"--name", p.Name,
		"--init",
		"--shm-size", fmt.Sprintf("%dm", shmMiB),
		"--cpus", formatDockerCPUs(cpus),
		"--memory", memLimit,
	}
	if p.DisableSwap {
		// Setting --memory-swap equal to --memory sets the container swap ceiling to zero.
		args = append(args, "--memory-swap", memLimit)
	}
	args = append(args,
		"--security-opt", "no-new-privileges:true",
		"--env-file", p.EnvFile,
		"-p", fmt.Sprintf("127.0.0.1:%d:%d", p.Port, DefaultGuestStreamPort),
		"-v", p.Volume+":/home/podgents",
	)
	if p.Spec.PidsLimit > 0 {
		args = append(args, "--pids-limit", fmt.Sprintf("%d", p.Spec.PidsLimit))
	}
	if len(p.Labels) > 0 {
		keys := make([]string, 0, len(p.Labels))
		for k := range p.Labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			args = append(args, "--label", k+"="+p.Labels[k])
		}
	}
	if p.Spec.MountWorkspace && strings.TrimSpace(p.WorkspaceMount) != "" {
		args = append(args, "-v", filepath.Clean(p.WorkspaceMount)+":/workspace")
	}
	args = append(args, p.Spec.Image)
	return args
}

// isDockerSwapLimitUnsupportedError reports whether a `docker run` failure indicates
// the host kernel or cgroup runtime does not support setting --memory-swap.
func isDockerSwapLimitUnsupportedError(text string) bool {
	lower := strings.ToLower(text)
	if strings.Contains(lower, "does not support swap limit") ||
		strings.Contains(lower, "no swap limit support") ||
		strings.Contains(lower, "memory.swap.max") ||
		strings.Contains(lower, "memory.memsw") {
		return true
	}
	if strings.Contains(lower, "memory-swap") || strings.Contains(lower, "swap limit") {
		return strings.Contains(lower, "not support") ||
			strings.Contains(lower, "unsupported") ||
			strings.Contains(lower, "no such file") ||
			strings.Contains(lower, "permission denied") ||
			strings.Contains(lower, "operation not permitted") ||
			strings.Contains(lower, "cannot set")
	}
	return false
}

// extractDockerContainerID returns the container ID printed by `docker run -d`,
// skipping warning lines if stdout and stderr were merged.
func extractDockerContainerID(raw []byte) string {
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" || strings.HasPrefix(strings.ToUpper(line), "WARNING:") {
			continue
		}
		return line
	}
	return ""
}

func formatDockerError(stdout, stderr []byte, err error) string {
	if s := strings.TrimSpace(string(stderr)); s != "" {
		return s
	}
	if s := strings.TrimSpace(string(stdout)); s != "" {
		return s
	}
	if err != nil {
		return err.Error()
	}
	return "unknown error"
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
	_, _, _ = b.host().Run(ctx, bin, "rm", "-f", name)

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

	limits := b.inspectDockerHostLimits(ctx, bin)
	requestedCPUs := spec.CPUs
	if requestedCPUs <= 0 {
		requestedCPUs = v1.DefaultVirtualDesktopCPUs
	}
	effectiveCPUs := effectiveDockerCPUs(requestedCPUs, limits.HostCPUs)
	if effectiveCPUs < float64(requestedCPUs) {
		b.logger().Info("vdesktop_docker_cpus_clamped",
			"container", name,
			"requested_cpus", requestedCPUs,
			"effective_cpus", formatDockerCPUs(effectiveCPUs),
			"host_cpus", limits.HostCPUs,
		)
	}
	disableSwap := limits.disableSwap()
	if !disableSwap {
		b.logger().Warn("vdesktop_docker_swap_limit_unavailable",
			"container", name,
			"cgroup_version", limits.CgroupVersion,
		)
	}

	params := dockerRunParams{
		Name:           name,
		Volume:         vol,
		EnvFile:        envFile,
		Port:           port,
		Spec:           spec,
		Labels:         b.Labels,
		WorkspaceMount: workspaceMount,
		EffectiveCPUs:  effectiveCPUs,
		DisableSwap:    disableSwap,
	}
	args := buildDockerRunArgs(params)

	stdout, stderr, runCode, runErr := b.runDockerSplit(ctx, bin, args...)
	if (runErr != nil || runCode != 0) && disableSwap && ctx.Err() == nil {
		errDetail := formatDockerError(stdout, stderr, runErr)
		if isDockerSwapLimitUnsupportedError(errDetail) {
			b.logger().Warn("vdesktop_docker_swap_limit_fallback",
				"container", name,
				"error", errDetail,
			)
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
			_, _, _ = b.host().Run(cleanupCtx, bin, "rm", "-f", name)
			cleanupCancel()

			params.DisableSwap = false
			stdout, stderr, runCode, runErr = b.runDockerSplit(ctx, bin, buildDockerRunArgs(params)...)
		}
	}
	if runErr != nil || runCode != 0 {
		return Instance{}, fmt.Errorf("docker run failed: %s", formatDockerError(stdout, stderr, runErr))
	}
	containerID := extractDockerContainerID(stdout)

	if err := b.waitHealth(ctx, port, 25*time.Second); err != nil {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 10*time.Second)
		_, _, _ = b.host().Run(cleanupCtx, bin, "rm", "-f", name)
		cleanupCancel()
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
