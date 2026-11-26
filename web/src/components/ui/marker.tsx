import * as React from "react"
import { cva, type VariantProps } from "class-variance-authority"

import { cn } from "@/lib/cn"

/**
 * Separators and status rows (shadcn chat primitives).
 *
 * Use `Marker` for content that is not a message itself, such as turn
 * separators, system handoff/conclusion notices, and dates, instead of
 * assembling a `Separator` with centered small text.
 */
const markerVariants = cva(
  "group/marker relative flex w-full min-w-0 items-center gap-2 text-left text-small text-ink-3",
  {
    variants: {
      variant: {
        default: "",
        separator:
          "before:mr-1 before:h-px before:min-w-0 before:flex-1 before:bg-line after:ml-1 after:h-px after:min-w-0 after:flex-1 after:bg-line",
        border: "border-b border-line-soft pb-2",
      },
    },
    defaultVariants: { variant: "default" },
  },
)

function Marker({
  className,
  variant = "default",
  ...props
}: React.ComponentProps<"div"> & VariantProps<typeof markerVariants>) {
  return (
    <div data-slot="marker" data-variant={variant} className={cn(markerVariants({ variant }), className)} {...props} />
  )
}

function MarkerIcon({ className, ...props }: React.ComponentProps<"span">) {
  return (
    <span
      data-slot="marker-icon"
      aria-hidden="true"
      className={cn("flex size-4 shrink-0 items-center justify-center [&_svg]:size-4", className)}
      {...props}
    />
  )
}

function MarkerContent({ className, ...props }: React.ComponentProps<"span">) {
  return (
    <span
      data-slot="marker-content"
      className={cn("min-w-0 break-words group-data-[variant=separator]/marker:flex-none group-data-[variant=separator]/marker:text-center", className)}
      {...props}
    />
  )
}

export { Marker, MarkerIcon, MarkerContent, markerVariants }
