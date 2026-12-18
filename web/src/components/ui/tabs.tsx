import { forwardRef, useRef, useState, type ComponentPropsWithoutRef, type ElementRef } from "react"
import * as TP from "@radix-ui/react-tabs"
import { cn } from "@/lib/cn"
import { lastInputModality } from "@/lib/inputModality"
import { styled } from "./_factory"

export const Tabs = /*#__PURE__*/ styled(TP.Root, "min-w-0 max-w-full", { "data-slot": "tabs" })
export const TabsList = /*#__PURE__*/ styled(TP.List, "strip-scroll flex max-w-full gap-4 overflow-x-auto overscroll-x-contain border-b border-line px-0.5 desk:gap-[22px]", { "data-slot": "tabs-list" })
export const TabsContent = /*#__PURE__*/ styled(TP.Content, "outline-none", { "data-slot": "tabs-content" })
export const TabsTrigger = /*#__PURE__*/ forwardRef<ElementRef<typeof TP.Trigger>, ComponentPropsWithoutRef<typeof TP.Trigger>>(
  ({ className, onMouseDown, onFocus, onBlur, onKeyDown, ...props }, ref) => {
    const pointerFocus = useRef(false); const [origin, setOrigin] = useState<"pointer" | "keyboard" | null>(null)
    return (
      <TP.Trigger
        ref={ref} data-slot="tabs-trigger" data-focus-origin={origin ?? undefined}
        onMouseDown={(e) => { pointerFocus.current = true; onMouseDown?.(e) }}
        onFocus={(e) => { setOrigin(pointerFocus.current || lastInputModality() !== "keyboard" ? "pointer" : "keyboard"); pointerFocus.current = false; onFocus?.(e) }}
        onBlur={(e) => { pointerFocus.current = false; setOrigin(null); onBlur?.(e) }}
        onKeyDown={(e) => { pointerFocus.current = false; onKeyDown?.(e) }}
        className={cn(
          "relative flex flex-none items-center gap-1.5 whitespace-nowrap rounded-[6px] py-2.5 text-body-lg font-medium text-ink-3 outline-none transition-colors duration-150 hover:text-ink focus-visible:outline-none disabled:pointer-events-none disabled:opacity-50",
          "data-[focus-origin=pointer]:shadow-none data-[focus-origin=keyboard]:shadow-ring-inset data-[state=active]:font-semibold data-[state=active]:text-ink",
          "after:absolute after:inset-x-0 after:-bottom-px after:h-0.5 after:origin-center after:scale-x-0 after:rounded-[2px] after:bg-terra after:opacity-0 after:transition-[transform,opacity] after:duration-200 after:ease-ease after:content-[''] data-[state=active]:after:scale-x-100 data-[state=active]:after:opacity-100",
          className,
        )}
        {...props}
      />
    )
  },
)
