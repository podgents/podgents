//go:build !unix

package main

import (
	"errors"
	"os"

	"github.com/podgents/podgents/cli/internal/cli"
)

// openNoFollow has no equivalent on non-unix platforms, which are not in the support matrix;
// writeSecretFile still runs an Lstat precheck, and the docs note these platforms are not released.
const openNoFollow = 0

// Non-unix platforms (Windows is not in the support matrix) have no no-echo TTY prompt:
// require --secret-stdin/--secret-file/--secret-env instead of pretending input is secure.
func isTerminal(*os.File) bool { return false }

func promptSecret(string) (string, error) {
	return "", &cli.UsageError{Code: "cli.usage", Reason: "secret_channel_required",
		Message: "this platform has no secure TTY prompt; use --secret-stdin, --secret-file or --secret-env",
		Details: map[string]any{"reason": "secret_channel_required"}}
}

func openBrowser(string) error { return errors.New("no browser launcher on this platform") }
