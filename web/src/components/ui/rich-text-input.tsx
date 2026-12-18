import { Maximize2 } from "lucide-react"
import { useEffect, useRef, useState, type ReactNode } from "react"
import { ComposerToolbar } from "@/components/topics/ComposerToolbar"
import { MarkdownEditor, type MarkdownEditorHandle } from "@/components/ui/markdown-editor"
import { Button } from "@/components/ui/button"
import { Modal } from "@/components/ui/modal"
import { cn } from "@/lib/cn"
import { useI18n } from "@/lib/i18n"
import { applyRichTextAction, type RichTextAction } from "@/lib/richText"

export interface RichTextInputProps {
  value: string; onChange: (value: string) => void; id?: string; rows?: number; placeholder?: string; maxLength?: number
  disabled?: boolean; autoFocus?: boolean; plain?: boolean; frame?: "default" | "none"; expandTitle?: string
  className?: string; textareaClassName?: string; invalid?: boolean; ariaLabel?: string; spellCheck?: boolean
}
export interface RichTextExpandDialogProps { open: boolean; value: string; title: string; plain?: boolean; onCancel: () => void; onConfirm: (value: string) => void }

function EditorField({ value, onChange, rows = 5, plain = false, frame = "default", placeholder, maxLength, disabled, autoFocus, id, invalid, ariaLabel, spellCheck = true, className, textareaClassName, actions, cornerAction }: RichTextInputProps & { actions?: ReactNode; cornerAction?: ReactNode }) {
  const editorRef = useRef<MarkdownEditorHandle | null>(null)
  const common = { id, value, placeholder, maxLength, disabled, autoFocus, spellCheck }
  const apply = (action: RichTextAction) => {
    const ed = editorRef.current; if (!ed) return
    const edit = applyRichTextAction(ed.getMarkdown(), ed.selection(), action)
    ed.setMarkdown(edit.value, edit.end); ed.focus()
  }
  return (
    <div className={cn("flex min-h-0 flex-col overflow-hidden", frame === "default" && "rounded-[10px] border border-line-2 bg-surface transition-[border-color,box-shadow] duration-150 focus-within:border-brand-400 focus-within:shadow-ring", frame === "default" && invalid && "border-err", className)}>
      <div className="relative flex min-h-0 flex-1 flex-col">
        {plain
          ? <textarea {...common} rows={rows} aria-label={ariaLabel} aria-invalid={invalid ? true : undefined} onChange={(e) => onChange(e.target.value)} className={cn("max-h-[46dvh] min-h-[72px] w-full min-w-0 resize-none border-0 bg-transparent px-3 py-2.5 pb-8 font-mono text-[16px] leading-normal text-ink outline-none placeholder:text-ink-4 disabled:cursor-not-allowed disabled:opacity-60 desk:text-mini", textareaClassName)} />
          : <MarkdownEditor {...common} ref={editorRef} onChange={onChange} ariaLabel={ariaLabel} style={{ minHeight: Math.max(96, rows * 21) }} className={cn("px-3 py-2.5 text-[16px] leading-relaxed text-ink placeholder:text-ink-4 desk:text-base", textareaClassName)} />}
        {cornerAction && plain ? <div className="absolute bottom-0.5 right-0.5">{cornerAction}</div> : null}
      </div>
      {actions || !plain ? (
        <div className={cn("flex items-center gap-1 px-1.5 py-1", frame !== "none" && "border-t border-line-soft")}>
          {plain ? null : <ComposerToolbar onAction={apply} className={cn("min-w-0 flex-1", disabled && "pointer-events-none opacity-50")} />}
          <div className="ml-auto flex shrink-0 items-center gap-0.5">{actions}</div>
        </div>
      ) : null}
    </div>
  )
}

export function RichTextExpandDialog({ open, value, title, plain, onCancel, onConfirm }: RichTextExpandDialogProps) {
  const { t } = useI18n()
  const [draft, setDraft] = useState(value)
  useEffect(() => { if (open) setDraft(value) }, [open, value])
  return <Modal open={open} onClose={onCancel} title={title} size="wide" className="max-w-[1040px]" footer={<><Button onClick={onCancel}>{t("common.cancel")}</Button><Button variant="primary" onClick={() => onConfirm(draft)}>{t("common.done")}</Button></>}><EditorField value={draft} onChange={setDraft} rows={10} plain={plain} autoFocus ariaLabel={title} className="min-h-0 flex-1" textareaClassName={plain ? "h-[min(56dvh,640px)] max-h-none" : undefined} /></Modal>
}

export function RichTextInput({ expandTitle, plain = false, ...props }: RichTextInputProps) {
  const { t } = useI18n()
  const [expanded, setExpanded] = useState(false)
  const title = expandTitle ?? t("richText.expand")
  const expand = <Button type="button" variant="ghost" size="icon" className="size-8 text-ink-3 hover:text-ink desk:size-7" aria-label={title} title={title} disabled={props.disabled} onClick={() => setExpanded(true)}><Maximize2 className="ic" aria-hidden="true" /></Button>
  return <><EditorField {...props} plain={plain} cornerAction={plain ? expand : undefined} actions={plain ? undefined : expand} /><RichTextExpandDialog open={expanded} value={props.value} title={title} plain={plain} onCancel={() => setExpanded(false)} onConfirm={(next) => { props.onChange(next); setExpanded(false) }} /></>
}
