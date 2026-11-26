package install

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// These tests execute server/internal/install/scripts/install.sh with a minimal stub
// environment to cover two user-visible paths: step progress and the actionable
// message when a local Daemon holds the host lock (instead of a raw or unrelated error).
//
// Stubs replace only external systems: curl (control plane), tar (artifact),
// launchctl / systemctl / loginctl (service manager and session), and sleep (waiting).
// The podgents binary behavior is controlled by FAKE_STATUS_JSON; script logic is not
// forked for tests.

type scriptEnv struct {
	dir        string
	home       string
	dataDir    string
	binDir     string
	statusJSON string
	callLog    string
	progress   string
}

func targetOS() string {
	if runtime.GOOS == "darwin" {
		return "darwin"
	}
	return "linux"
}

func targetArch() string {
	switch runtime.GOARCH {
	case "arm64":
		return "arm64"
	default:
		return "amd64"
	}
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// newScriptEnv prepares an executable install environment: stub commands, a fake podgents binary, manifest, and artifact.
func newScriptEnv(t *testing.T, statusJSON string) *scriptEnv {
	t.Helper()
	dir := t.TempDir()
	env := &scriptEnv{
		dir:        dir,
		home:       filepath.Join(dir, "home"),
		dataDir:    filepath.Join(dir, "home", ".local", "share", "podgents"),
		binDir:     filepath.Join(dir, "bin"),
		statusJSON: statusJSON,
		callLog:    filepath.Join(dir, "podgents-calls.log"),
		progress:   filepath.Join(dir, "progress.log"),
	}
	for _, sub := range []string{env.home, env.binDir, filepath.Join(dir, "tmp")} {
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// Fake podgents: answers the three questions the installer asks and logs calls for assertions.
	writeFile(t, filepath.Join(dir, "fake-podgents"), `#!/bin/sh
log_call() { printf '%s\n' "$*" >>"$FAKE_PODGENTS_CALL_LOG"; }
case "$1" in
  daemon)
    case "$2" in
      status)
        log_call "status"
        cat "$FAKE_STATUS_JSON"
        ;;
      service)
        log_call "service $3"
        ;;
      enroll)
        log_call "enroll"
        ;;
    esac
    ;;
esac
exit 0
`, 0o755)

	// Stub curl: manifest, artifact, and progress-report routes.
	writeFile(t, filepath.Join(env.binDir, "curl"), `#!/bin/sh
out=""; url=""; data=""; wanthis=""
while [ "$#" -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    -w) wanthis="$2"; shift 2 ;;
    --data) data="$2"; shift 2 ;;
    -H|-m|-X) shift 2 ;;
    http://*|https://*) url="$1"; shift ;;
    *) shift ;;
  esac
done
case "$url" in
  */api/v1/install/manifest) cp "$FAKE_MANIFEST" "$out"; [ -n "$wanthis" ] && printf '200'; exit 0 ;;
  */api/v1/install/artifacts/*) cp "$FAKE_ARTIFACT" "$out"; exit 0 ;;
  */api/v1/install/progress) printf '%s\n' "$data" >>"$FAKE_PROGRESS_LOG"; exit 0 ;;
esac
exit 0
`, 0o755)

	// Stub tar: extracts the fake podgents binary.
	writeFile(t, filepath.Join(env.binDir, "tar"), `#!/bin/sh
dir=""; prev=""
for arg in "$@"; do
  if [ "$prev" = "-C" ]; then dir="$arg"; fi
  prev="$arg"
done
cp "$FAKE_PODGENTS_BIN" "$dir/podgents"
chmod 0755 "$dir/podgents"
`, 0o755)

	// Service manager / sleep: avoid installing real services, waiting 30 seconds,
	// or relying on the host session. Stub both launchctl (macOS) and systemctl +
	// loginctl (linger / user manager) on Linux; otherwise start_user_service would hit
	// the real user service manager, which has no podgents.service, and always fail.
	writeFile(t, filepath.Join(env.binDir, "launchctl"), "#!/bin/sh\nexit 0\n", 0o755)
	writeFile(t, filepath.Join(env.binDir, "systemctl"), `#!/bin/sh
printf 'systemctl %s\n' "$*" >>"$FAKE_PODGENTS_CALL_LOG"
exit 0
`, 0o755)
	writeFile(t, filepath.Join(env.binDir, "loginctl"), `#!/bin/sh
case "$*" in
  *"-p Linger --value"*) printf 'yes' ;;
esac
exit 0
`, 0o755)
	writeFile(t, filepath.Join(env.binDir, "sleep"), "#!/bin/sh\nexit 0\n", 0o755)

	// Manifest and artifact: sha/size must match the artifact for the script to continue.
	artifact := []byte("fake-artifact")
	sum := sha256.Sum256(artifact)
	manifest := fmt.Sprintf(`{"version":"0.1.3","min_daemon_version":"0.1.0","targets":[{"os":"%s","arch":"%s","size":%d,"sha256":"%s"}]}`,
		targetOS(), targetArch(), len(artifact), hex.EncodeToString(sum[:]))
	writeFile(t, filepath.Join(dir, "manifest.json"), manifest, 0o644)
	writeFile(t, filepath.Join(dir, "artifact.tar.gz"), string(artifact), 0o644)
	writeFile(t, filepath.Join(dir, "status.json"), statusJSON, 0o644)
	writeFile(t, env.callLog, "", 0o644)
	writeFile(t, env.progress, "", 0o644)
	return env
}

// run executes the script and returns the exit code and stderr; extraArgs are appended (for example, --lang).
func (e *scriptEnv) run(t *testing.T, extraEnv map[string]string, extraArgs ...string) (int, string) {
	t.Helper()
	script, err := InstallScript()
	if err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(e.dir, "install.sh")
	writeFile(t, scriptPath, string(script), 0o755)

	args := []string{scriptPath,
		"--server", "https://podgents.example.com",
		"--workspace", "41c086ae-0000-0000-0000-000000000000",
		"--token", "connect-token"}
	args = append(args, extraArgs...)
	cmd := exec.Command("sh", args...)
	cmd.Env = append([]string{
		"HOME=" + e.home,
		"PATH=" + e.binDir + ":/usr/bin:/bin:/usr/sbin:/sbin",
		"TMPDIR=" + filepath.Join(e.dir, "tmp"),
		"FAKE_STATUS_JSON=" + filepath.Join(e.dir, "status.json"),
		"FAKE_MANIFEST=" + filepath.Join(e.dir, "manifest.json"),
		"FAKE_ARTIFACT=" + filepath.Join(e.dir, "artifact.tar.gz"),
		"FAKE_PODGENTS_BIN=" + filepath.Join(e.dir, "fake-podgents"),
		"FAKE_PODGENTS_CALL_LOG=" + e.callLog,
		"FAKE_PROGRESS_LOG=" + e.progress,
	}, "LANG=en_US.UTF-8")
	for key, value := range extraEnv {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	err = cmd.Run()
	code := 0
	if exitErr, ok := err.(*exec.ExitError); ok {
		code = exitErr.ExitCode()
	} else if err != nil {
		t.Fatalf("run installer: %v", err)
	}
	return code, stderr.String()
}

func (e *scriptEnv) read(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// statusWithInstance builds a daemon status payload: the registration list the installer reads
// and, when asked, the running instance it names in its explanation.
func statusWithInstance(dataDir string, instancePID int, instanceVersion string, running bool) string {
	instance := ""
	if instancePID != 0 {
		instance = fmt.Sprintf(`,
  "instance": {
    "pid": %d,
    "version": %q,
    "started_at": "2026-11-05T15:13:00Z",
    "control_plane": [],
    "data_dir": %q
  }`, instancePID, instanceVersion, dataDir)
	}
	return fmt.Sprintf(`{
  "data_dir": %q,
  "registrations": [],
  "running": %t%s
}`, dataDir, running, instance)
}

// The service could not start because an instance already holds this data dir: name that instance
// instead of leaving the user with a bare "service did not start".
func TestInstallScriptNamesTheInstanceOnAStartFailure(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "home", ".local", "share", "podgents")
	env := newScriptEnv(t, statusWithInstance(dataDir, 46510, "0.1.57", false))
	writeFile(t, filepath.Join(env.dataDir, "daemon.err.log"),
		"podgents daemon: another podgents daemon instance is already running\n", 0o644)

	code, stderr := env.run(t, map[string]string{"LANG": "zh_CN.UTF-8"})

	if code != 15 {
		t.Fatalf("exit code = %d, want 15 (service failure); stderr:\n%s", code, stderr)
	}
	for _, want := range []string{
		"[7/7]",
		"已经有一个 Daemon 实例在运行",
		"PID 46510",
		"0.1.57",
	} {
		if !strings.Contains(stderr, want) {
			t.Fatalf("stderr missing %q:\n%s", want, stderr)
		}
	}
	if progress := env.read(t, env.progress); !strings.Contains(progress, "host_lock_conflict") {
		t.Fatalf("failure reason must be host_lock_conflict for the control plane:\n%s", progress)
	}
}

// Normal install: every step has a number and completion message.
func TestInstallScriptShowsStepProgress(t *testing.T) {
	dataDir := filepath.Join(t.TempDir(), "home", ".local", "share", "podgents")
	env := newScriptEnv(t, statusWithInstance(dataDir, 0, "", true))
	code, stderr := env.run(t, nil)

	if code != 0 {
		t.Fatalf("exit code = %d, want 0; stderr:\n%s", code, stderr)
	}
	for index := 1; index <= 7; index++ {
		marker := fmt.Sprintf("[%d/7]", index)
		if !strings.Contains(stderr, marker) {
			t.Fatalf("stderr missing step %s:\n%s", marker, stderr)
		}
	}
	if !strings.Contains(stderr, "Installing PodGents in 7 steps") {
		t.Fatalf("installer must announce the step count:\n%s", stderr)
	}
	if !strings.Contains(stderr, "Done. podgents is installed at") {
		t.Fatalf("installer must end with a completion line:\n%s", stderr)
	}
	if runtime.GOOS == "linux" {
		// On Linux, starting the user service must actually call systemctl, not just read running=true.
		if calls := env.read(t, env.callLog); !strings.Contains(calls, "systemctl --user enable --now podgents.service") {
			t.Fatalf("installer must start the user unit through systemctl on linux:\n%s", calls)
		}
	}
}

// Service start fails without a lock conflict: surface the real cause from the log
// and filter out the misleading systemd-only hint for user-level installs.
func TestInstallScriptSurfacesServiceLogOnStartFailure(t *testing.T) {
	env := newScriptEnv(t, statusWithInstance("", 0, "", false))
	logPath := filepath.Join(env.dataDir, "daemon.err.log")
	writeFile(t, logPath, strings.Join([]string{
		"podgents daemon: 提示：系统安装未指定 --config（ProtectHome=true 时会失败）",
		"podgents daemon: listen tcp 127.0.0.1:8790: bind: address already in use",
	}, "\n")+"\n", 0o644)

	code, stderr := env.run(t, nil)
	if code != 15 {
		t.Fatalf("exit code = %d, want 15; stderr:\n%s", code, stderr)
	}
	if !strings.Contains(stderr, "bind: address already in use") {
		t.Fatalf("stderr must show the real cause from the service log:\n%s", stderr)
	}
	if !strings.Contains(stderr, "did not reach a running state within 30 seconds") {
		t.Fatalf("stderr must explain the 30s timeout:\n%s", stderr)
	}
	if strings.Contains(stderr, "ProtectHome") {
		t.Fatalf("stderr must not repeat the misleading systemd-only hint:\n%s", stderr)
	}
	if progress := env.read(t, env.progress); !strings.Contains(progress, "service_start_failed") {
		t.Fatalf("failure reason must be service_start_failed:\n%s", progress)
	}
}

// Chinese locale shows Chinese steps; English output must not leak any Chinese
// (human messages are localized; command/path/log text is not translated).
func TestInstallScriptLocalizesHumanMessages(t *testing.T) {
	zhEnv := newScriptEnv(t, statusWithInstance(filepath.Join(t.TempDir(), "x"), 0, "", true))
	code, zh := zhEnv.run(t, map[string]string{"LANG": "zh_CN.UTF-8"})
	if code != 0 {
		t.Fatalf("zh run exit = %d; stderr:\n%s", code, zh)
	}
	if !strings.Contains(zh, "开始安装 PodGents") || !strings.Contains(zh, "数据目录") {
		t.Fatalf("zh output must be Chinese:\n%s", zh)
	}

	enEnv := newScriptEnv(t, statusWithInstance(filepath.Join(t.TempDir(), "x"), 0, "", true))
	code, en := enEnv.run(t, map[string]string{"LANG": "en_US.UTF-8"})
	if code != 0 {
		t.Fatalf("en run exit = %d; stderr:\n%s", code, en)
	}
	for _, r := range en {
		if r >= 0x4E00 && r <= 0x9FFF {
			t.Fatalf("English output must not contain Chinese characters:\n%s", en)
		}
	}
}

// Language precedence matches the CLI: --lang > PODGENTS_LANG > LC_ALL > LC_MESSAGES > LANG > English;
// unknown languages fall back to English instead of using the raw value.
func TestInstallScriptLanguagePrecedence(t *testing.T) {
	cases := []struct {
		name  string
		env   map[string]string
		args  []string
		wantZ bool
	}{
		{"locale zh", map[string]string{"LANG": "zh_CN.UTF-8"}, nil, true},
		{"locale zh plain", map[string]string{"LANG": "zh"}, nil, true},
		{"unknown locale falls back to English", map[string]string{"LANG": "fr_FR.UTF-8"}, nil, false},
		{"PODGENTS_LANG beats LANG", map[string]string{"LANG": "en_US.UTF-8", "PODGENTS_LANG": "zh"}, nil, true},
		{"LC_ALL beats LANG", map[string]string{"LANG": "zh_CN.UTF-8", "LC_ALL": "en_US.UTF-8"}, nil, false},
		{"LC_MESSAGES beats LANG", map[string]string{"LANG": "en_US.UTF-8", "LC_MESSAGES": "zh_CN.UTF-8"}, nil, true},
		{"--lang beats env", map[string]string{"LANG": "en_US.UTF-8"}, []string{"--lang", "zh"}, true},
		{"--lang zh-CN", map[string]string{"LANG": "en_US.UTF-8"}, []string{"--lang", "zh-CN"}, true},
		{"--lang en beats zh env", map[string]string{"LANG": "zh_CN.UTF-8"}, []string{"--lang", "en"}, false},
		{"unsupported --lang falls back to English", map[string]string{"LANG": "zh_CN.UTF-8"}, []string{"--lang", "de"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env := newScriptEnv(t, statusWithInstance(filepath.Join(t.TempDir(), "x"), 0, "", true))
			code, stderr := env.run(t, tc.env, tc.args...)
			if code != 0 {
				t.Fatalf("exit = %d; stderr:\n%s", code, stderr)
			}
			gotZh := strings.Contains(stderr, "开始安装 PodGents")
			if gotZh != tc.wantZ {
				t.Fatalf("Chinese output = %t, want %t; stderr:\n%s", gotZh, tc.wantZ, stderr)
			}
		})
	}
}
