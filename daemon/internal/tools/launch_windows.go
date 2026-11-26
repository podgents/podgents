//go:build windows

package tools

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// PrepareLaunch adapts a tool launch for Windows. npm installs CLIs as .cmd batch shims, which
// CreateProcess cannot start directly, so they run through cmd.exe with an explicit command
// line. cmd.exe re-parses that line with its own quoting and expansion rules; arguments it would
// reinterpret are refused before launch instead of being passed with a different meaning.
func PrepareLaunch(command *exec.Cmd, args []string) error {
	if command == nil || len(args) == 0 {
		return nil
	}
	extension := strings.ToLower(filepath.Ext(args[0]))
	if extension != ".cmd" && extension != ".bat" {
		return nil
	}
	for _, arg := range args {
		if problem := unsafeBatchArgument(arg); problem != "" {
			return fmt.Errorf("%w: %s is a batch shim and an argument contains %s",
				ErrUnsafeBatchArgument, filepath.Base(args[0]), problem)
		}
	}
	interpreter := strings.TrimSpace(os.Getenv("COMSPEC"))
	if interpreter == "" {
		resolved, err := exec.LookPath("cmd.exe")
		if err != nil {
			return fmt.Errorf("find the Windows command interpreter: %w", err)
		}
		interpreter = resolved
	}
	command.Path = interpreter
	command.Args = []string{interpreter}
	command.SysProcAttr = &syscall.SysProcAttr{CmdLine: batchCommandLine(interpreter, args)}
	return nil
}

// unsafeBatchArgument names the first character class cmd.exe would not pass through as-is.
// Newlines separate commands, quotes break argument grouping, and percent starts expansion.
// Command separators only matter when the argument stays unquoted: syscall.EscapeArg wraps a
// value in quotes only when it contains a space or tab, and cmd.exe treats separators inside
// quotes literally.
func unsafeBatchArgument(value string) string {
	switch {
	case strings.ContainsAny(value, "\r\n"):
		return "a line break"
	case strings.ContainsRune(value, '"'):
		return "a double quote"
	case strings.ContainsRune(value, '%'):
		return "a percent sign"
	case strings.ContainsRune(value, '^'):
		return "a caret"
	case strings.ContainsAny(value, "&|<>()") && !strings.ContainsAny(value, " \t"):
		return "a command separator"
	}
	return ""
}

// batchCommandLine renders `cmd.exe /d /s /c ""shim" "arg" …"`: /s makes cmd.exe strip only
// the outer quote pair, while each part is quoted for its own parser.
func batchCommandLine(interpreter string, args []string) string {
	parts := make([]string, len(args))
	for index, arg := range args {
		parts[index] = syscall.EscapeArg(arg)
	}
	return syscall.EscapeArg(interpreter) + ` /d /s /c "` + strings.Join(parts, " ") + `"`
}
