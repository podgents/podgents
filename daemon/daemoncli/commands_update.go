package daemoncli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/podgents/podgents/daemon/internal/config"
	"github.com/podgents/podgents/daemon/internal/selfupdate"
	"github.com/podgents/podgents/daemon/internal/service"
)

// runUpdate is the entry point for local update policy and state (no control-plane operations).
//
// Usage:
//
//	podgents daemon update status
//	podgents daemon update policy --mode auto|notify|off
//
// The policy is written back to daemon.yaml (atomic replace), never as an in-memory-only
// change: it must survive a restart, or upgrade behavior drifts across restarts.
func runUpdate(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: podgents daemon update status | policy --mode auto|notify|off [--config <path>]")
	}
	action := args[0]
	flags := flag.NewFlagSet("update "+action, flag.ContinueOnError)
	configPath := flags.String("config", config.DefaultConfigPath(), "path to daemon config YAML")
	dataDir := flags.String("data-dir", "", "daemon data dir (overrides config)")
	mode := flags.String("mode", "", "update policy: auto, notify or off")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	cfg, _, err := loadConfig(*configPath, *dataDir)
	if err != nil {
		return err
	}
	statePath := filepath.Join(cfg.DataDir, "bin", "state.json")
	controller := selfupdate.New(selfupdate.Options{
		DataDir:        cfg.DataDir,
		StatePath:      statePath,
		Policy:         cfg.Update,
		RunningVersion: version,
	})
	switch action {
	case "status":
		result := controller.Describe()
		result["config"] = *configPath
		writeJSON(result)
		return nil
	case "policy":
		target := strings.ToLower(strings.TrimSpace(*mode))
		switch target {
		case config.UpdateModeAuto, config.UpdateModeNotify, config.UpdateModeOff:
		default:
			return fmt.Errorf("--mode must be auto, notify or off (got %q)", *mode)
		}
		if target == config.UpdateModeAuto && runtime.GOOS == "windows" {
			return errors.New("Windows 安装使用固定二进制，不支持自动更新：请替换二进制后重启服务")
		}
		if err := writeUpdatePolicy(*configPath, target); err != nil {
			return err
		}
		writeJSON(map[string]any{"updated": true, "mode": target, "config": *configPath,
			"note": "Daemon 重启或下一次配置加载后生效"})
		return nil
	default:
		return fmt.Errorf("unknown update action %q (expected status or policy)", action)
	}
}

// writeUpdatePolicy atomically rewrites daemon.yaml, changing only the update.mode line
// (other content and comments preserved).
func writeUpdatePolicy(path, mode string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		data = nil
	}
	text := string(data)
	if strings.TrimSpace(text) == "" {
		text = "update:\n  mode: " + mode + "\n"
	} else if !strings.Contains(text, "update:") {
		text = strings.TrimRight(text, "\n") + "\n\nupdate:\n  mode: " + mode + "\n"
	} else {
		lines := strings.Split(text, "\n")
		inUpdate := false
		replaced := false
		for index, line := range lines {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "update:") && !strings.HasPrefix(trimmed, "update_") {
				inUpdate = true
				continue
			}
			if inUpdate {
				if strings.HasPrefix(trimmed, "mode:") {
					indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
					lines[index] = indent + "mode: " + mode
					replaced = true
					break
				}
				if trimmed != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") {
					// Leaving the update section: insert a mode line at its end.
					lines = append(lines[:index], append([]string{"  mode: " + mode}, lines[index:]...)...)
					replaced = true
					break
				}
			}
		}
		if !replaced {
			lines = append(lines, "  mode: "+mode)
		}
		text = strings.Join(lines, "\n")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	// Preserve the original file mode: a system install's daemon.yaml is written by root
	// and read by the service account (0644), so overwriting with 0600 would make the next
	// service start fail with "permission denied". New files are created 0644; the config
	// itself holds no tokens (those live in data_dir/registrations.json, 0600).
	fileMode := os.FileMode(0o644)
	if info, err := os.Stat(path); err == nil {
		fileMode = info.Mode().Perm()
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, []byte(text), fileMode); err != nil {
		return err
	}
	if err := os.Chmod(temp, fileMode); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return os.Rename(temp, path)
}

// bootstrapManaged initializes the version selector needed for managed upgrades.
//
// It does two things: copy the current binary into versions/ as the "current version",
// then write the initial state.json. An existing selector is never overwritten — that
// would wipe the rollback target and quarantine list.
func bootstrapManaged(dataDir, runningVersion, executable string, withInfra bool) error {
	dir := filepath.Join(dataDir, "bin", "versions", selfupdate.NormalizeVersionName(runningVersion)+"-initial")
	dest := filepath.Join(dir, "podgents")
	statePath := filepath.Join(dataDir, "bin", "state.json")
	infraStatePath := service.ManagedInfraStatePath(dataDir)

	// Leave an existing selector untouched: a reinstall must not wipe the rollback target and quarantine list.
	needMain := !exists(statePath)
	needInfra := withInfra && !exists(infraStatePath)
	if !needMain && !needInfra {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create managed version dir: %w", err)
	}
	if !exists(dest) {
		if err := copyExecutable(executable, dest); err != nil {
			return fmt.Errorf("stage current binary: %w", err)
		}
	}
	if needMain {
		if err := selfupdate.InitializeState(statePath, dest); err != nil {
			return fmt.Errorf("initialize update state: %w", err)
		}
	}
	if needInfra {
		// Both units share one versions/: before the first activation they point at the
		// same binary; during upgrades their selectors advance independently, each
		// rolling back on its own failure.
		if err := selfupdate.InitializeState(infraStatePath, dest); err != nil {
			return fmt.Errorf("initialize privileged executor update state: %w", err)
		}
	}
	return nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func copyExecutable(source, dest string) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	temp := dest + ".tmp"
	output, err := os.OpenFile(temp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(output, input); err != nil {
		_ = output.Close()
		_ = os.Remove(temp)
		return err
	}
	if err := output.Sync(); err != nil {
		_ = output.Close()
		_ = os.Remove(temp)
		return err
	}
	if err := output.Close(); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return os.Rename(temp, dest)
}
