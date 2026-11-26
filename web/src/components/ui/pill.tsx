import { cva, type VariantProps } from "class-variance-authority"
import type { HTMLAttributes, ReactNode } from "react"

import { Badge } from "@/components/ui/badge"
import { cn } from "@/lib/cn"

/**
 * Status pills and tags: appearance comes from shadcn Badge (the semantic
 * color variants in `badge.tsx`); this only keeps the prototype's `.pill`
 * calling convention (tone/size) plus thin wrappers for status dots and tags.
 */
const pillTone = {
  neutral: "neutral",
  ok: "ok",
  warn: "warn",
  err: "err",
  info: "info",
  run: "run",
  brand: "brand",
  outline: "outline",
} as const

export type PillTone = keyof typeof pillTone

export interface PillProps extends Omit<HTMLAttributes<HTMLSpanElement>, "children"> {
  tone?: PillTone
  size?: "default" | "sm"
  children?: ReactNode
}

export function Pill({ tone = "neutral", size = "default", className, children, ...props }: PillProps) {
  return (
    <Badge
      variant={pillTone[tone]}
      size={size === "sm" ? "sm" : "default"}
      className={cn("gap-1.5", className)}
      {...props}
    >
      {children}
    </Badge>
  )
}

/** Status dot (prototype `.sdot`). */
export const dotVariants = cva("inline-block h-2 w-2 flex-none rounded-full", {
  variants: {
    tone: {
      idle: "bg-ink-4",
      ok: "bg-ok",
      warn: "bg-amber",
      err: "bg-err",
      run: "animate-pulse-dot bg-terra",
      off: "border-[1.5px] border-ink-4 bg-transparent",
    },
  },
  defaultVariants: { tone: "idle" },
})

export interface DotProps extends HTMLAttributes<HTMLSpanElement>, VariantProps<typeof dotVariants> {}

export function StatusDot({ className, tone, ...props }: DotProps) {
  return <span className={cn(dotVariants({ tone }), className)} {...props} />
}

/** Small tag (prototype `.tag`). */
export function Tag({ className, ...props }: HTMLAttributes<HTMLSpanElement>) {
  return <Badge variant="tag" size="tag" className={cn("h-5 rounded-xs", className)} {...props} />
}
