import { splitDoc } from "@/components/topics/composerDoc";
import type { DraftAttachment } from "@/hooks/useAttachmentDraft";
import { readStorage, removeStorage, writeStorage } from "./storage";

const PREFIX = "podgents.draft.";
export const NEW_TOPIC_DRAFT = "new-topic";
export interface DraftSnippetRequest { text: string; mentionName?: string }

const snippetListeners = new Map<string, Set<(s: DraftSnippetRequest) => void>>();
const focusListeners = new Map<string, Set<() => void>>();
const sub = <T,>(map: Map<string, Set<T>>, k: string, fn: T) => {
  (map.get(k) ?? map.set(k, new Set()).get(k)!).add(fn);
  return () => { const cur = map.get(k); if (cur) { cur.delete(fn); if (!cur.size) map.delete(k); } };
};

export const readDraft = (draft: string) => readStorage(PREFIX + draft) ?? "";
export const writeDraft = (draft: string, body: string) => (body.trim() ? writeStorage(PREFIX + draft, body) : removeStorage(PREFIX + draft));

export function mergeDraftSnippet(current: string, snippet: DraftSnippetRequest): string {
  const text = snippet.text.trimEnd();
  if (!text.trim()) return current;
  const trimmed = current.trimEnd();
  const mention = snippet.mentionName && !current.includes(`@${snippet.mentionName}`) ? `@${snippet.mentionName} ` : "";
  if (!trimmed) return mention ? `${mention}\n${text}\n` : `${text}\n`;
  return `${mention}${trimmed}\n\n${text}\n`;
}

export function enqueueDraftSnippet(draft: string, snippet: DraftSnippetRequest): void {
  const set = snippetListeners.get(draft);
  if (set?.size) { for (const fn of set) fn(snippet); return; }
  writeDraft(draft, mergeDraftSnippet(readDraft(draft), snippet));
}
export const subscribeDraftSnippet = (draft: string, fn: (s: DraftSnippetRequest) => void) => sub(snippetListeners, draft, fn);
export const focusDraftComposer = (draft: string) => { for (const fn of focusListeners.get(draft) ?? []) fn(); };
export const subscribeDraftFocus = (draft: string, fn: () => void) => sub(focusListeners, draft, fn);

export function draftAttachmentsOf(body: string): DraftAttachment[] {
  const seen = new Set<string>(), items: DraftAttachment[] = [];
  for (const part of splitDoc(body)) {
    if (part.kind !== "attachment" || seen.has(part.attachment.id)) continue;
    seen.add(part.attachment.id);
    items.push({ id: part.attachment.id, name: part.attachment.name, contentType: part.attachment.kind === "image" ? "image/*" : undefined, status: "ready" });
  }
  return items;
}
