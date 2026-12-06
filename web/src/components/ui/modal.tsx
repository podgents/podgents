import { X } from "lucide-react"
import { useRef, type ReactNode } from "react"

import { Button } from "@/components/ui/button"
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { useI18n } from "@/lib/i18n"
import { cn } from "@/lib/cn"

/**
 * In-project modal wrapper: one breadcrumb-style caption line + content + footer actions.
 * Not a second modal implementation — open/close, focus trap, Esc, scroll lock and focus
 * return all come from shadcn Dialog (Radix); this only fixes the layout and common slots.
 *
 * The header only locates, it does not explain: a single small `parent / title` line with
 * this modal's own entry on the right (e.g. "let the agent fill it in"); no subtitle and
 * no icon, the body carries the explanation.
 */
export interface ModalProps {
  open: boolean
  onClose: () => void
  title: string
  /** Breadcrumb parent level, e.g. "Apps"; the title renders as "Apps / New app". */
  parent?: string
  /** This modal's header entry, right of the title line; same position in every modal. */
  headerAction?: ReactNode
  /** Breadcrumb tail: a short identifier such as an object name or file metadata ("Remove node · node-1"); put long sentences in the body. */
  description?: string
  children: ReactNode
  footer?: ReactNode
  /** @deprecated The header no longer renders an icon. */
  lead?: ReactNode
  size?: "default" | "wide" | "command"
  className?: string
  /** Hide the header (the command palette has its own search row; the title is screen-reader only). */
  hideHeader?: boolean
}

export function Modal({
  open,
  onClose,
  title,
  parent,
  description,
  headerAction,
  children,
  footer,
  size = "default",
  className,
  hideHeader = false,
}: ModalProps) {
  const { t } = useI18n()

  // Record the focus element before opening: restore it on close (Radix only restores when there is a Trigger).
  const opener = useRef<HTMLElement | null>(null)
  const contentRef = useRef<HTMLDivElement | null>(null)
  const wasOpen = useRef(open)
  if (open && !wasOpen.current) {
    opener.current = document.activeElement instanceof HTMLElement ? document.activeElement : null
  }
  wasOpen.current = open

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) onClose()
      }}
    >
      <DialogContent
        ref={contentRef}
        showClose={false}
        onOpenAutoFocus={(event) => {
          // Focus the first text control on open: the header action must not steal focus, and a
          // visually hidden file input is an attachment picker, never the place to start typing.
          const node = contentRef.current?.querySelector<HTMLElement>(
            '[data-autofocus], input:not([type="hidden"]):not([type="file"]):not([disabled]), textarea:not([disabled]), select:not([disabled])',
          )
          if (!node) return
          event.preventDefault()
          node.focus()
        }}
        onCloseAutoFocus={(event) => {
          event.preventDefault()
          opener.current?.focus()
        }}
        aria-describedby={undefined}
        className={cn(
          "flex max-h-[calc(100dvh-24px)] w-full max-w-[560px] flex-col gap-0 overflow-hidden rounded-[14px] border-line p-0 shadow-lg desk:max-h-[calc(100dvh-48px)]",
          size === "wide" && "max-w-[720px]",
          size === "command" && "max-w-[620px]",
          className,
        )}
      >
        {hideHeader ? (
          <DialogTitle className="sr-only">{title}</DialogTitle>
        ) : (
          <DialogHeader className="flex flex-none flex-row items-center gap-2 px-4 pb-1 pt-3.5 desk:px-5 desk:pt-4">
            <DialogTitle className="flex min-w-0 flex-1 items-baseline gap-1.5 overflow-hidden text-small font-normal text-ink-2">
              {parent ? (
                <>
                  <span className="truncate text-ink-4">{parent}</span>
                  <span aria-hidden="true" className="text-ink-4">
                    /
                  </span>
                </>
              ) : null}
              <span className="truncate">{title}</span>
              {description ? (
                <>
                  <span aria-hidden="true" className="flex-none text-ink-4">
                    ·
                  </span>
                  <span className="min-w-0 truncate text-ink-4">{description}</span>
                </>
              ) : null}
            </DialogTitle>
            {headerAction ? <div className="flex flex-none items-center gap-1">{headerAction}</div> : null}
            <DialogClose asChild>
              <Button size="icon" variant="ghost" aria-label={t("common.close")}>
                <X className="ic" aria-hidden="true" />
              </Button>
            </DialogClose>
          </DialogHeader>
        )}

        <div className={cn("flex min-h-0 flex-1 flex-col gap-3.5 overflow-y-auto", hideHeader ? "" : "px-4 pb-4 pt-2 desk:px-5 desk:pb-[18px]")}>
          {children}
        </div>

        {footer ? (
          <DialogFooter className="flex flex-none flex-row flex-wrap items-center justify-end gap-2 border-t border-line-soft bg-surface-2 px-4 py-3 pb-[calc(0.75rem+var(--safe-bottom))] desk:px-5 desk:py-3.5">
            {footer}
          </DialogFooter>
        ) : null}
      </DialogContent>
    </Dialog>
  )
}
