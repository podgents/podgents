import * as React from "react"
import * as DialogPrimitive from "@radix-ui/react-dialog"
import { X } from "lucide-react"

import { cn } from "@/lib/cn"
import { translate, useI18nOptional } from "@/lib/i18n"
import { DEFAULT_LOCALE } from "@/lib/messages"

/**
 * shadcn Dialog (Radix): Radix handles focus trap, Esc, overlay click, scroll lock and focus return.
 * Styling follows the `.modal` prototype: 14px radius, 1px border, `--sh-lg`, overlay `rgba(11,32,27,.24)`;
 * enter animation pop .3s var(--spring) / fade .2s (mounted by base.css via data-slot).
 */
const Dialog = DialogPrimitive.Root
const DialogTrigger = DialogPrimitive.Trigger
const DialogPortal = DialogPrimitive.Portal
const DialogClose = DialogPrimitive.Close

const DialogOverlay = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Overlay>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Overlay>
>(({ className, ...props }, ref) => (
  <DialogPrimitive.Overlay
    ref={ref}
    data-slot="dialog-overlay"
    className={cn("fixed inset-0 z-50 bg-[rgba(11,32,27,0.24)]", className)}
    {...props}
  />
))
DialogOverlay.displayName = DialogPrimitive.Overlay.displayName

const DialogContent = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Content>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Content> & { showClose?: boolean }
>(({ className, children, showClose = true, ...props }, ref) => {
  const i18n = useI18nOptional();
  const closeLabel = i18n?.t("common.close") ?? translate(DEFAULT_LOCALE, "common.close");
  return (
    <DialogPortal>
      {/* Centering is handled by the overlay's grid; minmax(0,1fr) constrains every dialog to the viewport width even when callers pass a fixed max-w. */}
      <DialogOverlay className="grid grid-cols-[minmax(0,1fr)] place-items-center justify-items-center overflow-y-auto p-3 desk:p-4">
        <DialogPrimitive.Content
          ref={ref}
          data-slot="dialog-content"
          className={cn(
            "relative grid w-full min-w-0 max-w-full gap-4",
            "rounded-[14px] border border-line bg-surface p-4 text-ink shadow-lg outline-none desk:p-5",
            className,
          )}
          {...props}
        >
          {children}
          {showClose ? (
            <DialogPrimitive.Close
              className={cn(
                "absolute right-4 top-4 grid size-8 place-items-center rounded-[9px] text-ink-3 transition-colors duration-150",
                "hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring",
              )}
            >
              <X className="ic" aria-hidden="true" />
              <span className="sr-only">{closeLabel}</span>
            </DialogPrimitive.Close>
          ) : null}
        </DialogPrimitive.Content>
      </DialogOverlay>
    </DialogPortal>
  );
})
DialogContent.displayName = DialogPrimitive.Content.displayName

const DialogHeader = ({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) => (
  <div className={cn("flex flex-col gap-1.5 text-left", className)} {...props} />
)
DialogHeader.displayName = "DialogHeader"

const DialogFooter = ({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) => (
  <div className={cn("flex flex-col-reverse gap-2 desk:flex-row desk:justify-end", className)} {...props} />
)
DialogFooter.displayName = "DialogFooter"

const DialogTitle = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Title>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Title>
>(({ className, ...props }, ref) => (
  <DialogPrimitive.Title
    ref={ref}
    className={cn("m-0 text-title-lg font-bold leading-snug tracking-[-0.005em] text-ink", className)}
    {...props}
  />
))
DialogTitle.displayName = DialogPrimitive.Title.displayName

const DialogDescription = React.forwardRef<
  React.ElementRef<typeof DialogPrimitive.Description>,
  React.ComponentPropsWithoutRef<typeof DialogPrimitive.Description>
>(({ className, ...props }, ref) => (
  <DialogPrimitive.Description ref={ref} className={cn("m-0 text-mini text-ink-3", className)} {...props} />
))
DialogDescription.displayName = DialogPrimitive.Description.displayName

export {
  Dialog,
  DialogPortal,
  DialogOverlay,
  DialogTrigger,
  DialogClose,
  DialogContent,
  DialogHeader,
  DialogFooter,
  DialogTitle,
  DialogDescription,
}
