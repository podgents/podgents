import { splitDoc } from "@/components/topics/composerDoc";
import type { DraftAttachment } from "@/hooks/useAttachmentDraft";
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

const snippetListeners = new Map<string, Set<(s: DraftSnippetRequest) => void>>();
const quoteListeners = new Map<string, Set<(q: DraftQuote | null) => void>>();
const focusListeners = new Map<string, Set<() => void>>();
const sub = <T,>(map: Map<string, Set<T>>, k: string, fn: T) => {
  (map.get(k) ?? map.set(k, new Set()).get(k)!).add(fn);
  return () => { const cur = map.get(k); if (cur) { cur.delete(fn); if (!cur.size) map.delete(k); } };
};

export const readDraft = (draft: string) => readStorage(PREFIX + draft) ?? "";
export const writeDraft = (draft: string, body: string) => (body.trim() ? writeStorage(PREFIX + draft, body) : removeStorage(PREFIX + draft));

/**
 * Reads the persisted quote locator (id + sequence only). Any legacy cached preview fields
 * in localStorage are stripped immediately so withdrawn content cannot resurface offline.
 */
export function readDraftQuote(draft: string): DraftQuote | null {
  const raw = readStorage(QUOTE_PREFIX + draft);
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw) as Record<string, unknown>;
    const messageId = typeof parsed.messageId === "string" ? parsed.messageId.trim() : "";
    const sequence = typeof parsed.sequence === "number" && Number.isFinite(parsed.sequence) && parsed.sequence > 0 ? parsed.sequence : 0;
    if (!messageId || !sequence) {
      removeStorage(QUOTE_PREFIX + draft);
      return null;
    }
    const keys = Object.keys(parsed);
    if (keys.some((k) => k !== "messageId" && k !== "sequence")) {
      writeStorage(QUOTE_PREFIX + draft, JSON.stringify({ messageId, sequence }));
    }
    return { messageId, sequence, verified: false };
  } catch {
    removeStorage(QUOTE_PREFIX + draft);
    return null;
  }
}

/** Persists only the quote locator (messageId + sequence) to localStorage; never stores author or excerpt. */
export function writeDraftQuote(draft: string, quote: DraftQuote | null): void {
  if (!quote) {
    removeStorage(QUOTE_PREFIX + draft);
    return;
  }
  const locator: StoredDraftQuote = { messageId: quote.messageId, sequence: quote.sequence };
  writeStorage(QUOTE_PREFIX + draft, JSON.stringify(locator));
}

export function enqueueDraftQuote(draft: string, quote: DraftQuote | null): void {
  writeDraftQuote(draft, quote);
  const set = quoteListeners.get(draft);
  if (set?.size) {
    for (const fn of set) fn(quote);
  }
}

export function clearDraftQuoteIfMatch(draft: string, messageId: string): void {
  const current = readDraftQuote(draft);
  if (current?.messageId === messageId) enqueueDraftQuote(draft, null);
}

export const subscribeDraftQuote = (draft: string, fn: (q: DraftQuote | null) => void) => sub(quoteListeners, draft, fn);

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
