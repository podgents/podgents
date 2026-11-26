/**
 * Pure editing helpers for Markdown inputs.
 *
 * The editor holds the Markdown sent to the server; the toolbar only performs minimal edits on
 * the selection: wrap inline marks, prefix lines, insert code blocks. Everything is pure,
 * returning the new value and caret range so it can be tested and reused.
 */

export type RichTextAction = "bold" | "italic" | "code" | "codeBlock" | "bullet" | "ordered" | "quote" | "link";

interface RichTextSelection {
  start: number;
  end: number;
}

interface RichTextEdit extends RichTextSelection {
  value: string;
}

const INLINE_MARKER: Partial<Record<RichTextAction, string>> = { bold: "**", italic: "_", code: "`" };

const LINK_TARGET = "https://";

/** Full line range covered by the selection; ending at a line start excludes the next line. */
function lineBounds(value: string, start: number, end: number): { from: number; to: number } {
  const from = start === 0 ? 0 : value.lastIndexOf("\n", start - 1) + 1;
  const anchor = end > start && value[end - 1] === "\n" ? end - 1 : end;
  const nextBreak = value.indexOf("\n", anchor);
  return { from, to: nextBreak === -1 ? value.length : nextBreak };
}

function wrapInline(value: string, start: number, end: number, marker: string): RichTextEdit {
  const selected = value.slice(start, end);
  const before = value.slice(0, start);
  const after = value.slice(end);

  // Clicking again removes the marker when the selection is already inside it, acting as a toggle.
  if (before.endsWith(marker) && after.startsWith(marker)) {
    return {
      value: `${before.slice(0, -marker.length)}${selected}${after.slice(marker.length)}`,
      start: start - marker.length,
      end: end - marker.length,
    };
  }
  return {
    value: `${before}${marker}${selected}${marker}${after}`,
    start: start + marker.length,
    end: end + marker.length,
  };
}

function insertLink(value: string, start: number, end: number): RichTextEdit {
  const selected = value.slice(start, end);
  const before = value.slice(0, start);
  const after = value.slice(end);
  const text = `[${selected}](${LINK_TARGET})`;
  // With the caret on a URL, typing replaces https:// directly.
  const targetStart = start + selected.length + 3;
  return { value: `${before}${text}${after}`, start: targetStart, end: targetStart + LINK_TARGET.length };
}

function insertCodeBlock(value: string, start: number, end: number): RichTextEdit {
  const selected = value.slice(start, end);
  const before = value.slice(0, start);
  const after = value.slice(end);
  const lead = before && !before.endsWith("\n") ? "\n" : "";
  const trail = after && !after.startsWith("\n") ? "\n" : "";
  const body = selected ? `${selected}\n` : "\n";
  const text = `${lead}\`\`\`\n${body}\`\`\`${trail}`;
  const caret = start + lead.length + 4;
  return { value: `${before}${text}${after}`, start: caret, end: caret + selected.length };
}

const LINE_MARKER: Record<"bullet" | "ordered" | "quote", RegExp> = {
  bullet: /^\s*[-*+]\s+/,
  ordered: /^\s*\d+[.)]\s+/,
  quote: /^\s*>\s?/,
};

const ANY_LINE_MARKER = /^\s*(?:[-*+]\s+|\d+[.)]\s+|>\s?)/;

function applyLinePrefix(value: string, start: number, end: number, action: "bullet" | "ordered" | "quote"): RichTextEdit {
  const { from, to } = lineBounds(value, start, end);
  const lines = value.slice(from, to).split("\n");
  const filled = lines.filter((line) => line.trim() !== "");
  const marker = LINE_MARKER[action];
  // Clicking again removes a prefix every line already shares, avoiding `- - text`.
  const clear = filled.length > 0 && filled.every((line) => marker.test(line));

  let index = 0;
  const next = lines.map((line) => {
    if (line.trim() === "") return line;
    if (clear) return line.replace(marker, "");
    const text = line.replace(ANY_LINE_MARKER, "");
    if (action === "quote") return `> ${text}`;
    if (action === "bullet") return `- ${text}`;
    index += 1;
    return `${index}. ${text}`;
  });

  const text = next.join("\n");
  return { value: `${value.slice(0, from)}${text}${value.slice(to)}`, start: from, end: from + text.length };
}

/** Applies one toolbar action to the selection and returns the new value and caret range. */
export function applyRichTextAction(value: string, selection: RichTextSelection, action: RichTextAction): RichTextEdit {
  const start = Math.max(0, Math.min(selection.start, selection.end));
  const end = Math.max(start, Math.max(selection.start, selection.end));

  if (action === "bold" || action === "italic" || action === "code") {
    return wrapInline(value, start, end, INLINE_MARKER[action] ?? "");
  }
  if (action === "link") return insertLink(value, start, end);
  if (action === "codeBlock") return insertCodeBlock(value, start, end);
  return applyLinePrefix(value, start, end, action);
}
