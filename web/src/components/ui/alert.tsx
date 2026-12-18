import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "@/lib/cn"
import { styled } from "./_factory"

const alertVariants = /*#__PURE__*/ cva("relative flex w-full items-start gap-2.5 rounded-xl border px-3.5 py-2.5 text-mini", {
  variants: { variant: { default: "border-line-2 bg-surface-2 text-ink-2", destructive: "border-err-line bg-err-bg text-ink-2", warning: "border-warn-line bg-warn-bg text-ink-2", info: "border-info-line bg-info-bg text-ink-2" } },
  defaultVariants: { variant: "default" },
})

export const Alert = /*#__PURE__*/ React.forwardRef<HTMLDivElement, React.HTMLAttributes<HTMLDivElement> & VariantProps<typeof alertVariants>>(
  ({ className, variant, ...props }, ref) => <div ref={ref} role="alert" data-slot="alert" className={cn(alertVariants({ variant }), className)} {...props} />,
)
Alert.displayName = "Alert"
export const AlertTitle = /*#__PURE__*/ styled("div", "font-medium text-ink", { "data-slot": "alert-title" }, "AlertTitle")
export const AlertDescription = /*#__PURE__*/ styled("div", "text-tiny text-ink-3", { "data-slot": "alert-description" }, "AlertDescription")
