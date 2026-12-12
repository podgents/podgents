//go:build !windows

package vdesktop

import (
	"context"
	"fmt"
	"os/exec"
)

func configureHiddenWindow(_ *exec.Cmd) {}

func windowsDockerAppPath() string { return "" }

func inspectWindowsHost(_ context.Context) windowsHostInfo {
	return windowsHostInfo{}
}

func freeDiskBytes(_ string) (uint64, bool) {
	return 0, false
}

func runWindowsElevated(_ context.Context, _ string, _ []string) (int, bool, error) {
	return 1, false, fmt.Errorf("elevated Windows setup is only supported on Windows")
}

func verifyWindowsDockerSignature(_ context.Context, _ string) error {
	return fmt.Errorf("Authenticode verification is only supported on Windows")
}

func launchWindowsDetached(_ string, _ []string) error {
	return fmt.Errorf("Windows detached launch is only supported on Windows")
}
