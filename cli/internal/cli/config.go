package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Config is the CLI's local configuration. The token is stored only in a local file (0600) and never written to logs or stdout.
type Config struct {
	ControlPlaneURL string   `json:"control_plane_url,omitempty"`
	Token           string   `json:"token,omitempty"`
	Language        Language `json:"language,omitempty"`
}

// ConfigPathError reports that a safe config location cannot be determined.
//
// There is no fallback to os.TempDir(): predictable filenames in a shared temp
// directory can be pre-created as symlinks to overwrite or read the token.
// Without HOME it fails so the user must pass --config explicitly.
type ConfigPathError struct{ Reason string }

func (e *ConfigPathError) Error() string {
	return "cannot determine CLI config path: " + e.Reason + " (use --config or PODGENTS_CLI_CONFIG)"
}

// ConfigPath returns the CLI config file location: PODGENTS_CLI_CONFIG first,
// then the XDG config directory, then HOME. It returns an error when no unique,
// user-owned location is available and never writes to a shared directory.
func ConfigPath(env func(string) string) (string, error) {
	if env != nil {
		if value := strings.TrimSpace(env("PODGENTS_CLI_CONFIG")); value != "" {
			return value, nil
		}
		if xdg := strings.TrimSpace(env("XDG_CONFIG_HOME")); xdg != "" {
			return filepath.Join(xdg, "podgents", "cli.json"), nil
		}
	}
	home := ""
	if env != nil {
		// When the caller supplies an env function, use it exclusively (os.Getenv in
		// production, fully isolated in tests) and never fall back to the process HOME;
		// otherwise the "unset" case cannot be exercised.
		home = strings.TrimSpace(env("HOME"))
	} else {
		resolved, err := os.UserHomeDir()
		if err != nil {
			return "", &ConfigPathError{Reason: "HOME is not set"}
		}
		home = strings.TrimSpace(resolved)
	}
	if home == "" {
		return "", &ConfigPathError{Reason: "HOME is not set"}
	}
	return filepath.Join(home, ".config", "podgents", "cli.json"), nil
}

// LoadConfig reads the config and returns an empty config when the file is missing.
// It refuses to read symlinks or non-regular files to avoid being tricked into
// reading arbitrary files.
func LoadConfig(path string) (Config, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Config{}, nil
	case err != nil:
		return Config{}, &ConfigError{Err: fmt.Errorf("read cli config: %w", err)}
	case info.Mode()&os.ModeSymlink != 0:
		return Config{}, &ConfigError{Err: fmt.Errorf("cli config %s is a symlink; refusing to follow", path)}
	case !info.Mode().IsRegular():
		return Config{}, &ConfigError{Err: fmt.Errorf("cli config %s is not a regular file", path)}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, &ConfigError{Err: fmt.Errorf("read cli config: %w", err)}
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, &ConfigError{Err: fmt.Errorf("parse cli config %s: %w", path, err)}
	}
	return cfg, nil
}

// SaveConfig writes the config atomically with mode 0600: CreateTemp in the same
// directory, then fsync and rename; the directory is 0700. If the target already
// exists, it must not be a symlink (rename would replace the link itself, but
// rejecting up front makes a symlink attack fail explicitly).
func SaveConfig(path string, cfg Config) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return &ConfigError{Err: fmt.Errorf("create config dir: %w", err)}
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return &ConfigError{Err: fmt.Errorf("cli config %s is a symlink; refusing to replace", path)}
		}
		if !info.Mode().IsRegular() {
			return &ConfigError{Err: fmt.Errorf("cli config %s is not a regular file", path)}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return &ConfigError{Err: fmt.Errorf("stat cli config: %w", err)}
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temporary, err := os.CreateTemp(dir, ".cli-*.tmp")
	if err != nil {
		return &ConfigError{Err: fmt.Errorf("write cli config: %w", err)}
	}
	temporaryPath := temporary.Name()
	cleanup := func() {
		_ = temporary.Close()
		_ = os.Remove(temporaryPath)
	}
	if err := temporary.Chmod(0o600); err != nil {
		cleanup()
		return &ConfigError{Err: fmt.Errorf("chmod cli config: %w", err)}
	}
	if _, err := temporary.Write(data); err != nil {
		cleanup()
		return &ConfigError{Err: fmt.Errorf("write cli config: %w", err)}
	}
	if err := temporary.Sync(); err != nil {
		cleanup()
		return &ConfigError{Err: fmt.Errorf("sync cli config: %w", err)}
	}
	if err := temporary.Close(); err != nil {
		_ = os.Remove(temporaryPath)
		return &ConfigError{Err: fmt.Errorf("close cli config: %w", err)}
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		_ = os.Remove(temporaryPath)
		return &ConfigError{Err: fmt.Errorf("replace cli config: %w", err)}
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return &ConfigError{Err: fmt.Errorf("chmod cli config: %w", err)}
	}
	return nil
}

// Endpoint is the control-plane URL and token used by this command.
type Endpoint struct {
	URL   string
	Token string
}

// ResolveEndpoint selects the control plane as explicit --server > PODGENTS_SERVER
// > local config, and the token as PODGENTS_TOKEN > local config. The token is
// never printed or written to logs.
func ResolveEndpoint(flagServer string, cfg Config, env func(string) string) Endpoint {
	endpoint := Endpoint{URL: strings.TrimRight(strings.TrimSpace(cfg.ControlPlaneURL), "/"), Token: cfg.Token}
	if env != nil {
		if value := strings.TrimRight(strings.TrimSpace(env("PODGENTS_SERVER")), "/"); value != "" {
			endpoint.URL = value
		}
		if value := strings.TrimSpace(env("PODGENTS_TOKEN")); value != "" {
			endpoint.Token = value
		}
	}
	if value := strings.TrimRight(strings.TrimSpace(flagServer), "/"); value != "" {
		endpoint.URL = value
	}
	return endpoint
}

// Redacted returns a config summary safe to display.
func (c Config) Redacted() map[string]any {
	return map[string]any{
		"control_plane_url": c.ControlPlaneURL,
		"token_configured":  c.Token != "",
		"language":          c.Language,
	}
}
