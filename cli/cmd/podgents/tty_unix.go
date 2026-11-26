//go:build unix

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/podgents/podgents/cli/internal/cli"
)

// openNoFollow rejects symlinks at open time (O_NOFOLLOW), eliminating the race
// between an Lstat pre-check and the write.
const openNoFollow = unix.O_NOFOLLOW

// isTerminal reports whether stdin is a TTY; only TTYs get the no-echo prompt.
func isTerminal(file *os.File) bool {
	_, err := unix.IoctlGetTermios(int(file.Fd()), ioctlReadTermios)
	return err == nil
}

// promptSecret reads a secret from a TTY without echo and restores the terminal state afterwards.
func promptSecret(prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	original, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		return "", &cli.LocalError{Err: fmt.Errorf("read terminal state: %w", err)}
	}
	hidden := *original
	hidden.Lflag &^= unix.ECHO
	hidden.Lflag |= unix.ICANON | unix.ISIG
	hidden.Iflag |= unix.ICRNL
	if err := unix.IoctlSetTermios(fd, ioctlWriteTermios, &hidden); err != nil {
		return "", &cli.LocalError{Err: fmt.Errorf("disable terminal echo: %w", err)}
	}
	defer func() {
		_ = unix.IoctlSetTermios(fd, ioctlWriteTermios, original)
		fmt.Fprintln(os.Stderr)
	}()
	if prompt != "" {
		fmt.Fprint(os.Stderr, prompt+": ")
	}
	var builder strings.Builder
	buffer := make([]byte, 1)
	for {
		count, err := os.Stdin.Read(buffer)
		if count > 0 {
			if buffer[0] == '\n' || buffer[0] == '\r' {
				break
			}
			builder.WriteByte(buffer[0])
		}
		if err != nil {
			if errors.Is(err, os.ErrClosed) {
				return "", &cli.LocalError{Err: err}
			}
			break
		}
	}
	value := builder.String()
	if strings.TrimSpace(value) == "" {
		return "", &cli.UsageError{Code: "cli.usage", Reason: "secret_empty",
			Details: map[string]any{"field": "secret", "reason": "secret_empty"}}
	}
	return value, nil
}

// openBrowser opens the default browser; on failure the caller prompts the user to open the URL manually.
func openBrowser(url string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.Command("open", url).Start()
	default:
		return exec.Command("xdg-open", url).Start()
	}
}
