import { splitDoc } from "@/components/topics/composerDoc";
import { hasComposerMention } from "@/components/topics/mentionParser";
import type { DraftAttachment } from "@/hooks/useAttachmentDraft";
import { readStorage, removeStorage, writeStorage } from "./storage";

const PREFIX = "podgents.draft.";
export const NEW_TOPIC_DRAFT = "new-topic";
export interface DraftSnippetRequest { text: string; mentionName?: string }
export interface DraftScope { userId?: string | null; workspaceId?: string | null }

const snippetListeners = new Map<string, Set<(s: DraftSnippetRequest) => void>>();
const focusListeners = new Map<string, Set<() => void>>();
const sub = <T,>(map: Map<string, Set<T>>, k: string, fn: T) => {
  (map.get(k) ?? map.set(k, new Set()).get(k)!).add(fn);
  return () => { const cur = map.get(k); if (cur) { cur.delete(fn); if (!cur.size) map.delete(k); } };
};

/** Returns true for client-generated local upload placeholder IDs that do not exist on the server. */
export const isLocalDraftAttachmentId = (id: string) => id.trim().toLowerCase().startsWith("draft-");

/** Builds a storage and listener key isolated by user, workspace, and draft target. */
export function scopedDraftKey(draft: string, scope?: DraftScope): string {
  const userId = scope?.userId?.trim();
  const workspaceId = scope?.workspaceId?.trim();
  if (!userId && !workspaceId) return draft;
  return `${encodeURIComponent(userId || "_")}:${encodeURIComponent(workspaceId || "_")}:${draft}`;
}

export const readDraft = (draft: string, scope?: DraftScope) => readStorage(PREFIX + scopedDraftKey(draft, scope)) ?? "";
export const writeDraft = (draft: string, body: string, scope?: DraftScope) => {
  const key = PREFIX + scopedDraftKey(draft, scope);
  if (body.trim()) writeStorage(key, body);
  else removeStorage(key);
};

/** Removes all persisted composer drafts from local storage (used on sign-out). */
export function clearAllDrafts(): void {
  try {
    if (typeof window === "undefined" || !window.localStorage) return;
    const keys: string[] = [];
    for (let i = 0; i < window.localStorage.length; i += 1) {
      const k = window.localStorage.key(i);
      if (k && k.startsWith(PREFIX)) keys.push(k);
    }
    for (const k of keys) window.localStorage.removeItem(k);
  } catch { /* ignore */ }
}

export function mergeDraftSnippet(current: string, snippet: DraftSnippetRequest): string {
  const text = snippet.text.trimEnd();
  if (!text.trim()) return current;
  const trimmed = current.trimEnd();
  const mention = snippet.mentionName && !hasComposerMention(current, snippet.mentionName) ? `@${snippet.mentionName} ` : "";
  if (!trimmed) return mention ? `${mention}\n${text}\n` : `${text}\n`;
  return `${mention}${trimmed}\n\n${text}\n`;
}

export function enqueueDraftSnippet(draft: string, snippet: DraftSnippetRequest, scope?: DraftScope): void {
  const key = scopedDraftKey(draft, scope);
  const set = snippetListeners.get(key);
  if (set?.size) { for (const fn of set) fn(snippet); return; }
  writeDraft(draft, mergeDraftSnippet(readDraft(draft, scope), snippet), scope);
}
export const subscribeDraftSnippet = (draft: string, fn: (s: DraftSnippetRequest) => void, scope?: DraftScope) =>
  sub(snippetListeners, scopedDraftKey(draft, scope), fn);
export const focusDraftComposer = (draft: string, scope?: DraftScope) => {
  const key = scopedDraftKey(draft, scope);
  const scoped = focusListeners.get(key);
  if (scoped?.size) {
    for (const fn of scoped) fn();
    return;
  }
  if (key !== draft) {
    for (const fn of focusListeners.get(draft) ?? []) fn();
  }
};
export const subscribeDraftFocus = (draft: string, fn: () => void, scope?: DraftScope) =>
  sub(focusListeners, scopedDraftKey(draft, scope), fn);

export function draftAttachmentsOf(body: string): DraftAttachment[] {
  const seen = new Set<string>(), items: DraftAttachment[] = [];
  for (const part of splitDoc(body)) {
    if (part.kind !== "attachment" || seen.has(part.attachment.id)) continue;
    seen.add(part.attachment.id);
    const expiredLocal = isLocalDraftAttachmentId(part.attachment.id);
    items.push({
      id: part.attachment.id,
      name: part.attachment.name,
      contentType: part.attachment.kind === "image" ? "image/*" : undefined,
      status: expiredLocal ? "failed" : "ready",
      ...(expiredLocal ? { reselectRequired: true } : {}),
    });
  }
  return items;
}
