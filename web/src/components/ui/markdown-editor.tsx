import { Compartment, EditorState, type Extension } from "@codemirror/state"
import { EditorView, keymap, placeholder as placeholderExt } from "@codemirror/view"
import { defaultKeymap, history, historyKeymap } from "@codemirror/commands"
import { markdown } from "@codemirror/lang-markdown"
import { GFM } from "@lezer/markdown"
import { forwardRef, useEffect, useImperativeHandle, useRef, type CSSProperties } from "react"
import { cn } from "@/lib/cn"
import { clipboardFiles } from "@/lib/clipboard"
import { markdownLivePreview } from "@/lib/markdownLivePreview"
import { extractSlashQuery } from "@/lib/slashMenu"

export interface MarkdownTextChange {
  fromA: number
  toA: number
  fromB: number
  toB: number
}
export interface MarkdownEditorHandle {
  focus: () => void; view: () => EditorView | null; getMarkdown: () => string; setMarkdown: (next: string, caret?: number) => void
  insertText: (text: string) => void; clear: () => void; selection: () => { start: number; end: number }; textBeforeCaret: () => string
}
export interface MarkdownEditorProps {
  value: string; onChange: (next: string) => void; onDocChange?: (next: string, changes: readonly MarkdownTextChange[]) => void; ariaLabel?: string; placeholder?: string; autoFocus?: boolean
  disabled?: boolean; onSubmit?: () => void; onMention?: (query: string | null) => void; onSlash?: (query: string | null) => void
  onPasteFiles?: (files: File[]) => void; onBlur?: () => void; extensions?: Extension; style?: CSSProperties
  className?: string; spellCheck?: boolean; id?: string; maxLength?: number
}

const THEME = EditorView.theme({
  "&": { backgroundColor: "transparent", color: "inherit", fontSize: "inherit" }, "&.cm-focused": { outline: "none" },
  ".cm-scroller": { fontFamily: "inherit", lineHeight: "inherit", overflowY: "auto", maxHeight: "var(--md-max-h, 46dvh)" },
  ".cm-content": { padding: "0", caretColor: "var(--ink)", fontFamily: "inherit" }, ".cm-line": { padding: "0" },
})
const MENTION_TAIL = /(?:^|[^A-Za-z0-9_])@([\p{L}\p{N}_.-]*)$/u
const lengthLimit = (max: number): Extension => EditorState.transactionFilter.of((tr) => {
  if (!tr.docChanged || tr.newDoc.length <= max) return tr
  let count = 0; let only = { from: 0, to: 0, insert: "" }
  tr.changes.iterChanges((fromA, toA, _fb, _tb, ins) => { count += 1; only = { from: fromA, to: toA, insert: ins.toString() } })
  const room = count === 1 ? max - (tr.startState.doc.length - (only.to - only.from)) : 0
  return room > 0 ? { changes: { from: only.from, to: only.to, insert: only.insert.slice(0, room) }, scrollIntoView: true } : []
})

export const MarkdownEditor = /*#__PURE__*/ forwardRef<MarkdownEditorHandle, MarkdownEditorProps>(function MarkdownEditor(props, ref) {
  const { value, onChange, onDocChange, ariaLabel, placeholder, autoFocus = false, disabled = false, onSubmit, onMention, onSlash, onPasteFiles, onBlur, extensions, style, className, spellCheck = true, id, maxLength } = props
  const hostRef = useRef<HTMLDivElement | null>(null); const viewRef = useRef<EditorView | null>(null)
  const editableRef = useRef(new Compartment()); const extrasRef = useRef(new Compartment())
  const latest = useRef({ value, onChange, onDocChange, onMention, onSlash, onPasteFiles, onBlur, onSubmit })
  latest.current = { value, onChange, onDocChange, onMention, onSlash, onPasteFiles, onBlur, onSubmit }

  useEffect(() => {
    const host = hostRef.current; if (!host) return
    const view = new EditorView({
      parent: host,
      state: EditorState.create({
        doc: latest.current.value,
        extensions: [
          history(), keymap.of([{ key: "Mod-Enter", run: (v) => (latest.current.onSubmit && !v.composing ? (latest.current.onSubmit(), true) : false) }, ...defaultKeymap, ...historyKeymap]),
          markdown({ extensions: [GFM] }), markdownLivePreview(), maxLength ? lengthLimit(maxLength) : [], EditorView.lineWrapping, THEME,
          editableRef.current.of([EditorView.editable.of(!disabled), EditorState.readOnly.of(disabled)]), placeholderExt(placeholder ?? ""),
          EditorView.contentAttributes.of({ "aria-label": ariaLabel ?? "", "aria-multiline": "true", spellcheck: String(spellCheck), ...(id ? { id } : {}) }),
          EditorView.updateListener.of((u) => {
            const cb = latest.current
            if (u.docChanged) {
              const docText = u.state.doc.toString()
              if (cb.onDocChange) {
                const ranges: MarkdownTextChange[] = []
                u.changes.iterChanges((fromA, toA, fromB, toB) => {
                  ranges.push({ fromA, toA, fromB, toB })
                })
                cb.onDocChange(docText, ranges)
              }
              cb.onChange(docText)
            }
            if ((!cb.onMention && !cb.onSlash) || (!u.docChanged && !u.selectionSet)) return
            const before = u.state.doc.sliceString(0, u.state.selection.main.head)
            const m = cb.onMention ? MENTION_TAIL.exec(before) : null
            cb.onMention?.(m ? (m[1] ?? "") : null); cb.onSlash?.(m ? null : extractSlashQuery(before))
          }),
          EditorView.domEventHandlers({
            paste(e) { const files = clipboardFiles(e.clipboardData); if (!files.length || !latest.current.onPasteFiles) return false; e.preventDefault(); latest.current.onPasteFiles(files); return true },
            blur() { latest.current.onBlur?.() },
          }),
          extrasRef.current.of(extensions ?? []),
        ],
      }),
    })
    viewRef.current = view; if (autoFocus) view.focus()
    return () => { view.destroy(); viewRef.current = null }
  }, [])

  useEffect(() => { viewRef.current?.dispatch({ effects: extrasRef.current.reconfigure(extensions ?? []) }) }, [extensions])
  useEffect(() => { viewRef.current?.dispatch({ effects: editableRef.current.reconfigure([EditorView.editable.of(!disabled), EditorState.readOnly.of(disabled)]) }) }, [disabled])
  useEffect(() => {
    const view = viewRef.current; const cur = view?.state.doc.toString()
    if (!view || cur === undefined || cur === value) return
    let pre = 0; while (pre < cur.length && pre < value.length && cur[pre] === value[pre]) pre += 1
    let suf = 0; while (suf < cur.length - pre && suf < value.length - pre && cur[cur.length - 1 - suf] === value[value.length - 1 - suf]) suf += 1
    view.dispatch({ changes: { from: pre, to: cur.length - suf, insert: value.slice(pre, value.length - suf) }, selection: { anchor: Math.min(value.length, view.state.selection.main.head + value.length - cur.length) } })
  }, [value])

  useImperativeHandle(ref, () => ({
    focus: () => viewRef.current?.focus(), view: () => viewRef.current, getMarkdown: () => viewRef.current?.state.doc.toString() ?? latest.current.value,
    setMarkdown: (next, caret) => {
      const v = viewRef.current; if (!v) return
      const cur = v.state.doc.toString()
      const anchor = caret ?? Math.min(next.length, v.state.selection.main.head)
      if (cur === next) {
        if (v.state.selection.main.head !== anchor || v.state.selection.main.anchor !== anchor) v.dispatch({ selection: { anchor } })
        return
      }
      let pre = 0; while (pre < cur.length && pre < next.length && cur[pre] === next[pre]) pre += 1
      let suf = 0; while (suf < cur.length - pre && suf < next.length - pre && cur[cur.length - 1 - suf] === next[next.length - 1 - suf]) suf += 1
      v.dispatch({ changes: { from: pre, to: cur.length - suf, insert: next.slice(pre, next.length - suf) }, selection: { anchor } })
    },
    insertText: (text) => { const v = viewRef.current; if (v) { v.dispatch(v.state.replaceSelection(text)); v.focus() } },
    clear: () => { const v = viewRef.current; if (v?.state.doc.length) v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: "" } }) },
    selection: () => { const r = viewRef.current?.state.selection.main; return { start: r?.from ?? 0, end: r?.to ?? 0 } },
    textBeforeCaret: () => { const s = viewRef.current?.state; return s ? s.doc.sliceString(0, s.selection.main.head) : "" },
  }), [])

  return <div ref={hostRef} data-slot="markdown-editor" className={cn("live-md", className)} style={style} />
})
