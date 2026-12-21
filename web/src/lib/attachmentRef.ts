export const ATTACHMENT_SCHEME = "attachment:";
const REF = /attachment:([^\s)]+)/g;

export function attachmentIdOf(url: string | undefined): string | null {
  const id = url?.startsWith(ATTACHMENT_SCHEME) ? url.slice(ATTACHMENT_SCHEME.length).trim() : "";
  return id ? id.toLowerCase() : null;
}
export function referencedAttachmentIds(body: string | undefined): string[] {
  if (!body) return [];
  const seen = new Set<string>();
  for (const m of body.matchAll(REF)) if (m[1]) seen.add(m[1].toLowerCase());
  return [...seen];
}
export function isImageAttachment(a: { name: string; contentType?: string }): boolean {
  const type = (a.contentType ?? "").split(";")[0]?.trim() ?? "";
  return type ? /^image\//i.test(type) : /\.(png|jpe?g|gif|webp|avif|bmp)$/i.test(a.name);
}
