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

export interface DraftSnippetRequest {
  text: string;
  /** Optional participant name to pre-mention when not already present in the draft. */
  mentionName?: string;
}

type DraftSnippetListener = (snippet: DraftSnippetRequest) => void;
const snippetListeners = new Map<string, Set<DraftSnippetListener>>();
const focusListeners = new Map<string, Set<() => void>>();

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

/** Merges a cited snippet into an existing draft without overwriting in-progress text or duplicating mentions. */
export function mergeDraftSnippet(current: string, snippet: DraftSnippetRequest): string {
  const text = snippet.text.trimEnd();
  if (!text.trim()) return current;

  const trimmedCurrent = current.trimEnd();
  const mentionPrefix =
    snippet.mentionName && !current.includes(`@${snippet.mentionName}`) ? `@${snippet.mentionName} ` : "";

  if (!trimmedCurrent) {
    return mentionPrefix ? `${mentionPrefix}\n${text}\n` : `${text}\n`;
  }

  const body = `${trimmedCurrent}\n\n${text}\n`;
  return mentionPrefix ? `${mentionPrefix}${body}` : body;
}

/**
 * Appends a review citation to the target topic's composer draft.
 * Live mounted composers receive it immediately; unmounted topics persist it to local storage.
 */
export function enqueueDraftSnippet(draft: string, snippet: DraftSnippetRequest): void {
  const listeners = snippetListeners.get(draft);
  if (listeners && listeners.size > 0) {
    for (const listener of listeners) listener(snippet);
    return;
  }
  const merged = mergeDraftSnippet(readDraft(draft), snippet);
  writeDraft(draft, merged);
}

/** Subscribes a mounted composer to incoming draft snippets for `draft`. */
export function subscribeDraftSnippet(draft: string, listener: DraftSnippetListener): () => void {
  let set = snippetListeners.get(draft);
  if (!set) {
    set = new Set();
    snippetListeners.set(draft, set);
  }
  set.add(listener);
  return () => {
    const current = snippetListeners.get(draft);
    if (!current) return;
    current.delete(listener);
    if (current.size === 0) snippetListeners.delete(draft);
  };
}

/** Focuses a mounted composer for `draft` after an overlay closes. */
export function focusDraftComposer(draft: string): void {
  const listeners = focusListeners.get(draft);
  if (!listeners) return;
  for (const listener of listeners) listener();
}

/** Subscribes a mounted composer to focus requests for `draft`. */
export function subscribeDraftFocus(draft: string, listener: () => void): () => void {
  let set = focusListeners.get(draft);
  if (!set) {
    set = new Set();
    focusListeners.set(draft, set);
  }
  set.add(listener);
  return () => {
    const current = focusListeners.get(draft);
    if (!current) return;
    current.delete(listener);
    if (current.size === 0) focusListeners.delete(draft);
  };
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
