package executor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	v1 "github.com/podgents/podgents/contracts/go/v1"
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
}

// Runs on a user-connected machine carry no model service and must stay untouched.
func TestOfficialRuntimeEnvSkipsMachineRuns(t *testing.T) {
	executor := &Executor{opts: Options{RuntimeHome: t.TempDir()}}
	env, model, err := executor.officialRuntimeEnv(&v1.RunLease{Model: "sonnet"}, "ws-1")
	if err != nil || len(env) != 0 || model != "" {
		t.Fatalf("machine run = (%v, %q, %v), want nothing injected", env, model, err)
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
