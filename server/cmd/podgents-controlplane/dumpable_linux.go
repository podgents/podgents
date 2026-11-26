//go:build linux

package main

import (
	"fmt"
	"syscall"
)

// restrictProcessDump makes the control plane non-dumpable on Linux.
//
// The official runtime starts the Daemon and the Agent tools under the same account, so a
// same-uid process could otherwise read this process's environment (database URL, envelope key)
// through /proc. This closes that read path; it is not a substitute for running tools in a
// separate account or container.
func restrictProcessDump() error {
	const prSetDumpable = 4
	if _, _, errno := syscall.Syscall(syscall.SYS_PRCTL, prSetDumpable, 0, 0); errno != 0 {
		return fmt.Errorf("prctl(PR_SET_DUMPABLE): %w", errno)
	}
	return nil
}
