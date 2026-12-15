package daemoncli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/podgents/podgents/daemon/internal/config"
	"github.com/podgents/podgents/daemon/internal/tools"
	"github.com/podgents/podgents/daemon/internal/vdesktop"
	"github.com/podgents/podgents/daemon/internal/x11stage"
)

// IsVDesktopShimInvocation reports whether this process was invoked via the injected `vdesktop` shim.
func IsVDesktopShimInvocation(argv0 string) bool {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(argv0)))
	return base == "vdesktop" || base == "vdesktop.exe"
}

// RunVDesktopShim executes the `vdesktop` command-line entry point and returns its process exit code.
func RunVDesktopShim(args []string) int {
	code, err := runVDesktop(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "vdesktop:", err)
		if code == 0 {
			return 1
		}
	}
	return code
}

func runX11Stage(args []string) error {
	fs := flag.NewFlagSet("x11stage", flag.ContinueOnError)
	displayName := fs.String("display", firstNonEmpty(os.Getenv("DISPLAY"), ":99"), "X11 display name")
	listenAddr := fs.String("listen", "127.0.0.1:17890", "HTTP/WebSocket listen address")
	tokenFile := fs.String("token-file", "", "file containing the bearer token")
	if err := fs.Parse(args); err != nil {
		return err
	}
	token := strings.TrimSpace(os.Getenv("VDESKTOP_STREAM_TOKEN"))
	if *tokenFile != "" {
		raw, err := os.ReadFile(*tokenFile)
		if err != nil {
			return fmt.Errorf("read token file: %w", err)
		}
		token = strings.TrimSpace(string(raw))
	}
	if token == "" {
		return errors.New("bearer token is required (--token-file or VDESKTOP_STREAM_TOKEN)")
	}
	disp, err := x11stage.OpenX11Display(*displayName)
	if err != nil {
		return err
	}
	defer disp.Close()

	srv := x11stage.NewServer(disp, token)
	defer srv.Close()

	httpSrv := &http.Server{
		Addr:              *listenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
	}()
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		return err
	}
	return nil
}

func runVDesktopCommand(args []string) error {
	tools.DefaultPathResolver().InheritProcessPath()
	code, err := runVDesktop(args)
	if err != nil {
		return err
	}
	if code != 0 {
		os.Exit(code)
	}
	return nil
}

func runVDesktop(args []string) (int, error) {
	configPath := firstNonEmpty(os.Getenv("PODGENTS_VIRTUAL_DESKTOP_CONFIG"), os.Getenv("PODGENTS_DAEMON_CONFIG"))
	dataDir := firstNonEmpty(os.Getenv("PODGENTS_VIRTUAL_DESKTOP_DATA_DIR"), os.Getenv("PODGENTS_DAEMON_DATA_DIR"))
	workspaceDir := strings.TrimSpace(os.Getenv("PODGENTS_VIRTUAL_DESKTOP_WORKSPACE"))
	mode := strings.ToLower(strings.TrimSpace(os.Getenv("PODGENTS_VIRTUAL_DESKTOP_MODE")))
	remoteServer := strings.TrimSpace(os.Getenv("PODGENTS_SERVER"))
	remoteWorkspace := strings.TrimSpace(os.Getenv("PODGENTS_WORKSPACE"))
	remoteAgent := strings.TrimSpace(os.Getenv("PODGENTS_VIRTUAL_DESKTOP_AGENT_ID"))

	// Parse leading flags before subcommand so command args stay untouched.
	for len(args) >= 1 && strings.HasPrefix(args[0], "--") {
		if args[0] == "--remote" {
			mode = "remote"
			args = args[1:]
			continue
		}
		if len(args) < 2 {
			break
		}
		switch args[0] {
		case "--config":
			configPath = args[1]
			args = args[2:]
		case "--data-dir":
			dataDir = args[1]
			args = args[2:]
		case "--workspace":
			workspaceDir = args[1]
			args = args[2:]
		case "--server":
			remoteServer = args[1]
			args = args[2:]
		case "--workspace-id":
			remoteWorkspace = args[1]
			args = args[2:]
		case "--agent":
			remoteAgent = args[1]
			args = args[2:]
		default:
			goto doneFlags
		}
	}
doneFlags:
	if len(args) == 0 {
		return 2, errors.New("expected subcommand: status, probe, setup, prepare, start, stop, restart, reset, release, config, desktop, browser, run, copy-in, copy-out")
	}
	sub := args[0]
	rest := args[1:]

	if mode == "remote" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()
		return runRemoteVDesktop(ctx, remoteVDesktopConfig{
			ServerURL:   remoteServer,
			Token:       os.Getenv("PODGENTS_TOKEN"),
			WorkspaceID: remoteWorkspace,
			AgentID:     remoteAgent,
			Stdin:       os.Stdin,
			Stdout:      os.Stdout,
			Stderr:      os.Stderr,
		}, sub, rest)
	}

	if configPath == "" && dataDir != "" {
		cand := filepath.Join(dataDir, "daemon.yaml")
		if _, err := os.Stat(cand); err == nil {
			configPath = cand
		}
	}
	cfg, _, err := loadConfig(configPath, dataDir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return 1, err
		}
		// Desktop runtimes store base settings in daemon.json, so daemon.yaml may not exist yet.
		// Fall back to defaults while preserving configPath for `vdesktop config --json` to create on demand.
		cfg, _, err = loadConfig("", dataDir)
		if err != nil {
			return 1, err
		}
	}
	if workspaceDir == "" {
		workspaceDir = cfg.WorkspaceRoot
	}
	selfBin, _ := os.Executable()
	mgr, err := vdesktop.NewManager(vdesktop.ManagerOptions{
		DataDir:        cfg.DataDir,
		WorkspaceMount: workspaceDir,
		Config:         cfg.VirtualDesktop,
		SelfBinary:     selfBin,
	})
	if err != nil {
		return 1, err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	emitProgress := func(p vdesktop.Progress) {
		line, _ := json.Marshal(map[string]any{
			"event":   "progress",
			"phase":   p.Phase,
			"percent": p.Percent,
			"detail":  p.Detail,
		})
		fmt.Println(string(line))
	}

	switch sub {
	case "status":
		st := mgr.Status(ctx)
		writeJSON(st.PublicStatus())
		return 0, nil
	case "probe":
		writeJSON(map[string]any{
			"status": mgr.PublicStatus(ctx),
			"probes": mgr.ProbeAll(ctx),
		})
		return 0, nil
	case "setup":
		stream := hasFlag(rest, "--stream")
		var cb func(vdesktop.Progress)
		if stream {
			cb = emitProgress
		}
		st, err := mgr.Setup(ctx, cb)
		if stream {
			line, _ := json.Marshal(map[string]any{"event": "status", "status": st.PublicStatus()})
			fmt.Println(string(line))
		} else {
			writeJSON(st.PublicStatus())
		}
		if err != nil {
			return 1, err
		}
		return 0, nil
	case "prepare":
		stream := hasFlag(rest, "--stream")
		pull := hasFlag(rest, "--pull")
		var cb func(vdesktop.Progress)
		if stream {
			cb = emitProgress
		}
		st, err := mgr.PrepareWithOptions(ctx, vdesktop.PrepareOptions{ForcePull: pull}, cb)
		if stream {
			line, _ := json.Marshal(map[string]any{"event": "status", "status": st.PublicStatus()})
			fmt.Println(string(line))
		} else {
			writeJSON(st.PublicStatus())
		}
		if err != nil {
			return 1, err
		}
		return 0, nil
	case "start":
		stream := hasFlag(rest, "--stream")
		pull := hasFlag(rest, "--pull")
		var cb func(vdesktop.Progress)
		if stream {
			cb = emitProgress
		}
		st, err := mgr.StartWithOptions(ctx, workspaceDir, vdesktop.PrepareOptions{ForcePull: pull}, cb)
		if stream {
			line, _ := json.Marshal(map[string]any{"event": "status", "status": st.PublicStatus()})
			fmt.Println(string(line))
		} else {
			writeJSON(st.PublicStatus())
		}
		if err != nil {
			return 1, err
		}
		return 0, nil
	case "stop":
		st, err := mgr.Stop(ctx)
		writeJSON(st.PublicStatus())
		if err != nil {
			return 1, err
		}
		return 0, nil
	case "restart":
		stream := hasFlag(rest, "--stream")
		pull := hasFlag(rest, "--pull")
		var cb func(vdesktop.Progress)
		if stream {
			cb = emitProgress
		}
		st, err := mgr.RestartWithOptions(ctx, workspaceDir, vdesktop.PrepareOptions{ForcePull: pull}, cb)
		if stream {
			line, _ := json.Marshal(map[string]any{"event": "status", "status": st.PublicStatus()})
			fmt.Println(string(line))
		} else {
			writeJSON(st.PublicStatus())
		}
		if err != nil {
			return 1, err
		}
		return 0, nil
	case "reset":
		st, err := mgr.Reset(ctx)
		writeJSON(st.PublicStatus())
		if err != nil {
			return 1, err
		}
		return 0, nil
	case "config":
		return runVDesktopConfig(ctx, configPath, cfg, rest, selfBin, workspaceDir)
	case "desktop":
		if len(rest) == 0 {
			return 2, errors.New("usage: vdesktop desktop <agent-desktop args...>")
		}
		res, err := mgr.Exec(ctx, append([]string{"agent-desktop"}, rest...), workspaceDir, vdesktop.ExecOptions{
			Stdin:  os.Stdin,
			Stdout: os.Stdout,
			Stderr: os.Stderr,
		})
		return res.ExitCode, err
	case "browser":
		if len(rest) == 0 {
			return 2, errors.New("usage: vdesktop browser <agent-browser args...>")
		}
		res, err := mgr.Exec(ctx, append([]string{"agent-browser"}, rest...), workspaceDir, vdesktop.ExecOptions{
			Stdin:  os.Stdin,
			Stdout: os.Stdout,
			Stderr: os.Stderr,
		})
		return res.ExitCode, err
	case "run":
		if len(rest) > 0 && rest[0] == "--" {
			rest = rest[1:]
		}
		if len(rest) == 0 {
			return 2, errors.New("usage: vdesktop run -- <command...>")
		}
		res, err := mgr.Exec(ctx, rest, workspaceDir, vdesktop.ExecOptions{
			Stdin:  os.Stdin,
			Stdout: os.Stdout,
			Stderr: os.Stderr,
		})
		return res.ExitCode, err
	case "copy-in":
		if len(rest) != 2 {
			return 2, errors.New("usage: vdesktop copy-in <host-path> <guest-path>")
		}
		if err := mgr.CopyIn(ctx, rest[0], rest[1], workspaceDir); err != nil {
			return 1, err
		}
		writeJSON(map[string]any{"ok": true})
		return 0, nil
	case "copy-out":
		if len(rest) != 2 {
			return 2, errors.New("usage: vdesktop copy-out <guest-path> <host-path>")
		}
		if err := mgr.CopyOut(ctx, rest[0], rest[1], workspaceDir); err != nil {
			return 1, err
		}
		writeJSON(map[string]any{"ok": true})
		return 0, nil
	default:
		return 2, fmt.Errorf("unknown vdesktop subcommand %q", sub)
	}
}

func runVDesktopConfig(ctx context.Context, configPath string, cfg config.Config, args []string, selfBin, workspaceDir string) (int, error) {
	if configPath == "" {
		configPath = filepath.Join(cfg.DataDir, "daemon.yaml")
	}
	spec, err := cfg.VirtualDesktop.Normalize()
	if err != nil {
		return 1, err
	}
	if len(args) == 0 {
		writeJSON(spec)
		return 0, nil
	}
	var patch struct {
		Enabled          *bool   `json:"enabled"`
		Backend          *string `json:"backend"`
		Resolution       *string `json:"resolution"`
		Profile          *string `json:"profile"`
		IdleSleepMinutes *int    `json:"idle_sleep_minutes"`
		MountWorkspace   *bool   `json:"mount_workspace"`
		Image            *string `json:"image"`
	}
	fs := flag.NewFlagSet("vdesktop config", flag.ContinueOnError)
	jsonFlag := fs.String("json", "", "JSON patch for virtual_desktop config")
	if err := fs.Parse(args); err != nil {
		return 2, err
	}
	if strings.TrimSpace(*jsonFlag) == "" {
		writeJSON(spec)
		return 0, nil
	}
	if err := json.Unmarshal([]byte(*jsonFlag), &patch); err != nil {
		return 2, fmt.Errorf("parse config patch: %w", err)
	}
	nextCfg := spec.ToConfig()
	// Keep image omitted on disk when it was not explicitly pinned so daemon upgrades pick up new defaults.
	if strings.TrimSpace(cfg.VirtualDesktop.Image) == "" {
		nextCfg.Image = ""
	}
	if patch.Enabled != nil {
		nextCfg.Enabled = *patch.Enabled
	}
	if patch.Backend != nil {
		nextCfg.Backend = *patch.Backend
	}
	if patch.Resolution != nil {
		nextCfg.Resolution = *patch.Resolution
	}
	if patch.Profile != nil {
		nextCfg.Profile = *patch.Profile
	}
	if patch.IdleSleepMinutes != nil {
		v := *patch.IdleSleepMinutes
		nextCfg.IdleSleepMinutes = &v
	}
	if patch.MountWorkspace != nil {
		v := *patch.MountWorkspace
		nextCfg.MountWorkspace = &v
	}
	if patch.Image != nil {
		nextCfg.Image = strings.TrimSpace(*patch.Image)
	}
	normalized, err := nextCfg.Normalize()
	if err != nil {
		return 2, err
	}
	persistedCfg := normalized.ToConfig()
	persistedCfg.Image = nextCfg.Image
	if err := patchYAMLVirtualDesktop(configPath, persistedCfg); err != nil {
		return 1, err
	}
	shimDir := filepath.Join(cfg.DataDir, "bin")
	if normalized.Enabled && selfBin != "" {
		_, _ = vdesktop.EnsureShim(shimDir, selfBin)
	} else {
		vdesktop.RemoveShim(shimDir)
	}
	mgr, err := vdesktop.NewManager(vdesktop.ManagerOptions{
		DataDir:        cfg.DataDir,
		WorkspaceMount: workspaceDir,
		Config:         normalized.ToConfig(),
		SelfBinary:     selfBin,
	})
	if err != nil {
		return 1, err
	}
	if !normalized.Enabled {
		st, _ := mgr.Stop(ctx)
		writeJSON(st.PublicStatus())
		return 0, nil
	}
	writeJSON(mgr.PublicStatus(ctx))
	return 0, nil
}

// patchYAMLVirtualDesktop updates only the virtual_desktop block of daemon.yaml, preserving unrelated keys.
func patchYAMLVirtualDesktop(path string, vd vdesktop.Config) error {
	doc := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		if err := yaml.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		if doc == nil {
			doc = map[string]any{}
		}
	}
	doc["virtual_desktop"] = vd
	out, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmpFile, err := os.CreateTemp(dir, filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmp)
		}
	}()
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if _, err := tmpFile.Write(out); err != nil {
		_ = tmpFile.Close()
		return err
	}
	if err := tmpFile.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func hasFlag(args []string, flagName string) bool {
	for _, a := range args {
		if a == flagName {
			return true
		}
	}
	return false
}
