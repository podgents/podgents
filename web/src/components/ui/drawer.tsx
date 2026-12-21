import { X } from "lucide-react"
import type { ReactNode } from "react"
import { Button } from "@/components/ui/button"
import { Sheet, SheetClose, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet"
import { useI18n } from "@/lib/i18n"
import { cn } from "@/lib/cn"
import { useRestoreFocus } from "./_factory"

export interface DrawerProps { open: boolean; onClose: () => void; title: string; description?: string; children: ReactNode; actions?: ReactNode; className?: string }
export function Drawer({ open, onClose, title, description, children, actions, className }: DrawerProps) {
  const { t } = useI18n(); const onCloseAutoFocus = useRestoreFocus(open)
  return (
    <Sheet open={open} onOpenChange={(next) => { if (!next) onClose() }}>
      <SheetContent side="bottom" showClose={false} onCloseAutoFocus={onCloseAutoFocus} aria-describedby={undefined} className={cn("flex max-h-[85dvh] flex-col overflow-hidden rounded-t-[22px] border-t-0 bg-surface-2 p-0 shadow-lg", className)}>
        <div className="mx-auto mt-2.5 h-1 w-10 shrink-0 rounded-pill bg-line-2" aria-hidden="true" />
        <SheetHeader className="flex flex-none flex-row items-center gap-2 px-4 py-2">
          <SheetTitle className="flex-1">{title}</SheetTitle>
          {description ? <SheetDescription className="sr-only">{description}</SheetDescription> : null}
          {actions}
          <SheetClose asChild><Button size="icon" variant="ghost" aria-label={t("common.close")}><X className="ic" aria-hidden="true" /></Button></SheetClose>
        </SheetHeader>
        <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-2 pb-[calc(1.5rem+var(--safe-bottom))]">{children}</div>
      </SheetContent>
    </Sheet>
  )
}
