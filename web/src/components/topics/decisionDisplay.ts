import type {
  Message,
  ParticipantKind,
  TopicDecisionReference,
} from "@/lib/conversation";
import { describeResourceLink } from "./resourceDisplay";

const FENCED_CODE = /```[\s\S]*?```|~~~[\s\S]*?~~~/g;
const INLINE_CODE = /`[^`\n]*`/g;
const MARKDOWN_LINK = /(!?)\[([^\]\n]*)\]\(\s*<?(https?:\/\/[^\s)>]+)>?[^)]*\)/g;
const BARE_URL = /https?:\/\/[A-Za-z0-9\-._~:/?#@!$&'*+,;=%]+/g;
const MAX_DRAFT_TITLE = 120;
const MAX_DRAFT_EXCERPT = 240;

export interface DecisionDraftFromMessage {
  title: string;
  sourceMessageId: string;
  sourceSequence: number;
  sourceExcerpt: string;
  decidedBy?: { kind: ParticipantKind; id: string };
  references: TopicDecisionReference[];
}

/** Removes trailing sentence punctuation picked up by bare URLs in prose. */
function trimLinkTail(url: string): string {
  return url.replace(/[.,;:!?、。，；：！？'"]+$/, "");
}

/** Extracts unique http(s) references from message text, skipping code blocks and image embeds. */
export function extractDecisionReferences(body: string): TopicDecisionReference[] {
  const withoutCode = body.replace(FENCED_CODE, " ").replace(INLINE_CODE, " ");
  const found: Array<{ url: string; title?: string }> = [];
  const blanked = withoutCode.replace(MARKDOWN_LINK, (_match, bang: string, label: string, rawUrl: string) => {
    if (!bang) {
      const url = trimLinkTail(rawUrl.trim());
      const title = label.trim();
      found.push({ url, title: title && title !== url ? title : undefined });
    }
    return " ";
  });

  for (const match of blanked.matchAll(BARE_URL)) {
    found.push({ url: trimLinkTail(match[0]) });
  }

  const seen = new Set<string>();
  const refs: TopicDecisionReference[] = [];
  for (const item of found) {
    if (!item.url || seen.has(item.url)) continue;
    const parsed = parseDecisionReferenceUrl(item.url, item.title);
    if (!parsed) continue;
    seen.add(parsed.url);
    refs.push(parsed);
    if (refs.length >= 10) break;
  }
  return refs;
}

/** Validates an http(s) URL and classifies it as pull_request, issue, commit, or plain link. */
export function parseDecisionReferenceUrl(rawUrl: string, title?: string): TopicDecisionReference | null {
  const trimmed = rawUrl.trim();
  if (!trimmed) return null;
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") return null;
  const view = describeResourceLink({ url: trimmed, title });
  return {
    url: trimmed,
    title: title?.trim() || (view.reference && view.reference !== view.host ? view.reference : undefined),
    kind: view.kind,
  };
}

/** Extracts a concise single-line title candidate from a message body. */
function deriveDraftTitle(body: string): string {
  const withoutCode = body.replace(FENCED_CODE, "\n");
  for (const rawLine of withoutCode.split(/\r?\n/)) {
    const cleaned = rawLine
      .replace(/^\s{0,3}(?:#{1,6}\s+|[-*+]\s+|\d+\.\s+|>\s+)+/, "")
      .replace(/\[([^\]\n]+)\]\([^)]+\)/g, "$1")
      .replace(/[*_`~]+/g, "")
      .replace(/\s+/g, " ")
      .trim();
    if (!cleaned) continue;
    if (cleaned.length <= MAX_DRAFT_TITLE) return cleaned;
    return `${cleaned.slice(0, MAX_DRAFT_TITLE - 1).trimEnd()}…`;
  }
  return "";
}

/** Collapses whitespace into a bounded provenance quote. */
function deriveDraftExcerpt(body: string): string {
  const collapsed = body.replace(/\s+/g, " ").trim();
  if (collapsed.length <= MAX_DRAFT_EXCERPT) return collapsed;
  return `${collapsed.slice(0, MAX_DRAFT_EXCERPT - 1).trimEnd()}…`;
}

/** Builds prefilled editor state when recording a decision directly from a topic message or conclusion. */
export function draftDecisionFromMessage(
  message: Message,
  currentUserId: string | null,
): DecisionDraftFromMessage {
  const body = message.body ?? "";
  let decidedBy: { kind: ParticipantKind; id: string } | undefined;
  if (message.author_kind === "user" || message.author_kind === "agent") {
    decidedBy = { kind: message.author_kind, id: message.author_id };
  } else if (message.caused_by) {
    decidedBy = { kind: "user", id: message.caused_by };
  } else if (currentUserId) {
    decidedBy = { kind: "user", id: currentUserId };
  }

  return {
    title: deriveDraftTitle(body),
    sourceMessageId: message.id,
    sourceSequence: message.sequence,
    sourceExcerpt: deriveDraftExcerpt(body),
    decidedBy,
    references: extractDecisionReferences(body),
  };
}
