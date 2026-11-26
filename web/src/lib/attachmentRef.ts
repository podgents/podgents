/**
 * Attachment references in message bodies (`attachment:<id>`).
 *
 * Same internal protocol as `mention:`: images are written as `![name](attachment:<id>)`,
 * other files as `[name](attachment:<id>)`. When a message is stored, the server attaches
 * the referenced files by the same rule, so the renderer can always get the file name and
 * type from the message attachments and draw it in place.
 */
export const ATTACHMENT_SCHEME = "attachment:";

const REF = /attachment:([^\s)]+)/g;

/**
 * Internal URL -> file id; returns null when not an attachment reference.
 * The id shape is not validated: a malformed reference should render as
 * "file unavailable" rather than as a broken image.
 */
export function attachmentIdOf(url: string | undefined): string | null {
  if (!url || !url.startsWith(ATTACHMENT_SCHEME)) return null;
  const id = url.slice(ATTACHMENT_SCHEME.length).trim();
  return id ? id.toLowerCase() : null;
}

/** All file ids referenced by the body (lowercase, deduped, in order of appearance). */
export function referencedAttachmentIds(body: string | undefined): string[] {
  if (!body) return [];
  const seen = new Set<string>();
  const out: string[] = [];
  for (const match of body.matchAll(REF)) {
    const id = (match[1] ?? "").toLowerCase();
    if (!id || seen.has(id)) continue;
    seen.add(id);
    out.push(id);
  }
  return out;
}

const IMAGE_TYPE = /^image\//i;
const IMAGE_EXT = /\.(png|jpe?g|gif|webp|avif|bmp)$/i;

/** Whether to render as an image: use the type if present, otherwise fall back to the extension. */
export function isImageAttachment(attachment: { name: string; contentType?: string }): boolean {
  const type = (attachment.contentType ?? "").split(";")[0]?.trim() ?? "";
  if (type) return IMAGE_TYPE.test(type);
  return IMAGE_EXT.test(attachment.name);
}
