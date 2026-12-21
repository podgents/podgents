import { cva, type VariantProps } from "class-variance-authority"
import type { HTMLAttributes, ReactNode } from "react"
import { Badge } from "@/components/ui/badge"
import { cn } from "@/lib/cn"

export type PillTone = "neutral" | "ok" | "warn" | "err" | "info" | "run" | "brand" | "outline"
export interface PillProps extends Omit<HTMLAttributes<HTMLSpanElement>, "children"> { tone?: PillTone; size?: "default" | "sm"; children?: ReactNode }

export const Pill = ({ tone = "neutral", size = "default", className, children, ...props }: PillProps) => (
  <Badge variant={tone} size={size === "sm" ? "sm" : "default"} className={cn("gap-1.5", className)} {...props}>{children}</Badge>
)

export const dotVariants = /*#__PURE__*/ cva("inline-block h-2 w-2 flex-none rounded-full", {
  variants: { tone: { idle: "bg-ink-4", ok: "bg-ok", warn: "bg-amber", err: "bg-err", run: "animate-pulse-dot bg-terra", off: "border-[1.5px] border-ink-4 bg-transparent" } },
  defaultVariants: { tone: "idle" },
})

export interface DotProps extends HTMLAttributes<HTMLSpanElement>, VariantProps<typeof dotVariants> {}
export const StatusDot = ({ className, tone, ...props }: DotProps) => <span className={cn(dotVariants({ tone }), className)} {...props} />
export const Tag = ({ className, ...props }: HTMLAttributes<HTMLSpanElement>) => <Badge variant="tag" size="tag" className={cn("h-5 rounded-xs", className)} {...props} />
