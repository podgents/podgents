// Command pi launches the Pi client bundled with the desktop app.
//
// The app ships Pi's JavaScript build instead of a second Node runtime: this launcher runs that
// build with the app's own Electron binary in Node mode, so the bundled Pi starts like any other
// command-line tool while staying independent of whatever Pi the user installed themselves.
package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
)

func main() {
	node := os.Getenv("PODGENTS_DESKTOP_NODE")
	script := os.Getenv("PODGENTS_DESKTOP_PI_SCRIPT")
	if node == "" || script == "" {
		fmt.Fprintln(os.Stderr, "pi: the reserved runtime launcher is only available inside the PodGents desktop app")
		os.Exit(1)
	}
	if _, err := os.Stat(script); err != nil {
		fmt.Fprintf(os.Stderr, "pi: bundled client not found: %v\n", err)
		os.Exit(1)
	}

	args := append([]string{script}, os.Args[1:]...)
	cmd := exec.Command(node, args...)
	cmd.Env = append(os.Environ(), "ELECTRON_RUN_AS_NODE=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr

	err := cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		os.Exit(exitErr.ExitCode())
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "pi: %v\n", err)
		os.Exit(1)
	}
}
