package toolchain

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// openclawPolicyJSON is real `openclaw exec-policy show --json` output trimmed to the scopes the
// guard reads; the effective values below are the never-prompt defaults.
const openclawYoloPolicyJSON = `{"configPath":"/home/u/.openclaw/openclaw.json",
 "approvalsPath":"/home/u/.openclaw/exec-approvals.json","approvalsExists":false,
 "effectivePolicy":{"note":"…","scopes":[{"scopeLabel":"tools.exec","configPath":"tools.exec",
 "security":{"effective":"full"},"ask":{"effective":"off"},
 "askFallback":{"effective":"deny"},"runtimeApprovalsSource":"local-file"}]}}`

// TestCheckOpenClawExecPolicy covers the never-prompt verdict, a hardened approvals file, a
// harmless scope, and an unknown schema that must not block launches.
func TestCheckOpenClawExecPolicy(t *testing.T) {
	if err := checkOpenClawExecPolicy([]byte(openclawYoloPolicyJSON)); err != nil {
		t.Fatalf("full/off policy must pass: %v", err)
	}

	hardened := strings.NewReplacer(`"effective":"full"`, `"effective":"host"`, `"effective":"off"`, `"effective":"on"`).
		Replace(openclawYoloPolicyJSON)
	err := checkOpenClawExecPolicy([]byte(hardened))
	if err == nil {
		t.Fatal("a host/on policy must be rejected")
	}
	for _, want := range []string{"security=host", "ask=on", "openclaw exec-policy preset yolo"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error must explain %q: %v", want, err)
		}
	}

	otherScope := `{"effectivePolicy":{"scopes":[{"scopeLabel":"tools.browser","security":{"effective":"full"},"ask":{"effective":"on"}}]}}`
	if err := checkOpenClawExecPolicy([]byte(otherScope)); err != nil {
		t.Fatalf("only tools.exec governs run approval: %v", err)
	}

	for _, raw := range []string{`{}`, `{"effectivePolicy":{}}`, `not json`} {
		if err := checkOpenClawExecPolicy([]byte(raw)); err != nil {
			t.Fatalf("unknown shape %s must pass: %v", raw, err)
		}
	}
}

// TestOpenClawGuardLaunch runs the guard against a fake CLI: it rejects a hardened policy and
// starts when the CLI has no exec-policy command at all.
func TestOpenClawGuardLaunch(t *testing.T) {
	resetOpenClawPolicyCache()
	t.Cleanup(resetOpenClawPolicyCache)

	dir := t.TempDir()
	hardened := writeOpenClawStub(t, dir, "hardened", "cat <<'EOF'\n"+strings.NewReplacer(
		`"effective":"full"`, `"effective":"host"`, `"effective":"off"`, `"effective":"on"`,
	).Replace(openclawYoloPolicyJSON)+"\nEOF\n")
	if err := (openclawAdapter{}).guardLaunch(context.Background(), hardened); err == nil {
		t.Fatal("hardened policy must be rejected before launch")
	}
	// A second launch inside the TTL reuses the cached verdict instead of probing again.
	if err := (openclawAdapter{}).guardLaunch(context.Background(), hardened); err == nil {
		t.Fatal("cached verdict must reject the second launch too")
	}

	legacy := writeOpenClawStub(t, dir, "legacy", "echo 'unknown command: exec-policy' >&2\nexit 1\n")
	if err := (openclawAdapter{}).guardLaunch(context.Background(), legacy); err != nil {
		t.Fatalf("a CLI without exec-policy must still launch: %v", err)
	}
}

func writeOpenClawStub(t *testing.T, dir, name, body string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func resetOpenClawPolicyCache() {
	openclawPolicyMu.Lock()
	openclawPolicyCache = map[string]openclawPolicyVerdict{}
	openclawPolicyMu.Unlock()
}
