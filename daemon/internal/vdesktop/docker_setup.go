package vdesktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

const (
	// MinDockerServerVersion is the minimum Docker Engine release required for virtual desktop flags.
	MinDockerServerVersion = "20.10.0"
	// minWindowsBuildForDocker is Windows 10 2004 (19041), the floor where WSL 2 support exists.
	minWindowsBuildForDocker = 19041
	// minDockerFreeDiskBytes requires at least 2 GiB free before downloading/installing Docker Desktop.
	minDockerFreeDiskBytes = 2 << 30
	// maxDockerInstallerBytes bounds the downloaded Windows installer archive.
	maxDockerInstallerBytes = 2 << 30
	// winExitRebootRequired matches Windows ERROR_SUCCESS_REBOOT_REQUIRED (3010).
	winExitRebootRequired = 3010
	// winExitUserCancelled matches Windows ERROR_CANCELLED (1223) when the user declines UAC.
	winExitUserCancelled uint32 = 1223
	// winHResultUserCancelled matches HRESULT_FROM_WIN32(ERROR_CANCELLED) (0x800704c7 / -2147023673).
	winHResultUserCancelled uint32 = 0x800704c7
	// winExitDockerAlreadyCurrent is returned by Docker Desktop Installer when the target version is already installed.
	winExitDockerAlreadyCurrent = 3
	// dockerDesktopDownloadTimeout caps a slow corporate/home download of Docker Desktop Installer.exe.
	dockerDesktopDownloadTimeout = 20 * time.Minute
	// defaultDockerReadyTimeout bounds waiting for Docker Desktop engine startup.
	defaultDockerReadyTimeout = 120 * time.Second
	// defaultDockerSwitchTimeout bounds switching from Windows to Linux container engine.
	defaultDockerSwitchTimeout = 60 * time.Second
	// defaultDockerPollInterval sets how often setup polls docker info during startup/switch.
	defaultDockerPollInterval = 2 * time.Second
)

var utf8BOM = []byte{0xEF, 0xBB, 0xBF}

type windowsHostInfo struct {
	Probed               bool   `json:"-"`
	Build                int    `json:"build"`
	Edition              string `json:"edition"`
	ProductType          int    `json:"product_type"` // 1 = workstation, 2 = DC, 3 = server
	BootEpoch            int64  `json:"boot_epoch"`
	HypervisorPresent    *bool  `json:"hypervisor_present"`
	VirtFirmwareEnabled  *bool  `json:"virt_firmware_enabled"`
	PendingReboot        bool   `json:"pending_reboot"`
	CurrentUser          string `json:"current_user"`
	LogonID              string `json:"logon_id"`
	InDockerUsers        *bool  `json:"in_docker_users"`
	IsAdmin              bool   `json:"is_admin"`
	DockerAppPath        string `json:"docker_app_path"`
	DockerServiceState   string `json:"docker_service_state"`
	HyperVServicePresent bool   `json:"hyperv_service_present"`
}

func (w windowsHostInfo) isHomeEdition() bool {
	ed := strings.ToLower(strings.TrimSpace(w.Edition))
	return ed == "core" || strings.HasPrefix(ed, "core")
}

func (w windowsHostInfo) isServerEdition() bool {
	if w.ProductType == 2 || w.ProductType == 3 {
		return true
	}
	return strings.Contains(strings.ToLower(w.Edition), "server")
}

func (w windowsHostInfo) virtualizationDisabled() bool {
	if !w.Probed {
		return false
	}
	// When Hyper-V/VBS is active, Windows can report VirtualizationFirmwareEnabled=false while HypervisorPresent=true.
	if w.HypervisorPresent != nil && *w.HypervisorPresent {
		return false
	}
	return w.VirtFirmwareEnabled != nil && !*w.VirtFirmwareEnabled
}

type dockerInfoSnapshot struct {
	ServerVersion string   `json:"ServerVersion"`
	OSType        string   `json:"OSType"`
	Architecture  string   `json:"Architecture"`
	NCPU          int      `json:"NCPU"`
	MemTotal      int64    `json:"MemTotal"`
	SwapLimit     *bool    `json:"SwapLimit"`
	CgroupVersion string   `json:"CgroupVersion"`
	ServerErrors  []string `json:"ServerErrors"`
}

type pendingDockerSetup struct {
	Reason            string    `json:"reason"`
	BootEpoch         int64     `json:"boot_epoch,omitempty"`
	LogonID           string    `json:"logon_id,omitempty"`
	ResumeAfterReboot bool      `json:"resume_after_reboot,omitempty"`
	UpdatedAt         time.Time `json:"updated_at"`
}

// dockerHost abstracts OS commands and probes so Windows setup flows are deterministically testable everywhere.
type dockerHost interface {
	LookPath(name string) (string, error)
	FileExists(path string) bool
	Run(ctx context.Context, name string, args ...string) ([]byte, int, error)
	RunElevated(ctx context.Context, filePath string, args ...string) (exitCode int, canceled bool, err error)
	DockerAppPath() string
	InspectWindows(ctx context.Context) windowsHostInfo
	FreeDiskBytes(path string) (uint64, bool)
	VerifyDockerInstaller(ctx context.Context, installerPath string) error
	LaunchDetached(exePath string, args ...string) error
	UserHomeDir() string
	ProgramFilesDir() string
	ProgramDataDir() string
	LocalAppDataDir() string
	Now() time.Time
}

type osDockerHost struct {
	lookPathFn func(string) (string, error)
}

func (h *osDockerHost) LookPath(name string) (string, error) {
	if h.lookPathFn != nil {
		return h.lookPathFn(name)
	}
	return exec.LookPath(name)
}

func (h *osDockerHost) FileExists(p string) bool {
	if strings.TrimSpace(p) == "" {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

type dockerSplitRunner interface {
	RunSplit(ctx context.Context, name string, args ...string) (stdout, stderr []byte, exitCode int, err error)
}

func (h *osDockerHost) Run(ctx context.Context, name string, args ...string) ([]byte, int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	configureHiddenWindow(cmd)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return out, 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return out, exitErr.ExitCode(), err
	}
	return out, 1, err
}

func (h *osDockerHost) RunSplit(ctx context.Context, name string, args ...string) ([]byte, []byte, int, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	configureHiddenWindow(cmd)
	var stdoutBuf, stderrBuf bytes.Buffer
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf
	err := cmd.Run()
	if err == nil {
		return stdoutBuf.Bytes(), stderrBuf.Bytes(), 0, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return stdoutBuf.Bytes(), stderrBuf.Bytes(), exitErr.ExitCode(), err
	}
	return stdoutBuf.Bytes(), stderrBuf.Bytes(), 1, err
}

func (h *osDockerHost) RunElevated(ctx context.Context, filePath string, args ...string) (int, bool, error) {
	return runWindowsElevated(ctx, filePath, args)
}

func (h *osDockerHost) DockerAppPath() string { return windowsDockerAppPath() }

func (h *osDockerHost) InspectWindows(ctx context.Context) windowsHostInfo {
	return inspectWindowsHost(ctx)
}

func (h *osDockerHost) FreeDiskBytes(p string) (uint64, bool) {
	return freeDiskBytes(p)
}

func (h *osDockerHost) VerifyDockerInstaller(ctx context.Context, installerPath string) error {
	return verifyWindowsDockerSignature(ctx, installerPath)
}

func (h *osDockerHost) LaunchDetached(exePath string, args ...string) error {
	return launchWindowsDetached(exePath, args)
}

func (h *osDockerHost) UserHomeDir() string {
	d, _ := os.UserHomeDir()
	return d
}

func (h *osDockerHost) ProgramFilesDir() string {
	if v := strings.TrimSpace(os.Getenv("ProgramFiles")); v != "" {
		return v
	}
	return `C:\Program Files`
}

func (h *osDockerHost) ProgramDataDir() string {
	if v := strings.TrimSpace(os.Getenv("ProgramData")); v != "" {
		return v
	}
	return `C:\ProgramData`
}

func (h *osDockerHost) LocalAppDataDir() string {
	if v := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); v != "" {
		return v
	}
	return ""
}

func (h *osDockerHost) Now() time.Time {
	return time.Now()
}

func pendingSetupPath(dataDir string) string {
	return filepath.Join(RootDir(dataDir), "docker-setup.json")
}

func readPendingDockerSetup(dataDir string) (pendingDockerSetup, bool) {
	if strings.TrimSpace(dataDir) == "" {
		return pendingDockerSetup{}, false
	}
	raw, err := os.ReadFile(pendingSetupPath(dataDir))
	if err != nil {
		return pendingDockerSetup{}, false
	}
	var marker pendingDockerSetup
	if err := json.Unmarshal(raw, &marker); err != nil || marker.Reason == "" {
		return pendingDockerSetup{}, false
	}
	return marker, true
}

func writePendingDockerSetup(dataDir string, marker pendingDockerSetup) error {
	if strings.TrimSpace(dataDir) == "" {
		return nil
	}
	dir := RootDir(dataDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if marker.UpdatedAt.IsZero() {
		marker.UpdatedAt = time.Now().UTC()
	}
	raw, err := json.MarshalIndent(marker, "", "  ")
	if err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(dir, "docker-setup.*.tmp")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if _, err := tmpFile.Write(raw); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, pendingSetupPath(dataDir)); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func clearPendingDockerSetup(dataDir string) {
	if strings.TrimSpace(dataDir) == "" {
		return
	}
	_ = os.Remove(pendingSetupPath(dataDir))
}

func markerStillActive(marker pendingDockerSetup, host windowsHostInfo) bool {
	if host.Probed && marker.BootEpoch > 0 && host.BootEpoch > marker.BootEpoch+5 {
		return false
	}
	if marker.Reason == v1.VirtualDesktopReasonDockerReloginRequired {
		if host.Probed && marker.LogonID != "" && host.LogonID != "" && host.LogonID != marker.LogonID {
			return false
		}
		if host.InDockerUsers != nil && *host.InDockerUsers {
			return false
		}
	}
	return true
}

// compareSemver compares numeric major.minor.patch prefixes of Docker version strings.
func compareSemver(a, b string) int {
	pa := parseVersionTuple(a)
	pb := parseVersionTuple(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func parseVersionTuple(raw string) [3]int {
	cleaned := strings.TrimPrefix(strings.TrimSpace(raw), "v")
	if cut := strings.IndexAny(cleaned, "-+ "); cut >= 0 {
		cleaned = cleaned[:cut]
	}
	parts := strings.Split(cleaned, ".")
	var out [3]int
	for i := 0; i < 3 && i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err == nil && n >= 0 {
			out[i] = n
		}
	}
	return out
}

// decodeWSLOutput normalizes UTF-16LE (common on older Windows inbox wsl.exe) or UTF-8 bytes into plain text.
func decodeWSLOutput(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	hasBOM := len(raw) >= 2 && raw[0] == 0xFF && raw[1] == 0xFE
	nulCount := bytes.Count(raw, []byte{0})
	if hasBOM || (len(raw) >= 4 && nulCount*4 >= len(raw)) {
		data := raw
		if hasBOM {
			data = data[2:]
		}
		if len(data)%2 == 1 {
			data = data[:len(data)-1]
		}
		u16 := make([]uint16, len(data)/2)
		for i := range u16 {
			u16[i] = binary.LittleEndian.Uint16(data[i*2:])
		}
		return strings.TrimSpace(strings.ReplaceAll(string(utf16.Decode(u16)), "\x00", ""))
	}
	return strings.TrimSpace(strings.TrimPrefix(string(raw), "\uFEFF"))
}

// parseWSLDefaultVersion extracts the WSL default version (1 or 2) independently of Windows UI locale.
func parseWSLDefaultVersion(text string) int {
	for _, line := range strings.Split(text, "\n") {
		l := strings.TrimSpace(line)
		if l == "" {
			continue
		}
		_, after, ok := strings.Cut(l, ":")
		if !ok {
			_, after, ok = strings.Cut(l, "：")
		}
		if !ok {
			continue
		}
		val := strings.TrimSpace(after)
		if val == "2" {
			return 2
		}
		if val == "1" {
			return 1
		}
	}
	return 0
}

func parseDockerInfoJSON(raw []byte) (dockerInfoSnapshot, bool) {
	trimmed := strings.TrimSpace(strings.TrimPrefix(string(raw), "\uFEFF"))
	start := strings.IndexByte(trimmed, '{')
	end := strings.LastIndexByte(trimmed, '}')
	if start < 0 || end <= start {
		return dockerInfoSnapshot{}, false
	}
	var snap dockerInfoSnapshot
	if err := json.Unmarshal([]byte(trimmed[start:end+1]), &snap); err != nil {
		return dockerInfoSnapshot{}, false
	}
	return snap, snap.ServerVersion != "" || snap.OSType != "" || snap.NCPU > 0 || snap.SwapLimit != nil || len(snap.ServerErrors) > 0
}

func isDockerPermissionError(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "access is denied") ||
		strings.Contains(lower, "permission denied") ||
		strings.Contains(lower, "got permission denied") ||
		strings.Contains(lower, "docker-users") ||
		strings.Contains(text, "拒绝访问")
}

func isWinUACCancelExitCode(code int) bool {
	u := uint32(code)
	return u == winExitUserCancelled || u == winHResultUserCancelled
}

func isDockerWSLError(text string) bool {
	lower := strings.ToLower(text)
	return strings.Contains(lower, "0x800701bc") ||
		strings.Contains(lower, "wsl 2 installation is incomplete") ||
		strings.Contains(lower, "wsl2 is not supported") ||
		strings.Contains(lower, "wsl distro")
}

func dockerDaemonConfigCandidates(goos string, h dockerHost) []string {
	var paths []string
	if home := strings.TrimSpace(h.UserHomeDir()); home != "" {
		paths = append(paths, filepath.Join(home, ".docker", "daemon.json"))
	}
	if goos == "windows" {
		if pd := strings.TrimSpace(h.ProgramDataDir()); pd != "" {
			paths = append(paths, filepath.Join(pd, "docker", "config", "daemon.json"))
		}
	}
	return paths
}

// findCorruptDockerDaemonJSON reports the first existing daemon.json that has a UTF-8 BOM or invalid JSON syntax.
func findCorruptDockerDaemonJSON(paths []string) string {
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if len(bytes.TrimSpace(raw)) == 0 {
			continue
		}
		// Docker Engine rejects UTF-8 BOM written by Windows Notepad/PowerShell.
		if bytes.HasPrefix(raw, utf8BOM) {
			return p
		}
		var obj map[string]any
		if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
			return p
		}
	}
	return ""
}

// repairDockerDaemonJSON strips a UTF-8 BOM when the remaining JSON is valid, or backs up invalid
// content and writes an empty JSON object so Docker Engine can start cleanly.
func repairDockerDaemonJSON(path string, now time.Time) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	backup := fmt.Sprintf("%s.bak.%s", path, now.UTC().Format("20060102-150405"))
	if err := os.WriteFile(backup, raw, 0o600); err != nil {
		return "", fmt.Errorf("backup daemon.json: %w", err)
	}
	replacement := []byte("{}\n")
	if bytes.HasPrefix(raw, utf8BOM) {
		stripped := bytes.TrimPrefix(raw, utf8BOM)
		var obj map[string]any
		if json.Unmarshal(stripped, &obj) == nil && obj != nil {
			replacement = stripped
		}
	}
	if err := os.WriteFile(path, replacement, 0o600); err != nil {
		return backup, fmt.Errorf("rewrite daemon.json: %w", err)
	}
	return backup, nil
}

func windowsDockerInstallerURL(goarch, override string) (string, error) {
	if trimmed := strings.TrimSpace(override); trimmed != "" {
		u, err := url.Parse(trimmed)
		if err != nil || (u.Scheme != "https" && !isLoopbackHTTP(u)) {
			return "", fmt.Errorf("invalid docker installer URL %q", trimmed)
		}
		return trimmed, nil
	}
	if envURL := strings.TrimSpace(os.Getenv("PODGENTS_DOCKER_INSTALLER_URL")); envURL != "" {
		u, err := url.Parse(envURL)
		if err != nil || u.Scheme != "https" {
			return "", fmt.Errorf("invalid PODGENTS_DOCKER_INSTALLER_URL %q (https required)", envURL)
		}
		return envURL, nil
	}
	switch goarch {
	case "amd64":
		return "https://desktop.docker.com/win/main/amd64/Docker%20Desktop%20Installer.exe", nil
	case "arm64":
		return "https://desktop.docker.com/win/main/arm64/Docker%20Desktop%20Installer.exe", nil
	default:
		return "", fmt.Errorf("unsupported Windows architecture %q", goarch)
	}
}

func isLoopbackHTTP(u *url.URL) bool {
	if u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

func downloadInstaller(
	ctx context.Context,
	client *http.Client,
	rawURL, destPath string,
	onBytes func(done, total int64),
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d downloading Docker Desktop installer", resp.StatusCode)
	}
	f, err := os.OpenFile(destPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	limited := io.LimitReader(resp.Body, maxDockerInstallerBytes+1)
	buf := make([]byte, 128*1024)
	var written int64
	for {
		n, rErr := limited.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > maxDockerInstallerBytes {
				return fmt.Errorf("docker installer exceeds %d byte cap", maxDockerInstallerBytes)
			}
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				return wErr
			}
			if onBytes != nil {
				onBytes(written, resp.ContentLength)
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			return rErr
		}
	}
	return f.Close()
}

// Setup automatically installs, upgrades, configures, or starts Docker for the current host.
func (b *DockerBackend) Setup(ctx context.Context, onProgress func(Progress)) error {
	report := func(phase string, pct int, detail string) {
		if onProgress != nil {
			onProgress(Progress{Phase: phase, Percent: clampPercent(pct), Detail: detail})
		}
	}

	attempted := map[string]int{}
	const maxSteps = 6
	for step := 0; step < maxSteps; step++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		pr := b.Probe(ctx)
		if pr.Available {
			clearPendingDockerSetup(b.DataDir)
			report("ready", 100, "")
			return nil
		}
		reason := pr.MissingReason
		attempted[reason]++
		if attempted[reason] > 2 {
			return &SetupError{Reason: reason, Detail: pr.Detail}
		}

		switch reason {
		case v1.VirtualDesktopReasonDockerOSUnsupported,
			v1.VirtualDesktopReasonDockerVirtDisabled,
			v1.VirtualDesktopReasonDockerLowDisk,
			v1.VirtualDesktopReasonDockerRestartRequired,
			v1.VirtualDesktopReasonDockerReloginRequired:
			return &SetupError{Reason: reason, Detail: pr.Detail}

		case v1.VirtualDesktopReasonDockerConfigCorrupt:
			report("config", 25, "daemon.json")
			corrupt := findCorruptDockerDaemonJSON(dockerDaemonConfigCandidates(b.goos(), b.host()))
			if corrupt == "" {
				continue
			}
			if _, err := repairDockerDaemonJSON(corrupt, b.host().Now()); err != nil {
				return &SetupError{Reason: reason, Detail: err.Error(), Err: err}
			}

		case v1.VirtualDesktopReasonDockerContextInvalid:
			report("config", 30, "context")
			var ctxInfo windowsHostInfo
			if b.goos() == "windows" {
				ctxInfo = b.host().InspectWindows(ctx)
			}
			bin, ok := b.resolveDockerBinary(ctxInfo)
			if !ok {
				return &SetupError{Reason: v1.VirtualDesktopReasonDockerRequired, Detail: "docker CLI missing"}
			}
			targetCtx := b.findWorkingDockerContext(ctx, bin)
			if targetCtx == "" {
				targetCtx = "default"
			}
			if out, _, err := b.host().Run(ctx, bin, "context", "use", targetCtx); err != nil {
				return &SetupError{Reason: reason, Detail: strings.TrimSpace(string(out)), Err: err}
			}

		case v1.VirtualDesktopReasonDockerPermissionDenied:
			if b.goos() != "windows" {
				return &SetupError{Reason: reason, Detail: pr.Detail}
			}
			report("permission", 35, "docker-users")
			if err := b.ensureWindowsDockerUsersGroup(ctx); err != nil {
				return err
			}

		case v1.VirtualDesktopReasonDockerWSLRequired:
			if b.goos() != "windows" {
				return &SetupError{Reason: reason, Detail: pr.Detail}
			}
			report("wsl", 18, "wsl2")
			if err := b.ensureWindowsWSL2(ctx, false); err != nil {
				return err
			}

		case v1.VirtualDesktopReasonDockerRequired, v1.VirtualDesktopReasonDockerOutdated:
			if b.goos() != "windows" {
				return &SetupError{Reason: reason, Detail: pr.Detail}
			}
			upgrade := reason == v1.VirtualDesktopReasonDockerOutdated
			if err := b.installOrUpgradeWindowsDocker(ctx, upgrade, report); err != nil {
				return err
			}

		case v1.VirtualDesktopReasonDockerNotRunning:
			report("docker_start", 72, "engine")
			if err := b.startDockerRuntime(ctx, report); err != nil {
				return err
			}

		case v1.VirtualDesktopReasonDockerWindowsContainers:
			if b.goos() != "windows" {
				return &SetupError{Reason: reason, Detail: pr.Detail}
			}
			report("config", 82, "linux-engine")
			if err := b.switchWindowsToLinuxEngine(ctx); err != nil {
				return err
			}

		default:
			return &SetupError{Reason: reason, Detail: pr.Detail}
		}
	}

	finalProbe := b.Probe(ctx)
	if finalProbe.Available {
		clearPendingDockerSetup(b.DataDir)
		report("ready", 100, "")
		return nil
	}
	return &SetupError{Reason: finalProbe.MissingReason, Detail: finalProbe.Detail}
}

func (b *DockerBackend) checkWindowsWSLReady(ctx context.Context) (ready bool, reason string) {
	h := b.host()
	wslPath, err := h.LookPath("wsl.exe")
	if err != nil {
		wslPath, err = h.LookPath("wsl")
		if err != nil {
			return false, "wsl.exe missing"
		}
	}
	probeCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	raw, code, runErr := h.Run(probeCtx, wslPath, "--status")
	text := decodeWSLOutput(raw)
	if runErr != nil || code != 0 {
		return false, text
	}
	if ver := parseWSLDefaultVersion(text); ver == 1 {
		return false, "wsl default version is 1"
	}
	return true, ""
}

func (b *DockerBackend) ensureWindowsWSL2(ctx context.Context, resumeAfterReboot bool) error {
	h := b.host()
	info := h.InspectWindows(ctx)

	if wslPath, err := h.LookPath("wsl.exe"); err == nil && wslPath != "" {
		code, canceled, runErr := h.RunElevated(ctx, wslPath, "--install", "--no-distribution")
		if canceled || isWinUACCancelExitCode(code) {
			return &SetupError{Reason: v1.VirtualDesktopReasonDockerElevationCanceled, Detail: "administrator approval canceled"}
		}
		if code == winExitRebootRequired {
			_ = writePendingDockerSetup(b.DataDir, pendingDockerSetup{
				Reason:            v1.VirtualDesktopReasonDockerRestartRequired,
				BootEpoch:         info.BootEpoch,
				LogonID:           info.LogonID,
				ResumeAfterReboot: resumeAfterReboot,
				UpdatedAt:         h.Now().UTC(),
			})
			return &SetupError{Reason: v1.VirtualDesktopReasonDockerRestartRequired, Detail: "restart required to finish enabling WSL 2"}
		}
		if runErr == nil && code == 0 {
			_, _, _ = h.RunElevated(ctx, wslPath, "--update")
			_, _, _ = h.Run(ctx, wslPath, "--set-default-version", "2")
			afterInfo := h.InspectWindows(ctx)
			if afterInfo.PendingReboot && !info.PendingReboot {
				_ = writePendingDockerSetup(b.DataDir, pendingDockerSetup{
					Reason:            v1.VirtualDesktopReasonDockerRestartRequired,
					BootEpoch:         afterInfo.BootEpoch,
					LogonID:           afterInfo.LogonID,
					ResumeAfterReboot: resumeAfterReboot,
					UpdatedAt:         h.Now().UTC(),
				})
				return &SetupError{Reason: v1.VirtualDesktopReasonDockerRestartRequired, Detail: "restart required to activate WSL 2"}
			}
			return nil
		}
	}

	// Fallback for older Windows 10 builds where `wsl --install --no-distribution` is unavailable.
	dismPath, err := h.LookPath("dism.exe")
	if err != nil {
		dismPath = `C:\Windows\System32\dism.exe`
	}
	needsReboot := false
	for _, feature := range []string{"Microsoft-Windows-Subsystem-Linux", "VirtualMachinePlatform"} {
		code, canceled, runErr := h.RunElevated(
			ctx,
			dismPath,
			"/online",
			"/enable-feature",
			"/featurename:"+feature,
			"/all",
			"/norestart",
		)
		if canceled || isWinUACCancelExitCode(code) {
			return &SetupError{Reason: v1.VirtualDesktopReasonDockerElevationCanceled, Detail: "administrator approval canceled"}
		}
		if code == winExitRebootRequired {
			needsReboot = true
			continue
		}
		if runErr != nil || code != 0 {
			return &SetupError{
				Reason: v1.VirtualDesktopReasonDockerWSLRequired,
				Detail: fmt.Sprintf("enable %s failed (exit %d)", feature, code),
				Err:    runErr,
			}
		}
	}
	if needsReboot {
		_ = writePendingDockerSetup(b.DataDir, pendingDockerSetup{
			Reason:            v1.VirtualDesktopReasonDockerRestartRequired,
			BootEpoch:         info.BootEpoch,
			LogonID:           info.LogonID,
			ResumeAfterReboot: resumeAfterReboot,
			UpdatedAt:         h.Now().UTC(),
		})
		return &SetupError{Reason: v1.VirtualDesktopReasonDockerRestartRequired, Detail: "restart required after enabling WSL 2 features"}
	}
	if wslPath, err := h.LookPath("wsl.exe"); err == nil && wslPath != "" {
		_, _, _ = h.RunElevated(ctx, wslPath, "--update")
		_, _, _ = h.Run(ctx, wslPath, "--set-default-version", "2")
	}
	return nil
}

func (b *DockerBackend) ensureWindowsDockerUsersGroup(ctx context.Context) error {
	h := b.host()
	info := h.InspectWindows(ctx)
	user := strings.TrimSpace(info.CurrentUser)
	if user == "" {
		return &SetupError{Reason: v1.VirtualDesktopReasonDockerPermissionDenied, Detail: "unable to determine current Windows user"}
	}
	netPath, err := h.LookPath("net.exe")
	if err != nil {
		netPath = `C:\Windows\System32\net.exe`
	}
	code, canceled, runErr := h.RunElevated(ctx, netPath, "localgroup", "docker-users", user, "/add")
	if canceled {
		return &SetupError{Reason: v1.VirtualDesktopReasonDockerElevationCanceled, Detail: "administrator approval canceled"}
	}
	// Exit code 2 commonly occurs when the user is already in docker-users; verify via probe below.
	if runErr != nil && code != 2 {
		return &SetupError{Reason: v1.VirtualDesktopReasonDockerPermissionDenied, Detail: runErr.Error(), Err: runErr}
	}
	// Windows only adds newly assigned local group SIDs on the next logon session.
	if bin, ok := b.resolveDockerBinary(info); ok {
		if _, infoCode, infoErr := b.runDockerInfo(ctx, bin, ""); infoErr == nil && infoCode == 0 {
			clearPendingDockerSetup(b.DataDir)
			return nil
		}
	}
	_ = writePendingDockerSetup(b.DataDir, pendingDockerSetup{
		Reason:    v1.VirtualDesktopReasonDockerReloginRequired,
		BootEpoch: info.BootEpoch,
		LogonID:   info.LogonID,
		UpdatedAt: h.Now().UTC(),
	})
	return &SetupError{Reason: v1.VirtualDesktopReasonDockerReloginRequired, Detail: "sign out and sign back in to apply docker-users permission"}
}

func (b *DockerBackend) installOrUpgradeWindowsDocker(
	ctx context.Context,
	upgrade bool,
	report func(phase string, pct int, detail string),
) error {
	h := b.host()
	info := h.InspectWindows(ctx)

	if b.goarch() == "386" || (info.Probed && ((info.Build > 0 && info.Build < minWindowsBuildForDocker) || info.isServerEdition())) {
		return &SetupError{Reason: v1.VirtualDesktopReasonDockerOSUnsupported, Detail: "Docker Desktop requires 64-bit Windows 10 (build 19041+) or Windows 11"}
	}
	if info.virtualizationDisabled() {
		return &SetupError{Reason: v1.VirtualDesktopReasonDockerVirtDisabled, Detail: "enable hardware virtualization (VT-x / AMD-V) in BIOS/UEFI"}
	}
	if free, ok := h.FreeDiskBytes(b.DataDir); ok && free < minDockerFreeDiskBytes {
		return &SetupError{Reason: v1.VirtualDesktopReasonDockerLowDisk, Detail: "at least 2 GB free disk space required"}
	}

	// Select WSL 2 backend by default (mandatory on Windows Home); fall back to Hyper-V only when Pro/Enterprise has Hyper-V and WSL 2 setup fails.
	backendFlag := "wsl-2"
	if !upgrade {
		if wslReady, _ := b.checkWindowsWSLReady(ctx); !wslReady {
			report("wsl", 12, "wsl2")
			if err := b.ensureWindowsWSL2(ctx, true); err != nil {
				var sErr *SetupError
				if errors.As(err, &sErr) && (sErr.Reason == v1.VirtualDesktopReasonDockerRestartRequired || sErr.Reason == v1.VirtualDesktopReasonDockerElevationCanceled) {
					return err
				}
				if info.Probed && !info.isHomeEdition() && info.HyperVServicePresent {
					backendFlag = "hyper-v"
				} else {
					return err
				}
			}
		}
	}

	// Prefer winget when installed and unblocked; fall back to direct official installer download (e.g. LTSC / proxy / missing Store).
	if wingetBin, err := h.LookPath("winget.exe"); err == nil && wingetBin != "" {
		report("install", 30, "winget")
		verb := "install"
		if upgrade {
			verb = "upgrade"
		}
		overrideArgs := fmt.Sprintf("install --quiet --accept-license --backend=%s", backendFlag)
		out, code, runErr := h.Run(
			ctx,
			wingetBin,
			verb,
			"--id", "Docker.DockerDesktop",
			"--exact",
			"--source", "winget",
			"--accept-package-agreements",
			"--accept-source-agreements",
			"--silent",
			"--override", overrideArgs,
		)
		if isWinUACCancelExitCode(code) {
			return &SetupError{Reason: v1.VirtualDesktopReasonDockerElevationCanceled, Detail: "administrator approval canceled"}
		}
		if code == winExitRebootRequired {
			_ = writePendingDockerSetup(b.DataDir, pendingDockerSetup{
				Reason:    v1.VirtualDesktopReasonDockerRestartRequired,
				BootEpoch: info.BootEpoch,
				LogonID:   info.LogonID,
				UpdatedAt: h.Now().UTC(),
			})
			return &SetupError{Reason: v1.VirtualDesktopReasonDockerRestartRequired, Detail: "restart required to finish Docker Desktop setup"}
		}
		if runErr == nil && code == 0 {
			b.maybeEnsureDockerUsersAfterInstall(ctx, info)
			report("install", 68, "installed")
			return nil
		}
		_ = out // Fall through cleanly to the official signed installer.
	}

	installerURL, err := windowsDockerInstallerURL(b.goarch(), b.InstallerURL)
	if err != nil {
		return &SetupError{Reason: v1.VirtualDesktopReasonDockerOSUnsupported, Detail: err.Error(), Err: err}
	}
	tmpDir, err := os.MkdirTemp("", "podgents-docker-installer-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	installerPath := filepath.Join(tmpDir, "DockerDesktopInstaller.exe")
	report("download", 22, "Docker Desktop")
	client := b.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: dockerDesktopDownloadTimeout}
	}
	if err := downloadInstaller(ctx, client, installerURL, installerPath, func(done, total int64) {
		if total > 0 {
			pct := 22 + int((done*36)/total)
			if pct > 58 {
				pct = 58
			}
			report("download", pct, "Docker Desktop")
		}
	}); err != nil {
		return err
	}

	report("install", 60, "verify")
	if err := h.VerifyDockerInstaller(ctx, installerPath); err != nil {
		return fmt.Errorf("docker installer verification failed: %w", err)
	}

	report("install", 64, "Docker Desktop")
	code, canceled, runErr := h.RunElevated(
		ctx,
		installerPath,
		"install",
		"--quiet",
		"--accept-license",
		"--backend="+backendFlag,
	)
	if canceled {
		return &SetupError{Reason: v1.VirtualDesktopReasonDockerElevationCanceled, Detail: "administrator approval canceled"}
	}
	if code == winExitRebootRequired {
		_ = writePendingDockerSetup(b.DataDir, pendingDockerSetup{
			Reason:    v1.VirtualDesktopReasonDockerRestartRequired,
			BootEpoch: info.BootEpoch,
			LogonID:   info.LogonID,
			UpdatedAt: h.Now().UTC(),
		})
		return &SetupError{Reason: v1.VirtualDesktopReasonDockerRestartRequired, Detail: "restart required to finish Docker Desktop setup"}
	}
	if runErr != nil || (code != 0 && code != winExitDockerAlreadyCurrent) {
		return fmt.Errorf("docker desktop installer exited with code %d: %v", code, runErr)
	}

	b.maybeEnsureDockerUsersAfterInstall(ctx, info)
	report("install", 68, "installed")
	return nil
}

func (b *DockerBackend) maybeEnsureDockerUsersAfterInstall(ctx context.Context, info windowsHostInfo) {
	if !info.Probed || info.IsAdmin || info.CurrentUser == "" {
		return
	}
	if info.InDockerUsers != nil && *info.InDockerUsers {
		return
	}
	netPath, err := b.host().LookPath("net.exe")
	if err != nil {
		netPath = `C:\Windows\System32\net.exe`
	}
	_, _, _ = b.host().RunElevated(ctx, netPath, "localgroup", "docker-users", info.CurrentUser, "/add")
}

func (b *DockerBackend) startDockerRuntime(ctx context.Context, report func(phase string, pct int, detail string)) error {
	h := b.host()
	var winInfo windowsHostInfo
	switch b.goos() {
	case "windows":
		winInfo = h.InspectWindows(ctx)
		if strings.EqualFold(winInfo.DockerServiceState, "Stopped") {
			scPath, err := h.LookPath("sc.exe")
			if err != nil {
				scPath = `C:\Windows\System32\sc.exe`
			}
			_, canceled, _ := h.RunElevated(ctx, scPath, "start", "com.docker.service")
			if canceled {
				return &SetupError{Reason: v1.VirtualDesktopReasonDockerElevationCanceled, Detail: "administrator approval canceled"}
			}
		}
		desktopExe := b.resolveWindowsDockerDesktopExe(winInfo)
		if desktopExe == "" {
			return &SetupError{Reason: v1.VirtualDesktopReasonDockerNotRunning, Detail: "Docker Desktop executable not found"}
		}
		if err := h.LaunchDetached(desktopExe); err != nil {
			return fmt.Errorf("launch Docker Desktop: %w", err)
		}
	case "darwin":
		if _, _, err := h.Run(ctx, "open", "-g", "-a", "Docker"); err != nil {
			return fmt.Errorf("launch Docker Desktop: %w", err)
		}
	default:
		return &SetupError{Reason: v1.VirtualDesktopReasonDockerNotRunning, Detail: "docker daemon is not running"}
	}

	timeout := b.readyTimeout()
	interval := b.pollInterval()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	started := time.Now()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return &SetupError{Reason: v1.VirtualDesktopReasonDockerNotRunning, Detail: "timed out waiting for Docker Engine to start"}
		case <-ticker.C:
			elapsed := time.Since(started)
			pct := 72 + int((elapsed*20)/timeout)
			if pct > 92 {
				pct = 92
			}
			report("docker_start", pct, "engine")

			bin, ok := b.resolveDockerBinary(winInfo)
			if !ok {
				continue
			}
			raw, code, runErr := b.runDockerInfo(ctx, bin, "")
			if runErr == nil && code == 0 {
				return nil
			}
			text := string(raw)
			if isDockerPermissionError(text) {
				return nil // Re-probe in Setup loop triggers permission fix / relogin marker.
			}
			if b.goos() == "windows" && isDockerWSLError(text) {
				return nil // Re-probe in Setup loop triggers WSL 2 repair.
			}
		}
	}
}

func (b *DockerBackend) switchWindowsToLinuxEngine(ctx context.Context) error {
	h := b.host()
	info := h.InspectWindows(ctx)
	cliExe := b.resolveWindowsDockerCliExe(info)
	if cliExe == "" {
		return &SetupError{Reason: v1.VirtualDesktopReasonDockerWindowsContainers, Detail: "DockerCli.exe not found"}
	}
	if out, code, err := h.Run(ctx, cliExe, "-SwitchLinuxEngine"); err != nil || code != 0 {
		return &SetupError{
			Reason: v1.VirtualDesktopReasonDockerWindowsContainers,
			Detail: strings.TrimSpace(string(out)),
			Err:    err,
		}
	}
	timeout := b.switchTimeout()
	interval := b.pollInterval()
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return &SetupError{Reason: v1.VirtualDesktopReasonDockerWindowsContainers, Detail: "timed out switching Docker to Linux containers"}
		case <-ticker.C:
			bin, ok := b.resolveDockerBinary(info)
			if !ok {
				continue
			}
			raw, code, err := b.runDockerInfo(ctx, bin, "")
			if err == nil && code == 0 {
				if snap, parsed := parseDockerInfoJSON(raw); parsed && strings.EqualFold(snap.OSType, "linux") {
					return nil
				}
			}
		}
	}
}
