package vdesktop

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

// XvfbBackend runs a native Linux isolated X11 virtual display with a private D-Bus session,
// optional AT-SPI registry, Fluxbox window manager, and loopback x11stage streamer.
type XvfbBackend struct {
	DataDir    string
	SelfBinary string
	GOOS       string
	LookPath   func(string) (string, error)
}

func (b *XvfbBackend) Name() string { return v1.VirtualDesktopBackendXvfb }

func (b *XvfbBackend) goos() string {
	if b.GOOS != "" {
		return b.GOOS
	}
	return runtime.GOOS
}

func (b *XvfbBackend) lookPath(name string) (string, error) {
	if b.LookPath != nil {
		return b.LookPath(name)
	}
	return exec.LookPath(name)
}

func (b *XvfbBackend) Probe(_ context.Context) ProbeResult {
	if b.goos() != "linux" {
		return ProbeResult{Backend: b.Name(), Supported: false}
	}
	if _, err := b.lookPath("Xvfb"); err != nil {
		return ProbeResult{
			Backend:       b.Name(),
			Supported:     true,
			Available:     false,
			MissingReason: "xvfb_required",
			Detail:        "Xvfb binary not found on PATH",
		}
	}
	return ProbeResult{Backend: b.Name(), Supported: true, Available: true}
}

func (b *XvfbBackend) EnsurePrepared(_ context.Context, _ Spec, onProgress func(Progress)) error {
	if p := b.Probe(context.Background()); !p.Available {
		return errors.New("Xvfb is not installed on this machine")
	}
	if onProgress != nil {
		onProgress(Progress{Phase: "ready", Percent: 100})
	}
	return nil
}

func (b *XvfbBackend) Start(ctx context.Context, spec Spec, workspaceMount string) (Instance, error) {
	xvfbPath, err := b.lookPath("Xvfb")
	if err != nil {
		return Instance{}, fmt.Errorf("xvfb_required: %w", err)
	}
	selfBin := strings.TrimSpace(b.SelfBinary)
	if selfBin == "" {
		selfBin, err = os.Executable()
		if err != nil {
			return Instance{}, fmt.Errorf("resolve daemon executable: %w", err)
		}
	}
	port, err := allocateLoopbackPort()
	if err != nil {
		return Instance{}, err
	}
	token, err := GenerateStreamToken()
	if err != nil {
		return Instance{}, err
	}
	displayNum, err := findFreeX11Display()
	if err != nil {
		return Instance{}, err
	}
	display := fmt.Sprintf(":%d", displayNum)

	root := RootDir(b.DataDir)
	homeDir := filepath.Join(root, "home")
	runtimeDir := filepath.Join(root, "run")
	desktopHome := filepath.Join(root, "agent-desktop")
	for _, dir := range []string{root, homeDir, runtimeDir, desktopHome} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return Instance{}, err
		}
	}
	tokenFile := filepath.Join(runtimeDir, "stream.token")
	if err := os.WriteFile(tokenFile, []byte(token), 0o600); err != nil {
		return Instance{}, err
	}

	var auxPIDs []int
	cleanup := func(mainPID int) {
		for i := len(auxPIDs) - 1; i >= 0; i-- {
			stopPID(auxPIDs[i])
		}
		if mainPID > 0 {
			stopPID(mainPID)
		}
	}

	screenSpec := fmt.Sprintf("%dx%dx24", spec.Width, spec.Height)
	xvfbCmd := exec.Command(xvfbPath, display, "-screen", "0", screenSpec, "-nolisten", "tcp", "-ac", "+extension", "XTEST")
	if err := xvfbCmd.Start(); err != nil {
		return Instance{}, fmt.Errorf("start Xvfb: %w", err)
	}
	xvfbPID := xvfbCmd.Process.Pid
	_ = xvfbCmd.Process.Release()

	sockPath := fmt.Sprintf("/tmp/.X11-unix/X%d", displayNum)
	if err := waitForFile(ctx, sockPath, 5*time.Second); err != nil {
		cleanup(xvfbPID)
		return Instance{}, fmt.Errorf("wait for Xvfb display %s: %w", display, err)
	}

	baseEnv := isolatedBaseEnv(display, homeDir, runtimeDir, desktopHome, "", "")

	// Start a private D-Bus session so AT-SPI stays isolated from the user's host desktop.
	dbusAddr := ""
	if dbusBin, err := b.lookPath("dbus-daemon"); err == nil {
		dbusCmd := exec.Command(dbusBin, "--session", "--nofork", "--nopidfile", "--print-address=1")
		dbusCmd.Env = baseEnv
		stdout, pErr := dbusCmd.StdoutPipe()
		if pErr == nil && dbusCmd.Start() == nil {
			auxPIDs = append(auxPIDs, dbusCmd.Process.Pid)
			lineCh := make(chan string, 1)
			go func() {
				sc := bufio.NewScanner(stdout)
				if sc.Scan() {
					lineCh <- strings.TrimSpace(sc.Text())
				}
			}()
			select {
			case addr := <-lineCh:
				dbusAddr = addr
			case <-time.After(2 * time.Second):
			}
			_ = dbusCmd.Process.Release()
		}
	}
	baseEnv = isolatedBaseEnv(display, homeDir, runtimeDir, desktopHome, dbusAddr, "")

	// Start AT-SPI accessibility bus launcher if installed.
	if launcher := findATSPILauncher(b.lookPath); launcher != "" && dbusAddr != "" {
		atspiCmd := exec.Command(launcher, "--launch-immediately")
		atspiCmd.Env = baseEnv
		if atspiCmd.Start() == nil {
			auxPIDs = append(auxPIDs, atspiCmd.Process.Pid)
			_ = atspiCmd.Process.Release()
		}
	}

	// Start lightweight MIT-licensed Fluxbox window manager when present.
	if wmBin, err := b.lookPath("fluxbox"); err == nil {
		wmCmd := exec.Command(wmBin)
		wmCmd.Env = baseEnv
		if wmCmd.Start() == nil {
			auxPIDs = append(auxPIDs, wmCmd.Process.Pid)
			_ = wmCmd.Process.Release()
		}
	}

	// Launch loopback x11stage through the daemon executable.
	stageArgs := x11StageArgs(selfBin, display, fmt.Sprintf("127.0.0.1:%d", port), tokenFile)
	stageCmd := exec.Command(selfBin, stageArgs...)
	stageCmd.Env = baseEnv
	if err := stageCmd.Start(); err != nil {
		cleanup(xvfbPID)
		return Instance{}, fmt.Errorf("start x11stage: %w", err)
	}
	auxPIDs = append(auxPIDs, stageCmd.Process.Pid)
	_ = stageCmd.Process.Release()

	if err := waitForStreamHealth(ctx, port, 5*time.Second); err != nil {
		cleanup(xvfbPID)
		return Instance{}, fmt.Errorf("wait for x11stage health: %w", err)
	}

	return Instance{
		Backend:        b.Name(),
		StreamPort:     port,
		StreamToken:    token,
		Display:        display,
		PID:            xvfbPID,
		AuxPIDs:        auxPIDs,
		DBusAddress:    dbusAddr,
		HomeDir:        homeDir,
		RuntimeDir:     runtimeDir,
		WorkspaceMount: workspaceMount,
	}, nil
}

func (b *XvfbBackend) Stop(_ context.Context, st State) error {
	for i := len(st.AuxPIDs) - 1; i >= 0; i-- {
		stopPID(st.AuxPIDs[i])
	}
	if st.PID > 0 {
		stopPID(st.PID)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if !isPIDAlive(st.PID) {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	for _, pid := range st.AuxPIDs {
		if isPIDAlive(pid) {
			killPID(pid)
		}
	}
	if isPIDAlive(st.PID) {
		killPID(st.PID)
	}
	return nil
}

func (b *XvfbBackend) Reset(ctx context.Context, st State) error {
	_ = b.Stop(ctx, st)
	root := RootDir(b.DataDir)
	for _, sub := range []string{"home", "run", "agent-desktop"} {
		_ = os.RemoveAll(filepath.Join(root, sub))
	}
	return nil
}

func (b *XvfbBackend) IsRunning(ctx context.Context, st State) bool {
	if st.PID <= 0 || !isPIDAlive(st.PID) {
		return false
	}
	_, ok := ProbeStreamHealth(ctx, st.StreamPort)
	return ok
}

func (b *XvfbBackend) Exec(ctx context.Context, st State, argv []string, opts ExecOptions) (ExecResult, error) {
	if len(argv) == 0 {
		return ExecResult{ExitCode: 2}, errors.New("command required")
	}
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	if opts.WorkDir != "" {
		cmd.Dir = opts.WorkDir
	} else if st.WorkspaceMount != "" {
		cmd.Dir = st.WorkspaceMount
	} else if st.HomeDir != "" {
		cmd.Dir = st.HomeDir
	}
	desktopHome := filepath.Join(RootDir(b.DataDir), "agent-desktop")
	cmd.Env = append(isolatedBaseEnv(st.Display, st.HomeDir, st.RuntimeDir, desktopHome, st.DBusAddress, st.ATSPIAddress), opts.Env...)
	cmd.Stdin = opts.Stdin
	cmd.Stdout = opts.Stdout
	cmd.Stderr = opts.Stderr
	err := cmd.Run()
	if err == nil {
		return ExecResult{ExitCode: 0}, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return ExecResult{ExitCode: exitErr.ExitCode()}, nil
	}
	return ExecResult{ExitCode: 1}, err
}

func (b *XvfbBackend) CopyIn(_ context.Context, st State, hostPath, guestPath string) error {
	target := resolveGuestPath(st.HomeDir, guestPath)
	return copyLocalFile(hostPath, target)
}

func (b *XvfbBackend) CopyOut(_ context.Context, st State, guestPath, hostPath string) error {
	src := resolveGuestPath(st.HomeDir, guestPath)
	return copyLocalFile(src, hostPath)
}

func x11StageArgs(selfBin, display, listen, tokenFile string) []string {
	base := strings.ToLower(filepath.Base(selfBin))
	args := []string{"x11stage", "--display", display, "--listen", listen, "--token-file", tokenFile}
	if base == "podgents" || base == "podgents.exe" {
		return append([]string{"daemon"}, args...)
	}
	return args
}

func isolatedBaseEnv(display, homeDir, runtimeDir, desktopHome, dbusAddr, atspiAddr string) []string {
	env := make([]string, 0, len(os.Environ())+8)
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		switch key {
		case "DISPLAY", "WAYLAND_DISPLAY", "DBUS_SESSION_BUS_ADDRESS", "AT_SPI_BUS_ADDRESS",
			"XDG_RUNTIME_DIR", "HOME", "AGENT_DESKTOP_HOME", "AGENT_DESKTOP_SESSION", "AGENT_BROWSER_NAMESPACE":
			continue
		default:
			env = append(env, entry)
		}
	}
	env = append(env,
		"DISPLAY="+display,
		"HOME="+homeDir,
		"XDG_RUNTIME_DIR="+runtimeDir,
		"AGENT_DESKTOP_HOME="+desktopHome,
		"AGENT_BROWSER_NAMESPACE=podgents-vdesktop",
		"GTK_MODULES=gail:atk-bridge",
		"QT_ACCESSIBILITY=1",
		"ACCESSIBILITY_ENABLED=1",
	)
	if dbusAddr != "" {
		env = append(env, "DBUS_SESSION_BUS_ADDRESS="+dbusAddr)
	}
	if atspiAddr != "" {
		env = append(env, "AT_SPI_BUS_ADDRESS="+atspiAddr)
	}
	return env
}

func findFreeX11Display() (int, error) {
	for n := 90; n <= 149; n++ {
		sock := fmt.Sprintf("/tmp/.X11-unix/X%d", n)
		lock := fmt.Sprintf("/tmp/.X%d-lock", n)
		if _, err := os.Stat(sock); os.IsNotExist(err) {
			if _, lErr := os.Stat(lock); os.IsNotExist(lErr) {
				return n, nil
			}
		}
	}
	return 0, errors.New("no free X11 display number available in :90..:149")
}

func findATSPILauncher(lookPath func(string) (string, error)) string {
	candidates := []string{
		"/usr/libexec/at-spi-bus-launcher",
		"/usr/lib/at-spi2-core/at-spi-bus-launcher",
	}
	for _, p := range candidates {
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
	}
	if p, err := lookPath("at-spi-bus-launcher"); err == nil {
		return p
	}
	return ""
}

func waitForFile(ctx context.Context, target string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, err := os.Stat(target); err == nil {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for %s", target)
}

func waitForStreamHealth(ctx context.Context, port int, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if _, ok := ProbeStreamHealth(ctx, port); ok {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("timed out waiting for virtual desktop stream on 127.0.0.1:%d", port)
}

func resolveGuestPath(homeDir, guestPath string) string {
	if filepath.IsAbs(guestPath) {
		return guestPath
	}
	return filepath.Join(homeDir, guestPath)
}

func copyLocalFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, cErr := io.Copy(out, in)
	closeErr := out.Close()
	if cErr != nil {
		return cErr
	}
	return closeErr
}
