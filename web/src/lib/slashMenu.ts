import type { Agent, AgentTool, RuntimeMCPServer, RuntimeSkill, Skill } from "./catalog";
import { isImageAttachment } from "./attachmentRef";
import type { TopicResource } from "./conversation";
import { formatBytes } from "./conversationFormat";
import type { Connection } from "./identity";
import type { WorkspaceRepository } from "./repositories";

export type SlashCategory = "skill" | "mcp" | "file" | "repo" | "command";
export type SlashTab = "all" | SlashCategory;

export const SLASH_CATEGORY_ORDER: readonly SlashCategory[] = ["skill", "mcp", "file", "repo", "command"];

export interface SlashAttachmentTarget {
  id: string;
  name: string;
  size?: number;
  contentType?: string;
}

export type SlashAction =
  | { kind: "upload" }
  | { kind: "subtopic" }
  | { kind: "attach"; attachment: SlashAttachmentTarget };

export interface SlashItem {
  id: string;
  category: SlashCategory;
  /** Primary display label shown in the menu row. */
  label: string;
  /** Optional concise secondary text (skill description, endpoint host, file size). */
  detail?: string;
  /** Extra search terms matched during filtering; never rendered directly. */
  keywords?: string[];
  iconKind: "skill" | "mcp" | "upload" | "image" | "file" | "repo" | "subtopic";
  /** Text inserted at the caret on selection; omitted for pure actions. */
  insertText?: string;
  /** Optional side-effect action executed on selection. */
  action?: SlashAction;
}

/** Characters that indicate `/` is part of a URL, path, or identifier rather than a slash trigger. */
const FORBIDDEN_BEFORE_SLASH = /[A-Za-z0-9_./:\\~-]/;

/**
 * Extracts the active `/` filter query immediately before the caret, or null when not in a slash trigger.
 *
 * Ignores URLs (`https://...`), paths (`src/app`, `./foo`, `~/bar`), and double slashes (`//`),
 * while allowing `/` at line start, after whitespace, or after CJK text and punctuation.
 */
export function extractSlashQuery(textBeforeCaret: string): string | null {
  const slashIndex = textBeforeCaret.lastIndexOf("/");
  if (slashIndex < 0) return null;
  const after = textBeforeCaret.slice(slashIndex + 1);
  if (/[\s/]/.test(after)) return null;
  if (slashIndex > 0 && FORBIDDEN_BEFORE_SLASH.test(textBeforeCaret[slashIndex - 1]!)) return null;
  return after;
}

/**
 * Replaces the active `/query` token at the end of `textBeforeCaret` with `replacement`
 * and computes the next document text and caret offset.
 */
export function replaceSlashToken(
  textBeforeCaret: string,
  tail: string,
  replacement: string,
): { value: string; caret: number } {
  const active = extractSlashQuery(textBeforeCaret);
  const prefix = active !== null ? textBeforeCaret.slice(0, textBeforeCaret.lastIndexOf("/")) : textBeforeCaret;
  if (replacement.endsWith(" ") && tail.startsWith(" ")) {
    const trimmed = replacement.slice(0, -1);
    return {
      value: `${prefix}${trimmed}${tail}`,
      caret: prefix.length + trimmed.length + 1,
    };
  }
  return {
    value: `${prefix}${replacement}${tail}`,
    caret: prefix.length + replacement.length,
  };
}

/** Extracts a clean host string from an endpoint URL for quiet display. */
function shortEndpoint(endpoint?: string): string | undefined {
  const raw = endpoint?.trim();
  if (!raw) return undefined;
  try {
    const parsed = new URL(raw);
    return parsed.host || raw;
  } catch {
    return raw;
  }
}

export interface AgentRuntimeTarget {
  machineId: string;
  tool: AgentTool;
}

/** Collects deduplicated (machineId, tool) pairs across an agent's primary runtime and enabled pool slots. */
export function collectAgentRuntimeTargets(agents: readonly Agent[]): AgentRuntimeTarget[] {
  const seen = new Set<string>();
  const targets: AgentRuntimeTarget[] = [];
  const push = (machineId: string | undefined, tool: AgentTool | undefined) => {
    const id = machineId?.trim();
    if (!id || !tool) return;
    const key = `${id}|${tool}`;
    if (seen.has(key)) return;
    seen.add(key);
    targets.push({ machineId: id, tool });
  };
  for (const agent of agents) {
    if (agent.runtime_kind !== "official") {
      push(agent.machine_id, agent.tool);
    }
    for (const slot of agent.runtime_pool?.slots ?? []) {
      if (!slot.enabled || slot.runtime_kind === "official") continue;
      push(slot.machine_id, slot.tool);
    }
  }
  return targets;
}

/** Checks whether an agent explicitly disabled a runtime skill toggle. */
function isRuntimeSkillDisabled(agent: Agent, skill: RuntimeSkill): boolean {
  for (const toggle of agent.runtime_skills ?? []) {
    if (toggle.enabled) continue;
    if (toggle.tool !== skill.tool) continue;
    if (toggle.path && skill.path && toggle.path === skill.path) return true;
    if (toggle.name.toLowerCase() === skill.name.toLowerCase()) return true;
  }
  return false;
}

/** Formats an existing attachment into its Markdown reference for the composer body. */
export function attachmentMarkdownRef(attachment: SlashAttachmentTarget): string {
  const prefix = isImageAttachment({ name: attachment.name, contentType: attachment.contentType }) ? "!" : "";
  return `${prefix}[${attachment.name}](attachment:${attachment.id}) `;
}

export interface BuildSlashItemsInput {
  agents: readonly Agent[];
  workspaceSkills: readonly Skill[];
  workspaceMcp: readonly Connection[];
  runtimeSkillsByMachine: ReadonlyMap<string, readonly RuntimeSkill[]>;
  runtimeMcpByMachine: ReadonlyMap<string, readonly RuntimeMCPServer[]>;
  topicResources: readonly TopicResource[];
  repositories: readonly WorkspaceRepository[];
  uploadLabel: string;
  subtopicLabel?: string;
  canUpload?: boolean;
  canOpenSubtopic?: boolean;
}

/**
 * Builds the unified list of slash menu items for skills, MCP servers, files, repositories, and actions.
 *
 * When participating agents exist, skills and MCP reflect what those agents can actually run
 * (bound workspace items plus enabled machine runtime items). When no agents are chosen yet
 * (for example, opening a new topic before picking participants), falls back to workspace catalogs.
 */
export function buildSlashItems({
  agents,
  workspaceSkills,
  workspaceMcp,
  runtimeSkillsByMachine,
  runtimeMcpByMachine,
  topicResources,
  repositories,
  uploadLabel,
  subtopicLabel,
  canUpload = true,
  canOpenSubtopic = false,
}: BuildSlashItemsInput): SlashItem[] {
  const items: SlashItem[] = [];

  const skillDescById = new Map<string, string>();
  const skillDescByName = new Map<string, string>();
  for (const skill of workspaceSkills) {
    const desc = skill.description?.trim();
    if (!desc) continue;
    skillDescById.set(skill.id, desc);
    skillDescByName.set(skill.name.toLowerCase(), desc);
  }

  // 1. Skills
  const seenSkills = new Set<string>();
  const addSkill = (name: string, detail?: string, idSuffix?: string) => {
    const trimmed = name.trim();
    if (!trimmed) return;
    const key = trimmed.toLowerCase();
    if (seenSkills.has(key)) return;
    seenSkills.add(key);
    items.push({
      id: `skill:${idSuffix ?? key}`,
      category: "skill",
      label: `/${trimmed}`,
      detail: detail?.trim() || undefined,
      keywords: [trimmed],
      iconKind: "skill",
      insertText: `/${trimmed} `,
    });
  };

  if (agents.length > 0) {
    for (const agent of agents) {
      for (const ref of agent.skills ?? []) {
        if (ref.available === false) continue;
        const desc = skillDescById.get(ref.id) ?? skillDescByName.get(ref.name.toLowerCase());
        addSkill(ref.name, desc, ref.id);
      }
    }
    for (const agent of agents) {
      const targets = collectAgentRuntimeTargets([agent]);
      for (const target of targets) {
        const list = runtimeSkillsByMachine.get(target.machineId) ?? [];
        for (const skill of list) {
          if (skill.tool !== target.tool) continue;
          if (isRuntimeSkillDisabled(agent, skill)) continue;
          addSkill(skill.name, skill.description);
        }
      }
    }
  } else {
    for (const skill of workspaceSkills) {
      addSkill(skill.name, skill.description, skill.id);
    }
  }

  // 2. MCP servers
  const seenMcp = new Set<string>();
  const addMcp = (name: string, detail?: string, extraKeywords?: string[], idSuffix?: string) => {
    const trimmed = name.trim();
    if (!trimmed) return;
    const key = trimmed.toLowerCase();
    if (seenMcp.has(key)) return;
    seenMcp.add(key);
    items.push({
      id: `mcp:${idSuffix ?? key}`,
      category: "mcp",
      label: trimmed,
      detail: detail?.trim() || undefined,
      keywords: [trimmed, `mcp:${trimmed}`, ...(extraKeywords ?? [])],
      iconKind: "mcp",
      insertText: `/mcp:${trimmed} `,
    });
  };

  if (agents.length > 0) {
    for (const agent of agents) {
      for (const ref of agent.mcp_servers ?? []) {
        if (ref.available === false) continue;
        addMcp(ref.name, shortEndpoint(ref.endpoint), ref.endpoint ? [ref.endpoint] : undefined, ref.connection_id);
      }
    }
    for (const target of collectAgentRuntimeTargets(agents)) {
      const list = runtimeMcpByMachine.get(target.machineId) ?? [];
      for (const server of list) {
        if (server.tool !== target.tool) continue;
        addMcp(server.name, server.transport, server.source ? [server.source] : undefined);
      }
    }
  } else {
    for (const conn of workspaceMcp) {
      if (conn.kind !== "mcp") continue;
      addMcp(conn.name, shortEndpoint(conn.endpoint), conn.endpoint ? [conn.endpoint] : undefined, conn.id);
    }
  }

  // 3. Files (local upload action + topic shared files)
  if (canUpload) {
    items.push({
      id: "file:upload",
      category: "file",
      label: uploadLabel,
      keywords: ["upload", "file", "attach", "attachment", "上传", "文件", "附件"],
      iconKind: "upload",
      action: { kind: "upload" },
    });
  }
  const seenFiles = new Set<string>();
  for (const resource of topicResources) {
    if (resource.kind !== "file" || !resource.file || resource.file.status !== "attached") continue;
    const file = resource.file;
    const id = file.file_id.toLowerCase();
    if (seenFiles.has(id)) continue;
    seenFiles.add(id);
    const image = isImageAttachment({ name: file.name, contentType: file.content_type });
    items.push({
      id: `file:${id}`,
      category: "file",
      label: file.name,
      detail: typeof file.size_bytes === "number" && file.size_bytes > 0 ? formatBytes(file.size_bytes) : undefined,
      keywords: [file.name, file.content_type ?? ""].filter(Boolean),
      iconKind: image ? "image" : "file",
      insertText: attachmentMarkdownRef({
        id: file.file_id,
        name: file.name,
        size: file.size_bytes,
        contentType: file.content_type,
      }),
      action: {
        kind: "attach",
        attachment: {
          id: file.file_id,
          name: file.name,
          size: file.size_bytes,
          contentType: file.content_type,
        },
      },
    });
  }

  // 4. Repositories
  const seenRepos = new Set<string>();
  for (const repo of repositories) {
    const key = repo.id || repo.url || repo.name;
    if (!key || seenRepos.has(key)) continue;
    seenRepos.add(key);
    items.push({
      id: `repo:${key}`,
      category: "repo",
      label: repo.name,
      detail: repo.default_branch ? repo.default_branch : shortEndpoint(repo.url),
      keywords: [repo.name, repo.url, repo.default_branch ?? ""].filter(Boolean),
      iconKind: "repo",
      insertText: repo.url ? `[${repo.name}](${repo.url}) ` : `${repo.name} `,
    });
  }

  // 5. Commands
  if (canOpenSubtopic && subtopicLabel) {
    items.push({
      id: "command:subtopic",
      category: "command",
      label: subtopicLabel,
      keywords: ["subtopic", "branch", "子话题", "新建子话题"],
      iconKind: "subtopic",
      action: { kind: "subtopic" },
    });
  }

  return items;
}

const CATEGORY_ALIASES: Record<SlashCategory, readonly string[]> = {
  skill: ["skill", "skills", "技能"],
  mcp: ["mcp", "server", "服务"],
  file: ["file", "files", "upload", "attach", "attachment", "文件", "上传", "附件"],
  repo: ["repo", "repos", "repository", "git", "仓库"],
  command: ["command", "action", "subtopic", "命令", "操作", "子话题"],
};

/**
 * Filters and ranks slash items against the active query and selected category tab.
 */
export function filterSlashItems(items: readonly SlashItem[], query: string, tab: SlashTab): SlashItem[] {
  const scoped = tab === "all" ? items : items.filter((item) => item.category === tab);
  const raw = query.trim().toLowerCase();
  if (!raw) return [...scoped];

  // Allow typing `mcp:figma` to match MCP server `figma` directly.
  const mcpPrefixed = raw.startsWith("mcp:") ? raw.slice(4) : null;

  const scored: Array<{ item: SlashItem; score: number; order: number }> = [];
  scoped.forEach((item, order) => {
    const cleanName = item.label.replace(/^\//, "").toLowerCase();
    const insertLower = item.insertText?.trim().toLowerCase() ?? "";
    const detailLower = item.detail?.toLowerCase() ?? "";
    const keywords = (item.keywords ?? []).map((kw) => kw.toLowerCase());
    const aliases = CATEGORY_ALIASES[item.category];

    let score = -1;
    if (mcpPrefixed !== null) {
      if (item.category !== "mcp") return;
      if (!mcpPrefixed) score = 1;
      else if (cleanName === mcpPrefixed) score = 0;
      else if (cleanName.startsWith(mcpPrefixed)) score = 1;
      else if (cleanName.includes(mcpPrefixed)) score = 2;
      else if (detailLower.includes(mcpPrefixed)) score = 3;
    } else if (cleanName === raw || insertLower === `/${raw}` || insertLower === raw) {
      score = 0;
    } else if (cleanName.startsWith(raw)) {
      score = 1;
    } else if (cleanName.includes(raw)) {
      score = 2;
    } else if (keywords.some((kw) => kw.includes(raw)) || insertLower.includes(raw)) {
      score = 3;
    } else if (detailLower.includes(raw) || aliases.some((alias) => alias.startsWith(raw))) {
      score = 4;
    }

    if (score >= 0) scored.push({ item, score, order });
  });

  scored.sort((a, b) => a.score - b.score || a.order - b.order);
  return scored.map((entry) => entry.item);
}
