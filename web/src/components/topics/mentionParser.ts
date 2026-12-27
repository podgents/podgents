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

export interface BoundMention {
  /** Character offset of `@` in the composer Markdown body. */
  start: number;
  /** Length of `@name` (excluding trailing space). */
  length: number;
  id: string;
  name: string;
}

/**
 * Updates position-bound mention spans after a text change, shifting spans after the edit
 * and dropping any binding whose `@name` text was modified.
 */
export function shiftBoundMentions(
  bound: readonly BoundMention[],
  prev: string,
  next: string,
): BoundMention[] {
  if (bound.length === 0 || prev === next) return [...bound];

  let prefix = 0;
  const minLen = Math.min(prev.length, next.length);
  while (prefix < minLen && prev[prefix] === next[prefix]) prefix += 1;

  let suffix = 0;
  while (
    suffix < prev.length - prefix &&
    suffix < next.length - prefix &&
    prev[prev.length - 1 - suffix] === next[next.length - 1 - suffix]
  ) {
    suffix += 1;
  }

  const oldEnd = prev.length - suffix;
  const newEnd = next.length - suffix;
  const delta = newEnd - oldEnd;

  const out: BoundMention[] = [];
  for (const item of bound) {
    const itemEnd = item.start + item.length;
    let nextStart: number;
    if (oldEnd <= item.start) {
      nextStart = item.start + delta;
    } else if (prefix >= itemEnd) {
      nextStart = item.start;
    } else {
      // Edit touched inside the bound `@name` token; drop explicit binding.
      continue;
    }
    if (nextStart >= 0 && next.slice(nextStart, nextStart + item.length) === `@${item.name}`) {
      out.push({ ...item, start: nextStart });
    }
  }
  return out;
}

/**
 * Extracts mentioned participant IDs from human composer input in appearance order.
 *
 * Explicit position-bound picks take precedence at their `@` offset (preventing short-name
 * overrides or duplicate-name collisions); remaining `@` tokens use longest-prefix,
 * boundary-safe matching while skipping citations, code blocks, and URLs.
 */
export function extractComposerMentions(
  body: string,
  participants: readonly Pick<DirectoryEntry, "id" | "name">[],
  boundMentions?: readonly BoundMention[],
): string[] {
  if (!body || !body.includes("@") || participants.length === 0) return [];

  const masked = maskNonMentionRegions(body);
  if (!masked.includes("@")) return [];

  const participantIds = new Set(participants.map((entry) => entry.id));
  const boundByOffset = new Map<number, BoundMention>();
  for (const item of boundMentions ?? []) {
    if (!participantIds.has(item.id)) continue;
    if (masked.slice(item.start, item.start + item.length) === `@${item.name}`) {
      boundByOffset.set(item.start, item);
    }
  }

  const candidates = participants
    .map((entry, idx) => ({ id: entry.id, name: entry.name.trim(), idx }))
    .filter((entry) => entry.name.length > 0)
    .sort((a, b) => (b.name.length !== a.name.length ? b.name.length - a.name.length : a.idx - b.idx));

  const seen = new Set<string>();
  const out: string[] = [];

  for (let i = 0; i < masked.length; i += 1) {
    if (masked[i] !== "@") continue;

    const bound = boundByOffset.get(i);
    if (bound) {
      if (!seen.has(bound.id)) {
        seen.add(bound.id);
        out.push(bound.id);
      }
      i += bound.length - 1;
      continue;
    }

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
