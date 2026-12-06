import * as React from "react"
import * as SelectPrimitive from "@radix-ui/react-select"
import { Check, ChevronDown } from "lucide-react"

import { cn } from "@/lib/cn"

/**
 * shadcn Select (Radix). Behavior (arrow-key navigation, typeahead, Esc, focus return, portal)
 * comes entirely from Radix; styling follows the prototype overlay menu: 10px rounded trigger,
 * 12px rounded panel, check mark on the right of the selected item. Panel enters with
 * pop .25s var(--spring) (see base.css).
 *
 * Option rows span the full panel width (the panel has no padding; first/last rows are clipped
 * by the panel radius), and the selected/highlighted background fills the whole row, so adjacent
 * rows never form an irregular color block from their own insets.
 */
const Select = SelectPrimitive.Root
const SelectGroup = SelectPrimitive.Group
const SelectValue = SelectPrimitive.Value

const SelectTrigger = React.forwardRef<
  React.ElementRef<typeof SelectPrimitive.Trigger>,
  React.ComponentPropsWithoutRef<typeof SelectPrimitive.Trigger>
>(({ className, children, ...props }, ref) => (
  <SelectPrimitive.Trigger
    ref={ref}
    data-slot="select-trigger"
    className={cn(
      "flex h-9 w-full min-w-0 items-center justify-between gap-2 rounded-[10px] border border-line-2 bg-surface px-3",
      "text-base text-ink outline-none transition-[border-color,box-shadow] duration-150",
      "data-[placeholder]:text-ink-4",
      "focus-visible:border-brand-400 focus-visible:shadow-ring",
      "disabled:cursor-not-allowed disabled:opacity-60",
      "[&>span]:truncate",
      className,
    )}
    {...props}
  >
    {children}
    <SelectPrimitive.Icon asChild>
      <ChevronDown className="ic text-ink-3" aria-hidden="true" />
    </SelectPrimitive.Icon>
  </SelectPrimitive.Trigger>
))
SelectTrigger.displayName = SelectPrimitive.Trigger.displayName

const SelectContent = React.forwardRef<
  React.ElementRef<typeof SelectPrimitive.Content>,
  React.ComponentPropsWithoutRef<typeof SelectPrimitive.Content>
>(({ className, children, position = "popper", collisionPadding = 8, ...props }, ref) => (
  <SelectPrimitive.Portal>
    <SelectPrimitive.Content
      ref={ref}
      data-slot="select-content"
      position={position}
      sideOffset={6}
      collisionPadding={collisionPadding}
      className={cn(
        "relative z-50 max-h-[--radix-select-content-available-height] min-w-[8rem] max-w-[calc(100vw-16px)] overflow-hidden",
        "rounded-[var(--r)] border border-line bg-surface p-0 text-ink shadow-lg",
        position === "popper" && "w-[var(--radix-select-trigger-width)]",
        className,
      )}
      {...props}
    >
      <SelectPrimitive.Viewport
        className={cn(
          "max-h-[min(280px,var(--radix-select-content-available-height))] overflow-y-auto",
          position === "popper" && "w-full min-w-[var(--radix-select-trigger-width)]",
        )}
      >
        {children}
      </SelectPrimitive.Viewport>
    </SelectPrimitive.Content>
  </SelectPrimitive.Portal>
))
SelectContent.displayName = SelectPrimitive.Content.displayName

const SelectLabel = React.forwardRef<
  React.ElementRef<typeof SelectPrimitive.Label>,
  React.ComponentPropsWithoutRef<typeof SelectPrimitive.Label>
>(({ className, ...props }, ref) => (
  <SelectPrimitive.Label
    ref={ref}
    className={cn("px-3.5 pb-1 pt-2 text-micro uppercase tracking-[0.06em] text-ink-4", className)}
    {...props}
  />
))
SelectLabel.displayName = SelectPrimitive.Label.displayName

const SelectItem = React.forwardRef<
  React.ElementRef<typeof SelectPrimitive.Item>,
  React.ComponentPropsWithoutRef<typeof SelectPrimitive.Item>
>(({ className, children, ...props }, ref) => (
  <SelectPrimitive.Item
    ref={ref}
    data-slot="select-item"
    className={cn(
      "relative flex min-h-10 w-full cursor-pointer select-none items-center gap-2 px-3.5 py-1.5 pr-9 text-body text-ink-2 outline-none desk:min-h-8 desk:py-1 [&>span:first-child]:min-w-0 [&>span:first-child]:truncate",
      "transition-colors duration-150",
      "data-[highlighted]:bg-surface-3 data-[highlighted]:text-ink",
      "data-[state=checked]:bg-surface-3 data-[state=checked]:font-semibold data-[state=checked]:text-ink",
      "data-[disabled]:pointer-events-none data-[disabled]:opacity-50",
      className,
    )}
    {...props}
  >
    <SelectPrimitive.ItemText>{children}</SelectPrimitive.ItemText>
    <span className="absolute right-3 flex size-4 items-center justify-center">
      <SelectPrimitive.ItemIndicator>
        <Check className="ic text-terra" aria-hidden="true" />
      </SelectPrimitive.ItemIndicator>
    </span>
  </SelectPrimitive.Item>
))
SelectItem.displayName = SelectPrimitive.Item.displayName

const SelectSeparator = React.forwardRef<
  React.ElementRef<typeof SelectPrimitive.Separator>,
  React.ComponentPropsWithoutRef<typeof SelectPrimitive.Separator>
>(({ className, ...props }, ref) => (
  <SelectPrimitive.Separator ref={ref} className={cn("my-1 h-px bg-line-soft", className)} {...props} />
))
SelectSeparator.displayName = SelectPrimitive.Separator.displayName

export { Select, SelectGroup, SelectValue, SelectTrigger, SelectContent, SelectLabel, SelectItem, SelectSeparator }
