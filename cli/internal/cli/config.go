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

// Config is the CLI's local configuration (stored with mode 0600).
type Config struct {
	ControlPlaneURL string   `json:"control_plane_url,omitempty"`
	Token           string   `json:"token,omitempty"`
	Language        Language `json:"language,omitempty"`
}

type ConfigPathError struct{ Reason string }

func (e *ConfigPathError) Error() string {
	return "cannot determine CLI config path: " + e.Reason + " (use --config or PODGENTS_CLI_CONFIG)"
}

// ConfigPath resolves PODGENTS_CLI_CONFIG > XDG_CONFIG_HOME > HOME > USERPROFILE.
func ConfigPath(env func(string) string) (string, error) {
	if env != nil {
		if value := strings.TrimSpace(env("PODGENTS_CLI_CONFIG")); value != "" {
			return value, nil
		}
		if xdg := strings.TrimSpace(env("XDG_CONFIG_HOME")); xdg != "" {
			return filepath.Join(xdg, "podgents", "cli.json"), nil
		}
		if home := strings.TrimSpace(env("HOME")); home != "" {
			return filepath.Join(home, ".config", "podgents", "cli.json"), nil
		}
		if profile := strings.TrimSpace(env("USERPROFILE")); profile != "" {
			return filepath.Join(profile, ".config", "podgents", "cli.json"), nil
		}
		return "", &ConfigPathError{Reason: "HOME is not set"}
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", &ConfigPathError{Reason: "HOME is not set"}
	}
	return filepath.Join(strings.TrimSpace(home), ".config", "podgents", "cli.json"), nil
}

func checkRegularConfigFile(path, action string) (bool, error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, &ConfigError{Err: fmt.Errorf("%s cli config: %w", action, err)}
	case info.Mode()&os.ModeSymlink != 0:
		return false, &ConfigError{Err: fmt.Errorf("cli config %s is a symlink; refusing to %s", path, action)}
	case !info.Mode().IsRegular():
		return false, &ConfigError{Err: fmt.Errorf("cli config %s is not a regular file", path)}
	}
	return true, nil
}

// LoadConfig reads the config file, refusing symlinks and non-regular files.
func LoadConfig(path string) (Config, error) {
	exists, err := checkRegularConfigFile(path, "follow")
	if err != nil || !exists {
		return Config{}, err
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

// SaveConfig writes the config atomically with mode 0600 inside a 0700 directory.
func SaveConfig(path string, cfg Config) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return &ConfigError{Err: fmt.Errorf("create config dir: %w", err)}
	}
	if _, err := checkRegularConfigFile(path, "replace"); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(dir, ".cli-*.tmp")
	if err != nil {
		return &ConfigError{Err: fmt.Errorf("write cli config: %w", err)}
	}
	tempPath := temporary.Name()
	fail := func(op string, err error) error {
		_ = temporary.Close()
		_ = os.Remove(tempPath)
		return &ConfigError{Err: fmt.Errorf("%s cli config: %w", op, err)}
	}
	if err := temporary.Chmod(0o600); err != nil {
		return fail("chmod", err)
	}
	if _, err := temporary.Write(append(data, '\n')); err != nil {
		return fail("write", err)
	}
	if err := temporary.Sync(); err != nil {
		return fail("sync", err)
	}
	if err := temporary.Close(); err != nil {
		_ = os.Remove(tempPath)
		return &ConfigError{Err: fmt.Errorf("close cli config: %w", err)}
	}
	if err := os.Rename(tempPath, path); err != nil {
		_ = os.Remove(tempPath)
		return &ConfigError{Err: fmt.Errorf("replace cli config: %w", err)}
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return &ConfigError{Err: fmt.Errorf("chmod cli config: %w", err)}
	}
	return nil
}

// Endpoint is the control-plane URL and token used by a command.
type Endpoint struct{ URL, Token string }

// ResolveEndpoint selects URL (--server > PODGENTS_SERVER > config) and token (PODGENTS_TOKEN > config).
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

func (c Config) Redacted() map[string]any {
	return map[string]any{"control_plane_url": c.ControlPlaneURL, "token_configured": c.Token != "", "language": c.Language}
}
