import { cva, type VariantProps } from "class-variance-authority"
import type { ComponentProps, ReactNode } from "react"
import { cn } from "@/lib/cn"
import { styled } from "./_factory"

export const Empty = /*#__PURE__*/ styled("div", "flex min-w-0 flex-1 flex-col items-center justify-center gap-2 px-5 py-6 text-balance text-center", { "data-slot": "empty" }, "Empty")
export const EmptyHeader = /*#__PURE__*/ styled("div", "flex max-w-[280px] flex-col items-center gap-1", { "data-slot": "empty-header" }, "EmptyHeader")
export const EmptyTitle = /*#__PURE__*/ styled("div", "m-0 text-base font-semibold text-ink", { "data-slot": "empty-title" }, "EmptyTitle")
export const EmptyDescription = /*#__PURE__*/ styled("div", "m-0 max-w-[260px] text-small text-ink-3", { "data-slot": "empty-description" }, "EmptyDescription")
export const EmptyContent = /*#__PURE__*/ styled("div", "mt-1 flex w-full min-w-0 flex-col items-center gap-2 text-body", { "data-slot": "empty-content" }, "EmptyContent")

const mediaVariants = /*#__PURE__*/ cva("flex shrink-0 items-center justify-center", {
  variants: { variant: { default: "bg-transparent", icon: "grid size-9 place-items-center rounded-[10px] bg-surface-3 text-ink-2" } },
  defaultVariants: { variant: "default" },
})

export const EmptyMedia = ({ className, variant = "default", ...props }: ComponentProps<"div"> & VariantProps<typeof mediaVariants>) => (
  <div data-slot="empty-icon" data-variant={variant} className={cn(mediaVariants({ variant }), className)} {...props} />
)

export interface EmptyHintProps { title: ReactNode; action?: ReactNode; className?: string }
export const EmptyHint = ({ title, action, className }: EmptyHintProps) => (
  <div data-slot="empty-hint" className={cn("flex flex-col items-center justify-center gap-2 px-4 py-6 text-center", className)}>
    <p className="m-0 max-w-[280px] text-small text-ink-3">{title}</p>
    {action ? <div className="flex items-center gap-2">{action}</div> : null}
  </div>
)
