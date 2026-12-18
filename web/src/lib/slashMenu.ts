import type { Agent, AgentTool, RuntimeMCPServer, RuntimeSkill, Skill } from "./catalog";
import { isImageAttachment } from "./attachmentRef";
import type { TopicResource } from "./conversation";
import { formatBytes } from "./conversationFormat";
import type { Connection } from "./identity";
import type { WorkspaceRepository } from "./repositories";

export type SlashCategory = "skill" | "mcp" | "file" | "repo" | "command";
export type SlashTab = "all" | SlashCategory;
export const SLASH_CATEGORY_ORDER: readonly SlashCategory[] = ["skill", "mcp", "file", "repo", "command"];
export interface SlashAttachmentTarget { id: string; name: string; size?: number; contentType?: string }
export type SlashAction = { kind: "upload" } | { kind: "subtopic" } | { kind: "attach"; attachment: SlashAttachmentTarget };
export interface SlashItem { id: string; category: SlashCategory; label: string; detail?: string; keywords?: string[]; iconKind: "skill" | "mcp" | "upload" | "image" | "file" | "repo" | "subtopic"; insertText?: string; action?: SlashAction }
export interface AgentRuntimeTarget { machineId: string; tool: AgentTool }
export interface BuildSlashItemsInput {
  agents: readonly Agent[]; workspaceSkills: readonly Skill[]; workspaceMcp: readonly Connection[];
  runtimeSkillsByMachine: ReadonlyMap<string, readonly RuntimeSkill[]>; runtimeMcpByMachine: ReadonlyMap<string, readonly RuntimeMCPServer[]>;
  topicResources: readonly TopicResource[]; repositories: readonly WorkspaceRepository[];
  uploadLabel: string; subtopicLabel?: string; canUpload?: boolean; canOpenSubtopic?: boolean;
}

const FORBIDDEN = /[A-Za-z0-9_./:\\~-]/;
const ALIASES: Record<SlashCategory, readonly string[]> = {
  skill: ["skill", "skills", "技能"], mcp: ["mcp", "server", "服务"],
  file: ["file", "files", "upload", "attach", "attachment", "文件", "上传", "附件"],
  repo: ["repo", "repos", "repository", "git", "仓库"], command: ["command", "action", "subtopic", "命令", "操作", "子话题"],
};

export function extractSlashQuery(before: string): string | null {
  const i = before.lastIndexOf("/");
  if (i < 0) return null;
  const after = before.slice(i + 1);
  return /[\s/]/.test(after) || (i > 0 && FORBIDDEN.test(before[i - 1]!)) ? null : after;
}
export function replaceSlashToken(before: string, tail: string, replacement: string): { value: string; caret: number } {
  const prefix = extractSlashQuery(before) !== null ? before.slice(0, before.lastIndexOf("/")) : before;
  const trimmed = replacement.endsWith(" ") && tail.startsWith(" ") ? replacement.slice(0, -1) : replacement;
  return { value: `${prefix}${trimmed}${tail}`, caret: prefix.length + replacement.length };
}
const shortEndpoint = (ep?: string) => { const r = ep?.trim(); if (!r) return undefined; try { return new URL(r).host || r; } catch { return r; } };

export function collectAgentRuntimeTargets(agents: readonly Agent[]): AgentRuntimeTarget[] {
  const seen = new Set<string>(), out: AgentRuntimeTarget[] = [];
  const push = (mid?: string, tool?: AgentTool) => {
    const id = mid?.trim();
    if (id && tool && !seen.has(`${id}|${tool}`)) { seen.add(`${id}|${tool}`); out.push({ machineId: id, tool }); }
  };
  for (const a of agents) {
    if (a.runtime_kind !== "official") push(a.machine_id, a.tool);
    for (const s of a.runtime_pool?.slots ?? []) if (s.enabled && s.runtime_kind !== "official") push(s.machine_id, s.tool);
  }
  return out;
}

const isSkillDisabled = (a: Agent, s: RuntimeSkill) => (a.runtime_skills ?? []).some((t) =>
  !t.enabled && t.tool === s.tool && ((t.path && s.path && t.path === s.path) || t.name.toLowerCase() === s.name.toLowerCase()),
);
export const attachmentMarkdownRef = (a: SlashAttachmentTarget) =>
  `${isImageAttachment({ name: a.name, contentType: a.contentType }) ? "!" : ""}[${a.name}](attachment:${a.id}) `;

export function buildSlashItems({
  agents, workspaceSkills, workspaceMcp, runtimeSkillsByMachine, runtimeMcpByMachine,
  topicResources, repositories, uploadLabel, subtopicLabel, canUpload = true, canOpenSubtopic = false,
}: BuildSlashItemsInput): SlashItem[] {
  const items: SlashItem[] = [], seen = new Set<string>();
  const descById = new Map<string, string>(), descByName = new Map<string, string>();
  for (const s of workspaceSkills) { const d = s.description?.trim(); if (d) { descById.set(s.id, d); descByName.set(s.name.toLowerCase(), d); } }
  const addOnce = (ns: string, rawKey: string, make: (k: string) => SlashItem) => {
    const k = rawKey.trim().toLowerCase();
    if (k && !seen.has(`${ns}:${k}`)) { seen.add(`${ns}:${k}`); items.push(make(k)); }
  };
  const addSkill = (name: string, detail?: string, id?: string) => addOnce("s", name, (k) => {
    const t = name.trim();
    return { id: `skill:${id ?? k}`, category: "skill", label: `/${t}`, detail: detail?.trim() || undefined, keywords: [t], iconKind: "skill", insertText: `/${t} ` };
  });
  const addMcp = (name: string, detail?: string, extra?: string[], id?: string) => addOnce("m", name, (k) => {
    const t = name.trim();
    return { id: `mcp:${id ?? k}`, category: "mcp", label: t, detail: detail?.trim() || undefined, keywords: [t, `mcp:${t}`, ...(extra ?? [])], iconKind: "mcp", insertText: `/mcp:${t} ` };
  });

  if (agents.length) {
    for (const a of agents) for (const r of a.skills ?? []) if (r.available !== false) addSkill(r.name, descById.get(r.id) ?? descByName.get(r.name.toLowerCase()), r.id);
    for (const a of agents) for (const t of collectAgentRuntimeTargets([a])) for (const s of runtimeSkillsByMachine.get(t.machineId) ?? []) if (s.tool === t.tool && !isSkillDisabled(a, s)) addSkill(s.name, s.description);
    for (const a of agents) for (const r of a.mcp_servers ?? []) if (r.available !== false) addMcp(r.name, shortEndpoint(r.endpoint), r.endpoint ? [r.endpoint] : undefined, r.connection_id);
    for (const t of collectAgentRuntimeTargets(agents)) for (const srv of runtimeMcpByMachine.get(t.machineId) ?? []) if (srv.tool === t.tool) addMcp(srv.name, srv.transport, srv.source ? [srv.source] : undefined);
  } else {
    for (const s of workspaceSkills) addSkill(s.name, s.description, s.id);
    for (const c of workspaceMcp) if (c.kind === "mcp") addMcp(c.name, shortEndpoint(c.endpoint), c.endpoint ? [c.endpoint] : undefined, c.id);
  }

  if (canUpload) items.push({ id: "file:upload", category: "file", label: uploadLabel, keywords: ["upload", "file", "attach", "attachment", "上传", "文件", "附件"], iconKind: "upload", action: { kind: "upload" } });
  for (const r of topicResources) {
    const f = r.kind === "file" && r.file?.status === "attached" ? r.file : null;
    if (!f) continue;
    const attachment: SlashAttachmentTarget = { id: f.file_id, name: f.name, size: f.size_bytes, contentType: f.content_type };
    addOnce("f", f.file_id, (id) => ({
      id: `file:${id}`, category: "file", label: f.name, detail: typeof f.size_bytes === "number" && f.size_bytes > 0 ? formatBytes(f.size_bytes) : undefined,
      keywords: [f.name, f.content_type ?? ""].filter(Boolean), iconKind: isImageAttachment({ name: f.name, contentType: f.content_type }) ? "image" : "file",
      insertText: attachmentMarkdownRef(attachment), action: { kind: "attach", attachment },
    }));
  }
  for (const r of repositories) {
    const key = r.id || r.url || r.name;
    if (key) addOnce("r", key, () => ({
      id: `repo:${key}`, category: "repo", label: r.name, detail: r.default_branch || shortEndpoint(r.url),
      keywords: [r.name, r.url, r.default_branch ?? ""].filter(Boolean), iconKind: "repo", insertText: r.url ? `[${r.name}](${r.url}) ` : `${r.name} `,
    }));
  }
  if (canOpenSubtopic && subtopicLabel) items.push({ id: "command:subtopic", category: "command", label: subtopicLabel, keywords: ["subtopic", "branch", "子话题", "新建子话题"], iconKind: "subtopic", action: { kind: "subtopic" } });
  return items;
}

export function filterSlashItems(items: readonly SlashItem[], query: string, tab: SlashTab): SlashItem[] {
  const scoped = tab === "all" ? items : items.filter((i) => i.category === tab);
  const raw = query.trim().toLowerCase();
  if (!raw) return [...scoped];
  const mcpPref = raw.startsWith("mcp:") ? raw.slice(4) : null;
  const scored: { item: SlashItem; score: number; order: number }[] = [];
  scoped.forEach((item, order) => {
    const clean = item.label.replace(/^\//, "").toLowerCase(), ins = item.insertText?.trim().toLowerCase() ?? "", det = item.detail?.toLowerCase() ?? "";
    const score = mcpPref !== null
      ? (item.category !== "mcp" ? -1 : !mcpPref ? 1 : clean === mcpPref ? 0 : clean.startsWith(mcpPref) ? 1 : clean.includes(mcpPref) ? 2 : det.includes(mcpPref) ? 3 : -1)
      : clean === raw || ins === `/${raw}` || ins === raw ? 0 : clean.startsWith(raw) ? 1 : clean.includes(raw) ? 2
      : (item.keywords ?? []).some((kw) => kw.toLowerCase().includes(raw)) || ins.includes(raw) ? 3
      : det.includes(raw) || ALIASES[item.category].some((a) => a.startsWith(raw)) ? 4 : -1;
    if (score >= 0) scored.push({ item, score, order });
  });
  return scored.sort((a, b) => a.score - b.score || a.order - b.order).map((e) => e.item);
}
