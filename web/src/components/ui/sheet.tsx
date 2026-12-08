import * as React from "react"
import * as SheetPrimitive from "@radix-ui/react-dialog"
import { cva, type VariantProps } from "class-variance-authority"
import { X } from "lucide-react"

import { cn } from "@/lib/cn"
import { translate, useI18nOptional } from "@/lib/i18n"
import { DEFAULT_LOCALE } from "@/lib/messages"

/**
 * shadcn Sheet (side/bottom variant of Radix Dialog). Used by narrow-screen
 * navigation and detail drawers. Focus trap, Esc, scroll lock and focus return
 * come from Radix. The bottom drawer follows the `.drawer` prototype: 22px top
 * radius, surface-2 background, rise .35s var(--ease). `data-side` lets
 * styles/base.css attach rise / slide-in-* animations per direction.
 */
const Sheet = SheetPrimitive.Root
const SheetTrigger = SheetPrimitive.Trigger
const SheetClose = SheetPrimitive.Close
const SheetPortal = SheetPrimitive.Portal

const SheetOverlay = React.forwardRef<
  React.ElementRef<typeof SheetPrimitive.Overlay>,
  React.ComponentPropsWithoutRef<typeof SheetPrimitive.Overlay>
>(({ className, ...props }, ref) => (
  <SheetPrimitive.Overlay
    ref={ref}
    data-slot="sheet-overlay"
    className={cn("fixed inset-0 z-50 bg-[rgba(11,32,27,0.4)]", className)}
    {...props}
  />
))
SheetOverlay.displayName = SheetPrimitive.Overlay.displayName

const sheetVariants = cva("fixed z-50 flex max-w-full flex-col bg-surface-2 text-ink shadow-lg outline-none", {
  variants: {
    side: {
      top: "inset-x-0 top-0 border-b border-line pt-[var(--safe-top)]",
      // Bottom drawer: capped at 85dvh so it fits above the keyboard; keeps a bottom safe area.
      bottom: "inset-x-0 bottom-0 max-h-[85dvh] rounded-t-[22px] pb-[var(--safe-bottom)]",
      left: "inset-y-0 left-0 h-full w-[min(86vw,272px)] border-r border-line",
      right: "inset-y-0 right-0 h-full w-full border-l border-line desk:w-[min(88vw,360px)]",
    },
  },
  defaultVariants: { side: "right" },
})

interface SheetContentProps
  extends React.ComponentPropsWithoutRef<typeof SheetPrimitive.Content>,
    VariantProps<typeof sheetVariants> {
  showClose?: boolean
  overlayClassName?: string
}

const SheetContent = React.forwardRef<React.ElementRef<typeof SheetPrimitive.Content>, SheetContentProps>(
  ({ side = "right", className, overlayClassName, children, showClose = true, ...props }, ref) => {
    const i18n = useI18nOptional();
    const closeLabel = i18n?.t("common.close") ?? translate(DEFAULT_LOCALE, "common.close");
    return (
      <SheetPortal>
        <SheetOverlay className={overlayClassName} />
        <SheetPrimitive.Content
          ref={ref}
          data-slot="sheet-content"
          // Animation varies by side (rise / slide-in-*), see styles/base.css.
          data-side={side}
          className={cn(sheetVariants({ side }), className)}
          {...props}
        >
          {children}
          {showClose ? (
            <SheetPrimitive.Close
              className={cn(
                "absolute right-3 top-[calc(0.875rem+var(--safe-top))] grid size-8 place-items-center rounded-[9px] text-ink-3 transition-colors duration-150",
                "hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring",
              )}
            >
              <X className="ic" aria-hidden="true" />
              <span className="sr-only">{closeLabel}</span>
            </SheetPrimitive.Close>
          ) : null}
        </SheetPrimitive.Content>
      </SheetPortal>
    );
  },
)
SheetContent.displayName = SheetPrimitive.Content.displayName

const SheetHeader = ({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) => (
  <div className={cn("flex flex-col gap-1.5 text-left", className)} {...props} />
)
SheetHeader.displayName = "SheetHeader"

const SheetFooter = ({ className, ...props }: React.HTMLAttributes<HTMLDivElement>) => (
  <div className={cn("flex flex-col-reverse gap-2 desk:flex-row desk:justify-end", className)} {...props} />
)
SheetFooter.displayName = "SheetFooter"

const SheetTitle = React.forwardRef<
  React.ElementRef<typeof SheetPrimitive.Title>,
  React.ComponentPropsWithoutRef<typeof SheetPrimitive.Title>
>(({ className, ...props }, ref) => (
  <SheetPrimitive.Title ref={ref} className={cn("m-0 text-title font-semibold text-ink", className)} {...props} />
))
SheetTitle.displayName = SheetPrimitive.Title.displayName

const SheetDescription = React.forwardRef<
  React.ElementRef<typeof SheetPrimitive.Description>,
  React.ComponentPropsWithoutRef<typeof SheetPrimitive.Description>
>(({ className, ...props }, ref) => (
  <SheetPrimitive.Description ref={ref} className={cn("text-mini text-ink-3", className)} {...props} />
))
SheetDescription.displayName = SheetPrimitive.Description.displayName

export {
  Sheet,
  SheetPortal,
  SheetOverlay,
  SheetTrigger,
  SheetClose,
  SheetContent,
  SheetHeader,
  SheetFooter,
  SheetTitle,
  SheetDescription,
}
