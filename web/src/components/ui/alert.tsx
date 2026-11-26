import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"

import { cn } from "@/lib/cn"

/**
 * shadcn Alert with error, warning, info and neutral color variants.
 * Used only as the container for inline page hints; callers supply the icon and retry action.
 */
const alertVariants = cva("relative flex w-full items-start gap-2.5 rounded-xl border px-3.5 py-2.5 text-mini", {
  variants: {
    variant: {
      default: "border-line-2 bg-surface-2 text-ink-2",
      destructive: "border-err-line bg-err-bg text-ink-2",
      warning: "border-warn-line bg-warn-bg text-ink-2",
      info: "border-info-line bg-info-bg text-ink-2",
    },
  },
  defaultVariants: { variant: "default" },
})

const Alert = React.forwardRef<HTMLDivElement, React.HTMLAttributes<HTMLDivElement> & VariantProps<typeof alertVariants>>(
  ({ className, variant, ...props }, ref) => (
    <div ref={ref} role="alert" data-slot="alert" className={cn(alertVariants({ variant }), className)} {...props} />
  ),
)
Alert.displayName = "Alert"

const AlertTitle = React.forwardRef<HTMLParagraphElement, React.HTMLAttributes<HTMLHeadingElement>>(
  ({ className, ...props }, ref) => (
    <div ref={ref} data-slot="alert-title" className={cn("font-medium text-ink", className)} {...props} />
  ),
)
AlertTitle.displayName = "AlertTitle"

const AlertDescription = React.forwardRef<HTMLParagraphElement, React.HTMLAttributes<HTMLParagraphElement>>(
  ({ className, ...props }, ref) => (
    <div ref={ref} data-slot="alert-description" className={cn("text-tiny text-ink-3", className)} {...props} />
  ),
)
AlertDescription.displayName = "AlertDescription"

export { Alert, AlertTitle, AlertDescription }
