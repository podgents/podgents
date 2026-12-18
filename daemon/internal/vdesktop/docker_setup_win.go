package vdesktop

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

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
