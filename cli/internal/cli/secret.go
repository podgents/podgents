package cli

import (
	"fmt"
	"io"
	"os"
	"strings"
)

// SecretError carries a usage error for secret-channel validation failures (exit 2).
type SecretError struct{ Usage *UsageError }

func (e *SecretError) Error() string { return e.Usage.Error() }

// SecretSources holds the three mutually exclusive secret input channels.
type SecretSources struct {
	Stdin     bool
	File, Env string
}

func (s SecretSources) Count() int {
	n := 0
	if s.Stdin {
		n++
	}
	if s.File != "" {
		n++
	}
	if s.Env != "" {
		n++
	}
	return n
}

// ReadSecret reads a secret from stdin, a 0600 regular file, or an env var.
func ReadSecret(sources SecretSources, label string, stdin io.Reader, getenv func(string) string) (string, error) {
	switch sources.Count() {
	case 0:
		return "", &SecretError{Usage: usageError("cli.usage", "secret_channel_required", map[string]any{"field": label})}
	case 1:
	default:
		return "", &SecretError{Usage: usageError("cli.usage", "secret_channel_conflict", map[string]any{"field": label})}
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
		if raw = getenv(sources.Env); raw == "" {
			return "", &SecretError{Usage: usageError("cli.usage", "secret_env_empty", map[string]any{"field": label, "env": sources.Env})}
		}
	}
	value := strings.TrimRight(raw, "\r\n")
	if strings.TrimSpace(value) == "" {
		return "", &SecretError{Usage: usageError("cli.usage", "secret_empty", map[string]any{"field": label})}
	}
	return value, nil
}

func readSecretFile(path, label string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", &LocalError{Err: fmt.Errorf("read %s file: %w", label, err)}
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", &SecretError{Usage: usageError("cli.usage", "secret_file_symlink", map[string]any{"field": label, "path": path})}
	}
	if !info.Mode().IsRegular() {
		return "", &SecretError{Usage: usageError("cli.usage", "secret_file_not_regular", map[string]any{"field": label, "path": path})}
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", &SecretError{Usage: usageError("cli.usage", "secret_file_permissions", map[string]any{"field": label, "path": path, "mode": fmt.Sprintf("%04o", info.Mode().Perm())})}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", &LocalError{Err: fmt.Errorf("read %s file: %w", label, err)}
	}
	return string(data), nil
}
