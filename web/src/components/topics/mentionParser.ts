import type { DirectoryEntry } from "./directory";

const ASCII_WORD_CHAR = /[A-Za-z0-9_]/;
const ASCII_NAME_END = /[A-Za-z0-9_]$/;
const ASCII_CONTINUATION = /[A-Za-z0-9_-]/;
const UNICODE_CONTINUATION = /[\p{L}\p{N}_-]/u;

/** Masks fenced code blocks, blockquotes, inline code spans, and link/URL targets so mentions inside them are ignored. */
function maskNonMentionRegions(text: string): string {
  const lines = text.split("\n");
  let fenceChar: "`" | "~" | null = null;
  let fenceLen = 0;

  const processedLines = lines.map((line) => {
    if (fenceChar) {
      const closeRe = new RegExp(`^ {0,3}${fenceChar}{${fenceLen},}[ \\t]*$`);
      if (closeRe.test(line)) {
        fenceChar = null;
        fenceLen = 0;
      }
      return " ".repeat(line.length);
    }

    const openMatch = /^ {0,3}(`{3,}|~{3,})/.exec(line);
    if (openMatch) {
      const marker = openMatch[1]!;
      fenceChar = marker[0] as "`" | "~";
      fenceLen = marker.length;
      return " ".repeat(line.length);
    }

    // Ignore quoted lines (`> ...`) so replying with a citation does not re-ping old mentions.
    if (/^ {0,3}>/.test(line)) {
      return " ".repeat(line.length);
    }

    return maskInlineRegions(line);
  });

  return processedLines.join("\n");
}

function maskInlineRegions(line: string): string {
  const chars = Array.from(line);
  const len = chars.length;

  // Mask inline code spans (`...`, ``...``).
  let i = 0;
  while (i < len) {
    if (chars[i] === "`") {
      let tickCount = 0;
      while (i + tickCount < len && chars[i + tickCount] === "`") tickCount += 1;
      let j = i + tickCount;
      let closed = -1;
      while (j < len) {
        if (chars[j] === "`") {
          let run = 0;
          while (j + run < len && chars[j + run] === "`") run += 1;
          if (run === tickCount) {
            closed = j + run;
            break;
          }
          j += run;
        } else {
          j += 1;
        }
      }
      if (closed !== -1) {
        for (let k = i; k < closed; k += 1) chars[k] = " ";
        i = closed;
        continue;
      }
      i += tickCount;
      continue;
    }
    i += 1;
  }

  let out = chars.join("");
  // Mask Markdown link targets `](...)` and bare http(s) URLs.
  out = out.replace(/\]\(([^()\n]+)\)/g, (_full, inner: string) => `](${" ".repeat(inner.length)})`);
  out = out.replace(/https?:\/\/[^\s<>()]+/gi, (full) => " ".repeat(full.length));
  return out;
}

function hasValidTrailingBoundary(name: string, nextChar: string | undefined): boolean {
  if (nextChar === undefined) return true;
  if (ASCII_NAME_END.test(name)) return !ASCII_CONTINUATION.test(nextChar);
  return !UNICODE_CONTINUATION.test(nextChar);
}

/**
 * Extracts mentioned participant IDs from human composer input in appearance order.
 *
 * Uses longest-prefix matching with leading/trailing token boundaries, skips citations
 * and code blocks, and honors explicit participant picks when display names collide.
 */
export function extractComposerMentions(
  body: string,
  participants: readonly Pick<DirectoryEntry, "id" | "name">[],
  preferredByName?: ReadonlyMap<string, string>,
): string[] {
  if (!body || !body.includes("@") || participants.length === 0) return [];

  const masked = maskNonMentionRegions(body);
  if (!masked.includes("@")) return [];

  const candidates = participants
    .map((entry, idx) => ({ id: entry.id, name: entry.name.trim(), idx }))
    .filter((entry) => entry.name.length > 0)
    .sort((a, b) => {
      if (b.name.length !== a.name.length) return b.name.length - a.name.length;
      const prefA = preferredByName?.get(a.name) === a.id ? 1 : 0;
      const prefB = preferredByName?.get(b.name) === b.id ? 1 : 0;
      if (prefB !== prefA) return prefB - prefA;
      return a.idx - b.idx;
    });

  const seen = new Set<string>();
  const out: string[] = [];

  for (let i = 0; i < masked.length; i += 1) {
    if (masked[i] !== "@") continue;
    if (i > 0 && ASCII_WORD_CHAR.test(masked[i - 1]!)) continue;

    const rest = masked.slice(i + 1);
    for (const candidate of candidates) {
      if (!rest.startsWith(candidate.name)) continue;
      if (!hasValidTrailingBoundary(candidate.name, rest[candidate.name.length])) continue;
      if (!seen.has(candidate.id)) {
        seen.add(candidate.id);
        out.push(candidate.id);
      }
      i += candidate.name.length;
      break;
    }
  }

  return out;
}

/** Returns true when `body` already contains an active (non-quoted, boundary-safe) `@name` mention. */
export function hasComposerMention(
  body: string,
  name: string,
  participants?: readonly Pick<DirectoryEntry, "id" | "name">[],
): boolean {
  const trimmed = name.trim();
  if (!trimmed) return false;
  if (participants && participants.length > 0) {
    const ids = new Set(extractComposerMentions(body, participants));
    return participants.some((entry) => entry.name.trim() === trimmed && ids.has(entry.id));
  }
  return extractComposerMentions(body, [{ id: "__check__", name: trimmed }]).length > 0;
}
