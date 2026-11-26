import { cva, type VariantProps } from "class-variance-authority"
import type { ReactNode } from "react"

import { cn } from "@/lib/cn"

/**
 * shadcn Empty, modeled on the `.empty` prototype: illustration, title, one short
 * description and one action. Structure only — `EmptyState` puts the Gent
 * illustration into `EmptyMedia`.
 *
 * Type scale is deliberately flat: title 14px, description 12px. Lists, cards and
 * page areas share it so an empty state never reads louder than the content it replaces.
 */
function Empty({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="empty"
      className={cn(
        "flex min-w-0 flex-1 flex-col items-center justify-center gap-2 px-5 py-6 text-balance text-center",
        className,
      )}
      {...props}
    />
  )
}

function EmptyHeader({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div data-slot="empty-header" className={cn("flex max-w-[280px] flex-col items-center gap-1", className)} {...props} />
  )
}

const emptyMediaVariants = cva("flex shrink-0 items-center justify-center", {
  variants: {
    variant: {
      default: "bg-transparent",
      icon: "grid size-9 place-items-center rounded-[10px] bg-surface-3 text-ink-2",
    },
  },
  defaultVariants: { variant: "default" },
})

function EmptyMedia({ className, variant = "default", ...props }: React.ComponentProps<"div"> & VariantProps<typeof emptyMediaVariants>) {
  return <div data-slot="empty-icon" data-variant={variant} className={cn(emptyMediaVariants({ variant }), className)} {...props} />
}

function EmptyTitle({ className, ...props }: React.ComponentProps<"div">) {
  return <div data-slot="empty-title" className={cn("m-0 text-base font-semibold text-ink", className)} {...props} />
}

function EmptyDescription({ className, ...props }: React.ComponentProps<"p">) {
  return <div data-slot="empty-description" className={cn("m-0 max-w-[260px] text-small text-ink-3", className)} {...props} />
}

function EmptyContent({ className, ...props }: React.ComponentProps<"div">) {
  return (
    <div
      data-slot="empty-content"
      className={cn("mt-1 flex w-full min-w-0 flex-col items-center gap-2 text-body", className)}
      {...props}
    />
  )
}

export interface EmptyHintProps {
  title: ReactNode
  action?: ReactNode
  className?: string
}

/**
 * Text-only empty note for small surfaces: list rails, popovers, embedded panels and
 * pickers. The illustrated `EmptyState` is reserved for areas that can carry it.
 */
function EmptyHint({ title, action, className }: EmptyHintProps) {
  return (
    <div data-slot="empty-hint" className={cn("flex flex-col items-center justify-center gap-2 px-4 py-6 text-center", className)}>
      <p className="m-0 max-w-[280px] text-small text-ink-3">{title}</p>
      {action ? <div className="flex items-center gap-2">{action}</div> : null}
    </div>
  )
}

export { Empty, EmptyHeader, EmptyTitle, EmptyDescription, EmptyContent, EmptyMedia, EmptyHint }
