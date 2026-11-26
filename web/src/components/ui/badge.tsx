import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"

import { cn } from "@/lib/cn"

/**
 * shadcn Badge with variants extended to the `.pill` / `.tag` semantic colors.
 * Used for time, status and counts so pages don't hand-roll colored tags.
 */
const badgeVariants = cva(
  "inline-flex w-fit shrink-0 items-center justify-center gap-1 whitespace-nowrap rounded-pill border border-transparent px-2 text-small font-medium",
  {
    variants: {
      variant: {
        default: "bg-surface-3 text-ink-2",
        neutral: "bg-surface-3 text-ink-2",
        outline: "border-line-2 bg-transparent text-ink-2",
        ok: "bg-ok-bg text-ok",
        warn: "bg-warn-bg text-warn",
        err: "bg-err-bg text-err",
        info: "bg-info-bg text-info",
        run: "border-terra-100 bg-terra-50 text-terra-soft",
        brand: "bg-sage-100 text-brand-soft",
        tag: "rounded-xs bg-surface-3 px-[7px] text-tiny text-ink-2",
        secondary: "bg-surface-3 text-ink-2",
        destructive: "bg-err-bg text-err",
      },
      size: {
        default: "h-[22px]",
        sm: "h-[19px] gap-1 px-1.5 text-[11px]",
        tag: "h-5",
      },
    },
    defaultVariants: { variant: "default", size: "default" },
  },
)

export interface BadgeProps extends React.HTMLAttributes<HTMLSpanElement>, VariantProps<typeof badgeVariants> {}

function Badge({ className, variant, size, ...props }: BadgeProps) {
  return <span data-slot="badge" className={cn(badgeVariants({ variant, size }), className)} {...props} />
}

export { Badge, badgeVariants }
