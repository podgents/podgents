// Descriptor table for execution tools: tool identity, binary, skill directories,
// and execution channel, all in one place.
//
// Sources of truth: the daemon probe table (binary names),
// execenv's project skill directories, and local_skills' user skill paths. Only
// per-tool facts belong here, not platform policy; the capability matrix is still
// determined by what the installed version actually exposes, not inferred from
// this table.
//
// Boundary: Protocol is the execution channel we implement for a tool. Except for
// claude/codex/pi/cursor, the other tools have no structured protocol (ACP, etc.)
// wired up in this repo yet; they run in text mode and are labeled as such, so a
// "declared tool" is never reported as "protocol integrated".
package tools

// Protocol is the protocol family of the execution channel, selecting the adapter
// used to launch and parse.
type Protocol string

const (
	// ProtocolClaude is Claude Code's stream-json input/output (-p + stream-json, can append mid-run).
	// CLIs using the same set of flags follow this family.
	ProtocolClaude Protocol = "claude"
	// ProtocolCodex is Codex's app-server (JSON-RPC, turn/steer append).
	ProtocolCodex Protocol = "codex"
	// ProtocolPi is Pi's RPC mode (prompt/steer).
	ProtocolPi Protocol = "pi"
	// ProtocolCursor is Cursor Agent: stream-json output, prompt via command-line argument, no mid-run append.
	ProtocolCursor Protocol = "cursor"
	// ProtocolACP is Agent Client Protocol (JSON-RPC over stdio): initialize →
	// session/new (or session/load to resume) → session/prompt, with updates pushed
	// as session/update notifications. Upstream ACP tools all use this path; only
	// launch args differ.
	ProtocolACP Protocol = "acp"
	// ProtocolOpenCode is the opencode NDJSON event protocol (run --format json).
	ProtocolOpenCode Protocol = "opencode"
	// ProtocolOpenClaw is openclaw's one-shot JSON result protocol (agent --json --session-id).
	ProtocolOpenClaw Protocol = "openclaw"
	// ProtocolCopilot is GitHub Copilot CLI's headless JSONL protocol (--output-format json --allow-all --no-ask-user).
	ProtocolCopilot Protocol = "copilot"
	// ProtocolDSH is DSH's v2 JSONL stdio protocol (--profile podgents --stdio).
	ProtocolDSH Protocol = "dsh"
	// ProtocolText is the fallback channel: one-shot execution, prompt via command-line
	// argument, plain-text output. The structured protocol for this family is not wired
	// up yet; the capability matrix reports it as not integrated.
	ProtocolText Protocol = "text"
)

// Descriptor holds the static facts of one execution tool.
type Descriptor struct {
	Tool Tool
	// Binary is the default executable name.
	Binary string
	// AlternateBinaries are fallback executable names checked when Binary is not found
	// and no explicit override path is configured.
	AlternateBinaries []string
	// DisplayName is the product display name.
	DisplayName string
	// ProjectSkills is the skill directory under the project (relative to the working
	// directory); empty means no skills are delivered.
	ProjectSkills []string
	// UserSkills is the user-level skill directory (relative to the home directory);
	// used for "import skills from runtime".
	UserSkills []string
	// Protocol selects the adapter used to execute.
	Protocol Protocol
	// LaunchArgs are the arguments that put the tool into structured mode (required for ACP tools).
	LaunchArgs []string
}

// descriptors lists all execution tools. Order is the display order in the UI and heartbeat.
var descriptors = []Descriptor{
	{
		Tool: ClaudeCode, Binary: "claude", DisplayName: "Claude Code", Protocol: ProtocolClaude,
		ProjectSkills: []string{".claude", "skills"}, UserSkills: []string{".claude", "skills"},
	},
	{
		Tool: Codex, Binary: "codex", DisplayName: "Codex", Protocol: ProtocolCodex,
		ProjectSkills: []string{".codex", "skills"}, UserSkills: []string{".codex", "skills"},
	},
	{
		Tool: Pi, Binary: "pi", DisplayName: "Pi", Protocol: ProtocolPi,
		ProjectSkills: []string{".pi", "skills"}, UserSkills: []string{".pi", "agent", "skills"},
	},
	{
		Tool: Gemini, Binary: "gemini", DisplayName: "Gemini CLI", Protocol: ProtocolACP,
		// --approval-mode yolo auto-approves tool calls (ACP permission requests are rejected by the client),
		// --skip-trust trusts project files for this run only so .gemini/skills is delivered without writing settings.
		LaunchArgs:    []string{"--acp", "--approval-mode", "yolo", "--skip-trust"},
		ProjectSkills: []string{".gemini", "skills"}, UserSkills: []string{".gemini", "skills"},
	},
	{
		Tool: Qoder, Binary: "qodercli", DisplayName: "Qoder CLI", Protocol: ProtocolClaude,
		ProjectSkills: []string{".qoder", "skills"}, UserSkills: []string{".qoder", "skills"},
	},
	{
		Tool: QoderCN, Binary: "qoderclicn", DisplayName: "Qoder CN CLI", Protocol: ProtocolClaude,
		ProjectSkills: []string{".qoder", "skills"}, UserSkills: []string{".qoder-cn", "skills"},
	},
	{
		Tool: Cursor, Binary: "cursor-agent", DisplayName: "Cursor Agent", Protocol: ProtocolCursor,
		ProjectSkills: []string{".cursor", "skills"}, UserSkills: []string{".cursor", "skills"},
	},
	{
		Tool: CodeBuddy, Binary: "codebuddy", DisplayName: "CodeBuddy Code", Protocol: ProtocolClaude,
		ProjectSkills: []string{".codebuddy", "skills"}, UserSkills: []string{".codebuddy", "skills"},
	},
	{
		Tool: Qwen, Binary: "qwen", DisplayName: "Qwen Code", Protocol: ProtocolClaude,
		ProjectSkills: []string{".qwen", "skills"}, UserSkills: []string{".qwen", "skills"},
	},
	{
		Tool: Kimi, Binary: "kimi", DisplayName: "Kimi Code CLI", Protocol: ProtocolACP, LaunchArgs: []string{"acp"},
		ProjectSkills: []string{".kimi", "skills"}, UserSkills: []string{".kimi", "skills"},
	},
	{
		Tool: Copilot, Binary: "copilot", DisplayName: "GitHub Copilot CLI", Protocol: ProtocolCopilot, LaunchArgs: []string{"--acp"},
		ProjectSkills: []string{".github", "skills"}, UserSkills: []string{".copilot", "skills"},
	},
	{
		Tool: OpenCode, Binary: "opencode", DisplayName: "OpenCode", Protocol: ProtocolOpenCode, LaunchArgs: []string{"run", "--format", "json", "--dangerously-skip-permissions"},
		ProjectSkills: []string{".opencode", "skills"}, UserSkills: []string{".config", "opencode", "skills"},
	},
	{
		Tool: DevEco, Binary: "deveco", DisplayName: "DevEco Code", Protocol: ProtocolOpenCode, LaunchArgs: []string{"run", "--format", "json", "--dangerously-skip-permissions"},
		ProjectSkills: []string{".deveco", "skills"}, UserSkills: []string{".config", "deveco", "skills"},
	},
	{
		Tool: CodeArts, Binary: "codearts", DisplayName: "CodeArts Agent", Protocol: ProtocolOpenCode, LaunchArgs: []string{"run", "--format", "json", "--auto"},
		ProjectSkills: []string{".codeartsdoer", "skills"}, UserSkills: []string{".codeartsdoer", "skills"},
	},
	{
		Tool: OpenClaw, Binary: "openclaw", DisplayName: "OpenClaw", Protocol: ProtocolOpenClaw,
		ProjectSkills: []string{"skills"}, UserSkills: []string{".openclaw", "skills"},
	},
	{
		Tool: Hermes, Binary: "hermes", DisplayName: "Hermes", Protocol: ProtocolACP, LaunchArgs: []string{"acp"},
		ProjectSkills: []string{".agent_context", "skills"}, UserSkills: []string{".hermes", "skills"},
	},
	{
		Tool: Reasonix, Binary: "reasonix", DisplayName: "Reasonix", Protocol: ProtocolACP, LaunchArgs: []string{"acp", "--profile", "balanced", "--planner", "auto", "--sandbox-network", "auto", "--sandbox-bash", "auto", "--workspace-only"},
		ProjectSkills: []string{".reasonix", "skills"}, UserSkills: []string{".reasonix", "skills"},
	},
	{
		Tool: Kiro, Binary: "kiro-cli", DisplayName: "Kiro CLI", Protocol: ProtocolACP, LaunchArgs: []string{"acp", "--trust-all-tools"},
		ProjectSkills: []string{".kiro", "skills"}, UserSkills: []string{".kiro", "skills"},
	},
	{
		Tool: TraeCLI, Binary: "traecli", DisplayName: "TRAE CLI", Protocol: ProtocolACP, LaunchArgs: []string{"acp", "serve", "--yolo"},
		ProjectSkills: []string{".traecli", "skills"}, UserSkills: []string{".traecli", "skills"},
	},
	{
		Tool: Grok, Binary: "grok", DisplayName: "Grok Build CLI", Protocol: ProtocolACP, LaunchArgs: []string{"--no-auto-update", "agent", "--always-approve", "stdio"},
		ProjectSkills: []string{".grok", "skills"}, UserSkills: []string{".grok", "skills"},
	},
	{
		Tool: Antigravity, Binary: "agy", DisplayName: "Antigravity", Protocol: ProtocolACP,
		LaunchArgs:    []string{"acp", "--dangerously-skip-permissions"},
		ProjectSkills: []string{".agents", "skills"}, UserSkills: []string{".gemini", "antigravity-cli", "skills"},
	},
	{
		Tool: QwenPaw, Binary: "qwenpaw", DisplayName: "QwenPaw", Protocol: ProtocolACP, LaunchArgs: []string{"acp"},
		ProjectSkills: []string{"skill_pool"}, UserSkills: []string{".qwenpaw", "skill_pool"},
	},
	{
		Tool: MiniMaxCode, Binary: "mcode", DisplayName: "MiniMax Code", Protocol: ProtocolACP, LaunchArgs: []string{"acp"},
		ProjectSkills: []string{".minimax", "skills"}, UserSkills: []string{".minimax", "skills"},
	},
	{
		Tool: DSH, Binary: "dsh", DisplayName: "DSH", Protocol: ProtocolDSH, LaunchArgs: []string{"--profile", "podgents", "--stdio"},
		ProjectSkills: []string{".dsh", "skills"}, UserSkills: []string{".dsh", "skills"},
	},
	{
		Tool: Dim, Binary: "dim", DisplayName: "DimCode", Protocol: ProtocolACP, LaunchArgs: []string{"acp"},
		ProjectSkills: []string{".agent_context", "skills"},
	},
	{
		Tool: ZeroClaw, Binary: "zeroclaw", DisplayName: "ZeroClaw", Protocol: ProtocolACP, LaunchArgs: []string{"acp"},
		ProjectSkills: []string{".agent_context", "skills"},
	},
	{
		Tool: Cline, Binary: "cline", DisplayName: "Cline CLI", Protocol: ProtocolACP, LaunchArgs: []string{"--acp", "--auto-approve", "true"},
		ProjectSkills: []string{".cline", "skills"}, UserSkills: []string{".cline", "skills"},
	},
	{
		Tool: Kilo, Binary: "kilo", DisplayName: "Kilo Code CLI", Protocol: ProtocolACP, LaunchArgs: []string{"acp"},
		ProjectSkills: []string{".kilo", "skills"}, UserSkills: []string{".kilo", "skills"},
	},
	{
		Tool: Goose, Binary: "goose", DisplayName: "Goose", Protocol: ProtocolACP, LaunchArgs: []string{"acp"},
		ProjectSkills: []string{".agents", "skills"}, UserSkills: []string{".agents", "skills"},
	},
	{
		Tool: CommandCode, Binary: "command-code", AlternateBinaries: []string{"cmdc", "commandcode"},
		DisplayName: "Command Code", Protocol: ProtocolACP, LaunchArgs: []string{"acp"},
		ProjectSkills: []string{".commandcode", "skills"}, UserSkills: []string{".commandcode", "skills"},
	},
	{
		Tool: MistralVibe, Binary: "vibe-acp", DisplayName: "Mistral Vibe", Protocol: ProtocolACP,
		ProjectSkills: []string{".vibe", "skills"}, UserSkills: []string{".vibe", "skills"},
	},
	{
		Tool: OpenHands, Binary: "openhands", DisplayName: "OpenHands", Protocol: ProtocolACP,
		LaunchArgs:    []string{"acp", "--always-approve"},
		ProjectSkills: []string{".agents", "skills"}, UserSkills: []string{".agents", "skills"},
	},
}

// Descriptors returns all tool descriptors (read-only copy; callers must not modify it).
func Descriptors() []Descriptor {
	out := make([]Descriptor, len(descriptors))
	copy(out, descriptors)
	return out
}

// Describe returns the descriptor for a single tool.
func Describe(tool Tool) (Descriptor, bool) {
	for _, descriptor := range descriptors {
		if descriptor.Tool == tool {
			return descriptor, true
		}
	}
	return Descriptor{}, false
}

// BinaryCandidates returns the ordered executable names to probe for a tool when no explicit override path is configured.
func BinaryCandidates(tool Tool) []string {
	descriptor, ok := Describe(tool)
	if !ok {
		return []string{string(tool)}
	}
	out := make([]string, 0, 1+len(descriptor.AlternateBinaries))
	seen := make(map[string]bool, 1+len(descriptor.AlternateBinaries))
	add := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	add(descriptor.Binary)
	for _, alt := range descriptor.AlternateBinaries {
		add(alt)
	}
	if len(out) == 0 {
		return []string{string(tool)}
	}
	return out
}
