import { forwardRef, type ComponentPropsWithoutRef, type ElementRef } from "react"
import * as DP from "@radix-ui/react-dialog"
import { cn } from "@/lib/cn"
import { OverlayClose, styled } from "./_factory"

export const { Root: Dialog, Trigger: DialogTrigger, Portal: DialogPortal, Close: DialogClose } = DP
export const DialogOverlay = /*#__PURE__*/ styled(DP.Overlay, "fixed inset-0 z-50 bg-[rgba(11,32,27,0.24)]", { "data-slot": "dialog-overlay" })
export const DialogHeader = /*#__PURE__*/ styled("div", "flex flex-col gap-1.5 text-left", undefined, "DialogHeader")
export const DialogFooter = /*#__PURE__*/ styled("div", "flex flex-col-reverse gap-2 desk:flex-row desk:justify-end", undefined, "DialogFooter")
export const DialogTitle = /*#__PURE__*/ styled(DP.Title, "m-0 text-title-lg font-bold leading-snug tracking-[-0.005em] text-ink")
export const DialogDescription = /*#__PURE__*/ styled(DP.Description, "m-0 text-mini text-ink-3")

export const DialogContent = /*#__PURE__*/ forwardRef<ElementRef<typeof DP.Content>, ComponentPropsWithoutRef<typeof DP.Content> & { showClose?: boolean }>(
  ({ className, children, showClose = true, ...props }, ref) => (
    <DialogPortal>
      <DialogOverlay className="grid grid-cols-[minmax(0,1fr)] place-items-center justify-items-center overflow-y-auto p-3 desk:p-4">
        <DP.Content ref={ref} data-slot="dialog-content" className={cn("relative grid w-full min-w-0 max-w-full gap-4 rounded-[14px] border border-line bg-surface p-4 text-ink shadow-lg outline-none desk:p-5", className)} {...props}>
          {children}
          {showClose ? <OverlayClose Close={DP.Close} className="absolute right-4 top-4" /> : null}
        </DP.Content>
      </DialogOverlay>
    </DialogPortal>
  ),
)
