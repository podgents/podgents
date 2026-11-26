//go:build windows

package service

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// windowsServiceDisplayName is the name shown in the Services console.
const windowsServiceDisplayName = "PodGents Daemon"

// windowsServiceArgs are the daemon arguments stored with the service; the executable path is
// kept separate because the SCM stores them as one command line.
func windowsServiceArgs(options Options) []string {
	args := []string{"daemon", "run", "--data-dir", strings.TrimSpace(options.DataDir)}
	if config := strings.TrimSpace(options.ConfigPath); config != "" {
		args = append(args, "--config", config)
	}
	return args
}

// windowsCommandLine renders the full command line for an existing service definition.
func windowsCommandLine(binary string, options Options) string {
	parts := []string{syscall.EscapeArg(binary)}
	for _, arg := range windowsServiceArgs(options) {
		parts = append(parts, syscall.EscapeArg(arg))
	}
	return strings.Join(parts, " ")
}

// windowsInstall creates or updates the SCM service and starts it.
//
// The service runs under LocalSystem, the counterpart of the Linux system unit: it starts at boot
// and needs no logged-in user. Tools and model credentials must therefore be available to that
// account (machine PATH, system environment, or an explicit --config).
func windowsInstall(options Options) (string, error) {
	binary := strings.TrimSpace(options.BinaryPath)
	if binary == "" {
		return "", fmt.Errorf("service install requires --binary")
	}
	if strings.TrimSpace(options.DataDir) == "" {
		return "", fmt.Errorf("service install requires --data-dir")
	}
	if !windows.GetCurrentProcessToken().IsElevated() {
		return "", fmt.Errorf("installing the Windows service requires an elevated (Administrator) shell")
	}
	// The machine credential lives in the data dir. Files under ProgramData inherit read access
	// for every local user, and the platform's 0600 modes are advisory on Windows, so the ACL is
	// narrowed here: the service account (LocalSystem) and administrators only.
	if err := os.MkdirAll(options.DataDir, 0o700); err != nil {
		return "", fmt.Errorf("create data dir %s: %w", options.DataDir, err)
	}
	if _, err := options.Run("icacls", options.DataDir, "/inheritance:r",
		"/grant:r", "*S-1-5-18:(OI)(CI)F", "*S-1-5-32-544:(OI)(CI)F"); err != nil {
		return "", fmt.Errorf("restrict data dir %s to SYSTEM and administrators: %w", options.DataDir, err)
	}
	manager, err := mgr.Connect()
	if err != nil {
		return "", fmt.Errorf("connect to the Windows service manager (run as Administrator): %w", err)
	}
	defer manager.Disconnect()
	config := mgr.Config{
		// ChangeServiceConfig treats 0 as an invalid service type, not as "unchanged", so an
		// existing service updated with an empty field would fail; always state the real type.
		ServiceType:  windows.SERVICE_WIN32_OWN_PROCESS,
		DisplayName:  windowsServiceDisplayName,
		Description:  "PodGents machine daemon: heartbeats, agent runs, builds and infrastructure steps.",
		StartType:    mgr.StartAutomatic,
		ErrorControl: mgr.ErrorNormal,
	}
	instance, err := manager.OpenService(WindowsServiceName)
	switch {
	case err == nil:
		defer instance.Close()
		config.BinaryPathName = windowsCommandLine(binary, options)
		if err := instance.UpdateConfig(config); err != nil {
			return "", fmt.Errorf("update service %s: %w", WindowsServiceName, err)
		}
	case errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST):
		instance, err = manager.CreateService(WindowsServiceName, binary, config, windowsServiceArgs(options)...)
		if err != nil {
			return "", fmt.Errorf("create service %s: %w", WindowsServiceName, err)
		}
		defer instance.Close()
	default:
		return "", fmt.Errorf("open service %s: %w", WindowsServiceName, err)
	}
	// Same intent as systemd Restart=on-failure: recover from a crash, never restart a clean stop.
	_ = instance.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 30 * time.Second},
		{Type: mgr.ServiceRestart, Delay: 60 * time.Second},
	}, uint32((24 * time.Hour).Seconds()))
	// Reinstalling over a running service must apply the stored command line: stop it and start
	// again, matching the systemd restart that a Linux install performs.
	if status, queryErr := instance.Query(); queryErr == nil && status.State == svc.Running {
		if _, err := instance.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return WindowsServiceName, fmt.Errorf("stop service %s before restart: %w", WindowsServiceName, err)
		}
		waitWindowsServiceStopped(instance, 30*time.Second)
	}
	if err := instance.Start(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_ALREADY_RUNNING) {
		return WindowsServiceName, fmt.Errorf("start service %s: %w", WindowsServiceName, err)
	}
	return WindowsServiceName, nil
}

// waitWindowsServiceStopped waits for a stopping service to finish; the timeout only bounds the
// install command, because the SCM enforces its own stop timeout.
func waitWindowsServiceStopped(instance *mgr.Service, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if status, err := instance.Query(); err == nil && status.State == svc.Stopped {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// windowsUninstall stops and deletes the service; an absent service counts as already uninstalled.
func windowsUninstall() error {
	if !windows.GetCurrentProcessToken().IsElevated() {
		return fmt.Errorf("uninstalling the Windows service requires an elevated (Administrator) shell")
	}
	manager, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to the Windows service manager (run as Administrator): %w", err)
	}
	defer manager.Disconnect()
	instance, err := manager.OpenService(WindowsServiceName)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			return nil
		}
		return fmt.Errorf("open service %s: %w", WindowsServiceName, err)
	}
	defer instance.Close()
	if status, queryErr := instance.Query(); queryErr == nil && status.State != svc.Stopped {
		if _, err := instance.Control(svc.Stop); err != nil && !errors.Is(err, windows.ERROR_SERVICE_NOT_ACTIVE) {
			return fmt.Errorf("stop service %s: %w", WindowsServiceName, err)
		}
		waitWindowsServiceStopped(instance, 30*time.Second)
	}
	if err := instance.Delete(); err != nil && !errors.Is(err, windows.ERROR_SERVICE_MARKED_FOR_DELETE) {
		return fmt.Errorf("delete service %s: %w", WindowsServiceName, err)
	}
	return nil
}

// windowsStatus reads the service state with query rights only, so a non-elevated account can
// still inspect the installation.
func windowsStatus() (map[string]any, error) {
	result := map[string]any{"platform": "windows", "service": WindowsServiceName, "scope": "system"}
	manager, err := windows.OpenSCManager(nil, nil, windows.SC_MANAGER_CONNECT)
	if err != nil {
		return nil, fmt.Errorf("open service manager: %w", err)
	}
	defer windows.CloseServiceHandle(manager)
	instance, err := windows.OpenService(manager, windows.StringToUTF16Ptr(WindowsServiceName),
		windows.SERVICE_QUERY_STATUS)
	if err != nil {
		if errors.Is(err, windows.ERROR_SERVICE_DOES_NOT_EXIST) {
			result["installed"] = false
			return result, nil
		}
		return nil, fmt.Errorf("open service %s: %w", WindowsServiceName, err)
	}
	defer windows.CloseServiceHandle(instance)
	var status windows.SERVICE_STATUS_PROCESS
	var needed uint32
	if err := windows.QueryServiceStatusEx(instance, windows.SC_STATUS_PROCESS_INFO,
		(*byte)(unsafe.Pointer(&status)), uint32(unsafe.Sizeof(status)), &needed); err != nil {
		return nil, fmt.Errorf("query service %s: %w", WindowsServiceName, err)
	}
	result["installed"] = true
	result["state"] = windowsServiceState(status.CurrentState)
	result["active"] = status.CurrentState == windows.SERVICE_RUNNING
	if status.CurrentState == windows.SERVICE_RUNNING {
		result["pid"] = status.ProcessId
	}
	return result, nil
}

// windowsServiceState renders a service state with the same vocabulary as the other platforms.
func windowsServiceState(state uint32) string {
	switch state {
	case windows.SERVICE_STOPPED:
		return "stopped"
	case windows.SERVICE_START_PENDING:
		return "start_pending"
	case windows.SERVICE_STOP_PENDING:
		return "stop_pending"
	case windows.SERVICE_RUNNING:
		return "running"
	case windows.SERVICE_CONTINUE_PENDING:
		return "continue_pending"
	case windows.SERVICE_PAUSE_PENDING:
		return "pause_pending"
	case windows.SERVICE_PAUSED:
		return "paused"
	default:
		return "unknown"
	}
}
