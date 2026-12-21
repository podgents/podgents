import { forwardRef, type ComponentPropsWithoutRef, type ElementRef } from "react"
import * as DM from "@radix-ui/react-dropdown-menu"
import { Check, ChevronRight, Circle } from "lucide-react"
import { cn } from "@/lib/cn"
import { MENU_PANEL_CLS, MENU_ROW_CLS, styled, styledPortal } from "./_factory"

export const { Root: DropdownMenu, Trigger: DropdownMenuTrigger, Group: DropdownMenuGroup, Portal: DropdownMenuPortal, Sub: DropdownMenuSub, RadioGroup: DropdownMenuRadioGroup } = DM
export const DropdownMenuSubContent = /*#__PURE__*/ styled(DM.SubContent, `${MENU_PANEL_CLS} max-h-[var(--radix-dropdown-menu-content-available-height)] min-w-[180px] overflow-y-auto`, { "data-slot": "dropdown-menu-sub-content", collisionPadding: 8 })
export const DropdownMenuContent = /*#__PURE__*/ styledPortal(DM.Portal, DM.Content, `${MENU_PANEL_CLS} max-h-[var(--radix-dropdown-menu-content-available-height)] min-w-[220px] overflow-y-auto`, { "data-slot": "dropdown-menu-content", sideOffset: 6, collisionPadding: 8 })
export const DropdownMenuSeparator = /*#__PURE__*/ styled(DM.Separator, "my-1 h-px bg-line-soft")
export const DropdownMenuShortcut = /*#__PURE__*/ styled("span", "ml-auto text-tiny tracking-widest text-ink-4", undefined, "DropdownMenuShortcut")

export const DropdownMenuSubTrigger = /*#__PURE__*/ forwardRef<ElementRef<typeof DM.SubTrigger>, ComponentPropsWithoutRef<typeof DM.SubTrigger> & { inset?: boolean }>(
  ({ className, inset, children, ...props }, ref) => <DM.SubTrigger ref={ref} data-slot="dropdown-menu-sub-trigger" className={cn("flex min-h-10 cursor-pointer select-none items-center gap-2 px-3.5 py-1.5 text-body text-ink-2 outline-none desk:min-h-8 desk:py-1 data-[highlighted]:bg-surface-3 data-[highlighted]:text-ink data-[state=open]:bg-surface-3 data-[state=open]:text-ink", inset && "pl-9", className)} {...props}>{children}<ChevronRight className="ic ml-auto text-ink-4" aria-hidden="true" /></DM.SubTrigger>,
)
export const DropdownMenuItem = /*#__PURE__*/ forwardRef<ElementRef<typeof DM.Item>, ComponentPropsWithoutRef<typeof DM.Item> & { inset?: boolean }>(
  ({ className, inset, ...props }, ref) => <DM.Item ref={ref} data-slot="dropdown-menu-item" className={cn(MENU_ROW_CLS, "gap-2.5 px-3.5 desk:py-1", inset && "pl-8", className)} {...props} />,
)
export const DropdownMenuLabel = /*#__PURE__*/ forwardRef<ElementRef<typeof DM.Label>, ComponentPropsWithoutRef<typeof DM.Label> & { inset?: boolean }>(
  ({ className, inset, ...props }, ref) => <DM.Label ref={ref} className={cn("px-3.5 pb-1 pt-2 text-micro uppercase tracking-[0.06em] text-ink-4", inset && "pl-8", className)} {...props} />,
)
export const DropdownMenuCheckboxItem = /*#__PURE__*/ forwardRef<ElementRef<typeof DM.CheckboxItem>, ComponentPropsWithoutRef<typeof DM.CheckboxItem>>(
  ({ className, children, checked, ...props }, ref) => <DM.CheckboxItem ref={ref} className={cn(MENU_ROW_CLS, "pl-9 pr-3.5", className)} checked={checked} {...props}><span className="absolute left-3 flex size-4 items-center justify-center"><DM.ItemIndicator><Check className="ic text-terra" aria-hidden="true" /></DM.ItemIndicator></span>{children}</DM.CheckboxItem>,
)
export const DropdownMenuRadioItem = /*#__PURE__*/ forwardRef<ElementRef<typeof DM.RadioItem>, ComponentPropsWithoutRef<typeof DM.RadioItem>>(
  ({ className, children, ...props }, ref) => <DM.RadioItem ref={ref} className={cn(MENU_ROW_CLS, "pl-9 pr-3.5", className)} {...props}><span className="absolute left-3 flex size-4 items-center justify-center"><DM.ItemIndicator><Circle className="size-[6px] fill-terra text-terra" aria-hidden="true" /></DM.ItemIndicator></span>{children}</DM.RadioItem>,
)
