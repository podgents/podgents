//go:build windows

package botwatcher

import (
	"context"
	"os/exec"
	"time"
)

func buildShellCommand(ctx context.Context, command string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "cmd", "/C", command)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
