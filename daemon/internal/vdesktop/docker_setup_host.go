package vdesktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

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
