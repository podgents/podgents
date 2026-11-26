//go:build !windows

package tools

import "os/exec"

// PrepareLaunch is a no-op outside Windows: executables are started directly.
func PrepareLaunch(*exec.Cmd, []string) error { return nil }
