import { forwardRef, type ComponentPropsWithoutRef, type ElementRef } from "react"
import * as SP from "@radix-ui/react-dialog"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "@/lib/cn"
import { OverlayClose, styled } from "./_factory"

export const { Root: Sheet, Trigger: SheetTrigger, Close: SheetClose, Portal: SheetPortal } = SP
export const SheetOverlay = /*#__PURE__*/ styled(SP.Overlay, "fixed inset-0 z-50 bg-[rgba(11,32,27,0.4)]", { "data-slot": "sheet-overlay" })
export const SheetHeader = /*#__PURE__*/ styled("div", "flex flex-col gap-1.5 text-left", undefined, "SheetHeader")
export const SheetFooter = /*#__PURE__*/ styled("div", "flex flex-col-reverse gap-2 desk:flex-row desk:justify-end", undefined, "SheetFooter")
export const SheetTitle = /*#__PURE__*/ styled(SP.Title, "m-0 text-title font-semibold text-ink")
export const SheetDescription = /*#__PURE__*/ styled(SP.Description, "text-mini text-ink-3")

const sheetVariants = /*#__PURE__*/ cva("fixed z-50 flex max-w-full flex-col bg-surface-2 text-ink shadow-lg outline-none", {
  variants: {
    side: {
      top: "inset-x-0 top-0 border-b border-line pt-[var(--safe-top)]",
      bottom: "inset-x-0 bottom-0 max-h-[85dvh] rounded-t-[22px] pb-[var(--safe-bottom)]",
      left: "inset-y-0 left-0 h-full w-[min(86vw,272px)] border-r border-line",
      right: "inset-y-0 right-0 h-full w-full border-l border-line desk:w-[min(88vw,360px)]",
    },
  },
  defaultVariants: { side: "right" },
})

export const SheetContent = /*#__PURE__*/ forwardRef<ElementRef<typeof SP.Content>, ComponentPropsWithoutRef<typeof SP.Content> & VariantProps<typeof sheetVariants> & { showClose?: boolean; overlayClassName?: string }>(
  ({ side = "right", className, overlayClassName, children, showClose = true, ...props }, ref) => (
    <SheetPortal>
      <SheetOverlay className={overlayClassName} />
      <SP.Content ref={ref} data-slot="sheet-content" data-side={side} className={cn(sheetVariants({ side }), className)} {...props}>
        {children}
        {showClose ? (
          <OverlayClose
            Close={SP.Close}
            className={cn("absolute right-3", side === "bottom" ? "top-3.5" : "top-[calc(0.875rem+var(--safe-top))]")}
          />
        ) : null}
      </SP.Content>
    </SheetPortal>
  ),
)
