import { forwardRef, type ComponentPropsWithoutRef, type ElementRef } from "react"
import * as S from "@radix-ui/react-select"
import { Check, ChevronDown } from "lucide-react"
import { cn } from "@/lib/cn"
import { MENU_PANEL_CLS, MENU_ROW_CLS, styled } from "./_factory"

export const { Root: Select, Group: SelectGroup, Value: SelectValue } = S
export const SelectLabel = /*#__PURE__*/ styled(S.Label, "px-3.5 pb-1 pt-2 text-micro uppercase tracking-[0.06em] text-ink-4")
export const SelectSeparator = /*#__PURE__*/ styled(S.Separator, "my-1 h-px bg-line-soft")

export const SelectTrigger = /*#__PURE__*/ forwardRef<ElementRef<typeof S.Trigger>, ComponentPropsWithoutRef<typeof S.Trigger>>(({ className, children, ...props }, ref) => (
  <S.Trigger ref={ref} data-slot="select-trigger" className={cn("flex h-9 w-full min-w-0 items-center justify-between gap-2 rounded-[10px] border border-line-2 bg-surface px-3 text-base text-ink outline-none transition-[border-color,box-shadow] duration-150 data-[placeholder]:text-ink-4 focus-visible:border-brand-400 focus-visible:shadow-ring disabled:cursor-not-allowed disabled:opacity-60 [&>span]:truncate", className)} {...props}>
    {children}<S.Icon asChild><ChevronDown className="ic text-ink-3" aria-hidden="true" /></S.Icon>
  </S.Trigger>
))
export const SelectContent = /*#__PURE__*/ forwardRef<ElementRef<typeof S.Content>, ComponentPropsWithoutRef<typeof S.Content>>(({ className, children, position = "popper", collisionPadding = 8, ...props }, ref) => (
  <S.Portal>
    <S.Content ref={ref} data-slot="select-content" position={position} sideOffset={6} collisionPadding={collisionPadding} className={cn("relative max-h-[--radix-select-content-available-height] min-w-[8rem] overflow-hidden", MENU_PANEL_CLS, position === "popper" && "w-[var(--radix-select-trigger-width)]", className)} {...props}>
      <S.Viewport className={cn("max-h-[min(280px,var(--radix-select-content-available-height))] overflow-y-auto", position === "popper" && "w-full min-w-[var(--radix-select-trigger-width)]")}>{children}</S.Viewport>
    </S.Content>
  </S.Portal>
))
export const SelectItem = /*#__PURE__*/ forwardRef<ElementRef<typeof S.Item>, ComponentPropsWithoutRef<typeof S.Item>>(({ className, children, ...props }, ref) => (
  <S.Item ref={ref} data-slot="select-item" className={cn(MENU_ROW_CLS, "w-full gap-2 px-3.5 pr-9 desk:py-1 [&>span:first-child]:min-w-0 [&>span:first-child]:truncate data-[state=checked]:bg-surface-3 data-[state=checked]:font-semibold data-[state=checked]:text-ink", className)} {...props}>
    <S.ItemText>{children}</S.ItemText>
    <span className="absolute right-3 flex size-4 items-center justify-center"><S.ItemIndicator><Check className="ic text-terra" aria-hidden="true" /></S.ItemIndicator></span>
  </S.Item>
))
