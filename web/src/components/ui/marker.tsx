import type { ComponentProps } from "react"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "@/lib/cn"
import { styled } from "./_factory"

export const markerVariants = /*#__PURE__*/ cva("group/marker relative flex w-full min-w-0 items-center gap-2 text-left text-small text-ink-3", {
  variants: { variant: { default: "", separator: "before:mr-1 before:h-px before:min-w-0 before:flex-1 before:bg-line after:ml-1 after:h-px after:min-w-0 after:flex-1 after:bg-line", border: "border-b border-line-soft pb-2" } },
  defaultVariants: { variant: "default" },
})

export const Marker = ({ className, variant = "default", ...props }: ComponentProps<"div"> & VariantProps<typeof markerVariants>) => (
  <div data-slot="marker" data-variant={variant} className={cn(markerVariants({ variant }), className)} {...props} />
)
export const MarkerIcon = /*#__PURE__*/ styled("span", "flex size-4 shrink-0 items-center justify-center [&_svg]:size-4", { "data-slot": "marker-icon", "aria-hidden": "true" }, "MarkerIcon")
export const MarkerContent = /*#__PURE__*/ styled("span", "min-w-0 break-words group-data-[variant=separator]/marker:flex-none group-data-[variant=separator]/marker:text-center", { "data-slot": "marker-content" }, "MarkerContent")
