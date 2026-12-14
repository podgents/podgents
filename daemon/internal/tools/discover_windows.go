//go:build windows

package tools

import "os/exec"

// configureShellProbe is a no-op on Windows where POSIX login shell probing is skipped.
func configureShellProbe(*exec.Cmd) {}
