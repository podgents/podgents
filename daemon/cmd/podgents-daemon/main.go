// Command podgents-daemon is the standalone entry point for the machine-level executor.
//
// Users do not install or bootstrap this executable directly: the unified
// entry point is `podgents daemon …` (same implementation, see daemon/daemoncli).
// This is only a thin wrapper for existing deployments and local debugging
// builds, and it is not shipped in the release package.
package main

import (
	"fmt"
	"os"

	"github.com/podgents/podgents/daemon/daemoncli"
)

var (
	version = "dev"
	commit  = "unknown"
)

func main() {
	if daemoncli.IsGitShimInvocation(os.Args[0]) {
		os.Exit(daemoncli.RunGitShim(os.Args[1:]))
	}
	if daemoncli.IsDesktopShimInvocation(os.Args[0]) {
		os.Exit(daemoncli.RunDesktopShim(os.Args[1:]))
	}
	if daemoncli.IsBrowserShimInvocation(os.Args[0]) {
		os.Exit(daemoncli.RunBrowserShim(os.Args[1:]))
	}
	if daemoncli.IsVDesktopShimInvocation(os.Args[0]) {
		os.Exit(daemoncli.RunVDesktopShim(os.Args[1:]))
	}
	if err := daemoncli.Run(os.Args[1:], version, commit); err != nil {
		fmt.Fprintln(os.Stderr, "podgents daemon:", err)
		os.Exit(1)
	}
}
