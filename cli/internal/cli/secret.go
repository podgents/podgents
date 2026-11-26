package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// Secret input channels.
//
// Rules:
//   - Secrets come only from stdin, a file, an environment variable, or a no-echo TTY prompt; **never from argv**.
//   - `--secret-file` requires a regular file with mode 0600 owned by the current user, and rejects symlinks.
//   - With no TTY and no channel given, fail with a usage error (exit 2) instead of silently waiting on stdin.
//   - Secret values never appear in error details, logs, or JSON output.

// SecretError carries a usage error that can be shown to the user (exit 2).
type SecretError struct {
	Usage *UsageError
}

func (e *SecretError) Error() string { return e.Usage.Error() }

// SecretSources holds the three secret sources for one command. They are mutually exclusive.
type SecretSources struct {
	Stdin bool
	File  string
	Env   string
}

// Count returns the number of declared sources.
func (s SecretSources) Count() int {
	count := 0
	if s.Stdin {
		count++
	}
	if s.File != "" {
		count++
	}
	if s.Env != "" {
		count++
	}
	return count
}

// ReadSecret reads the secret from its source. label is used only in error details (e.g. "password") and never includes the value.
func ReadSecret(sources SecretSources, label string, stdin io.Reader, getenv func(string) string) (string, error) {
	switch sources.Count() {
	case 0:
		return "", &SecretError{Usage: usageError("cli.usage", "secret_channel_required", map[string]any{
			"field": label,
		})}
	case 1:
	default:
		return "", &SecretError{Usage: usageError("cli.usage", "secret_channel_conflict", map[string]any{
			"field": label,
		})}
	}
	var raw string
	switch {
	case sources.Stdin:
		data, err := io.ReadAll(io.LimitReader(stdin, 8<<10))
		if err != nil {
			return "", &LocalError{Err: fmt.Errorf("read %s from stdin: %w", label, err)}
		}
		raw = string(data)
	case sources.File != "":
		data, err := readSecretFile(sources.File, label)
		if err != nil {
			return "", err
		}
		raw = data
	default:
		raw = getenv(sources.Env)
		if raw == "" {
			return "", &SecretError{Usage: usageError("cli.usage", "secret_env_empty", map[string]any{
				"field": label, "env": sources.Env,
			})}
		}
	}
	// File and stdin input often end with a newline; trim trailing newlines but keep inner whitespace.
	value := strings.TrimRight(raw, "\r\n")
	if strings.TrimSpace(value) == "" {
		return "", &SecretError{Usage: usageError("cli.usage", "secret_empty", map[string]any{"field": label})}
	}
	return value, nil
}

// readSecretFile reads regular files only: it rejects symlinks, permissions other than 0600, and non-regular types.
func readSecretFile(path, label string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", &LocalError{Err: fmt.Errorf("read %s file: %w", label, err)}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", &SecretError{Usage: usageError("cli.usage", "secret_file_symlink", map[string]any{
			"field": label, "path": path,
		})}
	}
	if !info.Mode().IsRegular() {
		return "", &SecretError{Usage: usageError("cli.usage", "secret_file_not_regular", map[string]any{
			"field": label, "path": path,
		})}
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", &SecretError{Usage: usageError("cli.usage", "secret_file_permissions", map[string]any{
			"field": label, "path": path, "mode": fmt.Sprintf("%04o", info.Mode().Perm()),
		})}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", &LocalError{Err: fmt.Errorf("read %s file: %w", label, err)}
	}
	return string(data), nil
}
