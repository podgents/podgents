import { X } from "lucide-react"
import { useRef, type ReactNode } from "react"
import { Button } from "@/components/ui/button"
import { Dialog, DialogClose, DialogContent, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog"
import { useI18n } from "@/lib/i18n"
import { cn } from "@/lib/cn"
import { useRestoreFocus } from "./_factory"

export interface ModalProps {
  open: boolean; onClose: () => void; title: string; parent?: string; headerAction?: ReactNode; description?: string
  children: ReactNode; footer?: ReactNode; lead?: ReactNode; size?: "default" | "wide" | "command"; className?: string; hideHeader?: boolean
}
const AUTOFOCUS_SEL = '[data-autofocus], input:not([type="hidden"]):not([type="file"]):not([disabled]), textarea:not([disabled]), select:not([disabled])'

export function Modal({ open, onClose, title, parent, description, headerAction, children, footer, size = "default", className, hideHeader = false }: ModalProps) {
  const { t } = useI18n(); const contentRef = useRef<HTMLDivElement | null>(null); const onCloseAutoFocus = useRestoreFocus(open)
  return (
    <Dialog open={open} onOpenChange={(next) => { if (!next) onClose() }}>
      <DialogContent ref={contentRef} showClose={false} onCloseAutoFocus={onCloseAutoFocus} aria-describedby={undefined} onOpenAutoFocus={(e) => { const n = contentRef.current?.querySelector<HTMLElement>(AUTOFOCUS_SEL); if (n) { e.preventDefault(); n.focus() } }} className={cn("flex max-h-[calc(100dvh-24px)] w-full max-w-[560px] flex-col gap-0 overflow-hidden rounded-[14px] border-line p-0 shadow-lg desk:max-h-[calc(100dvh-48px)]", size === "wide" && "max-w-[720px]", size === "command" && "max-w-[620px]", className)}>
        {hideHeader ? <DialogTitle className="sr-only">{title}</DialogTitle> : (
          <DialogHeader className="flex flex-none flex-row items-center gap-2 px-4 pb-1 pt-3.5 desk:px-5 desk:pt-4">
            <DialogTitle className="flex min-w-0 flex-1 items-baseline gap-1.5 overflow-hidden text-small font-normal text-ink-2">
              {parent ? <><span className="truncate text-ink-4">{parent}</span><span aria-hidden="true" className="text-ink-4">/</span></> : null}
              <span className="truncate">{title}</span>
              {description ? <><span aria-hidden="true" className="flex-none text-ink-4">·</span><span className="min-w-0 truncate text-ink-4">{description}</span></> : null}
            </DialogTitle>
            {headerAction ? <div className="flex flex-none items-center gap-1">{headerAction}</div> : null}
            <DialogClose asChild><Button size="icon" variant="ghost" aria-label={t("common.close")}><X className="ic" aria-hidden="true" /></Button></DialogClose>
          </DialogHeader>
        )}
        <div className={cn("flex min-h-0 flex-1 flex-col gap-3.5 overflow-y-auto", !hideHeader && "px-4 pb-4 pt-2 desk:px-5 desk:pb-[18px]")}>{children}</div>
        {footer ? <DialogFooter className="flex flex-none flex-row flex-wrap items-center justify-end gap-2 border-t border-line-soft bg-surface-2 px-4 py-3 pb-[calc(0.75rem+var(--safe-bottom))] desk:px-5 desk:py-3.5">{footer}</DialogFooter> : null}
      </DialogContent>
    </Dialog>
  )
}
