package vdesktop

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func writeFakeBoxLiteScript(t *testing.T, logPath, extraBody string) string {
	t.Helper()
	binDir := t.TempDir()
	fakeBin := filepath.Join(binDir, "boxlite")
	script := "#!/bin/sh\n" +
		"(\n" +
		"  printf '%s' \"$1\"\n" +
		"  shift\n" +
		"  for arg in \"$@\"; do\n" +
		"    printf '\\t%s' \"$arg\"\n" +
		"  done\n" +
		"  printf '\\n'\n" +
		") >> " + strconv.Quote(logPath) + "\n" +
		extraBody + "\n" +
		"exit 0\n"
	if err := os.WriteFile(fakeBin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return fakeBin
}

func readFakeBoxLiteCalls(t *testing.T, logPath string) [][]string {
	t.Helper()
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read fake boxlite log: %v", err)
	}
	var calls [][]string
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if line == "" {
			continue
		}
		calls = append(calls, strings.Split(line, "\t"))
	}
	return calls
}

func TestBoxLiteBackendStartFlagsTokenMountAndBootExec(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake boxlite binary requires POSIX sh")
	}

	dataDir := t.TempDir()
	workspaceDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "calls.log")
	portFile := filepath.Join(t.TempDir(), "port.txt")

	// Pre-plant a symlink at stream.token to verify Start unlinks it instead of writing through it.
	secDir := filepath.Join(RootDir(dataDir), "box-run")
	if err := os.MkdirAll(secDir, 0o700); err != nil {
		t.Fatal(err)
	}
	symlinkTarget := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(symlinkTarget, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(symlinkTarget, filepath.Join(secDir, "stream.token")); err != nil {
		t.Fatal(err)
	}

	// Capture the published port argument during `boxlite run` so the test can serve /health on it.
	extra := `
if [ "$1" = "run" ]; then
  prev=""
  for arg in "$@"; do
    if [ "$prev" = "-p" ]; then
      printf '%s' "$arg" > ` + strconv.Quote(portFile) + `
      break
    fi
    prev="$arg"
  done
fi
`
	fakeBin := writeFakeBoxLiteScript(t, logPath, extra)

	backend := &BoxLiteBackend{
		DataDir:  dataDir,
		GOOS:     "darwin",
		GOARCH:   "arm64",
		LookPath: func(string) (string, error) { return fakeBin, nil },
	}
	spec, err := (Config{Enabled: true, Backend: "boxlite"}).Normalize()
	if err != nil {
		t.Fatal(err)
	}

	// Start a loopback /health server as soon as fake `boxlite run` records the allocated port.
	srvErrCh := make(chan error, 1)
	stopWatch := make(chan struct{})
	var srvMu sync.Mutex
	var srv *http.Server
	go func() {
		defer close(srvErrCh)
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			select {
			case <-stopWatch:
				return
			default:
			}
			raw, err := os.ReadFile(portFile)
			if err != nil || len(raw) == 0 {
				time.Sleep(15 * time.Millisecond)
				continue
			}
			hostPort, _, ok := strings.Cut(strings.TrimSpace(string(raw)), ":")
			if !ok {
				return
			}
			ln, err := net.Listen("tcp", "127.0.0.1:"+hostPort)
			if err != nil {
				srvErrCh <- err
				return
			}
			mux := http.NewServeMux()
			mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(StreamHealth{OK: true, Viewers: 0})
			})
			s := &http.Server{Handler: mux}
			srvMu.Lock()
			srv = s
			srvMu.Unlock()
			go func() { _ = s.Serve(ln) }()
			return
		}
	}()
	t.Cleanup(func() {
		close(stopWatch)
		<-srvErrCh
		srvMu.Lock()
		s := srv
		srvMu.Unlock()
		if s != nil {
			_ = s.Close()
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	inst, err := backend.Start(ctx, spec, workspaceDir)
	if err != nil {
		t.Fatalf("BoxLiteBackend.Start failed: %v", err)
	}
	if err := <-srvErrCh; err != nil {
		t.Fatalf("health server listen failed: %v", err)
	}

	// Verify symlink target was never overwritten and stream.token is a regular 0600 file.
	outsideBytes, err := os.ReadFile(symlinkTarget)
	if err != nil || string(outsideBytes) != "untouched" {
		t.Fatalf("expected symlink target untouched, got %q err=%v", string(outsideBytes), err)
	}
	tokenInfo, err := os.Lstat(filepath.Join(secDir, "stream.token"))
	if err != nil {
		t.Fatalf("lstat stream.token: %v", err)
	}
	if tokenInfo.Mode()&os.ModeSymlink != 0 || tokenInfo.Mode().Perm() != 0o600 {
		t.Fatalf("unexpected stream.token mode %v", tokenInfo.Mode())
	}

	calls := readFakeBoxLiteCalls(t, logPath)
	var runCall, bootExecCall []string
	var runIdx, execIdx = -1, -1
	for i, call := range calls {
		if len(call) > 0 && call[0] == "run" {
			runCall = call
			runIdx = i
		}
		if len(call) > 0 && call[0] == "exec" {
			bootExecCall = call
			execIdx = i
		}
	}
	if runIdx < 0 {
		t.Fatalf("expected boxlite run call, got %v", calls)
	}
	if execIdx <= runIdx {
		t.Fatalf("expected boot exec call after run, got calls %v", calls)
	}

	wantPortFlag := strconv.Itoa(inst.StreamPort) + ":" + strconv.Itoa(DefaultGuestStreamPort)
	var gotPortFlag, gotSecMount string
	for i := 0; i < len(runCall)-1; i++ {
		if runCall[i] == "-p" {
			gotPortFlag = runCall[i+1]
		}
		if runCall[i] == "-v" && strings.Contains(runCall[i+1], ":/run/podgents") {
			gotSecMount = runCall[i+1]
		}
	}
	if gotPortFlag != wantPortFlag {
		t.Fatalf("boxlite -p = %q, want %q (without bind IP prefix)", gotPortFlag, wantPortFlag)
	}
	wantSecMount := secDir + ":/run/podgents"
	if gotSecMount != wantSecMount {
		t.Fatalf("boxlite secrets mount = %q, want %q (writable for auto-idmap)", gotSecMount, wantSecMount)
	}

	wantBootExec := []string{"exec", backend.boxName(), "--", "true"}
	if strings.Join(bootExecCall, "\x00") != strings.Join(wantBootExec, "\x00") {
		t.Fatalf("boot exec call = %v, want %v", bootExecCall, wantBootExec)
	}
}

func TestBoxLiteBackendStartCleansUpOnBootExecFailure(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake boxlite binary requires POSIX sh")
	}

	dataDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "calls.log")
	extra := `
if [ "$1" = "exec" ]; then
  echo "guest container failed to start" >&2
  exit 1
fi
`
	fakeBin := writeFakeBoxLiteScript(t, logPath, extra)
	backend := &BoxLiteBackend{
		DataDir:  dataDir,
		GOOS:     "darwin",
		GOARCH:   "arm64",
		LookPath: func(string) (string, error) { return fakeBin, nil },
	}
	spec, err := (Config{Enabled: true, Backend: "boxlite"}).Normalize()
	if err != nil {
		t.Fatal(err)
	}

	_, err = backend.Start(context.Background(), spec, "")
	if err == nil || !strings.Contains(err.Error(), "guest container failed to start") {
		t.Fatalf("expected boot exec failure error, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(backend.secretsDir(), "stream.token")); !os.IsNotExist(statErr) {
		t.Fatalf("expected stream.token removed on failure, stat err=%v", statErr)
	}
	calls := readFakeBoxLiteCalls(t, logPath)
	last := calls[len(calls)-1]
	if len(last) < 3 || last[0] != "rm" || last[1] != "-f" || last[2] != backend.boxName() {
		t.Fatalf("expected rm -f cleanup after boot exec failure, got calls %v", calls)
	}
}

func TestBoxLiteBackendExecPassesSeparatorBeforeCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell script fake boxlite binary requires POSIX sh")
	}

	dataDir := t.TempDir()
	logPath := filepath.Join(t.TempDir(), "calls.log")
	extra := `
if [ "$1" = "exec" ]; then
  cat
  exit 7
fi
`
	fakeBin := writeFakeBoxLiteScript(t, logPath, extra)
	backend := &BoxLiteBackend{
		DataDir:  dataDir,
		GOOS:     "darwin",
		GOARCH:   "arm64",
		LookPath: func(string) (string, error) { return fakeBin, nil },
	}

	var stdout bytes.Buffer
	res, err := backend.Exec(
		context.Background(),
		State{WorkspaceMount: "/tmp/ws"},
		[]string{"ls", "-la"},
		ExecOptions{
			Env:    []string{"FOO=bar"},
			Stdin:  strings.NewReader("payload"),
			Stdout: &stdout,
		},
	)
	if err != nil {
		t.Fatalf("Exec returned unexpected error: %v", err)
	}
	if res.ExitCode != 7 {
		t.Fatalf("Exec exit code = %d, want 7", res.ExitCode)
	}
	if stdout.String() != "payload" {
		t.Fatalf("Exec stdout = %q, want %q", stdout.String(), "payload")
	}

	calls := readFakeBoxLiteCalls(t, logPath)
	if len(calls) != 1 {
		t.Fatalf("expected 1 boxlite call, got %v", calls)
	}
	want := []string{
		"exec", "-w", "/workspace", "-i", "-e", "FOO=bar",
		backend.boxName(), "--", "/usr/local/bin/vdesktop-env", "ls", "-la",
	}
	if strings.Join(calls[0], "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("boxlite exec args = %v, want %v", calls[0], want)
	}
}
