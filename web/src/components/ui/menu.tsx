import { useCallback, useRef, useState, type ReactNode } from "react"

import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { cn } from "@/lib/cn"

/**
 * Menu composition used across the project: `Menu` + `MenuItem/MenuLabel/MenuSeparator`
 * follow the shadcn DropdownMenu pattern (trigger button + portal panel).
 * Floating placement, arrow keys, typeahead, Esc and focus return are left to Radix;
 * only the layout and call style are kept here.
 */
export interface MenuProps {
  trigger: (props: { open: boolean; id: string }) => ReactNode
  children: (props: { close: () => void }) => ReactNode
  align?: "start" | "center" | "end"
  /** Extra panel styles (original `className` semantics, keeping callers unchanged). */
  className?: string
  panelClassName?: string
  /** Open state (the sidebar pins itself open so it does not collapse when the pointer moves to the portal menu). */
  onOpenChange?: (open: boolean) => void
}

export function Menu({ trigger, children, align = "start", className, panelClassName, onOpenChange }: MenuProps) {
  const [open, setOpen] = useState(false)
  // Single exit for open state: both Radix closes and the caller's `close()` go through it,
  // otherwise pinned-open consumers like the sidebar never hear about the close and stay expanded.
  const openRef = useRef(false)
  // After a pointer selection Radix returns focus to the trigger, which matches :focus-visible,
  // so the sidebar would think the keyboard is still inside and stay expanded.
  const pointerSelect = useRef(false)
  const notifyOpenChange = useCallback(
    (next: boolean) => {
      if (openRef.current === next) return
      openRef.current = next
      if (next) pointerSelect.current = false
      setOpen(next)
      onOpenChange?.(next)
    },
    [onOpenChange],
  )

  return (
    <DropdownMenu open={open} modal={false} onOpenChange={notifyOpenChange}>
      <DropdownMenuTrigger asChild>{trigger({ open, id: "" })}</DropdownMenuTrigger>
      <DropdownMenuContent
        align={align}
        className={cn("min-w-[220px]", className, panelClassName)}
        onPointerDown={() => {
          pointerSelect.current = true
        }}
        onCloseAutoFocus={(event) => {
          if (!pointerSelect.current) return
          pointerSelect.current = false
          event.preventDefault()
        }}
      >
        {children({ close: () => notifyOpenChange(false) })}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

export interface MenuItemProps {
  icon?: ReactNode
  children: ReactNode
  onSelect?: () => void
  disabled?: boolean
  /** Selected state (e.g. current workspace or status). */
  active?: boolean
  trailing?: ReactNode
  title?: string
  className?: string
}

export function MenuItem({ icon, children, onSelect, disabled, active, trailing, title, className }: MenuItemProps) {
  return (
    <DropdownMenuItem
      disabled={disabled}
      title={title}
      onSelect={() => onSelect?.()}
      className={cn("gap-2.5", active && "bg-surface-3 font-semibold text-ink", className)}
    >
      {icon ? <span className="flex-none text-ink-3">{icon}</span> : null}
      <span className="min-w-0 flex-1 truncate">{children}</span>
      {trailing ? <span className="flex-none text-tiny text-ink-4">{trailing}</span> : null}
    </DropdownMenuItem>
  )
}

export function MenuLabel({ children }: { children: ReactNode }) {
  return <DropdownMenuLabel>{children}</DropdownMenuLabel>
}

export function MenuSeparator() {
  return <DropdownMenuSeparator />
}

