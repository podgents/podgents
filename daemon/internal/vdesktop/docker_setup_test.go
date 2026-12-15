package vdesktop

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf16"

	v1 "github.com/podgents/podgents/contracts/go/v1"
)

type fakeDockerHost struct {
	mu           sync.Mutex
	paths        map[string]string
	files        map[string]bool
	winInfo      windowsHostInfo
	inspections  int
	freeDisk     uint64
	hasFreeDisk  bool
	homeDir      string
	programFiles string
	programData  string
	localAppData string
	now          time.Time
	verifyErr    error
	runFn        func(ctx context.Context, name string, args ...string) ([]byte, int, error)
	runSplitFn   func(ctx context.Context, name string, args ...string) ([]byte, []byte, int, error)
	elevatedFn   func(ctx context.Context, filePath string, args ...string) (int, bool, error)
	launchFn     func(exePath string, args ...string) error
	elevatedLog  [][]string
	launched     []string
}

func newFakeDockerHost(t *testing.T) *fakeDockerHost {
	t.Helper()
	return &fakeDockerHost{
		paths:        map[string]string{},
		files:        map[string]bool{},
		freeDisk:     20 << 30,
		hasFreeDisk:  true,
		homeDir:      t.TempDir(),
		programFiles: `C:\Program Files`,
		programData:  `C:\ProgramData`,
		localAppData: `C:\Users\alice\AppData\Local`,
		now:          time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC),
	}
}

func (f *fakeDockerHost) LookPath(name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if p, ok := f.paths[name]; ok && p != "" {
		return p, nil
	}
	return "", os.ErrNotExist
}

func (f *fakeDockerHost) FileExists(p string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.files[p]
}

func (f *fakeDockerHost) Run(ctx context.Context, name string, args ...string) ([]byte, int, error) {
	if f.runFn != nil {
		return f.runFn(ctx, name, args...)
	}
	return nil, 1, errors.New("unexpected command")
}

func (f *fakeDockerHost) RunSplit(ctx context.Context, name string, args ...string) ([]byte, []byte, int, error) {
	if f.runSplitFn != nil {
		return f.runSplitFn(ctx, name, args...)
	}
	out, code, err := f.Run(ctx, name, args...)
	return out, nil, code, err
}

func (f *fakeDockerHost) RunElevated(ctx context.Context, filePath string, args ...string) (int, bool, error) {
	f.mu.Lock()
	entry := append([]string{filePath}, args...)
	f.elevatedLog = append(f.elevatedLog, entry)
	f.mu.Unlock()
	if f.elevatedFn != nil {
		return f.elevatedFn(ctx, filePath, args...)
	}
	return 0, false, nil
}

func (f *fakeDockerHost) DockerAppPath() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.winInfo.DockerAppPath
}

func (f *fakeDockerHost) InspectWindows(_ context.Context) windowsHostInfo {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.inspections++
	return f.winInfo
}

func (f *fakeDockerHost) FreeDiskBytes(_ string) (uint64, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.freeDisk, f.hasFreeDisk
}

func (f *fakeDockerHost) VerifyDockerInstaller(_ context.Context, _ string) error {
	return f.verifyErr
}

func (f *fakeDockerHost) LaunchDetached(exePath string, args ...string) error {
	f.mu.Lock()
	f.launched = append(f.launched, exePath)
	f.mu.Unlock()
	if f.launchFn != nil {
		return f.launchFn(exePath, args...)
	}
	return nil
}

func (f *fakeDockerHost) UserHomeDir() string     { return f.homeDir }
func (f *fakeDockerHost) ProgramFilesDir() string { return f.programFiles }
func (f *fakeDockerHost) ProgramDataDir() string  { return f.programData }
func (f *fakeDockerHost) LocalAppDataDir() string { return f.localAppData }
func (f *fakeDockerHost) Now() time.Time          { return f.now }

func boolPtr(v bool) *bool { return &v }

func encodeUTF16LE(s string, withBOM bool) []byte {
	u16 := utf16.Encode([]rune(s))
	offset := 0
	if withBOM {
		offset = 2
	}
	buf := make([]byte, offset+len(u16)*2)
	if withBOM {
		buf[0] = 0xFF
		buf[1] = 0xFE
	}
	for i, v := range u16 {
		binary.LittleEndian.PutUint16(buf[offset+i*2:], v)
	}
	return buf
}

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"20.10.0", "20.10.0", 0},
		{"19.03.15", "20.10.0", -1},
		{"27.3.1-rd", "20.10.0", 1},
		{"v24.0.7", "20.10.0", 1},
		{"20.9.9", "20.10.0", -1},
		{"28.0.0-rc.1", "27.5.1", 1},
	}
	for _, tc := range cases {
		if got := compareSemver(tc.a, tc.b); got != tc.want {
			t.Errorf("compareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestDecodeWSLOutputAndParseVersion(t *testing.T) {
	zhUTF16 := encodeUTF16LE("默认版本：2\r\nWSL 版本: 2.3.26.0\r\n", true)
	decodedZH := decodeWSLOutput(zhUTF16)
	if got := parseWSLDefaultVersion(decodedZH); got != 2 {
		t.Fatalf("zh UTF-16LE version = %d, want 2 (decoded=%q)", got, decodedZH)
	}

	enNoBOM := encodeUTF16LE("Default Version: 1\r\n", false)
	if got := parseWSLDefaultVersion(decodeWSLOutput(enNoBOM)); got != 1 {
		t.Fatalf("en UTF-16LE without BOM = %d, want 1", got)
	}

	jaUTF8 := []byte("既定のバージョン: 2\n")
	if got := parseWSLDefaultVersion(decodeWSLOutput(jaUTF8)); got != 2 {
		t.Fatalf("ja UTF-8 version = %d, want 2", got)
	}
}

func TestDaemonJSONValidationAndRepair(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 8, 9, 15, 0, 0, time.UTC)

	// Valid JSON with UTF-8 BOM (common Windows Notepad edit) should keep settings without BOM.
	bomPath := filepath.Join(dir, "bom.json")
	content := []byte(`{"registry-mirrors":["https://mirror.example.com"]}`)
	if err := os.WriteFile(bomPath, append(append([]byte(nil), utf8BOM...), content...), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := findCorruptDockerDaemonJSON([]string{bomPath}); got != bomPath {
		t.Fatalf("expected BOM daemon.json flagged corrupt, got %q", got)
	}
	bak, err := repairDockerDaemonJSON(bomPath, now)
	if err != nil {
		t.Fatalf("repair BOM daemon.json: %v", err)
	}
	if _, err := os.Stat(bak); err != nil {
		t.Fatalf("expected backup at %s: %v", bak, err)
	}
	repaired, _ := os.ReadFile(bomPath)
	if bytes.HasPrefix(repaired, utf8BOM) || !bytes.Contains(repaired, []byte("mirror.example.com")) {
		t.Fatalf("expected BOM removed and mirrors preserved, got %q", string(repaired))
	}

	// Broken JSON syntax should be backed up and reset to {}.
	badPath := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(badPath, []byte(`{"debug": true,}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := findCorruptDockerDaemonJSON([]string{badPath}); got != badPath {
		t.Fatalf("expected broken daemon.json flagged corrupt, got %q", got)
	}
	if _, err := repairDockerDaemonJSON(badPath, now); err != nil {
		t.Fatalf("repair broken daemon.json: %v", err)
	}
	resetData, _ := os.ReadFile(badPath)
	if strings.TrimSpace(string(resetData)) != "{}" {
		t.Fatalf("expected reset daemon.json {}, got %q", string(resetData))
	}
}

func TestWindowsDockerInstallerURLSelection(t *testing.T) {
	uAMD, err := windowsDockerInstallerURL("amd64", "")
	if err != nil || !strings.Contains(uAMD, "/amd64/") {
		t.Fatalf("amd64 url = %q err=%v", uAMD, err)
	}
	uARM, err := windowsDockerInstallerURL("arm64", "")
	if err != nil || !strings.Contains(uARM, "/arm64/") {
		t.Fatalf("arm64 url = %q err=%v", uARM, err)
	}
	if _, err := windowsDockerInstallerURL("386", ""); err == nil {
		t.Fatal("expected error for 32-bit Windows")
	}
	t.Setenv("PODGENTS_DOCKER_INSTALLER_URL", "http://insecure.example.com/docker.exe")
	if _, err := windowsDockerInstallerURL("amd64", ""); err == nil {
		t.Fatal("expected https enforcement on PODGENTS_DOCKER_INSTALLER_URL")
	}
}

func TestWindowsHeartbeatSharesDockerInventory(t *testing.T) {
	ctx := context.Background()
	host := newFakeDockerHost(t)
	backend := &DockerBackend{DataDir: t.TempDir(), GOOS: "windows", GOARCH: "amd64", hostImpl: host}
	local, err := NewManager(ManagerOptions{
		DataDir: backend.DataDir, GOOS: "windows", GOARCH: "amd64",
		Backends: map[string]Backend{backend.Name(): backend},
	})
	if err != nil {
		t.Fatal(err)
	}
	pool := NewPoolManager(PoolManagerOptions{
		DataDir: backend.DataDir, GOOS: "windows", Now: host.Now,
	})
	pool.probeDocker = backend.probe
	for beat := 0; beat < 4; beat++ {
		if beat > 0 {
			host.now = host.now.Add(30 * time.Second)
		}
		var wg sync.WaitGroup
		for _, ws := range []string{"ws1", "ws2"} {
			wg.Go(func() {
				status := local.HeartbeatStatus(ctx, pool.HeartbeatDockerProbe)
				report := pool.Report(ctx, ws)
				if status.ErrorReason != v1.VirtualDesktopReasonDockerRequired || report.ErrorReason != status.ErrorReason {
					t.Errorf("inconsistent Docker status: %+v, %+v", status, report)
				}
			})
		}
		wg.Wait()
	}
	if host.inspections != 1 {
		t.Fatalf("got %d inventories for 4 heartbeats, want 1", host.inspections)
	}
	// The next heartbeat must see an install before the inventory expires.
	host.now = host.now.Add(10 * time.Second)
	host.winInfo.DockerAppPath = `D:\Apps\Docker`
	bin := joinOSPath(host.winInfo.DockerAppPath, "resources", "bin", "docker.exe")
	host.files[bin] = true
	host.runFn = func(context.Context, string, ...string) ([]byte, int, error) {
		return []byte(`{"ServerVersion":"27.3.1","OSType":"linux"}`), 0, nil
	}
	if !pool.Report(ctx, "ws1").DockerAvailable || host.inspections != 1 {
		t.Fatal("newly installed engine not detected via fresh registry lookup")
	}
	delete(host.files, bin)
	if st := local.PublicStatus(ctx); st.ErrorReason != v1.VirtualDesktopReasonDockerRequired {
		t.Fatalf("explicit status used a stale heartbeat: %+v", st)
	}
	host.now = host.now.Add(20 * time.Second)
	if pool.Report(ctx, "ws2").DockerAvailable || host.inspections != 3 {
		t.Fatalf("expected fresh explicit and expired heartbeat inventories, got %d", host.inspections)
	}
}

func TestCanceledDockerInventoryIsNotCached(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	calls := 0
	pool := NewPoolManager(PoolManagerOptions{DataDir: t.TempDir(), GOOS: "windows", ProbeDocker: func(context.Context) ProbeResult {
		calls++
		if calls == 1 {
			cancel()
			return ProbeResult{Supported: true, MissingReason: v1.VirtualDesktopReasonDockerRequired}
		}
		return ProbeResult{Supported: true, Available: true}
	}})
	if pool.Report(ctx, "ws1") != nil || !pool.Report(t.Context(), "ws2").DockerAvailable {
		t.Fatal("a canceled inventory leaked into another workspace heartbeat")
	}
}

func TestWindowsDockerProbeMatrix(t *testing.T) {
	ctx := context.Background()

	t.Run("fresh windows 11 offers one-click setup", func(t *testing.T) {
		fh := newFakeDockerHost(t)
		fh.winInfo = windowsHostInfo{Probed: true, Build: 22631, Edition: "Core", ProductType: 1, VirtFirmwareEnabled: boolPtr(true)}
		b := &DockerBackend{DataDir: t.TempDir(), GOOS: "windows", GOARCH: "amd64", hostImpl: fh}
		pr := b.Probe(ctx)
		if pr.Available || !pr.CanSetup || pr.MissingReason != v1.VirtualDesktopReasonDockerRequired {
			t.Fatalf("unexpected probe: %+v", pr)
		}
	})

	t.Run("hypervisor active masks VirtFirmwareEnabled=false quirk", func(t *testing.T) {
		fh := newFakeDockerHost(t)
		fh.winInfo = windowsHostInfo{
			Probed:              true,
			Build:               22631,
			Edition:             "Professional",
			ProductType:         1,
			HypervisorPresent:   boolPtr(true),
			VirtFirmwareEnabled: boolPtr(false),
		}
		b := &DockerBackend{DataDir: t.TempDir(), GOOS: "windows", GOARCH: "amd64", hostImpl: fh}
		pr := b.Probe(ctx)
		if pr.MissingReason != v1.VirtualDesktopReasonDockerRequired || !pr.CanSetup {
			t.Fatalf("must not falsely report virtualization disabled when HypervisorPresent=true: %+v", pr)
		}
	})

	t.Run("BIOS virtualization disabled blocks setup cleanly", func(t *testing.T) {
		fh := newFakeDockerHost(t)
		fh.winInfo = windowsHostInfo{
			Probed:              true,
			Build:               22631,
			ProductType:         1,
			HypervisorPresent:   boolPtr(false),
			VirtFirmwareEnabled: boolPtr(false),
		}
		b := &DockerBackend{DataDir: t.TempDir(), GOOS: "windows", GOARCH: "amd64", hostImpl: fh}
		pr := b.Probe(ctx)
		if pr.CanSetup || pr.MissingReason != v1.VirtualDesktopReasonDockerVirtDisabled {
			t.Fatalf("unexpected probe: %+v", pr)
		}
	})

	t.Run("old windows build and server unsupported without running docker", func(t *testing.T) {
		for _, wi := range []windowsHostInfo{
			{Probed: true, Build: 18363, ProductType: 1},
			{Probed: true, Build: 20348, Edition: "ServerStandard", ProductType: 3},
		} {
			fh := newFakeDockerHost(t)
			fh.winInfo = wi
			b := &DockerBackend{DataDir: t.TempDir(), GOOS: "windows", GOARCH: "amd64", hostImpl: fh}
			pr := b.Probe(ctx)
			if pr.CanSetup || pr.MissingReason != v1.VirtualDesktopReasonDockerOSUnsupported {
				t.Fatalf("wi=%+v -> %+v, want docker_os_unsupported", wi, pr)
			}
		}
	})

	t.Run("low disk blocks install before download", func(t *testing.T) {
		fh := newFakeDockerHost(t)
		fh.winInfo = windowsHostInfo{Probed: true, Build: 22631, ProductType: 1}
		fh.freeDisk = 512 << 20
		b := &DockerBackend{DataDir: t.TempDir(), GOOS: "windows", GOARCH: "amd64", hostImpl: fh}
		pr := b.Probe(ctx)
		if pr.CanSetup || pr.MissingReason != v1.VirtualDesktopReasonDockerLowDisk {
			t.Fatalf("unexpected probe: %+v", pr)
		}
	})

	t.Run("stale PATH discovers docker.exe via registry AppPath", func(t *testing.T) {
		fh := newFakeDockerHost(t)
		customDir := `D:\Tools\Docker`
		dockerExe := customDir + `\resources\bin\docker.exe`
		fh.winInfo = windowsHostInfo{Probed: true, Build: 22631, ProductType: 1, DockerAppPath: customDir}
		fh.files[dockerExe] = true
		fh.runFn = func(_ context.Context, name string, args ...string) ([]byte, int, error) {
			if name == dockerExe {
				return []byte(`{"ServerVersion":"27.3.1","OSType":"linux"}`), 0, nil
			}
			return nil, 1, errors.New("unexpected")
		}
		b := &DockerBackend{DataDir: t.TempDir(), GOOS: "windows", GOARCH: "amd64", hostImpl: fh}
		if pr := b.Probe(ctx); !pr.Available {
			t.Fatalf("expected healthy probe via custom registry path, got %+v", pr)
		}
		if bin, err := b.lookPathDocker(); err != nil || bin != dockerExe {
			t.Fatalf("Docker path = %q, err = %v", bin, err)
		}
		if fh.inspections != 0 {
			t.Fatalf("healthy engine and CLI lookup started %d full inventories", fh.inspections)
		}
	})

	t.Run("windows containers, outdated engine, localized permission denied, WSL error", func(t *testing.T) {
		dockerExe := `C:\Program Files\Docker\Docker\resources\bin\docker.exe`
		cliExe := `C:\Program Files\Docker\Docker\DockerCli.exe`
		cases := []struct {
			name     string
			out      string
			code     int
			wantCode string
			wantFix  bool
		}{
			{"windows containers", `{"ServerVersion":"27.1.0","OSType":"windows"}`, 0, v1.VirtualDesktopReasonDockerWindowsContainers, true},
			{"outdated engine", `{"ServerVersion":"19.03.13","OSType":"linux"}`, 0, v1.VirtualDesktopReasonDockerOutdated, true},
			{"zh permission denied", `open //./pipe/docker_engine: 拒绝访问。`, 1, v1.VirtualDesktopReasonDockerPermissionDenied, true},
			{"wsl error code", `WSL 2 error 0x800701bc`, 1, v1.VirtualDesktopReasonDockerWSLRequired, true},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				fh := newFakeDockerHost(t)
				fh.winInfo = windowsHostInfo{Probed: true, Build: 22631, ProductType: 1}
				fh.files[dockerExe] = true
				fh.files[cliExe] = true
				fh.runFn = func(_ context.Context, _ string, args ...string) ([]byte, int, error) {
					if len(args) > 0 && args[0] == "context" {
						return []byte("default\n"), 0, nil
					}
					var err error
					if tc.code != 0 {
						err = errors.New("exit 1")
					}
					return []byte(tc.out), tc.code, err
				}
				b := &DockerBackend{DataDir: t.TempDir(), GOOS: "windows", GOARCH: "amd64", hostImpl: fh}
				pr := b.Probe(ctx)
				if pr.MissingReason != tc.wantCode || pr.CanSetup != tc.wantFix {
					t.Fatalf("got reason=%q canSetup=%v, want %q / %v", pr.MissingReason, pr.CanSetup, tc.wantCode, tc.wantFix)
				}
			})
		}
	})

	t.Run("pending reboot and relogin markers clear automatically after boot or logon change", func(t *testing.T) {
		dataDir := t.TempDir()
		fh := newFakeDockerHost(t)
		fh.winInfo = windowsHostInfo{Probed: true, Build: 22631, ProductType: 1, BootEpoch: 1000, LogonID: "sess-1"}
		_ = writePendingDockerSetup(dataDir, pendingDockerSetup{
			Reason:    v1.VirtualDesktopReasonDockerRestartRequired,
			BootEpoch: 1000,
		})
		b := &DockerBackend{DataDir: dataDir, GOOS: "windows", GOARCH: "amd64", hostImpl: fh}
		if pr := b.Probe(ctx); pr.MissingReason != v1.VirtualDesktopReasonDockerRestartRequired {
			t.Fatalf("expected restart required before reboot, got %+v", pr)
		}
		fh.winInfo.BootEpoch = 1500
		if pr := b.Probe(ctx); pr.MissingReason != v1.VirtualDesktopReasonDockerRequired || !pr.CanSetup {
			t.Fatalf("expected marker cleared after reboot, got %+v", pr)
		}
		if _, ok := readPendingDockerSetup(dataDir); ok {
			t.Fatal("expected docker-setup.json deleted after reboot")
		}
	})

	t.Run("non-windows missing docker keeps can_setup=false", func(t *testing.T) {
		fh := newFakeDockerHost(t)
		b := &DockerBackend{DataDir: t.TempDir(), GOOS: "darwin", GOARCH: "amd64", hostImpl: fh}
		pr := b.Probe(ctx)
		if pr.MissingReason != v1.VirtualDesktopReasonDockerRequired || pr.CanSetup {
			t.Fatalf("unexpected Intel Mac probe: %+v", pr)
		}
	})
}

func TestWindowsDockerSetupFullInstallFallbackFromWinget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("fake-signed-docker-desktop-installer"))
	}))
	defer srv.Close()

	fh := newFakeDockerHost(t)
	fh.winInfo = windowsHostInfo{
		Probed:              true,
		Build:               22631,
		Edition:             "Core", // Windows Home -> must use --backend=wsl-2
		ProductType:         1,
		BootEpoch:           1000,
		CurrentUser:         `PC\alice`,
		IsAdmin:             true,
		DockerServiceState:  "Stopped",
		VirtFirmwareEnabled: boolPtr(true),
	}
	fh.paths["wsl.exe"] = `C:\Windows\System32\wsl.exe`
	fh.paths["winget.exe"] = `C:\Users\alice\AppData\Local\Microsoft\WindowsApps\winget.exe`
	fh.paths["sc.exe"] = `C:\Windows\System32\sc.exe`

	dockerExe := `C:\Program Files\Docker\Docker\resources\bin\docker.exe`
	desktopExe := `C:\Program Files\Docker\Docker\Docker Desktop.exe`
	cliExe := `C:\Program Files\Docker\Docker\DockerCli.exe`

	var stateMu sync.Mutex
	wslReady := false
	engineStarted := false
	osType := "windows"

	fh.runFn = func(_ context.Context, name string, args ...string) ([]byte, int, error) {
		stateMu.Lock()
		defer stateMu.Unlock()
		switch {
		case strings.HasSuffix(name, "wsl.exe"):
			if len(args) > 0 && args[0] == "--status" {
				if !wslReady {
					return encodeUTF16LE("WSL not installed", true), 1, errors.New("exit 1")
				}
				return encodeUTF16LE("默认版本: 2\n", true), 0, nil
			}
			return nil, 0, nil
		case strings.HasSuffix(name, "winget.exe"):
			// Simulate blocked/broken winget on corporate/LTSC network -> triggers official installer fallback.
			return []byte("source unavailable"), 1, errors.New("exit 1")
		case name == cliExe && len(args) == 1 && args[0] == "-SwitchLinuxEngine":
			osType = "linux"
			return nil, 0, nil
		case name == dockerExe:
			if len(args) > 0 && args[0] == "context" {
				return []byte("default\n"), 0, nil
			}
			if !engineStarted {
				return []byte("error during connect: pipe/dockerDesktopLinuxEngine"), 1, errors.New("stopped")
			}
			return []byte(`{"ServerVersion":"27.4.0","OSType":"` + osType + `"}`), 0, nil
		default:
			return nil, 1, errors.New("unexpected command: " + name)
		}
	}
	fh.elevatedFn = func(_ context.Context, filePath string, args ...string) (int, bool, error) {
		stateMu.Lock()
		defer stateMu.Unlock()
		switch {
		case strings.HasSuffix(filePath, "wsl.exe"):
			wslReady = true
			return 0, false, nil
		case strings.HasSuffix(filePath, "DockerDesktopInstaller.exe"):
			if !strings.Contains(strings.Join(args, " "), "--backend=wsl-2") {
				t.Errorf("expected --backend=wsl-2 on Windows Home, got %v", args)
			}
			fh.mu.Lock()
			fh.files[dockerExe] = true
			fh.files[desktopExe] = true
			fh.files[cliExe] = true
			fh.mu.Unlock()
			return 0, false, nil
		case strings.HasSuffix(filePath, "sc.exe"):
			fh.mu.Lock()
			fh.winInfo.DockerServiceState = "Running"
			fh.mu.Unlock()
			return 0, false, nil
		default:
			return 0, false, nil
		}
	}
	fh.launchFn = func(exePath string, _ ...string) error {
		if exePath == desktopExe {
			stateMu.Lock()
			engineStarted = true
			stateMu.Unlock()
		}
		return nil
	}

	backend := &DockerBackend{
		DataDir:       t.TempDir(),
		GOOS:          "windows",
		GOARCH:        "amd64",
		InstallerURL:  srv.URL + "/installer.exe",
		HTTPClient:    srv.Client(),
		ReadyTimeout:  2 * time.Second,
		SwitchTimeout: 2 * time.Second,
		PollInterval:  5 * time.Millisecond,
		hostImpl:      fh,
	}

	var phases []string
	if err := backend.Setup(context.Background(), func(p Progress) {
		if len(phases) == 0 || phases[len(phases)-1] != p.Phase {
			phases = append(phases, p.Phase)
		}
	}); err != nil {
		t.Fatalf("Setup failed: %v", err)
	}
	if pr := backend.Probe(context.Background()); !pr.Available {
		t.Fatalf("expected Docker available after Setup, got %+v", pr)
	}
	for _, want := range []string{"wsl", "download", "install", "docker_start", "config", "ready"} {
		found := false
		for _, got := range phases {
			if got == want {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing expected setup phase %q in %v", want, phases)
		}
	}
}

func TestWindowsDockerSetupProHyperVFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("installer"))
	}))
	defer srv.Close()

	fh := newFakeDockerHost(t)
	fh.winInfo = windowsHostInfo{
		Probed:               true,
		Build:                22631,
		Edition:              "Professional",
		ProductType:          1,
		IsAdmin:              true,
		HyperVServicePresent: true,
	}
	dockerExe := `C:\Program Files\Docker\Docker\resources\bin\docker.exe`
	var sawHyperV bool
	fh.elevatedFn = func(_ context.Context, filePath string, args ...string) (int, bool, error) {
		if strings.HasSuffix(filePath, "dism.exe") {
			return 50, false, errors.New("blocked by policy")
		}
		if strings.HasSuffix(filePath, "DockerDesktopInstaller.exe") {
			if strings.Contains(strings.Join(args, " "), "--backend=hyper-v") {
				sawHyperV = true
			}
			fh.mu.Lock()
			fh.files[dockerExe] = true
			fh.mu.Unlock()
			return 0, false, nil
		}
		return 0, false, nil
	}
	fh.runFn = func(_ context.Context, name string, _ ...string) ([]byte, int, error) {
		if name == dockerExe {
			return []byte(`{"ServerVersion":"27.4.0","OSType":"linux"}`), 0, nil
		}
		return nil, 1, errors.New("err")
	}

	backend := &DockerBackend{
		DataDir:      t.TempDir(),
		GOOS:         "windows",
		GOARCH:       "amd64",
		InstallerURL: srv.URL + "/installer.exe",
		HTTPClient:   srv.Client(),
		PollInterval: 5 * time.Millisecond,
		hostImpl:     fh,
	}
	if err := backend.Setup(context.Background(), nil); err != nil {
		t.Fatalf("Setup with Hyper-V fallback failed: %v", err)
	}
	if !sawHyperV {
		t.Fatal("expected Windows Pro fallback to --backend=hyper-v")
	}
}

func TestManagerSetupRebootUACCancelAndBadSignature(t *testing.T) {
	t.Run("exit 3010 persists restart required", func(t *testing.T) {
		dataDir := t.TempDir()
		fh := newFakeDockerHost(t)
		fh.winInfo = windowsHostInfo{Probed: true, Build: 22631, Edition: "Core", ProductType: 1, BootEpoch: 2000}
		fh.paths["wsl.exe"] = `C:\Windows\System32\wsl.exe`
		fh.runFn = func(_ context.Context, _ string, _ ...string) ([]byte, int, error) {
			return nil, 1, errors.New("not installed")
		}
		fh.elevatedFn = func(_ context.Context, _ string, _ ...string) (int, bool, error) {
			return winExitRebootRequired, false, nil
		}
		db := &DockerBackend{DataDir: dataDir, GOOS: "windows", GOARCH: "amd64", hostImpl: fh}
		mgr, err := NewManager(ManagerOptions{
			DataDir:  dataDir,
			GOOS:     "windows",
			GOARCH:   "amd64",
			Backends: map[string]Backend{"docker": db},
		})
		if err != nil {
			t.Fatal(err)
		}
		st, sErr := mgr.Setup(context.Background(), nil)
		if sErr == nil || st.State != v1.VirtualDesktopStateUnavailable || st.ErrorReason != v1.VirtualDesktopReasonDockerRestartRequired || st.CanSetup {
			t.Fatalf("unexpected restart state: st=%+v err=%v", st, sErr)
		}
	})

	t.Run("UAC cancel keeps can_setup=true", func(t *testing.T) {
		dataDir := t.TempDir()
		fh := newFakeDockerHost(t)
		fh.winInfo = windowsHostInfo{Probed: true, Build: 22631, Edition: "Core", ProductType: 1}
		fh.paths["wsl.exe"] = `C:\Windows\System32\wsl.exe`
		fh.runFn = func(_ context.Context, _ string, _ ...string) ([]byte, int, error) {
			return nil, 1, errors.New("not installed")
		}
		fh.elevatedFn = func(_ context.Context, _ string, _ ...string) (int, bool, error) {
			return 1223, true, nil
		}
		db := &DockerBackend{DataDir: dataDir, GOOS: "windows", GOARCH: "amd64", hostImpl: fh}
		mgr, _ := NewManager(ManagerOptions{
			DataDir:  dataDir,
			GOOS:     "windows",
			GOARCH:   "amd64",
			Backends: map[string]Backend{"docker": db},
		})
		st, sErr := mgr.Setup(context.Background(), nil)
		if sErr == nil || st.ErrorReason != v1.VirtualDesktopReasonDockerElevationCanceled || !st.CanSetup {
			t.Fatalf("unexpected UAC cancel state: st=%+v err=%v", st, sErr)
		}
	})

	t.Run("invalid Authenticode signature aborts before elevation", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("tampered"))
		}))
		defer srv.Close()

		fh := newFakeDockerHost(t)
		fh.winInfo = windowsHostInfo{Probed: true, Build: 22631, Edition: "Core", ProductType: 1}
		fh.paths["wsl.exe"] = `C:\Windows\System32\wsl.exe`
		fh.runFn = func(_ context.Context, _ string, _ ...string) ([]byte, int, error) {
			return encodeUTF16LE("Default Version: 2\n", true), 0, nil
		}
		fh.verifyErr = errors.New("untrusted signer")
		db := &DockerBackend{
			DataDir:      t.TempDir(),
			GOOS:         "windows",
			GOARCH:       "amd64",
			InstallerURL: srv.URL + "/bad.exe",
			HTTPClient:   srv.Client(),
			hostImpl:     fh,
		}
		if err := db.Setup(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "verification failed") {
			t.Fatalf("expected signature verification error, got %v", err)
		}
		if len(fh.elevatedLog) != 0 {
			t.Fatalf("tampered installer must never be executed elevated, calls=%v", fh.elevatedLog)
		}
	})
}

func TestWindowsDockerSetupRepairsConfigContextAndPermission(t *testing.T) {
	t.Run("repairs BOM daemon.json and broken context", func(t *testing.T) {
		fh := newFakeDockerHost(t)
		fh.winInfo = windowsHostInfo{Probed: true, Build: 22631, ProductType: 1}
		dockerExe := `C:\Program Files\Docker\Docker\resources\bin\docker.exe`
		fh.files[dockerExe] = true

		cfgDir := filepath.Join(fh.homeDir, ".docker")
		if err := os.MkdirAll(cfgDir, 0o700); err != nil {
			t.Fatal(err)
		}
		cfgFile := filepath.Join(cfgDir, "daemon.json")
		if err := os.WriteFile(cfgFile, append(append([]byte(nil), utf8BOM...), []byte(`{"debug":false}`)...), 0o600); err != nil {
			t.Fatal(err)
		}

		activeCtx := "stale-remote"
		fh.runFn = func(_ context.Context, _ string, args ...string) ([]byte, int, error) {
			if len(args) == 2 && args[0] == "context" && args[1] == "show" {
				return []byte(activeCtx + "\n"), 0, nil
			}
			if len(args) == 3 && args[0] == "context" && args[1] == "use" {
				activeCtx = args[2]
				return nil, 0, nil
			}
			if len(args) >= 2 && args[0] == "--context" && args[1] == "desktop-linux" {
				return []byte(`{"ServerVersion":"27.2.0","OSType":"linux"}`), 0, nil
			}
			if activeCtx == "desktop-linux" {
				return []byte(`{"ServerVersion":"27.2.0","OSType":"linux"}`), 0, nil
			}
			return []byte("cannot connect to stale-remote"), 1, errors.New("exit 1")
		}

		b := &DockerBackend{DataDir: t.TempDir(), GOOS: "windows", GOARCH: "amd64", hostImpl: fh}
		if err := b.Setup(context.Background(), nil); err != nil {
			t.Fatalf("Setup repair failed: %v", err)
		}
		if activeCtx != "desktop-linux" {
			t.Fatalf("activeCtx = %q, want desktop-linux", activeCtx)
		}
		raw, _ := os.ReadFile(cfgFile)
		if bytes.HasPrefix(raw, utf8BOM) {
			t.Fatal("expected UTF-8 BOM stripped from daemon.json")
		}
	})

	t.Run("permission denied adds docker-users and asks to re-login", func(t *testing.T) {
		dataDir := t.TempDir()
		fh := newFakeDockerHost(t)
		fh.winInfo = windowsHostInfo{
			Probed:      true,
			Build:       22631,
			ProductType: 1,
			BootEpoch:   3000,
			LogonID:     "sess-old",
			CurrentUser: `CORP\bob`,
		}
		dockerExe := `C:\Program Files\Docker\Docker\resources\bin\docker.exe`
		fh.files[dockerExe] = true
		fh.runFn = func(_ context.Context, _ string, _ ...string) ([]byte, int, error) {
			return []byte("open //./pipe/docker_engine: Access is denied."), 1, errors.New("denied")
		}

		b := &DockerBackend{DataDir: dataDir, GOOS: "windows", GOARCH: "amd64", hostImpl: fh}
		err := b.Setup(context.Background(), nil)
		var sErr *SetupError
		if !errors.As(err, &sErr) || sErr.Reason != v1.VirtualDesktopReasonDockerReloginRequired {
			t.Fatalf("expected docker_relogin_required, got %v", err)
		}
		if len(fh.elevatedLog) != 1 || !strings.Contains(strings.Join(fh.elevatedLog[0], " "), "docker-users") {
			t.Fatalf("expected net localgroup docker-users call, got %v", fh.elevatedLog)
		}
		if pr := b.Probe(context.Background()); pr.MissingReason != v1.VirtualDesktopReasonDockerReloginRequired || pr.CanSetup {
			t.Fatalf("expected relogin marker active before sign-out, got %+v", pr)
		}
		fh.winInfo.LogonID = "sess-new"
		if pr := b.Probe(context.Background()); pr.MissingReason != v1.VirtualDesktopReasonDockerPermissionDenied {
			t.Fatalf("expected stale relogin marker cleared after new logon session, got %+v", pr)
		}
	})
}

func TestWindowsDockerSetupWingetUACCancelSkipsFallback(t *testing.T) {
	for _, tc := range []struct {
		name string
		code int
	}{
		{"win32 ERROR_CANCELLED", 1223},
		{"signed HRESULT 0x800704c7", -2147023673},
	} {
		t.Run(tc.name, func(t *testing.T) {
			downloads := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				downloads++
				w.WriteHeader(http.StatusOK)
			}))
			defer srv.Close()

			fh := newFakeDockerHost(t)
			fh.winInfo = windowsHostInfo{Probed: true, Build: 22631, Edition: "Core", ProductType: 1}
			fh.paths["wsl.exe"] = `C:\Windows\System32\wsl.exe`
			fh.paths["winget.exe"] = `C:\Windows\System32\winget.exe`
			fh.runFn = func(_ context.Context, name string, _ ...string) ([]byte, int, error) {
				if strings.HasSuffix(name, "wsl.exe") {
					return encodeUTF16LE("Default Version: 2\n", true), 0, nil
				}
				return []byte("canceled"), tc.code, errors.New("canceled")
			}

			b := &DockerBackend{
				DataDir:      t.TempDir(),
				GOOS:         "windows",
				GOARCH:       "amd64",
				InstallerURL: srv.URL + "/installer.exe",
				HTTPClient:   srv.Client(),
				hostImpl:     fh,
			}
			err := b.Setup(context.Background(), nil)
			var sErr *SetupError
			if !errors.As(err, &sErr) || sErr.Reason != v1.VirtualDesktopReasonDockerElevationCanceled {
				t.Fatalf("expected docker_elevation_canceled, got %v", err)
			}
			if downloads != 0 || len(fh.elevatedLog) != 0 {
				t.Fatalf("must not fall back to download/elevate after winget UAC cancel (downloads=%d elevated=%d)", downloads, len(fh.elevatedLog))
			}
		})
	}
}

func TestManagerRecoversStalePreparingPIDAndSetupFailed(t *testing.T) {
	dataDir := t.TempDir()
	now := time.Date(2026, 12, 8, 9, 30, 0, 0, time.UTC)
	if err := WriteState(dataDir, State{
		Enabled:       false,
		State:         v1.VirtualDesktopStatePreparing,
		Backend:       "docker",
		PreparingPID:  424242,
		Progress:      42,
		ProgressPhase: "download",
		UpdatedAt:     now,
	}); err != nil {
		t.Fatal(err)
	}

	alive := true
	fb := &fakeBackend{
		name:  "docker",
		probe: ProbeResult{Supported: true, Available: false, CanSetup: true, MissingReason: v1.VirtualDesktopReasonDockerRequired},
	}
	mgr, err := NewManager(ManagerOptions{
		DataDir:    dataDir,
		GOOS:       "windows",
		GOARCH:     "amd64",
		Backends:   map[string]Backend{"docker": fb},
		IsPIDAlive: func(pid int) bool { return pid == 424242 && alive },
		Now:        func() time.Time { return now.Add(time.Second) },
	})
	if err != nil {
		t.Fatal(err)
	}

	if st := mgr.Status(context.Background()); st.State != v1.VirtualDesktopStatePreparing || st.Progress != 42 {
		t.Fatalf("alive preparing process must remain preparing, got %+v", st)
	}

	// Simulate abrupt TerminateProcess exit on Windows.
	alive = false
	st := mgr.Status(context.Background())
	if st.State != v1.VirtualDesktopStateUnavailable || st.ErrorReason != v1.VirtualDesktopReasonDockerRequired || !st.CanSetup || st.Progress != 0 || st.PreparingPID != 0 {
		t.Fatalf("expected stale preparing recovered cleanly, got %+v", st)
	}
	persisted, ok := ReadState(dataDir)
	if !ok || persisted.State != v1.VirtualDesktopStateUnavailable || persisted.PreparingPID != 0 {
		t.Fatalf("expected repaired state persisted to disk, got ok=%v st=%+v", ok, persisted)
	}

	// Verify setup_failed clears automatically once Docker becomes available even when enabled=true.
	if err := mgr.ReloadConfig(Config{Enabled: true, Backend: "docker"}); err != nil {
		t.Fatal(err)
	}
	if err := WriteState(dataDir, State{
		Enabled:     true,
		State:       v1.VirtualDesktopStateError,
		Backend:     "docker",
		ErrorReason: "setup_failed",
		UpdatedAt:   now.Add(2 * time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	fb.probe = ProbeResult{Supported: true, Available: true}
	if recovered := mgr.Status(context.Background()); recovered.State != v1.VirtualDesktopStateSleeping || recovered.ErrorReason != "" {
		t.Fatalf("expected setup_failed cleared into sleeping, got %+v", recovered)
	}
}
