//go:build !windows

package service

import "fmt"

// windowsInstall is unreachable on a non-Windows host; the GOOS field is injectable, so this
// keeps a simulated Windows install from silently claiming success.
func windowsInstall(Options) (string, error) {
	return "", fmt.Errorf("Windows service management requires a Windows host")
}

// windowsUninstall mirrors windowsInstall for uninstallation.
func windowsUninstall() error {
	return fmt.Errorf("Windows service management requires a Windows host")
}

// windowsStatus mirrors windowsInstall for status queries.
func windowsStatus() (map[string]any, error) {
	return nil, fmt.Errorf("Windows service management requires a Windows host")
}
