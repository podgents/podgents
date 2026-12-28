import { splitDoc } from "@/components/topics/composerDoc";
import { hasComposerMention } from "@/components/topics/mentionParser";
import type { DraftAttachment } from "@/hooks/useAttachmentDraft";
import { ATTACHMENT_SCHEME } from "./attachmentRef";
import { readStorage, removeStorage, writeStorage } from "./storage";

const PREFIX = "podgents.draft.";
const QUOTE_PREFIX = "podgents.draftQuote.";
export const NEW_TOPIC_DRAFT = "new-topic";
export interface DraftSnippetRequest { text: string; mentionName?: string }
export interface StoredDraftQuote {
  messageId: string;
  sequence: number;
}
export interface DraftQuote extends StoredDraftQuote {
  authorKind?: "user" | "agent" | "system";
  authorId?: string;
  authorName?: string;
  excerpt?: string;
  attachmentCount?: number;
  verified?: boolean;
}
export interface DraftScope { userId?: string | null; workspaceId?: string | null }

const snippetListeners = new Map<string, Set<(s: DraftSnippetRequest) => void>>();
const quoteListeners = new Map<string, Set<(q: DraftQuote | null) => void>>();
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

/** Removes all persisted composer drafts and quote locators from local storage (used on sign-out). */
export function clearAllDrafts(): void {
  try {
    if (typeof window === "undefined" || !window.localStorage) return;
    const keys: string[] = [];
    for (let i = 0; i < window.localStorage.length; i += 1) {
      const k = window.localStorage.key(i);
      if (k && (k.startsWith(PREFIX) || k.startsWith(QUOTE_PREFIX))) keys.push(k);
    }
    for (const k of keys) window.localStorage.removeItem(k);
  } catch { /* ignore */ }
}

/**
 * Reads the persisted quote locator (id + sequence only). Any legacy cached preview fields
 * in localStorage are stripped immediately so withdrawn content cannot resurface offline.
 */
export function readDraftQuote(draft: string, scope?: DraftScope): DraftQuote | null {
  const storageKey = QUOTE_PREFIX + scopedDraftKey(draft, scope);
  const raw = readStorage(storageKey);
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    const messageId = typeof parsed.messageId === "string" ? parsed.messageId.trim() : "";
    const sequence = typeof parsed.sequence === "number" && Number.isFinite(parsed.sequence) && parsed.sequence > 0 ? parsed.sequence : 0;
    if (!messageId || !sequence) {
      removeStorage(storageKey);
      return null;
    }
    const keys = Object.keys(parsed);
    if (keys.some((k) => k !== "messageId" && k !== "sequence")) {
      writeStorage(storageKey, JSON.stringify({ messageId, sequence }));
    }
    return { messageId, sequence, verified: false };
  } catch {
    removeStorage(storageKey);
    return null;
  }
}

/** Persists only the quote locator (messageId + sequence) to localStorage; never stores author or excerpt. */
export function writeDraftQuote(draft: string, quote: DraftQuote | null, scope?: DraftScope): void {
  const storageKey = QUOTE_PREFIX + scopedDraftKey(draft, scope);
  if (!quote) {
    removeStorage(storageKey);
    return;
  }
  const locator: StoredDraftQuote = { messageId: quote.messageId, sequence: quote.sequence };
  writeStorage(storageKey, JSON.stringify(locator));
}

export function enqueueDraftQuote(draft: string, quote: DraftQuote | null, scope?: DraftScope): void {
  const key = scopedDraftKey(draft, scope);
  writeDraftQuote(draft, quote, scope);
  const set = quoteListeners.get(key);
  if (set?.size) {
    for (const fn of set) fn(quote);
  }
}

function draftQuoteKeyMatches(key: string, draft: string, scope?: DraftScope): boolean {
  const ws = scope?.workspaceId?.trim();
  const user = scope?.userId?.trim();
  if (user && ws) return key === scopedDraftKey(draft, scope);
  if (key === draft) return true;
  if (!key.endsWith(`:${draft}`)) return false;
  if (!ws) return true;
  const parts = key.slice(0, -(draft.length + 1)).split(":");
  return parts.length === 2 && parts[1] === encodeURIComponent(ws);
}

export function clearDraftQuoteIfMatch(draft: string, messageId: string, scope?: DraftScope): void {
  const matchedKeys = new Set<string>();
  const directKey = scopedDraftKey(draft, scope);
  const direct = readDraftQuote(draft, scope);
  if (direct?.messageId === messageId) matchedKeys.add(directKey);
  try {
    if (typeof window !== "undefined" && window.localStorage) {
      for (let i = 0; i < window.localStorage.length; i += 1) {
        const storageKey = window.localStorage.key(i);
        if (!storageKey || !storageKey.startsWith(QUOTE_PREFIX)) continue;
        const key = storageKey.slice(QUOTE_PREFIX.length);
        if (!draftQuoteKeyMatches(key, draft, scope)) continue;
        const raw = window.localStorage.getItem(storageKey);
        if (!raw) continue;
        try {
          const parsed = JSON.parse(raw) as Record<string, unknown>;
          if (parsed.messageId === messageId) matchedKeys.add(key);
        } catch { /* ignore */ }
      }
    }
  } catch { /* ignore */ }
  for (const key of matchedKeys) {
    removeStorage(QUOTE_PREFIX + key);
    const set = quoteListeners.get(key);
    if (set?.size) {
      for (const fn of set) fn(null);
    }
  }
}

export const subscribeDraftQuote = (draft: string, fn: (q: DraftQuote | null) => void, scope?: DraftScope) =>
  sub(quoteListeners, scopedDraftKey(draft, scope), fn);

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

/** Returns true when the Markdown body still references any local draft-* placeholder ID. */
export function hasLocalDraftAttachment(body: string): boolean {
  return draftAttachmentsOf(body).some((item) => isLocalDraftAttachmentId(item.id));
}

/** Merges tracked draft attachments with any untracked local draft-* references present in the body (e.g. via paste or undo). */
export function reconcileComposerAttachments(body: string, attachments: readonly DraftAttachment[]): readonly DraftAttachment[] {
  const trackedIds = new Set<string>();
  for (const item of attachments) {
    trackedIds.add(item.id.toLowerCase());
    if (item.draftId) trackedIds.add(item.draftId.toLowerCase());
  }
  const extras = draftAttachmentsOf(body).filter(
    (item) => isLocalDraftAttachmentId(item.id) && !trackedIds.has(item.id.toLowerCase()),
  );
  return extras.length > 0 ? [...attachments, ...extras] : attachments;
}

const ATTACHMENT_REF_RE = new RegExp(`(!?)\\[([^\\]\\n]*)\\]\\(${ATTACHMENT_SCHEME}([^\\s)]+)\\)`, "g");

/** Replaces local draft-* refs with their server file IDs when the corresponding upload is already ready. */
export function resolveUploadedAttachmentRefs(body: string, attachments: readonly DraftAttachment[]): string {
  const readyByDraftId = new Map<string, string>();
  for (const item of attachments) {
    if (item.status === "ready" && item.draftId && !isLocalDraftAttachmentId(item.id)) {
      readyByDraftId.set(item.draftId.toLowerCase(), item.id);
    }
  }
  if (readyByDraftId.size === 0) return body;
  return body.replace(ATTACHMENT_REF_RE, (full, bang: string, name: string, id: string) => {
    const resolved = readyByDraftId.get(id.toLowerCase());
    return resolved ? `${bang}[${name}](${ATTACHMENT_SCHEME}${resolved})` : full;
  });
}

/** Strips all Markdown attachment references matching `attachmentId` from a composer body. */
export function stripAttachmentRef(body: string, attachmentId: string): string {
  const target = attachmentId.toLowerCase();
  return body.replace(ATTACHMENT_REF_RE, (full, _bang: string, _name: string, id: string) =>
    id.toLowerCase() === target ? "" : full,
  );
}
