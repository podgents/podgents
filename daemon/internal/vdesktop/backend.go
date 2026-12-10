package vdesktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// ProbeResult describes whether a virtual desktop backend can run on the current host.
type ProbeResult struct {
	Backend       string `json:"backend"`
	Supported     bool   `json:"supported"`
	Available     bool   `json:"available"`
	NeedsDownload bool   `json:"needs_download,omitempty"`
	CanSetup      bool   `json:"can_setup,omitempty"`
	MissingReason string `json:"missing_reason,omitempty"`
	Detail        string `json:"detail,omitempty"`
}

// SetupError carries a stable machine-readable reason when automated backend setup pauses or fails.
type SetupError struct {
	Reason string
	Detail string
	Err    error
}

func (e *SetupError) Error() string {
	if e.Detail != "" {
		return fmt.Sprintf("%s: %s", e.Reason, e.Detail)
	}
	if e.Err != nil {
		return fmt.Sprintf("%s: %v", e.Reason, e.Err)
	}
	return e.Reason
}

func (e *SetupError) Unwrap() error { return e.Err }

// SetupBackend is optionally implemented by backends that can automatically install,
// start, upgrade, or repair host runtime prerequisites when invoked by the user.
type SetupBackend interface {
	Setup(ctx context.Context, onProgress func(Progress)) error
}

// Progress reports incremental preparation progress (runtime download or image pull).
type Progress struct {
	Phase   string `json:"phase"`   // "runtime" | "image" | "ready"
	Percent int    `json:"percent"` // 0..100
	Detail  string `json:"detail,omitempty"`
}

// Instance holds runtime coordinates for a live virtual desktop returned by Backend.Start.
type Instance struct {
	Backend        string
	StreamPort     int
	StreamToken    string
	Display        string
	PID            int
	AuxPIDs        []int
	DBusAddress    string
	ATSPIAddress   string
	HomeDir        string
	RuntimeDir     string
	InstanceID     string
	ImageDigest    string
	WorkspaceMount string
}

// ExecOptions configures one command executed inside the virtual desktop.
type ExecOptions struct {
	WorkDir string
	Env     []string
	Stdin   io.Reader
	Stdout  io.Writer
	Stderr  io.Writer
}

// ExecResult reports the command exit code after completion.
type ExecResult struct {
	ExitCode int `json:"exit_code"`
}

// Backend manages one virtual desktop isolation engine (xvfb, boxlite, or docker).
type Backend interface {
	Name() string
	Probe(ctx context.Context) ProbeResult
	EnsurePrepared(ctx context.Context, spec Spec, onProgress func(Progress)) error
	Start(ctx context.Context, spec Spec, workspaceMount string) (Instance, error)
	Stop(ctx context.Context, st State) error
	Reset(ctx context.Context, st State) error
	IsRunning(ctx context.Context, st State) bool
	Exec(ctx context.Context, st State, argv []string, opts ExecOptions) (ExecResult, error)
	CopyIn(ctx context.Context, st State, hostPath, guestPath string) error
	CopyOut(ctx context.Context, st State, guestPath, hostPath string) error
}

// PlatformBackendOrder returns candidate backend names ordered from lightest/default to fallback.
func PlatformBackendOrder(goos, goarch string) []string {
	switch goos {
	case "linux":
		return []string{v1.VirtualDesktopBackendXvfb, v1.VirtualDesktopBackendBoxLite, v1.VirtualDesktopBackendDocker}
	case "darwin":
		if goarch == "arm64" {
			return []string{v1.VirtualDesktopBackendBoxLite, v1.VirtualDesktopBackendDocker}
		}
		return []string{v1.VirtualDesktopBackendDocker}
	case "windows":
		return []string{v1.VirtualDesktopBackendDocker}
	default:
		return nil
	}
}

// SelectBackend picks the active backend given OS/arch, user preference, and probe results.
// When none can run, it returns an actionable error reason code.
func SelectBackend(goos, goarch, preferred string, probes map[string]ProbeResult) (selected string, supported []string, errReason string) {
	order := PlatformBackendOrder(goos, goarch)
	for _, name := range order {
		if p, ok := probes[name]; ok && p.Supported {
			supported = append(supported, name)
		}
	}
	if len(order) == 0 {
		return "", nil, "unsupported_platform"
	}

	if preferred != "" && preferred != v1.VirtualDesktopBackendAuto {
		p, ok := probes[preferred]
		if !ok || !p.Supported {
			return "", supported, "backend_unsupported"
		}
		if p.Available || p.NeedsDownload {
			return preferred, supported, ""
		}
		if p.MissingReason != "" {
			return "", supported, p.MissingReason
		}
		return "", supported, "backend_unavailable"
	}

	// Prefer immediately ready backends in platform priority order; allow downloadable BoxLite
	// on Apple Silicon macOS before falling back to Docker only when explicitly requested or ready.
	for _, name := range order {
		p, ok := probes[name]
		if !ok || !p.Supported {
			continue
		}
		if p.Available {
			return name, supported, ""
		}
		// On Apple Silicon macOS, BoxLite downloads cleanly without requiring Docker Desktop.
		if goos == "darwin" && goarch == "arm64" && name == v1.VirtualDesktopBackendBoxLite && p.NeedsDownload {
			return name, supported, ""
		}
	}
	for _, name := range order {
		p, ok := probes[name]
		if ok && p.Supported && p.NeedsDownload {
			return name, supported, ""
		}
	}

	// Surface the primary platform requirement when nothing is available.
	primary := probes[order[0]]
	if primary.MissingReason != "" {
		return "", supported, primary.MissingReason
	}
	switch goos {
	case "linux":
		return "", supported, "xvfb_required"
	case "darwin", "windows":
		return "", supported, "docker_required"
	default:
		return "", supported, "unsupported_platform"
	}
}

// allocateLoopbackPort finds an available TCP port bound to 127.0.0.1.
func allocateLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, fmt.Errorf("allocate loopback port: %w", err)
	}
	defer ln.Close()
	addr, ok := ln.Addr().(*net.TCPAddr)
	if !ok || addr.Port <= 0 {
		return 0, fmt.Errorf("unexpected loopback listener address %v", ln.Addr())
	}
	return addr.Port, nil
}

// instanceSlug returns a stable 12-character hex identifier derived from the daemon data dir.
func instanceSlug(dataDir string) string {
	clean := filepath.Clean(strings.TrimSpace(dataDir))
	sum := sha256.Sum256([]byte(clean))
	return hex.EncodeToString(sum[:6])
}
