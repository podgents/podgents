import { Compartment, EditorState, type Extension } from "@codemirror/state";
import { EditorView, keymap, placeholder as placeholderExtension } from "@codemirror/view";
import { defaultKeymap, history, historyKeymap } from "@codemirror/commands";
import { markdown } from "@codemirror/lang-markdown";
import { GFM } from "@lezer/markdown";
import { forwardRef, useEffect, useImperativeHandle, useRef, type CSSProperties } from "react";

import { cn } from "@/lib/cn";
import { clipboardFiles } from "@/lib/clipboard";
import { markdownLivePreview } from "@/lib/markdownLivePreview";
import { extractSlashQuery } from "@/lib/slashMenu";

export interface MarkdownEditorHandle {
  focus: () => void;
  view: () => EditorView | null;
  getMarkdown: () => string;
  /** Replace the document from outside (toolbar, draft restore); the caret lands at `caret` or stays put. */
  setMarkdown: (next: string, caret?: number) => void;
  insertText: (text: string) => void;
  clear: () => void;
  selection: () => { start: number; end: number };
  textBeforeCaret: () => string;
}

export interface MarkdownEditorProps {
  /** Markdown source; the editor renders it live but never rewrites it. */
  value: string;
  onChange: (next: string) => void;
  ariaLabel?: string;
  placeholder?: string;
  autoFocus?: boolean;
  disabled?: boolean;
  /** Mod-Enter submits (the composer); Enter inserts a new line. */
  onSubmit?: () => void;
  /** Called after every change with the text before the caret, for the `@` picker. */
  onMention?: (query: string | null) => void;
  /** Called after every change with the active `/` query before the caret, or null when inactive. */
  onSlash?: (query: string | null) => void;
  /** Files pasted into the editor. */
  onPasteFiles?: (files: File[]) => void;
  onBlur?: () => void;
  /** Extra extensions, e.g. attachment widgets in the composer. */
  extensions?: Extension;
  /** Heights come from CSS variables so the same editor serves dialogs and the composer. */
  style?: CSSProperties;
  className?: string;
  spellCheck?: boolean;
  /** Native DOM id, so labels and dialogs can point at the editable area. */
  id?: string;
  /** Character cap for the Markdown source; further input is trimmed instead of being dropped. */
  maxLength?: number;
}

const THEME = EditorView.theme({
  "&": { backgroundColor: "transparent", color: "inherit", fontSize: "inherit" },
  "&.cm-focused": { outline: "none" },
  ".cm-scroller": { fontFamily: "inherit", lineHeight: "inherit", overflowY: "auto", maxHeight: "var(--md-max-h, 46dvh)" },
  ".cm-content": { padding: "0", caretColor: "var(--ink)", fontFamily: "inherit" },
  ".cm-line": { padding: "0" },
});

/** Keeps the document within `maxLength`; a pasted block is trimmed instead of vanishing. */
function lengthLimit(maxLength: number): Extension {
  return EditorState.transactionFilter.of((transaction) => {
    if (!transaction.docChanged || transaction.newDoc.length <= maxLength) return transaction;
    let count = 0;
    let only = { from: 0, to: 0, insert: "" };
    transaction.changes.iterChanges((fromA, toA, _fromB, _toB, inserted) => {
      count += 1;
      only = { from: fromA, to: toA, insert: inserted.toString() };
    });
    if (count !== 1) return [];
    const room = maxLength - (transaction.startState.doc.length - (only.to - only.from));
    if (room <= 0) return [];
    return { changes: { from: only.from, to: only.to, insert: only.insert.slice(0, room) }, scrollIntoView: true };
  });
}

/** Same query the composer picks up after `@`: letters, digits, dots, underscores and dashes. */
const MENTION_TAIL = /@([\p{L}\p{N}_.-]*)$/u;

/**
 * Markdown editor: a CodeMirror surface that renders the Markdown source while typing.
 *
 * The document text is still Markdown, so callers keep sending what the server stores and
 * the formatting toolbar keeps editing markers. `markdownLivePreview` only changes the
 * drawing, and shows syntax marks again while the caret is on them.
 */
export const MarkdownEditor = forwardRef<MarkdownEditorHandle, MarkdownEditorProps>(function MarkdownEditor(
  {
    value,
    onChange,
    ariaLabel,
    placeholder,
    autoFocus = false,
    disabled = false,
    onSubmit,
    onMention,
    onSlash,
    onPasteFiles,
    onBlur,
    extensions,
    style,
    className,
    spellCheck = true,
    id,
    maxLength,
  },
  ref,
) {
  const hostRef = useRef<HTMLDivElement | null>(null);
  const viewRef = useRef<EditorView | null>(null);
  const onChangeRef = useRef(onChange);
  const onMentionRef = useRef(onMention);
  const onSlashRef = useRef(onSlash);
  const onPasteRef = useRef(onPasteFiles);
  const onBlurRef = useRef(onBlur);
  const onSubmitRef = useRef(onSubmit);
  const valueRef = useRef(value);
  const editableRef = useRef<Compartment | null>(null);
  const extras = useRef(new Compartment());

  onChangeRef.current = onChange;
  onMentionRef.current = onMention;
  onSlashRef.current = onSlash;
  onPasteRef.current = onPasteFiles;
  onBlurRef.current = onBlur;
  onSubmitRef.current = onSubmit;
  valueRef.current = value;

  // Create the view once: recreating it on every keystroke would drop the caret and the undo history.
  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;

    const editable = new Compartment();
    const view = new EditorView({
      parent: host,
      state: EditorState.create({
        doc: valueRef.current,
        extensions: [
          history(),
          keymap.of([
            // Mod-Enter sends when the composer asked for it; Enter always inserts a new line.
            { key: "Mod-Enter", run: (view) => (onSubmitRef.current && !view.composing ? (onSubmitRef.current(), true) : false) },
            ...defaultKeymap,
            ...historyKeymap,
          ]),
          markdown({ extensions: [GFM] }),
          markdownLivePreview(),
          maxLength ? lengthLimit(maxLength) : [],
          EditorView.lineWrapping,
          THEME,
          editable.of([EditorView.editable.of(!disabled), EditorState.readOnly.of(disabled)]),
          placeholderExtension(placeholder ?? ""),
          EditorView.contentAttributes.of({
            "aria-label": ariaLabel ?? "",
            "aria-multiline": "true",
            spellcheck: String(spellCheck),
            ...(id ? { id } : {}),
          }),
          EditorView.updateListener.of((update) => {
            if (update.docChanged) onChangeRef.current(update.state.doc.toString());
            if ((!onMentionRef.current && !onSlashRef.current) || (!update.docChanged && !update.selectionSet)) return;
            const head = update.state.selection.main.head;
            const before = update.state.doc.sliceString(0, head);
            const mentionMatch = onMentionRef.current ? MENTION_TAIL.exec(before) : null;
            if (onMentionRef.current) {
              onMentionRef.current(mentionMatch ? (mentionMatch[1] ?? "") : null);
            }
            if (onSlashRef.current) {
              onSlashRef.current(mentionMatch ? null : extractSlashQuery(before));
            }
          }),
          EditorView.domEventHandlers({
            paste(event) {
              const files = clipboardFiles(event.clipboardData);
              if (!files.length || !onPasteRef.current) return false;
              event.preventDefault();
              onPasteRef.current(files);
              return true;
            },
            blur() {
              onBlurRef.current?.();
            },
          }),
          extras.current.of(extensions ?? []),
        ],
      }),
    });
    viewRef.current = view;
    editableRef.current = editable;
    if (autoFocus) view.focus();
    return () => {
      view.destroy();
      viewRef.current = null;
    };
  }, []);

  // Caller extensions (attachment chips) are rebuilt from new props without touching the document.
  useEffect(() => {
    viewRef.current?.dispatch({ effects: extras.current.reconfigure(extensions ?? []) });
  }, [extensions]);

  // Read-only is toggled after mount (e.g. a send in progress), without rebuilding the view.
  useEffect(() => {
    const view = viewRef.current;
    const compartment = editableRef.current;
    if (!view || !compartment) return;
    view.dispatch({
      effects: compartment.reconfigure([EditorView.editable.of(!disabled), EditorState.readOnly.of(disabled)]),
    });
  }, [disabled]);

  // External value edits (toolbar, draft restore, expand dialog) are written only when they differ.
  useEffect(() => {
    const view = viewRef.current;
    if (!view) return;
    const current = view.state.doc.toString();
    if (current === value) return;
    let prefix = 0;
    while (prefix < current.length && prefix < value.length && current[prefix] === value[prefix]) prefix += 1;
    let suffix = 0;
    while (
      suffix < current.length - prefix &&
      suffix < value.length - prefix &&
      current[current.length - 1 - suffix] === value[value.length - 1 - suffix]
    ) {
      suffix += 1;
    }
    const head = view.state.selection.main.head;
    view.dispatch({
      changes: { from: prefix, to: current.length - suffix, insert: value.slice(prefix, value.length - suffix) },
      selection: { anchor: Math.min(value.length, head + value.length - current.length) },
    });
  }, [value]);

  useImperativeHandle(
    ref,
    () => ({
      focus: () => viewRef.current?.focus(),
      view: () => viewRef.current,
      getMarkdown: () => viewRef.current?.state.doc.toString() ?? valueRef.current,
      setMarkdown: (next: string, caret?: number) => {
        const view = viewRef.current;
        if (!view) return;
        const length = view.state.doc.length;
        view.dispatch({
          changes: { from: 0, to: length, insert: next },
          selection: { anchor: caret === undefined ? Math.min(next.length, view.state.selection.main.head) : caret },
        });
      },
      insertText: (text: string) => {
        const view = viewRef.current;
        if (!view) return;
        view.dispatch(view.state.replaceSelection(text));
        view.focus();
      },
      clear: () => {
        const view = viewRef.current;
        if (!view || view.state.doc.length === 0) return;
        view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: "" } });
      },
      selection: () => {
        const range = viewRef.current?.state.selection.main;
        return { start: range?.from ?? 0, end: range?.to ?? 0 };
      },
      textBeforeCaret: () => {
        const state = viewRef.current?.state;
        return state ? state.doc.sliceString(0, state.selection.main.head) : "";
      },
    }),
    [],
  );

  return <div ref={hostRef} data-slot="markdown-editor" className={cn("live-md", className)} style={style} />;
});
