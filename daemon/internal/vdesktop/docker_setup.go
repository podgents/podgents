package vdesktop

import (
	"context"
	"fmt"
	"strings"
	"time"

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
