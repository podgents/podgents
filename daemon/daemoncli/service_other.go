//go:build !windows

package daemoncli

import "context"

// runAsWindowsService is a no-op outside Windows: the daemon runs as a plain process there,
// started by systemd, launchd or the user's terminal.
func runAsWindowsService(context.CancelFunc, func() error) (bool, error) { return false, nil }
