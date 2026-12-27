import { splitDoc } from "@/components/topics/composerDoc";
import type { DraftAttachment } from "@/hooks/useAttachmentDraft";
import { readStorage, removeStorage, writeStorage } from "./storage";

const PREFIX = "podgents.draft.";
const QUOTE_PREFIX = "podgents.draftQuote.";
export const NEW_TOPIC_DRAFT = "new-topic";
export interface DraftSnippetRequest { text: string; mentionName?: string }
export interface DraftQuote {
  messageId: string;
  sequence: number;
  authorKind: "user" | "agent" | "system";
  authorId: string;
  authorName?: string;
  excerpt: string;
  attachmentCount?: number;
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

export function readDraftQuote(draft: string): DraftQuote | null {
  const raw = readStorage(QUOTE_PREFIX + draft);
  if (!raw) return null;
  try {
    const parsed = JSON.parse(raw) as Partial<DraftQuote>;
    if (typeof parsed.messageId !== "string" || !parsed.messageId || typeof parsed.sequence !== "number") return null;
    return {
      messageId: parsed.messageId,
      sequence: parsed.sequence,
      authorKind: parsed.authorKind === "agent" || parsed.authorKind === "system" ? parsed.authorKind : "user",
      authorId: typeof parsed.authorId === "string" ? parsed.authorId : "",
      authorName: typeof parsed.authorName === "string" ? parsed.authorName : undefined,
      excerpt: typeof parsed.excerpt === "string" ? parsed.excerpt : "",
      attachmentCount: typeof parsed.attachmentCount === "number" && parsed.attachmentCount > 0 ? parsed.attachmentCount : undefined,
    };
  } catch {
    return null;
  }
}

export function writeDraftQuote(draft: string, quote: DraftQuote | null): void {
  if (!quote) {
    removeStorage(QUOTE_PREFIX + draft);
    return;
  }
  writeStorage(QUOTE_PREFIX + draft, JSON.stringify(quote));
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
