import {
  Children,
  createContext,
  isValidElement,
  memo,
  useContext,
  useMemo,
  type ReactElement,
  type ReactNode,
} from "react";
import ReactMarkdown, { defaultUrlTransform, type Components } from "react-markdown";
import remarkGfm from "remark-gfm";
import type { Link, Parent, Root, RootContent, Text } from "mdast";

import { attachmentIdOf } from "@/lib/attachmentRef";
import { cn } from "@/lib/cn";
import { CodeBlock } from "./CodeBlock";
import { InlineAttachment, type MarkdownAttachmentContext } from "./InlineAttachment";

/**
 * Renders message bodies and Markdown attachments.
 *
 * Uses `react-markdown` + `remark-gfm` instead of a hand-written parser: tables,
 * strikethrough, task lists, nested lists, headings and fenced code blocks are handled
 * by mature implementations; we only customize five things — code blocks keep PodGents's
 * dark `.code` (with diff highlighting), links always open in a new window, images are
 * width-constrained, text typed on its own line stays on its own line, and `@mentions`
 * become spans in mdast (never via innerHTML). Mention text is matched against topic
 * participant names, so names with spaces (for example `@Static Reviewer`) are
 * highlighted as one span.
 *
 * Attachments use the platform's internal `attachment:<file_id>` address: images render
 * inline, other files become a file chip, at the exact position the author wrote them.
 * Attachments are never pulled out and stacked at the end of the body.
 *
 * Raw HTML is not parsed by default (react-markdown does not use dangerouslySetInnerHTML),
 * so `<script>` in a message remains plain text.
 */

/** Fallback for Markdown sources without a participant directory, such as document previews. */
const MENTION_TOKEN = /@[\p{L}\p{N}_.-]+/gu;
const REGEXP_SPECIAL = /[.*+?^${}()|[\]\\]/g;

/** Mentions resolve to participant display names, including spaces inside a name. */
function mentionPattern(names?: string[]): RegExp {
  const unique = [...new Set((names ?? []).map((name) => name.trim()).filter(Boolean))];
  if (unique.length === 0) return MENTION_TOKEN;
  // Longest first so a short name does not win inside a longer one.
  unique.sort((a, b) => b.length - a.length);
  const alternatives = unique.map((name) =>
    `@${name
      .split(/\s+/)
      .map((part) => part.replace(REGEXP_SPECIAL, "\\$&"))
      .join("[ \\t]+")}`,
  );
  return new RegExp(alternatives.join("|"), "gu");
}

/**
 * Handles `@mentions` in mdast: splits only text nodes, so code blocks and inline code
 * are naturally unaffected. Generated nodes use `data.hName/hProperties` so
 * mdast-util-to-hast emits `<span class="mention">` directly, with no extra rehype plugin
 * and no contact with raw HTML.
 */
function remarkMentions(names?: string[]) {
  const matcher = mentionPattern(names);
  return () => (tree: Root) => {
    visit(tree, matcher);
  };
}

function visit(node: Parent | Root, matcher: RegExp): void {
  const next: RootContent[] = [];
  for (const child of node.children) {
    if (child.type === "text" && child.value.includes("@")) {
      next.push(...splitMentions(child.value, matcher));
      continue;
    }
    // Do not split mentions inside link text, to avoid nesting spans in an a (same for link references).
    if (child.type !== "link" && child.type !== "linkReference" && "children" in child) {
      visit(child as Parent, matcher);
    }
    next.push(child);
  }
  node.children = next;
}

function splitMentions(value: string, matcher: RegExp): RootContent[] {
  const out: RootContent[] = [];
  let last = 0;
  for (const match of value.matchAll(matcher)) {
    const index = match.index ?? 0;
    if (index > last) {
      const text: Text = { type: "text", value: value.slice(last, index) };
      out.push(text);
    }
    const mention = match[0];
    const link: Link = {
      type: "link",
      url: `mention:${mention.slice(1)}`,
      children: [{ type: "text", value: mention }],
    };
    out.push(link);
    last = index + mention.length;
  }
  if (last < value.length) {
    const text: Text = { type: "text", value: value.slice(last) };
    out.push(text);
  }
  return out;
}

/**
 * One newline in a message is one line break.
 *
 * CommonMark reads a single newline as a soft break, i.e. whitespace, so a body typed across
 * several lines would render as one wrapped paragraph and lose the author's line structure.
 * Document previews keep soft breaks: Markdown files are hard-wrapped on purpose.
 */
function remarkLineBreaks() {
  return (tree: Root) => {
    breakLines(tree);
  };
}

function breakLines(node: Parent | Root): void {
  const next: RootContent[] = [];
  for (const child of node.children) {
    if (child.type === "text" && child.value.includes("\n")) {
      child.value.split("\n").forEach((line, index) => {
        if (index > 0) next.push({ type: "break" });
        if (line) next.push({ type: "text", value: line });
      });
      continue;
    }
    if ("children" in child) breakLines(child as Parent);
    next.push(child);
  }
  node.children = next;
}

/** Plain text inside code blocks: react-markdown places it under `<code>`. */
function textOf(node: ReactNode): string {
  if (node === null || node === undefined || typeof node === "boolean") return "";
  if (typeof node === "string" || typeof node === "number") return String(node);
  if (Array.isArray(node)) return node.map(textOf).join("");
  if (isValidElement(node)) return textOf((node.props as { children?: ReactNode }).children ?? "");
  return "";
}

/** Fenced code blocks keep PodGents's `.code`: language header bar and diff line highlighting. */
function PreBlock({ children }: { children?: ReactNode }) {
  const child = Children.toArray(children).find((item) => isValidElement(item)) as
    | ReactElement<{ className?: string; children?: ReactNode }>
    | undefined;
  const className = typeof child?.props?.className === "string" ? child.props.className : "";
  const language = /language-([\w+-]+)/.exec(className)?.[1] ?? "";
  const text = textOf(child?.props?.children).replace(/\n$/, "");
  return <CodeBlock language={language} lines={text.split("\n")} />;
}

export interface MarkdownProps {
  source: string;
  /** `doc` for attachment previews: looser line height and heading scale. */
  variant?: "message" | "doc";
  /** Attachments carried by the message: used to resolve `attachment:` references in the body. */
  attachments?: MarkdownAttachmentContext;
  /** Topic participant names; when absent, mentions use a generic token fallback (document previews). */
  mentionNames?: string[];
}

/**
 * Attachment metadata for body references.
 *
 * A context instead of a closure keeps every renderer component below stable across
 * re-renders: an inline `components` map would give `react-markdown` a new component
 * type each time and remount images on every conversation refresh.
 */
const AttachmentContext = createContext<MarkdownAttachmentContext | undefined>(undefined);

function MarkdownLink({ children, href }: { children?: ReactNode; href?: string }) {
  const attachments = useContext(AttachmentContext);
  if (href?.startsWith("mention:")) return <span className="mention">{children}</span>;
  const fileId = attachmentIdOf(href);
  if (fileId) {
    return <InlineAttachment fileId={fileId} variant="file" fallbackLabel={textOf(children)} context={attachments} />;
  }
  return (
    <a href={href} target="_blank" rel="noreferrer noopener">
      {children}
    </a>
  );
}

function MarkdownImage({ src, alt }: { src?: string; alt?: string }) {
  const attachments = useContext(AttachmentContext);
  const fileId = attachmentIdOf(src);
  if (fileId) {
    return <InlineAttachment fileId={fileId} variant="image" fallbackLabel={alt ?? ""} context={attachments} />;
  }
  return <img className="md-img" src={src} alt={alt ?? ""} loading="lazy" decoding="async" />;
}

function MarkdownTable({ children }: { children?: ReactNode }) {
  return (
    <div className="md-table">
      <table>{children}</table>
    </div>
  );
}

/** Stable component types: the body is re-rendered on every event sync, not rebuilt. */
const BODY_COMPONENTS: Components = {
  pre: PreBlock,
  a: MarkdownLink,
  img: MarkdownImage,
  table: MarkdownTable,
};

export const Markdown = memo(function Markdown({
  source,
  variant = "message",
  attachments,
  mentionNames,
}: MarkdownProps) {
  const plugins = useMemo(
    () =>
      variant === "doc"
        ? [remarkGfm, remarkMentions(mentionNames)]
        : [remarkGfm, remarkLineBreaks, remarkMentions(mentionNames)],
    [variant, mentionNames],
  );
  return (
    <div className={cn("md min-w-0 [overflow-wrap:anywhere]", variant === "doc" && "md-doc")}>
      <AttachmentContext.Provider value={attachments}>
        <ReactMarkdown
          remarkPlugins={plugins}
          // `mention:` and `attachment:` are internal schemes (rendered only in components); other URLs go through the default filter.
          urlTransform={(url) =>
            url.startsWith("mention:") || url.startsWith("attachment:") ? url : defaultUrlTransform(url)
          }
          components={BODY_COMPONENTS}
        >
          {source}
        </ReactMarkdown>
      </AttachmentContext.Provider>
    </div>
  );
});
