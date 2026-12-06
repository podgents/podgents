import * as React from "react"
import * as TabsPrimitive from "@radix-ui/react-tabs"

import { cn } from "@/lib/cn"
import { lastInputModality } from "@/lib/inputModality"

/**
 * shadcn Tabs (Radix): arrow-key navigation, roving focus and aria-selected are handled by Radix.
 * Styling follows the `.tabs` prototype: 1px bottom divider, 22px gap, 2px terracotta underline on the active tab.
 */
const Tabs = React.forwardRef<
  React.ElementRef<typeof TabsPrimitive.Root>,
  React.ComponentPropsWithoutRef<typeof TabsPrimitive.Root>
>(({ className, ...props }, ref) => (
  <TabsPrimitive.Root ref={ref} data-slot="tabs" className={cn("min-w-0 max-w-full", className)} {...props} />
))
Tabs.displayName = TabsPrimitive.Root.displayName

const TabsList = React.forwardRef<
  React.ElementRef<typeof TabsPrimitive.List>,
  React.ComponentPropsWithoutRef<typeof TabsPrimitive.List>
>(({ className, ...props }, ref) => (
  <TabsPrimitive.List
    ref={ref}
    data-slot="tabs-list"
    className={cn("strip-scroll flex max-w-full gap-4 overflow-x-auto overscroll-x-contain border-b border-line px-0.5 desk:gap-[22px]", className)}
    {...props}
  />
))
TabsList.displayName = TabsPrimitive.List.displayName

/**
 * Focus ring origin: Radix focuses the selected trigger on mousedown, and it focuses the first
 * control when a dialog or sheet opens. Both are scripted focus, and the browser reports them as
 * `:focus-visible`, so a pointer-opened dialog would still draw a ring around the active tab.
 * Track the focus origin here: pointer interaction and scripted focus draw no ring, keyboard focus
 * (Tab/arrow keys) keeps it, and the ring is drawn as an inset shadow so the tab bar's horizontal
 * scroll container doesn't clip it into two vertical edges.
 */
const TabsTrigger = React.forwardRef<
  React.ElementRef<typeof TabsPrimitive.Trigger>,
  React.ComponentPropsWithoutRef<typeof TabsPrimitive.Trigger>
>(({ className, onMouseDown, onFocus, onBlur, onKeyDown, ...props }, ref) => {
  const pointerFocus = React.useRef(false)
  const [focusOrigin, setFocusOrigin] = React.useState<"pointer" | "keyboard" | null>(null)

  return (
    <TabsPrimitive.Trigger
      ref={ref}
      data-slot="tabs-trigger"
      data-focus-origin={focusOrigin ?? undefined}
      onMouseDown={(event) => {
        pointerFocus.current = true
        onMouseDown?.(event)
      }}
      onFocus={(event) => {
        // Only a keyboard-driven move counts as keyboard focus: pointer clicks and the focus a
        // dialog moves in on open keep the ring off.
        setFocusOrigin(pointerFocus.current || lastInputModality() !== "keyboard" ? "pointer" : "keyboard")
        pointerFocus.current = false
        onFocus?.(event)
      }}
      onBlur={(event) => {
        pointerFocus.current = false
        setFocusOrigin(null)
        onBlur?.(event)
      }}
      onKeyDown={(event) => {
        pointerFocus.current = false
        onKeyDown?.(event)
      }}
      className={cn(
        "relative flex flex-none items-center gap-1.5 whitespace-nowrap rounded-[6px] py-2.5 text-body-lg font-medium text-ink-3 outline-none",
        "transition-colors duration-150 hover:text-ink",
        "focus-visible:outline-none",
        "data-[focus-origin=pointer]:shadow-none",
        "data-[focus-origin=keyboard]:shadow-ring-inset",
        "data-[state=active]:font-semibold data-[state=active]:text-ink",
        "after:absolute after:inset-x-0 after:-bottom-px after:h-0.5 after:origin-center after:scale-x-0 after:rounded-[2px] after:bg-terra after:opacity-0 after:transition-[transform,opacity] after:duration-200 after:ease-ease after:content-['']",
        "data-[state=active]:after:scale-x-100 data-[state=active]:after:opacity-100",
        "disabled:pointer-events-none disabled:opacity-50",
        className,
      )}
      {...props}
    />
  );
})
TabsTrigger.displayName = TabsPrimitive.Trigger.displayName

const TabsContent = React.forwardRef<
  React.ElementRef<typeof TabsPrimitive.Content>,
  React.ComponentPropsWithoutRef<typeof TabsPrimitive.Content>
>(({ className, ...props }, ref) => (
  <TabsPrimitive.Content
    ref={ref}
    data-slot="tabs-content"
    className={cn("outline-none", className)}
    {...props}
  />
))
TabsContent.displayName = TabsPrimitive.Content.displayName

export { Tabs, TabsList, TabsTrigger, TabsContent }
