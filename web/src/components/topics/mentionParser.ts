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
  const len = line.length;
  let out = "";

  // Mask inline code spans (`...`, ``...``) in UTF-16 code units so offsets stay aligned across emoji/surrogate pairs.
  let i = 0;
  while (i < len) {
    if (line[i] === "`") {
      let tickCount = 0;
      while (i + tickCount < len && line[i + tickCount] === "`") tickCount += 1;
      let j = i + tickCount;
      let closed = -1;
      while (j < len) {
        if (line[j] === "`") {
          let run = 0;
          while (j + run < len && line[j + run] === "`") run += 1;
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
        out += " ".repeat(closed - i);
        i = closed;
        continue;
      }
      out += line.slice(i, i + tickCount);
      i += tickCount;
      continue;
    }
    out += line[i];
    i += 1;
  }

  // Mask Markdown link targets `](...)` and bare http(s) URLs while preserving UTF-16 length.
  out = out.replace(/\]\(([^()\n]+)\)/g, (_full, inner: string) => `](${" ".repeat(inner.length)})`);
  out = out.replace(/https?:\/\/[^\s<>()]+/gi, (full) => " ".repeat(full.length));
  return out;
}

function nextCodePointChar(text: string, index: number): string | undefined {
  if (index < 0 || index >= text.length) return undefined;
  const cp = text.codePointAt(index);
  return cp === undefined ? undefined : String.fromCodePoint(cp);
}

function hasValidTrailingBoundary(name: string, nextChar: string | undefined): boolean {
  if (nextChar === undefined) return true;
  if (ASCII_NAME_END.test(name)) return !ASCII_CONTINUATION.test(nextChar);
  return !UNICODE_CONTINUATION.test(nextChar);
}

export interface BoundMention {
  /** UTF-16 code unit offset of `@` in the composer Markdown body. */
  start: number;
  /** UTF-16 length of `@name` (excluding trailing space). */
  length: number;
  id: string;
  name: string;
}

export interface TextChangeRange {
  fromA: number;
  toA: number;
  fromB: number;
  toB: number;
}

/**
 * Maps position-bound mention spans across exact CodeMirror change ranges,
 * preserving unaffected mentions (even with duplicate names) and dropping edited ones.
 */
export function mapBoundMentions(
  bound: readonly BoundMention[],
  changes: readonly TextChangeRange[],
  next: string,
): BoundMention[] {
  if (bound.length === 0) return [];
  if (changes.length === 0) return [...bound];

  const out: BoundMention[] = [];
  for (const item of bound) {
    const itemStart = item.start;
    const itemEnd = item.start + item.length;
    let delta = 0;
    let touched = false;

    for (const change of changes) {
      if (change.toA <= itemStart) {
        delta += (change.toB - change.fromB) - (change.toA - change.fromA);
      } else if (change.fromA >= itemEnd) {
        break;
      } else {
        touched = true;
        break;
      }
    }

    if (touched) continue;
    const nextStart = itemStart + delta;
    if (nextStart < 0 || nextStart + item.length > next.length) continue;
    if (nextStart > 0 && ASCII_WORD_CHAR.test(next[nextStart - 1]!)) continue;
    if (next.slice(nextStart, nextStart + item.length) !== `@${item.name}`) continue;
    if (!hasValidTrailingBoundary(item.name, nextCodePointChar(next, nextStart + item.length))) continue;
    out.push({ ...item, start: nextStart });
  }
  return out;
}

/**
 * Fallback offset shifter when exact editor change ranges are unavailable.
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

  return mapBoundMentions(
    bound,
    [{ fromA: prefix, toA: prev.length - suffix, fromB: prefix, toB: next.length - suffix }],
    next,
  );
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
      if (!hasValidTrailingBoundary(candidate.name, nextCodePointChar(rest, candidate.name.length))) continue;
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
