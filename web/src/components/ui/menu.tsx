import { useCallback, useRef, useState, type ReactNode } from "react"
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from "@/components/ui/dropdown-menu"
import { cn } from "@/lib/cn"

export interface MenuProps { trigger: (props: { open: boolean; id: string }) => ReactNode; children: (props: { close: () => void }) => ReactNode; align?: "start" | "center" | "end"; className?: string; panelClassName?: string; onOpenChange?: (open: boolean) => void }
export function Menu({ trigger, children, align = "start", className, panelClassName, onOpenChange }: MenuProps) {
  const [open, setOpen] = useState(false); const openRef = useRef(false); const pointerSelect = useRef(false)
  const notify = useCallback((next: boolean) => {
    if (openRef.current === next) return
    openRef.current = next; if (next) pointerSelect.current = false
    setOpen(next); onOpenChange?.(next)
  }, [onOpenChange])
  return (
    <DropdownMenu open={open} modal={false} onOpenChange={notify}>
      <DropdownMenuTrigger asChild>{trigger({ open, id: "" })}</DropdownMenuTrigger>
      <DropdownMenuContent align={align} className={cn("min-w-[220px]", className, panelClassName)} onPointerDown={() => { pointerSelect.current = true }} onCloseAutoFocus={(e) => { if (!pointerSelect.current) return; pointerSelect.current = false; e.preventDefault() }}>
        {children({ close: () => notify(false) })}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
export interface MenuItemProps { icon?: ReactNode; children: ReactNode; onSelect?: () => void; disabled?: boolean; active?: boolean; trailing?: ReactNode; title?: string; className?: string }
export const MenuItem = ({ icon, children, onSelect, disabled, active, trailing, title, className }: MenuItemProps) => (
  <DropdownMenuItem disabled={disabled} title={title} onSelect={() => onSelect?.()} className={cn("gap-2.5", active && "bg-surface-3 font-semibold text-ink", className)}>
    {icon ? <span className="flex-none text-ink-3">{icon}</span> : null}
    <span className="min-w-0 flex-1 truncate">{children}</span>
    {trailing ? <span className="flex-none text-tiny text-ink-4">{trailing}</span> : null}
  </DropdownMenuItem>
)
export const MenuLabel = ({ children }: { children: ReactNode }) => <DropdownMenuLabel>{children}</DropdownMenuLabel>
export const MenuSeparator = () => <DropdownMenuSeparator />
