import type { WaterfallStatus } from "./types";

/** Citation and display formatting helpers for file changes, diff snippets, and tool calls. */

/** Splits a repository-relative path into directory prefix and file name for compact display. */
export function splitFilePath(filePath: string): { dir: string; name: string } {
  const slash = filePath.lastIndexOf("/");
  if (slash < 0) return { dir: "", name: filePath };
  return { dir: filePath.slice(0, slash + 1), name: filePath.slice(slash + 1) };
}

/** Formats concise line-delta text for a single file change. */
export function formatFileDelta(file: { added: number; removed: number; binary?: boolean; untracked?: boolean }): string {
  if (file.binary) return "binary";
  const parts: string[] = [];
  if (file.added > 0 || file.removed === 0) parts.push(`+${file.added}`);
  if (file.removed > 0) parts.push(`-${file.removed}`);
  return parts.join(" ");
}

/** Formats distinct round indices as `#2` or `#1,#2`. */
export function formatRoundIndices(indices: readonly number[]): string | undefined {
  if (indices.length === 0) return undefined;
  return indices.map((n) => `#${n}`).join(",");
}

/** Returns the single agent name to auto-mention when all cited files belong to one agent. */
export function resolveCitationMention(
  files: ReadonlyArray<{ agentIds?: readonly string[] }>,
  resolveAgentName?: (agentId: string) => string | undefined,
): string | undefined {
  if (!resolveAgentName) return undefined;
  const distinct = new Set<string>();
  for (const file of files) {
    for (const id of file.agentIds ?? []) {
      if (id) distinct.add(id);
    }
  }
  if (distinct.size !== 1) return undefined;
  const [onlyId] = distinct;
  return onlyId ? resolveAgentName(onlyId) : undefined;
}

/** Formats source-attributed file citations with per-file round and author provenance. */
export function formatFilesCitation(options: {
  files: ReadonlyArray<{
    path: string;
    fromPath?: string;
    added: number;
    removed: number;
    binary?: boolean;
    untracked?: boolean;
    roundIndices?: readonly number[];
    agentIds?: readonly string[];
  }>;
  roundLabel?: string;
  resolveAgentName?: (agentId: string) => string | undefined;
}): string {
  const { files, roundLabel, resolveAgentName } = options;
  if (files.length === 0) return "";

  const allAgents = new Set<string>();
  for (const file of files) {
    for (const id of file.agentIds ?? []) {
      if (id) allAgents.add(id);
    }
  }
  const mixedAuthors = allAgents.size > 1;

  const lines = files.map((file) => {
    const pathText = file.fromPath ? `\`${file.fromPath}\` → \`${file.path}\`` : `\`${file.path}\``;
    const stats = formatFileDelta(file);
    const roundsText = file.roundIndices && file.roundIndices.length > 0 ? formatRoundIndices(file.roundIndices) : roundLabel;
    const authorsText =
      mixedAuthors && resolveAgentName && file.agentIds && file.agentIds.length > 0
        ? file.agentIds
            .map((id) => resolveAgentName(id))
            .filter((name): name is string => Boolean(name))
            .join(", ")
        : undefined;
    const meta = [stats, roundsText, authorsText].filter(Boolean).join(" · ");
    return `> ${pathText}${meta ? ` (${meta})` : ""}`;
  });
  return `${lines.join("\n")}\n\n`;
}

/** Formats a selected diff code snippet with file path and optional hunk header for topic composer citation. */
export function formatDiffSnippetCitation(options: {
  path: string;
  lines: readonly string[];
  hunkHeader?: string;
}): string {
  const { path, lines, hunkHeader } = options;
  const header = hunkHeader ? `> \`${path}\` · \`${hunkHeader.trim()}\`` : `> \`${path}\``;
  if (lines.length === 0) return `${header}\n\n`;
  return `${header}\n\`\`\`diff\n${lines.join("\n")}\n\`\`\`\n\n`;
}

/** Formats a single tool call citation with duration and summary for targeted feedback. */
export function formatToolCallCitation(options: {
  name: string;
  summary?: string;
  durationText?: string;
  status?: WaterfallStatus;
}): string {
  const parts = [`\`${options.name}\``];
  if (options.summary) parts.push(options.summary);
  const tail = [options.durationText, options.status && options.status !== "ok" ? options.status : undefined]
    .filter(Boolean)
    .join(" · ");
  return `> ${parts.join(": ")}${tail ? ` (${tail})` : ""}\n\n`;
}
