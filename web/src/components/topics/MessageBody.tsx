import { CodeBlock } from "./CodeBlock";
import { Markdown } from "./Markdown";
import type { MarkdownAttachmentContext } from "./InlineAttachment";

/**
 * Message body.
 *
 * Markdown is delegated to `Markdown` (react-markdown + remark-gfm); only two
 * special body forms are handled here: code-only bodies reuse the same code
 * block, and empty bodies render nothing.
 */
export function MessageBody({
  body,
  bodyFormat,
  attachments,
  mentionNames,
}: {
  body: string;
  bodyFormat?: "markdown" | "code" | "attachment_only";
  /** Resolves `attachment:` references in the body into file names and types. */
  attachments?: MarkdownAttachmentContext;
  /** Topic participant names, so mentions that contain spaces stay one highlighted span. */
  mentionNames?: string[];
}) {
  if (!body.trim()) return null;
  if (bodyFormat === "code") return <CodeBlock lines={body.split("\n")} language="" />;
  return <Markdown source={body} attachments={attachments} mentionNames={mentionNames} />;
}
