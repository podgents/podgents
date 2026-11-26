import type { MessageAttachment, TopicResource, TopicResourceLink } from "@/lib/conversation";
import { imageAttachmentsOf } from "./AttachmentPreview";

/** Link kinds the resource list can name; anything else stays a plain link. */
export type ResourceLinkKind = "pull_request" | "issue" | "commit" | "link";

export interface ResourceLinkView {
  href: string;
  kind: ResourceLinkKind;
  /** Link text from the message, or a readable fallback derived from the URL. */
  title: string;
  /** Short identifier derived from the URL (`owner/repo#12`), so a titled link still shows which one it is. */
  reference: string;
  /** Bare host shown as the second line, without the `www.` prefix. */
  host: string;
}

const PULL_REQUEST = /\/(?:pull|pulls|merge_requests|pull-requests)\/(\d+)/i;
const ISSUE = /\/issues\/(\d+)/i;
const COMMIT = /\/commits?\/([0-9a-f]{7,40})/i;

/**
 * Names a link for the resource list.
 *
 * A pull request, issue or commit reads as `owner/repo#12` or `owner/repo@1a2b3c4`,
 * which is what people refer to in a conversation; other links show their last path segment.
 */
export function describeResourceLink(link: TopicResourceLink): ResourceLinkView {
  const href = link.url;
  let parsed: URL | null = null;
  try {
    parsed = new URL(href);
  } catch {
    parsed = null;
  }
  const host = parsed?.hostname.replace(/^www\./, "") ?? href;
  const path = parsed?.pathname ?? "";
  const segments = path.split("/").filter(Boolean);
  const repo = segments.length >= 2 ? `${segments[0]}/${segments[1]}` : "";

  let kind: ResourceLinkKind = "link";
  let derived = "";
  const pullRequest = path.match(PULL_REQUEST);
  const issue = path.match(ISSUE);
  const commit = path.match(COMMIT);
  if (pullRequest) {
    kind = "pull_request";
    const number = pullRequest[1] ?? "";
    derived = repo ? `${repo}#${number}` : `#${number}`;
  } else if (issue) {
    kind = "issue";
    const number = issue[1] ?? "";
    derived = repo ? `${repo}#${number}` : `#${number}`;
  } else if (commit) {
    kind = "commit";
    const short = (commit[1] ?? "").slice(0, 7);
    derived = repo ? `${repo}@${short}` : short;
  } else {
    const last = segments.at(-1) ?? "";
    derived = last ? safeDecode(last) : host;
  }

  const title = link.title?.trim() || derived || host;
  return { href, kind, title, reference: derived, host };
}

function safeDecode(value: string): string {
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

/** Files in a resource list, in the same order. */
export function resourceFiles(items: TopicResource[]): MessageAttachment[] {
  return items.flatMap((item) => (item.kind === "file" && item.file ? [item.file] : []));
}

/** Every image of the topic as one gallery, so opening any thumbnail pages through the rest. */
export function resourceGallery(items: TopicResource[]): MessageAttachment[] {
  return imageAttachmentsOf(resourceFiles(items));
}

/** Stable identity for a resource row: the file or the URL it points at. */
export function resourceKey(resource: TopicResource): string {
  if (resource.kind === "file" && resource.file) return `file:${resource.file.file_id}`;
  if (resource.kind === "link" && resource.link) return `link:${resource.link.url}`;
  return `unknown:${resource.created_at}`;
}
