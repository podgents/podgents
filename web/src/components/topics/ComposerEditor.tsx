import { forwardRef, useEffect, useImperativeHandle, useMemo, useRef, useState, type CSSProperties, type KeyboardEvent } from "react";

import type { DraftAttachment } from "@/hooks/useAttachmentDraft";
import { cn } from "@/lib/cn";
import { MarkdownEditor, type MarkdownEditorHandle, type MarkdownTextChange } from "@/components/ui/markdown-editor";
import { attachmentChips, attachmentRef, attachmentRefs } from "./composerAttachments";

export interface ComposerEditorHandle {
  focus: () => void;
  /** Insert plain text at the caret (mentions and format marks go through here). */
  insertText: (text: string) => void;
  /** Full body as Markdown; empty string when there is no content. */
  getMarkdown: () => string;
  /** Rewrite the document from Markdown (toolbar writes back after edits); caret lands at `caret`. */
  setMarkdown: (markdown: string, caret?: number) => void;
  clear: () => void;
  /** Text from the start of the document to the caret, used for `@` search. */
  textBeforeCaret: () => string;
  /** Current selection offsets in Markdown; the format toolbar edits based on it. */
  selection: () => { start: number; end: number };
}

export interface ComposerEditorProps {
  /** Document content changed, as Markdown. */
  onChange: (markdown: string) => void;
  /** Optional change notification with exact CodeMirror change ranges (runs before `onChange`). */
  onDocChange?: (markdown: string, changes: readonly MarkdownTextChange[]) => void;
  /** Query while typing `@`; null means no longer in a mention input. */
  onMention: (query: string | null) => void;
  /** Query while typing `/`; null means no longer in a slash command input. */
  onSlash?: (query: string | null) => void;
  /** Mod-Enter submits; Enter inserts a new line. */
  onSubmit: () => void;
  /** Files pasted in. */
  onPasteFiles: (files: File[]) => void;
  /** Composer attachments: images render inline, other files as clickable file chips. */
  attachments: readonly DraftAttachment[];
  onRemoveAttachment: (id: string) => void;
  onOpenAttachment: (id: string) => void;
  placeholder?: string;
  /** Body at mount (local draft); afterwards the editor maintains it. */
  defaultValue?: string;
  /** Marks this editor as the control a dialog should focus when it opens. */
  autoFocus?: boolean;
  ariaLabel?: string;
  className?: string;
  /** Scroller height cap, e.g. the composer's expanded height. */
  maxHeight?: string;
  onBlur?: () => void;
  /** Arrow keys and Enter go to the mention panel first when it is open; intercept in the capture phase. */
  onKeyDownCapture?: (event: KeyboardEvent<HTMLDivElement>) => void;
}

/** Attachment identity across uploads: the local draft id stays while the server id is assigned. */
function identity(item: DraftAttachment): string {
  return item.draftId ?? item.id;
}

/**
 * Composer body: Markdown that renders while typing, with attachments as atomic chips.
 *
 * The document keeps Markdown references (`attachment:<id>`), so the body sent to the
 * server and the local draft use the same text as before; a reference is drawn as an
 * image thumbnail or a file chip, and removing a chip removes the reference with it.
 */
export const ComposerEditor = forwardRef<ComposerEditorHandle, ComposerEditorProps>(function ComposerEditor(
  {
    onChange,
    onDocChange,
    onMention,
    onSlash,
    onSubmit,
    onPasteFiles,
    attachments,
    onRemoveAttachment,
    onOpenAttachment,
    placeholder,
    defaultValue,
    autoFocus,
    ariaLabel,
    className,
    maxHeight,
    onBlur,
    onKeyDownCapture,
  },
  ref,
) {
  const editorRef = useRef<MarkdownEditorHandle | null>(null);
  const [value, setValue] = useState(defaultValue ?? "");
  const previous = useRef<readonly DraftAttachment[]>([]);

  // Chip handlers read through a ref: the extension is rebuilt on attachment changes, not on every keystroke.
  const handlers = useRef({ remove: onRemoveAttachment, open: onOpenAttachment });
  handlers.current = { remove: onRemoveAttachment, open: onOpenAttachment };

  const extensions = useMemo(
    () =>
      attachmentChips(attachments, {
        remove: (id) => handlers.current.remove(id),
        open: (id) => handlers.current.open(id),
      }),
    [attachments],
  );

  // Keep the document in step with the attachment list: new files get a reference at the caret,
  // finished uploads swap the local id for the server id in place, removals drop the reference.
  useEffect(() => {
    const view = editorRef.current?.view();
    if (!view) return;
    const before = new Map(previous.current.map((item) => [identity(item), item]));
    const after = new Map(attachments.map((item) => [identity(item), item]));
    const refs = attachmentRefs(view.state.doc.toString());

    const changes: Array<{ from: number; to: number; insert: string }> = [];
    for (const [key, old] of before) {
      if (after.has(key)) continue;
      for (const ref of refs) if (ref.id === old.id.toLowerCase()) changes.push({ from: ref.from, to: ref.to, insert: "" });
    }
    for (const [key, item] of after) {
      const old = before.get(key);
      if (!old || old.id === item.id) continue;
      for (const ref of refs) {
        if (ref.id === old.id.toLowerCase()) changes.push({ from: ref.from, to: ref.to, insert: attachmentRef(item) });
      }
    }
    if (changes.length > 0) {
      changes.sort((a, b) => a.from - b.from);
      view.dispatch({ changes });
    }

    const placed = new Set(attachmentRefs(view.state.doc.toString()).map((ref) => ref.id));
    const fresh = attachments.filter((item) => !placed.has(item.id.toLowerCase()) && !before.has(identity(item)));
    if (fresh.length > 0) {
      const text = fresh.map(attachmentRef).join("");
      // Chips follow the caret; with no focus they go to the end, like the old document did.
      const at = view.hasFocus ? view.state.selection.main.head : view.state.doc.length;
      view.dispatch({ changes: { from: at, insert: text }, selection: { anchor: at + text.length } });
    }
    previous.current = attachments;
  }, [attachments]);

  const change = (next: string) => {
    setValue(next);
    onChange(next);
  };

  useImperativeHandle(
    ref,
    () => ({
      focus: () => editorRef.current?.focus(),
      insertText: (text: string) => editorRef.current?.insertText(text),
      getMarkdown: () => editorRef.current?.getMarkdown() ?? value,
      setMarkdown: (markdown: string, caret?: number) => {
        setValue(markdown);
        editorRef.current?.setMarkdown(markdown, caret);
      },
      clear: () => {
        setValue("");
        editorRef.current?.clear();
      },
      textBeforeCaret: () => editorRef.current?.textBeforeCaret() ?? "",
      selection: () => {
        const range = editorRef.current?.selection();
        return { start: range?.start ?? 0, end: range?.end ?? 0 };
      },
    }),
    [value],
  );

  return (
    <div
      data-autofocus={autoFocus ? "" : undefined}
      data-slot="composer-editor"
      className={cn("composer-editor w-full min-w-0", className)}
      onKeyDownCapture={onKeyDownCapture}
    >
      <MarkdownEditor
        ref={editorRef}
        value={value}
        onChange={change}
        onDocChange={onDocChange}
        onMention={onMention}
        onSlash={onSlash}
        onSubmit={onSubmit}
        onPasteFiles={onPasteFiles}
        onBlur={onBlur}
        autoFocus={autoFocus}
        extensions={extensions}
        ariaLabel={ariaLabel}
        placeholder={placeholder}
        spellCheck
        style={maxHeight ? ({ "--md-max-h": maxHeight } as CSSProperties) : undefined}
      />
    </div>
  );
});
