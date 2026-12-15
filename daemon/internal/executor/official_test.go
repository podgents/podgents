package executor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
	"github.com/podgents/podgents/daemon/internal/tools"
)

func officialLease() *v1.RunLease {
	return &v1.RunLease{
		AgentID: "agent-1",
		Model:   "reasoner",
		Execution: &v1.RunExecution{
			Tool: "pi",
			ModelService: &v1.RunModelService{
				BaseURL: "https://api.example.com/v1", API: "openai-completions",
				APIKey: "sk-official-test", DefaultModel: "fast",
				Models: []v1.RunModel{
					{ID: "fast", Vision: true},
					{ID: "reasoner", Name: "Reasoner", Reasoning: true, ContextWindow: 200000, ThinkingLevels: []string{"low", "high", "max"}},
				},
			},
		},
	}
}

// The official runtime hands the workspace model endpoint to the tool: a private per-Agent home
// with a generated provider, and the key only through the environment.
func TestOfficialRuntimeEnvWritesModelConfig(t *testing.T) {
	home := t.TempDir()
	executor := &Executor{opts: Options{RuntimeHome: home}}
	env, model, err := executor.officialRuntimeEnv(officialLease(), "ws-1")
	if err != nil {
		t.Fatalf("officialRuntimeEnv: %v", err)
	}
	if model != "podgents/reasoner" {
		t.Fatalf("model = %q, want the provider-qualified model", model)
	}
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "PI_CODING_AGENT_DIR=") {
		t.Fatalf("env = %v, want an isolated tool home", env)
	}
	if !strings.Contains(joined, "PODGENTS_MODEL_API_KEY=sk-official-test") {
		t.Fatalf("env = %v, want the key passed through the environment", env)
	}

	data, err := os.ReadFile(filepath.Join(home, "ws-1", "agent-1", "models.json"))
	if err != nil {
		t.Fatalf("read models.json: %v", err)
	}
	content := string(data)
	for _, want := range []string{
		"https://api.example.com/v1", "openai-completions", "$PODGENTS_MODEL_API_KEY",
		"\"reasoner\"", "\"reasoning\": true", "\"thinkingLevelMap\"",
		"\"low\": \"low\"", "\"high\": \"high\"", "\"max\": \"max\"", "\"minimal\": null",
		"\"image\"",
	} {
		if !strings.Contains(content, want) {
			t.Fatalf("models.json missing %q: %s", want, content)
		}
	}
	// The key must never be written next to the configuration that Agents can read.
	if strings.Contains(content, "sk-official-test") {
		t.Fatal("models.json must reference the key variable, not contain the key")
	}

	settingsData, err := os.ReadFile(filepath.Join(home, "ws-1", "agent-1", "settings.json"))
	if err != nil {
		t.Fatalf("read settings.json: %v", err)
	}
	var settings struct {
		DefaultTools []string `json:"defaultTools"`
	}
	if err := json.Unmarshal(settingsData, &settings); err != nil {
		t.Fatalf("parse settings.json: %v", err)
	}
	if !reflect.DeepEqual(settings.DefaultTools, []string{"+codemode"}) {
		t.Fatalf("defaultTools = %v, want [+codemode]", settings.DefaultTools)
	}
}

func TestOfficialRuntimeEnvPreservesExistingPiSettings(t *testing.T) {
	home := t.TempDir()
	agentHome := filepath.Join(home, "ws-1", "agent-1")
	if err := os.MkdirAll(agentHome, 0o700); err != nil {
		t.Fatalf("mkdir agent home: %v", err)
	}
	settingsPath := filepath.Join(agentHome, "settings.json")
	if err := os.WriteFile(settingsPath, []byte(`{"deviceId":"dev-1"}`), 0o600); err != nil {
		t.Fatalf("seed settings.json: %v", err)
	}

	executor := &Executor{opts: Options{RuntimeHome: home}}
	if _, _, err := executor.officialRuntimeEnv(officialLease(), "ws-1"); err != nil {
		t.Fatalf("officialRuntimeEnv: %v", err)
	}

	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("read settings.json: %v", err)
	}
	var merged map[string]any
	if err := json.Unmarshal(raw, &merged); err != nil {
		t.Fatalf("parse settings.json: %v", err)
	}
	if merged["deviceId"] != "dev-1" {
		t.Fatalf("deviceId = %v, want dev-1", merged["deviceId"])
	}
	if !reflect.DeepEqual(merged["defaultTools"], []any{"+codemode"}) {
		t.Fatalf("defaultTools = %v, want [+codemode]", merged["defaultTools"])
	}

	// Explicit defaultTools overrides in the managed home must remain intact across runs.
	custom := `{"deviceId":"dev-1","defaultTools":["-codemode"]}`
	if err := os.WriteFile(settingsPath, []byte(custom), 0o600); err != nil {
		t.Fatalf("write custom settings.json: %v", err)
	}
	if _, _, err := executor.officialRuntimeEnv(officialLease(), "ws-1"); err != nil {
		t.Fatalf("officialRuntimeEnv with override: %v", err)
	}
	after, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatalf("read overridden settings.json: %v", err)
	}
	if string(after) != custom {
		t.Fatalf("settings.json = %s, want explicit override %s untouched", string(after), custom)
	}
}

func TestDesktopPiShell(t *testing.T) {
	root := filepath.Join(t.TempDir(), "桌面 app", "runtime")
	pi := filepath.Join(root, "bin", "pi.exe")
	shell := filepath.Join(root, "bash", "bin", "bash.exe")
	if got := bundledPiShell(pi, ""); got != "" {
		t.Fatalf("missing shell should leave Pi discovery intact: %q", got)
	}
	if err := os.MkdirAll(filepath.Dir(shell), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(shell, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, launcher, current, want string }{
		{"fresh", pi, "", shell},
		{"upgrade", pi, "", shell},
		{"moved", pi, filepath.Join(t.TempDir(), "runtime", "bash", "bin", "bash.exe"), shell},
		{"override", pi, "custom.exe", "custom.exe"},
		{"unix", filepath.Join(root, "bin", "pi"), "", ""},
		{"server", "", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			agent := filepath.Join(home, "ws-1", "agent-1")
			if err := os.MkdirAll(agent, 0o700); err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(agent, "settings.json")
			wantTools := []string{"+codemode"}
			if tc.name != "fresh" {
				wantTools = []string{"-codemode"}
				seed, _ := json.Marshal(map[string]any{"defaultTools": wantTools, "shellPath": tc.current})
				if err := os.WriteFile(file, seed, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			e := &Executor{opts: Options{RuntimeHome: home, BundledTools: map[tools.Tool]string{tools.Pi: tc.launcher}}}
			if _, _, err := e.officialRuntimeEnv(officialLease(), "ws-1"); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				ShellPath    string
				DefaultTools []string
			}
			if err := json.Unmarshal(raw, &got); err != nil || got.ShellPath != tc.want || !reflect.DeepEqual(got.DefaultTools, wantTools) {
				t.Fatalf("settings = %s, want shellPath %q and tools %v", raw, tc.want, wantTools)
			}
		})
	}
}

func TestOfficialRuntimeEnvRecoversInvalidPiSettings(t *testing.T) {
	home := t.TempDir()
	agentHome := filepath.Join(home, "ws-1", "agent-1")
	if err := os.MkdirAll(agentHome, 0o700); err != nil {
		t.Fatalf("mkdir agent home: %v", err)
	}
	settingsPath := filepath.Join(agentHome, "settings.json")
	executor := &Executor{opts: Options{RuntimeHome: home}}

	for _, seed := range []string{"{broken", `{"defaultTools":null}`, `{"defaultTools":"codemode"}`} {
		if err := os.WriteFile(settingsPath, []byte(seed), 0o600); err != nil {
			t.Fatalf("seed %q: %v", seed, err)
		}
		if _, _, err := executor.officialRuntimeEnv(officialLease(), "ws-1"); err != nil {
			t.Fatalf("officialRuntimeEnv for seed %q: %v", seed, err)
		}
		data, err := os.ReadFile(settingsPath)
		if err != nil {
			t.Fatalf("read settings.json for seed %q: %v", seed, err)
		}
		var parsed struct {
			DefaultTools []string `json:"defaultTools"`
		}
		if err := json.Unmarshal(data, &parsed); err != nil {
			t.Fatalf("parse settings.json for seed %q: %v", seed, err)
		}
		if !reflect.DeepEqual(parsed.DefaultTools, []string{"+codemode"}) {
			t.Fatalf("seed %q: defaultTools = %v, want [+codemode]", seed, parsed.DefaultTools)
		}
	}
}

// Runs on a user-connected machine carry no model service and must stay untouched.
func TestOfficialRuntimeEnvSkipsMachineRuns(t *testing.T) {
	home := t.TempDir()
	executor := &Executor{opts: Options{RuntimeHome: home}}
	env, model, err := executor.officialRuntimeEnv(&v1.RunLease{
		AgentID:   "agent-1",
		Tool:      "pi",
		Model:     "sonnet",
		Execution: &v1.RunExecution{Tool: "pi"},
	}, "ws-1")
	if err != nil || len(env) != 0 || model != "" {
		t.Fatalf("machine run = (%v, %q, %v), want nothing injected", env, model, err)
	}
	entries, err := os.ReadDir(home)
	if err != nil {
		t.Fatalf("read runtime home: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("machine run created runtime home files: %v", entries)
	}
}

func TestOfficialRuntimeEnvFailsWithoutRuntimeHome(t *testing.T) {
	executor := &Executor{}
	if _, _, err := executor.officialRuntimeEnv(officialLease(), "ws-1"); err == nil {
		t.Fatal("an official run without a runtime home must fail explicitly")
	}
}

// The desktop app's Pi must not pick up skills from the user's own directories, so toggles for
// discovered skills never reach a desktop run.
func TestDesktopRunsDropDiscoveredSkillToggles(t *testing.T) {
	lease := officialLease()
	lease.Execution.RuntimeSkills = []v1.RunSkillToggle{{Name: "opscli", Path: "/Users/user/.agents/skills/opscli", Enabled: true}}

	desktop := &Executor{opts: Options{NoUserSkills: true}}
	if got := desktop.runtimeSkills(lease); len(got) != 0 {
		t.Fatalf("desktop run toggles = %+v, want none", got)
	}
	machine := &Executor{}
	if got := machine.runtimeSkills(lease); len(got) != 1 {
		t.Fatalf("machine run toggles = %+v, want the configured entry", got)
	}
}
