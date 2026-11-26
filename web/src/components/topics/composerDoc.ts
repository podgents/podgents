/**
 * Attachment references in a composer body.
 *
 * The editor stores the body as Markdown and sends it unchanged; this only reads the
 * `attachment:<id>` references back out, in order, so a local draft can restore its
 * attachments to the composer.
 */
import { ATTACHMENT_SCHEME } from "@/lib/attachmentRef";

interface DocAttachment {
  id: string;
  name: string;
  /** Images render inline; other files render as a clickable file chip. */
  kind: "image" | "file";
}

type DocPart = { kind: "text"; text: string } | { kind: "attachment"; attachment: DocAttachment };

/** Matches `![name](attachment:<id>)` or `[name](attachment:<id>)`. */
const REF = new RegExp(`(!?)\\[([^\\]]*)\\]\\(${ATTACHMENT_SCHEME}([^\\s)]+)\\)`, "g");

/** Markdown → text segments and attachments in document order. */
export function splitDoc(text: string): DocPart[] {
  const parts: DocPart[] = [];
  let last = 0;
  for (const match of text.matchAll(REF)) {
    const index = match.index ?? 0;
    if (index > last) parts.push({ kind: "text", text: text.slice(last, index) });
    parts.push({
      kind: "attachment",
      attachment: {
        id: (match[3] ?? "").toLowerCase(),
        name: match[2] ?? "",
        kind: match[1] === "!" ? "image" : "file",
      },
    });
    last = index + match[0].length;
  }
  if (last < text.length) parts.push({ kind: "text", text: text.slice(last) });
  return parts;
}
