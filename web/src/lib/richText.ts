export type RichTextAction = "bold" | "italic" | "code" | "codeBlock" | "bullet" | "ordered" | "quote" | "link";
const INLINE: Record<"bold" | "italic" | "code", string> = { bold: "**", italic: "_", code: "`" };
const LINE_RE: Record<"bullet" | "ordered" | "quote", RegExp> = { bullet: /^\s*[-*+]\s+/, ordered: /^\s*\d+[.)]\s+/, quote: /^\s*>\s?/ };
const ANY_LINE_RE = /^\s*(?:[-*+]\s+|\d+[.)]\s+|>\s?)/;

export function applyRichTextAction(value: string, selection: { start: number; end: number }, action: RichTextAction) {
  const start = Math.max(0, Math.min(selection.start, selection.end)), end = Math.max(start, Math.max(selection.start, selection.end));
  const [before, sel, after] = [value.slice(0, start), value.slice(start, end), value.slice(end)];

  if (action === "bold" || action === "italic" || action === "code") {
    const m = INLINE[action];
    return before.endsWith(m) && after.startsWith(m)
      ? { value: `${before.slice(0, -m.length)}${sel}${after.slice(m.length)}`, start: start - m.length, end: end - m.length }
      : { value: `${before}${m}${sel}${m}${after}`, start: start + m.length, end: end + m.length };
  }
  if (action === "link") {
    const s = start + sel.length + 3;
    return { value: `${before}[${sel}](https://)${after}`, start: s, end: s + 8 };
  }
  if (action === "codeBlock") {
    const lead = before && !before.endsWith("\n") ? "\n" : "", trail = after && !after.startsWith("\n") ? "\n" : "";
    const caret = start + lead.length + 4;
    return { value: `${before}${lead}\`\`\`\n${sel ? `${sel}\n` : "\n"}\`\`\`${trail}${after}`, start: caret, end: caret + sel.length };
  }

  const from = start === 0 ? 0 : value.lastIndexOf("\n", start - 1) + 1;
  const nextBreak = value.indexOf("\n", end > start && value[end - 1] === "\n" ? end - 1 : end);
  const to = nextBreak === -1 ? value.length : nextBreak;
  const lines = value.slice(from, to).split("\n");
  const re = LINE_RE[action], filled = lines.filter((l) => l.trim() !== ""), clear = filled.length > 0 && filled.every((l) => re.test(l));
  let idx = 0;
  const text = lines.map((l) => !l.trim() ? l : clear ? l.replace(re, "") : (() => {
    const c = l.replace(ANY_LINE_RE, "");
    return action === "quote" ? `> ${c}` : action === "bullet" ? `- ${c}` : `${++idx}. ${c}`;
  })()).join("\n");
  return { value: `${value.slice(0, from)}${text}${value.slice(to)}`, start: from, end: from + text.length };
}
