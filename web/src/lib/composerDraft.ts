/**
 * Local draft for the composer.
 *
 * The body (Markdown including attachment references) is kept on this machine
 * under the draft key, so it survives switching topics, reloading the page, and
 * failed sends. An attachment reference is itself a server file id; on restore
 * the attachments go back into the composer by reference, and image thumbnails
 * are refilled from the server file.
 *
 * What is stored is the body, not a snapshot of one input: the same key is the
 * same draft, and clearing the body deletes it.
 */
import { splitDoc } from "@/components/topics/composerDoc";
import type { DraftAttachment } from "@/hooks/useAttachmentDraft";

const PREFIX = "podgents.draft.";

/** Topic composer and new-topic first message each have their own draft. */
export const NEW_TOPIC_DRAFT = "new-topic";

function keyOf(draft: string): string {
  return `${PREFIX}${draft}`;
}

/** Reads a draft; no saved draft (first visit, private mode, cleaned up) means an empty body. */
export function readDraft(draft: string): string {
  try {
    return window.localStorage.getItem(keyOf(draft)) ?? "";
  } catch {
    return "";
  }
}

/** Writes a draft; an empty body removes the key instead of keeping an empty draft. */
export function writeDraft(draft: string, body: string): void {
  try {
    if (body.trim()) window.localStorage.setItem(keyOf(draft), body);
    else window.localStorage.removeItem(keyOf(draft));
  } catch {
    /* Private mode or quota exceeded: the draft only lives for this session */
  }
}

/** Restores attachments referenced in the draft body into the composer list, in body order. */
export function draftAttachmentsOf(body: string): DraftAttachment[] {
  const seen = new Set<string>();
  const items: DraftAttachment[] = [];
  for (const part of splitDoc(body)) {
    if (part.kind !== "attachment") continue;
    const { id, name, kind } = part.attachment;
    if (seen.has(id)) continue;
    seen.add(id);
    items.push({ id, name, contentType: kind === "image" ? "image/*" : undefined, status: "ready" });
  }
  return items;
}
