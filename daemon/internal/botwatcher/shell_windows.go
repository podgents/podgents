//go:build windows

package botwatcher

import (
	"context"
	"os"
	"os/exec"
	"time"
)

func openFileNonBlocking(path string) (*os.File, error) {
	return os.Open(path)
}

func buildShellCommand(ctx context.Context, command string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "cmd", "/C", command)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
