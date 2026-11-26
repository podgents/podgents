package terminal

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/podgents/podgents/daemon/internal/controlplane"
)

// launch is one prepared shell process plus the cleanup its pod kubeconfig needs.
type launch struct {
	command *exec.Cmd
	env     []string
	cleanup func()
}

func noCleanup() {}

// buildLaunch prepares the process for a machine shell or a pod exec.
func (w *Worker) buildLaunch(session controlplane.ShellSession) (launch, error) {
	env := append(os.Environ(), "TERM="+firstNonEmpty(session.Term, "xterm-256color"))
	if session.Target == "pod" || session.Kube != nil {
		return w.buildPodLaunch(session, env)
	}
	shell, err := machineShell()
	if err != nil {
		return launch{}, err
	}
	command := exec.Command(shell, shellArgs(session.Command)...)
	// A login shell resolves the user's home itself. Forcing Dir here fails when the service
	// account's home is not readable (fork/exec permission denied) even though the shell is.
	return launch{command: command, env: env, cleanup: noCleanup}, nil
}

// buildPodLaunch writes a temporary kubeconfig and prepares kubectl exec. The token is never
// placed in argv: it stays in the 0600 file, which is removed when the session ends.
func (w *Worker) buildPodLaunch(session controlplane.ShellSession, env []string) (launch, error) {
	kube := session.Kube
	if kube == nil || strings.TrimSpace(kube.APIServer) == "" || strings.TrimSpace(kube.Token) == "" ||
		strings.TrimSpace(kube.Namespace) == "" || strings.TrimSpace(kube.Pod) == "" {
		return launch{}, errors.New("terminal: pod session is missing cluster credentials or pod identity")
	}
	binary, prefix, err := w.kubectl()
	if err != nil {
		return launch{}, err
	}
	dir, err := os.MkdirTemp(w.opts.DataDir, "terminal-")
	if err != nil {
		return launch{}, fmt.Errorf("terminal: create kubeconfig directory: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	path := filepath.Join(dir, "kubeconfig")
	if err := os.WriteFile(path, kubeconfigFile(kube), 0o600); err != nil {
		cleanup()
		return launch{}, fmt.Errorf("terminal: write kubeconfig: %w", err)
	}
	args := append([]string{}, prefix...)
	args = append(args, "exec", "-n", kube.Namespace, kube.Pod)
	if kube.Container != "" {
		args = append(args, "-c", kube.Container)
	}
	args = append(args, "-i")
	if session.TTY {
		args = append(args, "-t")
	}
	script := session.Command
	if strings.TrimSpace(script) == "" {
		script = "if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi"
	}
	args = append(args, "--", "sh", "-lc", script)
	command := exec.Command(binary, args...)
	command.Env = append(env, "KUBECONFIG="+path)
	return launch{command: command, env: command.Env, cleanup: cleanup}, nil
}

// kubeconfigFile renders a minimal kubeconfig; the CA is public material and the token lives
// only in this file for the duration of the process.
func kubeconfigFile(kube *controlplane.ShellKube) []byte {
	cluster := map[string]any{"server": kube.APIServer}
	if strings.TrimSpace(kube.CAPEM) != "" {
		cluster["certificate-authority-data"] = base64.StdEncoding.EncodeToString([]byte(kube.CAPEM))
	}
	document := map[string]any{
		"apiVersion": "v1",
		"kind":       "Config",
		"clusters": []map[string]any{{
			"name":    "podgents",
			"cluster": cluster,
		}},
		"users": []map[string]any{{
			"name": "podgents",
			"user": map[string]any{"token": kube.Token},
		}},
		"contexts": []map[string]any{{
			"name": "podgents",
			"context": map[string]any{
				"cluster": "podgents", "user": "podgents", "namespace": kube.Namespace,
			},
		}},
		"current-context": "podgents",
	}
	payload, _ := json.Marshal(document)
	return payload
}

// kubectl finds a kubectl binary; k3s bundles one at a symlink that may be missing from PATH,
// so the fixed location and `k3s kubectl` are both tried before failing.
func (w *Worker) kubectl() (string, []string, error) {
	if w.opts.KubectlPath != "" {
		if path, err := exec.LookPath(w.opts.KubectlPath); err == nil {
			return path, nil, nil
		}
		if _, err := os.Stat(w.opts.KubectlPath); err == nil {
			return w.opts.KubectlPath, nil, nil
		}
		return "", nil, fmt.Errorf("terminal: kubectl %s is not executable", w.opts.KubectlPath)
	}
	if path, err := exec.LookPath("kubectl"); err == nil {
		return path, nil, nil
	}
	for _, candidate := range []string{"/usr/local/bin/kubectl", "/usr/bin/kubectl", "/opt/homebrew/bin/kubectl"} {
		if _, err := os.Stat(candidate); err == nil {
			return candidate, nil, nil
		}
	}
	for _, candidate := range []string{"/usr/local/bin/k3s", "k3s"} {
		if path, err := exec.LookPath(candidate); err == nil {
			return path, []string{"kubectl"}, nil
		}
	}
	return "", nil, errors.New("terminal: kubectl is not installed on this machine; pod terminals need kubectl")
}

// parseSize decodes a resize frame written by the gateway.
func parseSize(payload []byte) (int, int, bool) {
	var size struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	}
	if err := json.Unmarshal(payload, &size); err != nil {
		return 0, 0, false
	}
	if size.Cols <= 0 || size.Rows <= 0 || size.Cols > 10000 || size.Rows > 10000 {
		return 0, 0, false
	}
	return size.Cols, size.Rows, true
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return value
		}
	}
	return ""
}
