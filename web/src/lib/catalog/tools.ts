/** Agent tool taxonomy, capability metadata, model options, and quota types. */

export type Visibility = "private" | "public";
export type VariableOperation = "keep" | "set" | "clear";

export type AgentTool =
  | "claude-code"
  | "codex"
  | "pi"
  | "gemini"
  | "qoder"
  | "qoderclicn"
  | "cursor"
  | "codebuddy"
  | "qwen"
  | "kimi"
  | "copilot"
  | "opencode"
  | "deveco"
  | "codearts"
  | "openclaw"
  | "hermes"
  | "reasonix"
  | "kiro"
  | "traecli"
  | "grok"
  | "antigravity"
  | "qwenpaw"
  | "mcode"
  | "dsh"
  | "dim"
  | "zeroclaw"
  | "cline"
  | "kilo"
  | "goose"
  | "command-code"
  | "mistral-vibe";

export type CapabilityStatus = "supported" | "unsupported";

export interface ToolCapability {
  name: string;
  status: CapabilityStatus;
  note?: string;
}

export interface ModelOption {
  id: string;
  label?: string;
  thinking_levels?: string[];
  default_thinking_level?: string;
  fast_tier?: string;
}

export type QuotaKind = "subscription" | "api_credit" | "workspace_quota" | "local_estimate" | "unknown";
export type QuotaStatus = "ok" | "warning" | "exhausted" | "unavailable" | "unconfigured";

export interface QuotaWindow {
  key: string;
  label?: string;
  used_percent?: number;
  remaining_percent?: number;
  used?: number;
  limit?: number;
  remaining?: number;
  unit?: string;
  resets_at?: string;
  window_seconds?: number;
}

export interface QuotaBalance {
  amount: number;
  limit?: number;
  used?: number;
  currency?: string;
  unlimited?: boolean;
}

export interface ToolQuota {
  tool: AgentTool;
  provider?: string;
  kind: QuotaKind;
  plan?: string;
  status: QuotaStatus;
  windows: QuotaWindow[];
  balance?: QuotaBalance;
  source?: string;
  detail?: string;
  detected_at: string;
}

/** Display metadata for each supported agent CLI tool. */
export const TOOL_META: Record<AgentTool, { name: string }> = {
  "claude-code": { name: "Claude Code" },
  codex: { name: "Codex" },
  pi: { name: "Pi" },
  gemini: { name: "Gemini CLI" },
  qoder: { name: "Qoder CLI" },
  qoderclicn: { name: "Qoder CN CLI" },
  cursor: { name: "Cursor Agent" },
  codebuddy: { name: "CodeBuddy Code" },
  qwen: { name: "Qwen Code" },
  kimi: { name: "Kimi Code CLI" },
  copilot: { name: "GitHub Copilot CLI" },
  opencode: { name: "OpenCode" },
  deveco: { name: "DevEco Code" },
  codearts: { name: "CodeArts Agent" },
  openclaw: { name: "OpenClaw" },
  hermes: { name: "Hermes" },
  reasonix: { name: "Reasonix" },
  kiro: { name: "Kiro CLI" },
  traecli: { name: "TRAE CLI" },
  grok: { name: "Grok Build CLI" },
  antigravity: { name: "Antigravity" },
  qwenpaw: { name: "QwenPaw" },
  mcode: { name: "MiniMax Code" },
  dsh: { name: "DSH" },
  dim: { name: "DimCode" },
  zeroclaw: { name: "ZeroClaw" },
  cline: { name: "Cline CLI" },
  kilo: { name: "Kilo Code CLI" },
  goose: { name: "Goose" },
  "command-code": { name: "Command Code" },
  "mistral-vibe": { name: "Mistral Vibe" },
};

export const AGENT_TOOLS: AgentTool[] = Object.keys(TOOL_META) as AgentTool[];
