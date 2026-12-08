package vdesktop

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// EnsureShim installs or updates the `vdesktop` executable link inside dir so agent runs can
// invoke `vdesktop desktop|browser|run|status|copy-in|copy-out` alongside host `agent-desktop`.
func EnsureShim(dir, executable string) (string, error) {
	if strings.TrimSpace(dir) == "" || strings.TrimSpace(executable) == "" {
		return "", errors.New("shim directory and executable are required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	target := shimPath(dir)
	if execInfo, err := os.Stat(executable); err == nil {
		if targetInfo, tErr := os.Stat(target); tErr == nil && os.SameFile(execInfo, targetInfo) {
			return dir, nil
		}
	}
	_ = os.Remove(target)
	if runtime.GOOS == "windows" {
		if err := os.Link(executable, target); err == nil {
			return dir, nil
		}
		return dir, copyLocalFile(executable, target)
	}
	if err := os.Symlink(executable, target); err != nil {
		return "", err
	}
	return dir, nil
}

// RemoveShim removes the `vdesktop` link inside dir when the virtual desktop is disabled.
func RemoveShim(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	_ = os.Remove(shimPath(dir))
}

func shimPath(dir string) string {
	name := "vdesktop"
	if runtime.GOOS == "windows" {
		name = "vdesktop.exe"
	}
	return filepath.Join(dir, name)
}
