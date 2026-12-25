package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fakeToolDetector(tool Tool, binary, help, auth string) *Detector {
	detector := New(nil, map[string]string{string(tool): "0.0.1"}, time.Second)
	detector.LookPath = func(string) (string, error) { return "/opt/fake/" + binary, nil }
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		switch {
		case len(args) == 1 && args[0] == "--version":
			return binary + " 9.9.9\n", nil
		case len(args) == 1 && args[0] == "--help":
			return help, nil
		case len(args) >= 2 && args[0] == "auth" && args[1] == "status":
			return auth, nil
		case len(args) >= 2 && args[0] == "login" && args[1] == "status":
			return auth, nil
		case len(args) == 1 && args[0] == "--list-models":
			return "provider model\nmagpie group/test\n", nil
		case len(args) >= 2 && args[0] == "auth" && args[1] == "check":
			return `{"status":"ready","provider":"magpie"}`, nil
		}
		return "", nil
	}
	return detector
}

func capabilityStatus(detection Detection, name CapabilityName) CapabilityStatus {
	for _, capability := range detection.Capabilities {
		if capability.Name == name {
			return capability.Status
		}
	}
	return ""
}

func TestClaudeCapabilitiesFromRealFlags(t *testing.T) {
	help := strings.Join([]string{
		"--input-format <format> output input format (text, stream-json)",
		"--output-format <format> (text, json, stream-json)",
		"--resume <session-id>",
		"--model <model>",
		"--effort <level>",
		"--mcp-config <configs...>",
		"mcp   Manage MCP servers",
		"--disable-slash-commands",
	}, "\n")
	detector := fakeToolDetector(ClaudeCode, "claude", help, `{"loggedIn":true,"authMethod":"oauth_token"}`)
	detection := detector.Detect(context.Background(), ClaudeCode)
	if detection.Authenticated == nil || !*detection.Authenticated {
		t.Fatalf("claude auth status should be parsed: %+v", detection)
	}
	for _, name := range CapabilityNames {
		if status := capabilityStatus(detection, name); status != StatusSupported {
			t.Fatalf("claude capability %s = %q, want supported", name, status)
		}
	}
	if !strings.Contains(detection.Capabilities[0].Note, "9.9.9") {
		t.Fatalf("capability notes must cite verified version: %+v", detection.Capabilities[0])
	}
}

func TestCodexCapabilitiesReportInherentGaps(t *testing.T) {
	// Real 0.164.0 --help: app-server provides turn/steer and thread/resume.
	help := strings.Join([]string{
		"  app-server        [experimental] Run the app server or related tooling",
		"  resume            Resume a previous interactive session",
		"--json             Print events to stdout as JSONL",
		"-m, --model <MODEL>",
		"  mcp               Manage external MCP servers",
		"  plugin            Manage Codex plugins",
	}, "\n")
	detector := fakeToolDetector(Codex, "codex", help, "API key configured - sk-***")
	detection := detector.Detect(context.Background(), Codex)
	if detection.Authenticated == nil || !*detection.Authenticated {
		t.Fatalf("codex login status should be parsed: %+v", detection)
	}
	if status := capabilityStatus(detection, CapabilityAppendInput); status != StatusSupported {
		t.Fatalf("codex append = %q, want supported via app-server turn/steer", status)
	}
	// Skills means native skill support; without skills/list in the protocol schema, do not claim support.
	if status := capabilityStatus(detection, CapabilitySkills); status != StatusUnsupported {
		t.Fatalf("codex skills without skills/list = %q, want unsupported", status)
	}
	for _, name := range []CapabilityName{CapabilityResumeSession, CapabilityToolEvents, CapabilityUsageReport, CapabilityModelSelect, CapabilityMCP} {
		if status := capabilityStatus(detection, name); status != StatusSupported {
			t.Fatalf("codex capability %s = %q, want supported", name, status)
		}
	}
}

// TestCodexSkillsFollowAppServerSchema checks Codex native skills support:
// it is supported only when the tool-generated app-server protocol schema includes skills/list.
func TestCodexSkillsFollowAppServerSchema(t *testing.T) {
	help := strings.Join([]string{
		"  app-server        [experimental] Run the app server or related tooling",
		"-m, --model <MODEL>",
	}, "\n")
	detector := fakeToolDetector(Codex, "codex", help, "API key configured - sk-***")
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		switch {
		case len(args) == 1 && args[0] == "--version":
			return "codex 0.164.0\n", nil
		case len(args) == 1 && args[0] == "--help":
			return help, nil
		case len(args) >= 2 && args[0] == "login" && args[1] == "status":
			return "API key configured", nil
		case len(args) >= 4 && args[0] == "app-server" && args[1] == "generate-json-schema":
			out := args[len(args)-1]
			payload := `{"oneOf":[{"properties":{"method":{"enum":["skills/list","skills/config/write"]}}}]}`
			if err := os.WriteFile(filepath.Join(out, "ClientRequest.json"), []byte(payload), 0o644); err != nil {
				return "", err
			}
			return "", nil
		}
		return "", nil
	}
	detection := detector.Detect(context.Background(), Codex)
	if status := capabilityStatus(detection, CapabilitySkills); status != StatusSupported {
		t.Fatalf("codex skills = %q, want supported when the schema exposes skills/list", status)
	}
	note := ""
	for _, capability := range detection.Capabilities {
		if capability.Name == CapabilitySkills {
			note = capability.Note
		}
	}
	if !strings.Contains(note, ".codex/skills") {
		t.Fatalf("skills note must name the delivery directory, got %q", note)
	}
}

func TestCodexAppendFallsBackWithoutAppServer(t *testing.T) {
	help := strings.Join([]string{
		"  resume            Resume a previous interactive session",
		"--json             Print events to stdout as JSONL",
		"-m, --model <MODEL>",
	}, "\n")
	detector := fakeToolDetector(Codex, "codex", help, "API key configured - sk-***")
	detection := detector.Detect(context.Background(), Codex)
	if status := capabilityStatus(detection, CapabilityAppendInput); status != StatusUnsupported {
		t.Fatalf("codex append without app-server = %q, want unsupported", status)
	}
}

func TestPiCapabilitiesRequireRPCForAppend(t *testing.T) {
	help := strings.Join([]string{
		"--mode <mode> Output mode: text, json, or rpc",
		"--resume",
		"--session <path|id>",
		"--model <pattern>",
		"--thinking <level>",
		"--skill <path>",
		"  mcp <command>",
	}, "\n")
	detector := fakeToolDetector(Pi, "pi", help, "")
	detection := detector.Detect(context.Background(), Pi)
	if status := capabilityStatus(detection, CapabilityAppendInput); status != StatusSupported {
		t.Fatalf("pi append = %q, want supported via rpc", status)
	}
	if status := capabilityStatus(detection, CapabilitySkills); status != StatusSupported {
		t.Fatalf("pi skills = %q, want supported", status)
	}
	if detection.Authenticated == nil || !*detection.Authenticated {
		t.Fatalf("pi auth check should report ready: %+v", detection)
	}
}

func TestUnreadableHelpStaysUnsupported(t *testing.T) {
	detector := fakeToolDetector(ClaudeCode, "claude", "", `{"loggedIn":false}`)
	detection := detector.Detect(context.Background(), ClaudeCode)
	for _, capability := range detection.Capabilities {
		if capability.Status != StatusUnsupported {
			t.Fatalf("unreadable help must keep %s unsupported, got %q", capability.Name, capability.Status)
		}
	}
	if detection.Authenticated == nil || *detection.Authenticated {
		t.Fatalf("loggedIn=false must be reported: %+v", detection)
	}
}

// TestGeminiCapabilitiesFollowACP verifies Gemini is probed as an ACP tool: no in-turn append,
// resume/model/MCP/usage through the protocol, and skills from its own skill directories.
func TestGeminiCapabilitiesFollowACP(t *testing.T) {
	help := strings.Join([]string{
		"--acp  Starts the agent in ACP mode",
		"--approval-mode  Set the approval mode",
		"--model <model>",
		"--list-models  List available Gemini models and exit",
	}, "\n")
	detection := fakeToolDetector(Gemini, "gemini", help, "").Detect(context.Background(), Gemini)
	if status := capabilityStatus(detection, CapabilityAppendInput); status != StatusUnsupported {
		t.Fatalf("gemini append = %q, want unsupported without a steer entry point", status)
	}
	if status := capabilityStatus(detection, CapabilityResumeSession); status != StatusSupported {
		t.Fatalf("gemini resume = %q, want supported via session/load", status)
	}
	if status := capabilityStatus(detection, CapabilityModelSelect); status != StatusSupported {
		t.Fatalf("gemini model select = %q, want supported via session/set_model", status)
	}
	if status := capabilityStatus(detection, CapabilitySkills); status != StatusSupported {
		t.Fatalf("gemini skills = %q, want supported via .gemini/skills", status)
	}
	if detection.Authenticated != nil {
		t.Fatalf("gemini has no login-status command, auth must stay unverified: %+v", detection.Authenticated)
	}
}

func TestAntigravityDetectionAuthModelsAndCapabilities(t *testing.T) {
	help := strings.Join([]string{
		"Usage of agy:",
		"  --conversation                  Resume a previous conversation by ID",
		"  --dangerously-skip-permissions  Auto-approve all tool permission requests",
		"  --disable-slash-commands        Disable slash command and skill expansion",
		"  --effort                        Reasoning effort (low|medium|high|xhigh|max)",
		"  --model                         Model for the current CLI session",
		"  --output-format                 Output format (text, json, stream-json)",
		"  acp                             Start the Agent Client Protocol (ACP) stdio server",
		"  mcp                             Manage MCP servers",
		"  models                          List available models",
	}, "\n")
	detector := New(nil, map[string]string{string(Antigravity): "1.5.12"}, time.Second)
	detector.LookPath = func(string) (string, error) { return "/Users/test/.local/bin/agy", nil }
	modelsCalls := 0
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		switch {
		case len(args) == 1 && args[0] == "--version":
			return "1.5.12\n", nil
		case len(args) == 1 && args[0] == "--help":
			return help, nil
		case len(args) == 1 && args[0] == "models":
			modelsCalls++
			return "\r⠋ Fetching available models...\rgemini-4-neon-high              Gemini 4 Neon (High)\nclaude-opus-5-5-high            Claude Opus 5.5 (High)\n", nil
		}
		return "", nil
	}

	detection := detector.Detect(context.Background(), Antigravity)
	if modelsCalls != 1 {
		t.Fatalf("agy models should be called once per Detect, got %d", modelsCalls)
	}
	if detection.Version != "1.5.12" || detection.VersionSupported == nil || !*detection.VersionSupported {
		t.Fatalf("version must be supported: %+v", detection)
	}
	if detection.Authenticated == nil || !*detection.Authenticated {
		t.Fatalf("agy models success must mark authenticated=true: %+v", detection)
	}
	if len(detection.Models) != 2 || detection.Models[0].ID != "gemini-4-neon-high" {
		t.Fatalf("models = %+v", detection.Models)
	}
	for _, capName := range CapabilityNames {
		if status := capabilityStatus(detection, capName); status != StatusSupported {
			t.Fatalf("antigravity capability %s = %q, want supported", capName, status)
		}
	}

	legacy := fakeToolDetector(Antigravity, "agy", "Usage of agy:\n  --print  Run a single prompt\n  --model  Select model\n", "").Detect(context.Background(), Antigravity)
	if status := capabilityStatus(legacy, CapabilityAppendInput); status != StatusUnsupported {
		t.Fatalf("legacy agy without acp must report unsupported, got %q", status)
	}
}

func TestQwenAndQoderCNCapabilitiesArePopulated(t *testing.T) {
	help := strings.Join([]string{
		"--output-format <format>",
		"--input-format <format>",
		"--resume <id>",
		"--model <model>",
		"--mcp-config <file>",
	}, "\n")
	for _, tool := range []Tool{Qwen, QoderCN} {
		detection := fakeToolDetector(tool, DefaultBinary(tool), help, "").Detect(context.Background(), tool)
		if len(detection.Capabilities) != len(CapabilityNames) {
			t.Fatalf("%s capabilities len = %d, want %d", tool, len(detection.Capabilities), len(CapabilityNames))
		}
		if status := capabilityStatus(detection, CapabilityModelSelect); status != StatusSupported {
			t.Fatalf("%s model_select = %q, want supported", tool, status)
		}
	}
}

func TestClineKiloGooseCapabilitiesFollowACP(t *testing.T) {
	clineHelp := "--acp  Run in Agent Client Protocol (ACP) mode\n--auto-approve <boolean>  Auto-approve tool calls\n"
	cline := fakeToolDetector(Cline, "cline", clineHelp, "").Detect(context.Background(), Cline)
	for _, capName := range []CapabilityName{CapabilityResumeSession, CapabilityToolEvents, CapabilityModelSelect, CapabilitySkills} {
		if status := capabilityStatus(cline, capName); status != StatusSupported {
			t.Fatalf("cline capability %s = %q, want supported", capName, status)
		}
	}
	for _, capName := range []CapabilityName{CapabilityMCP, CapabilityUsageReport, CapabilityAppendInput} {
		if status := capabilityStatus(cline, capName); status != StatusUnsupported {
			t.Fatalf("cline capability %s = %q, want unsupported", capName, status)
		}
	}

	acpHelp := "Usage: tool acp [options]\n  --help     Show help\n  --version  Show version\n"
	for _, tool := range []Tool{Kilo, Goose} {
		detection := fakeToolDetector(tool, DefaultBinary(tool), acpHelp, "").Detect(context.Background(), tool)
		for _, capName := range []CapabilityName{
			CapabilityResumeSession, CapabilityToolEvents, CapabilityUsageReport, CapabilityModelSelect, CapabilityMCP, CapabilitySkills,
		} {
			if status := capabilityStatus(detection, capName); status != StatusSupported {
				t.Fatalf("%s capability %s = %q, want supported", tool, capName, status)
			}
		}
		if status := capabilityStatus(detection, CapabilityAppendInput); status != StatusUnsupported {
			t.Fatalf("%s append = %q, want unsupported", tool, status)
		}
	}
}

func TestCommandCodeDetectionAuthFallbackAndCapabilities(t *testing.T) {
	help := "Command Code v1.96.1\nCommands\n  command-code status  Show authentication status\n  command-code acp     Run as an ACP agent over stdio\nOptions\n  -m, --model <model>\n  --effort <level>\n"
	var lookedUp []string
	detector := New(nil, nil, time.Second)
	detector.LookPath = func(name string) (string, error) {
		lookedUp = append(lookedUp, name)
		if name == "cmdc" {
			return "/usr/local/bin/cmdc", nil
		}
		return "", os.ErrNotExist
	}
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "--version":
			return "1.96.1\n", nil
		case "--help":
			return help, nil
		case "status --json":
			return `{"authenticated":true,"version":"1.96.1","user":"alice"}`, nil
		default:
			return "", nil
		}
	}
	detector.RunRPC = func(_ context.Context, _ string, _, _, _ []string) (string, error) {
		return strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`,
			`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"cc-1","models":{"availableModels":[{"modelId":"deepseek/deepseek-v4-pro","name":"DeepSeek V4 Pro"}]},"configOptions":[{"id":"effort","category":"thought_level","currentValue":"default","options":[{"value":"default","name":"Default"},{"value":"low","name":"Low"},{"value":"high","name":"High"}]}]}}`,
		}, "\n"), nil
	}

	detection := detector.Detect(context.Background(), CommandCode)
	if !detection.Installed || detection.Binary != "/usr/local/bin/cmdc" || detection.Version != "1.96.1" {
		t.Fatalf("unexpected detection: %+v", detection)
	}
	if strings.Join(lookedUp, ",") != "command-code,cmdc" {
		t.Fatalf("lookup order = %v, want [command-code cmdc]", lookedUp)
	}
	if detection.Authenticated == nil || !*detection.Authenticated {
		t.Fatalf("authenticated = %v, want true", detection.Authenticated)
	}
	for _, capName := range []CapabilityName{
		CapabilityResumeSession, CapabilityToolEvents, CapabilityUsageReport, CapabilityModelSelect, CapabilityMCP, CapabilitySkills,
	} {
		if status := capabilityStatus(detection, capName); status != StatusSupported {
			t.Fatalf("command-code capability %s = %q, want supported", capName, status)
		}
	}
	if status := capabilityStatus(detection, CapabilityAppendInput); status != StatusUnsupported {
		t.Fatalf("command-code append = %q, want unsupported", status)
	}
	if len(detection.Models) != 1 || detection.Models[0].ID != "deepseek/deepseek-v4-pro" ||
		detection.Models[0].Label != "DeepSeek V4 Pro" ||
		strings.Join(detection.Models[0].ThinkingLevels, ",") != "low,high" ||
		detection.Models[0].DefaultThinkingLevel != "" {
		t.Fatalf("unexpected command-code models: %+v", detection.Models)
	}

	// Ensure `cmd` is never included in BinaryCandidates to avoid colliding with Windows cmd.exe.
	for _, candidate := range BinaryCandidates(CommandCode) {
		if candidate == "cmd" {
			t.Fatalf("command-code candidates must not include cmd: %v", BinaryCandidates(CommandCode))
		}
	}

	// Logged-out status JSON returns authenticated=false with empty note.
	auth, note := parseCommandCodeAuth(`{"authenticated":false,"version":"1.96.1"}`, os.ErrPermission)
	if auth == nil || *auth || note != "" {
		t.Fatalf("logged-out auth = (%v, %q), want (false, \"\")", auth, note)
	}
	// Trailing non-JSON notice after status JSON must still decode the first JSON object cleanly.
	auth, note = parseCommandCodeAuth("{\"authenticated\":false,\"version\":\"1.96.1\"}\nUpdate available: 1.97.0\n", os.ErrPermission)
	if auth == nil || *auth || note != "" {
		t.Fatalf("status JSON with trailing notice = (%v, %q), want (false, \"\")", auth, note)
	}
	// Plain-text "unauthenticated" fallback must return false rather than matching "authenticated".
	auth, note = parseCommandCodeAuth("Status: unauthenticated", os.ErrPermission)
	if auth == nil || *auth || note != "" {
		t.Fatalf("unauthenticated text = (%v, %q), want (false, \"\")", auth, note)
	}
	// Error in status JSON stays unknown rather than falsely reporting logged out.
	auth, note = parseCommandCodeAuth(`{"authenticated":false,"version":"1.96.1","error":"network timeout"}`, os.ErrPermission)
	if auth != nil || note != "auth_status_unreadable" {
		t.Fatalf("errored auth = (%v, %q), want (nil, auth_status_unreadable)", auth, note)
	}

	// Older binary without `acp` in --help must not claim ACP capabilities.
	legacy := fakeToolDetector(CommandCode, "command-code", "Usage: command-code [prompt] [options]\n  --version  Output version\n  --model    Select model\n", "").Detect(context.Background(), CommandCode)
	if status := capabilityStatus(legacy, CapabilityResumeSession); status != StatusUnsupported {
		t.Fatalf("legacy command-code without acp must report unsupported, got %q", status)
	}
}

func TestMistralVibeDetectionAndAuth(t *testing.T) {
	help := "usage: vibe-acp [-h] [-v] [--setup]\n\nRun Mistral Vibe in ACP mode\n\noptions:\n  -h, --help     show this help message and exit\n  -v, --version  show program's version number and exit\n  --setup        Sign in to Mistral or register an API key, then exit\n"
	detector := New(nil, nil, 0)
	detector.LookPath = func(name string) (string, error) {
		if name == "vibe-acp" {
			return "/usr/local/bin/vibe-acp", nil
		}
		return "", os.ErrNotExist
	}
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "--version":
			return "vibe-acp 3.2.3\n", nil
		case "--help":
			return help, nil
		default:
			return "", nil
		}
	}
	var rpcArgs []string
	var rpcReqs []string
	detector.RunRPC = func(_ context.Context, _ string, args, reqs, _ []string) (string, error) {
		rpcArgs = append([]string(nil), args...)
		rpcReqs = append([]string(nil), reqs...)
		return strings.Join([]string{
			`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}`,
			`{"jsonrpc":"2.0","id":2,"result":{"authenticated":true,"authState":"ready"}}`,
		}, "\n"), nil
	}

	detection := detector.Detect(context.Background(), MistralVibe)
	if !detection.Installed || detection.Binary != "/usr/local/bin/vibe-acp" || detection.Version != "3.2.3" {
		t.Fatalf("unexpected detection: %+v", detection)
	}
	if len(rpcArgs) != 0 {
		t.Fatalf("vibe-acp RunRPC args = %v, want empty", rpcArgs)
	}
	if len(rpcReqs) != 2 || !strings.Contains(rpcReqs[1], `"_auth/status"`) {
		t.Fatalf("vibe-acp auth probe requests = %v, want initialize + _auth/status", rpcReqs)
	}
	if detection.Authenticated == nil || !*detection.Authenticated || detection.AuthNote != "" {
		t.Fatalf("authenticated = (%v, %q), want (true, \"\")", detection.Authenticated, detection.AuthNote)
	}
	for _, capName := range []CapabilityName{
		CapabilityResumeSession, CapabilityToolEvents, CapabilityUsageReport, CapabilityMCP, CapabilitySkills,
	} {
		if status := capabilityStatus(detection, capName); status != StatusSupported {
			t.Fatalf("mistral-vibe capability %s = %q, want supported", capName, status)
		}
	}
	for _, capName := range []CapabilityName{CapabilityAppendInput, CapabilityModelSelect} {
		if status := capabilityStatus(detection, capName); status != StatusUnsupported {
			t.Fatalf("mistral-vibe capability %s = %q, want unsupported", capName, status)
		}
	}
	if len(detection.Models) != 0 {
		t.Fatalf("mistral-vibe models must stay empty while model switching is disabled, got %+v", detection.Models)
	}

	// Unauthenticated _auth/status returns false with empty note.
	auth, note := parseMistralVibeAuth(`{"jsonrpc":"2.0","id":2,"result":{"authenticated":false,"authState":"unauthenticated"}}`, nil)
	if auth == nil || *auth || note != "" {
		t.Fatalf("unauthenticated auth = (%v, %q), want (false, \"\")", auth, note)
	}
	// Config error stays unknown rather than falsely reporting logged out.
	auth, note = parseMistralVibeAuth(`{"jsonrpc":"2.0","id":2,"result":{"authenticated":false,"configError":"invalid config.toml"}}`, nil)
	if auth != nil || note != "auth_status_unreadable" {
		t.Fatalf("config-errored auth = (%v, %q), want (nil, auth_status_unreadable)", auth, note)
	}
	// JSON-RPC error returns unreadable.
	auth, note = parseMistralVibeAuth(`{"jsonrpc":"2.0","id":2,"error":{"code":-32601,"message":"method not found"}}`, nil)
	if auth != nil || note != "auth_status_unreadable" {
		t.Fatalf("rpc-errored auth = (%v, %q), want (nil, auth_status_unreadable)", auth, note)
	}
	// Empty output with transport error returns unavailable.
	auth, note = parseMistralVibeAuth("", os.ErrPermission)
	if auth != nil || note != "auth_status_unavailable" {
		t.Fatalf("unavailable auth = (%v, %q), want (nil, auth_status_unavailable)", auth, note)
	}
}

func TestDetectCrushCapabilitiesAuthAndModels(t *testing.T) {
	help := "Crush - Terminal AI coding agent\n\nUsage:\n  crush [command]\n\nAvailable Commands:\n  acp         Run Crush as an Agent Client Protocol agent\n  models      List all available models\n\nFlags:\n  -y, --yolo  Skip permission prompts\n"
	detector := New(nil, nil, 0)
	detector.LookPath = func(name string) (string, error) {
		if name == "crush" {
			return "/usr/local/bin/crush", nil
		}
		return "", os.ErrNotExist
	}
	detector.Run = func(_ context.Context, _ string, args ...string) (string, error) {
		switch strings.Join(args, " ") {
		case "--version":
			return "crush version 1.2.1\n", nil
		case "--help":
			return help, nil
		default:
			return "", nil
		}
	}
	detector.RunRPC = func(_ context.Context, _ string, args, reqs, _ []string) (string, error) {
		if len(reqs) == 1 && strings.Contains(reqs[0], `"initialize"`) {
			return `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"authMethods":[]}}` + "\n", nil
		}
		if len(reqs) == 2 && strings.Contains(reqs[1], `"session/new"`) {
			return strings.Join([]string{
				`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"authMethods":[]}}`,
				`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"sess-1","configOptions":[{"id":"model","category":"model","currentValue":"anthropic/claude-sonnet-4","options":[{"value":"anthropic/claude-sonnet-4","name":"Claude Sonnet 4"},{"value":"openai/gpt-4o","name":"GPT-4o"}]},{"id":"reasoning_effort","category":"thought_level","currentValue":"medium","options":[{"value":"low","name":"Low"},{"value":"medium","name":"Medium"},{"value":"high","name":"High"}]}]}}`,
			}, "\n"), nil
		}
		return "", nil
	}

	detection := detector.Detect(context.Background(), Crush)
	if !detection.Installed || detection.Binary != "/usr/local/bin/crush" || detection.Version != "1.2.1" {
		t.Fatalf("unexpected detection: %+v", detection)
	}
	if detection.Authenticated == nil || !*detection.Authenticated || detection.AuthNote != "" {
		t.Fatalf("authenticated = (%v, %q), want (true, \"\")", detection.Authenticated, detection.AuthNote)
	}
	for _, capName := range []CapabilityName{
		CapabilityResumeSession, CapabilityToolEvents, CapabilityUsageReport, CapabilityModelSelect, CapabilityMCP, CapabilitySkills,
	} {
		if status := capabilityStatus(detection, capName); status != StatusSupported {
			t.Fatalf("crush capability %s = %q, want supported", capName, status)
		}
	}
	if status := capabilityStatus(detection, CapabilityAppendInput); status != StatusUnsupported {
		t.Fatalf("crush capability append_input = %q, want unsupported", status)
	}
	if len(detection.Models) != 2 || detection.Models[0].ID != "anthropic/claude-sonnet-4" || len(detection.Models[0].ThinkingLevels) != 3 {
		t.Fatalf("crush models = %+v, want active model with 3 reasoning levels", detection.Models)
	}
	if detection.Models[1].ID != "openai/gpt-4o" || len(detection.Models[1].ThinkingLevels) != 0 {
		t.Fatalf("crush non-active model must not inherit active model thinking levels, got %+v", detection.Models[1])
	}

	// Older Crush without acp subcommand must report unsupported capabilities.
	legacyHelp := "Crush - Terminal AI coding agent\n\nUsage:\n  crush [flags]\n\nFlags:\n  -y, --yolo  Skip permission prompts\n"
	for _, cap := range capabilitiesFor(Crush, legacyHelp, "1.0.0", codexSkillProbe{}) {
		if cap.Status != StatusUnsupported {
			t.Fatalf("legacy crush capability %s = %q, want unsupported", cap.Name, cap.Status)
		}
	}

	// Unauthenticated initialize returns crush-login auth method.
	auth, note := parseCrushAuth(`{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1,"authMethods":[{"id":"crush-login","name":"Log in with Crush"}]}}`, nil)
	if auth == nil || *auth || note != "" {
		t.Fatalf("unauthenticated crush auth = (%v, %q), want (false, \"\")", auth, note)
	}
	// JSON-RPC error returns unreadable.
	auth, note = parseCrushAuth(`{"jsonrpc":"2.0","id":1,"error":{"code":-32601,"message":"method not found"}}`, nil)
	if auth != nil || note != "auth_status_unreadable" {
		t.Fatalf("rpc-errored crush auth = (%v, %q), want (nil, auth_status_unreadable)", auth, note)
	}
	// Empty output with transport error returns unavailable.
	auth, note = parseCrushAuth("", os.ErrPermission)
	if auth != nil || note != "auth_status_unavailable" {
		t.Fatalf("unavailable crush auth = (%v, %q), want (nil, auth_status_unavailable)", auth, note)
	}
}
