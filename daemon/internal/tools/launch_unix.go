//go:build !windows

package tools

import "os/exec"

// PrepareLaunch is a no-op outside Windows: executables are started directly.
func PrepareLaunch(*exec.Cmd, []string) error { return nil }

// TrackProcessTree is a no-op outside Windows, where runs use process groups.
func TrackProcessTree(*exec.Cmd) (func(), error) { return nil, nil }
