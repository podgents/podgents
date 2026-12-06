import * as React from "react"
import * as TogglePrimitive from "@radix-ui/react-toggle"
import { cva, type VariantProps } from "class-variance-authority"

import { cn } from "@/lib/cn"

/** shadcn Toggle: single-item look for the prototype `.seg button`; style base for ToggleGroup, where the group owns the track and the item shows the active highlight. */
const toggleVariants = cva(
  [
    "inline-flex min-w-0 shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-[7px] text-mini font-medium text-ink-3",
    "transition-[color,background-color,box-shadow] duration-200 ease-ease hover:text-ink",
    "focus-visible:outline-none focus-visible:shadow-ring",
    "disabled:pointer-events-none disabled:opacity-50",
    "data-[state=on]:bg-[var(--seg-thumb)] data-[state=on]:font-semibold data-[state=on]:text-ink data-[state=on]:shadow-[0_0_0_1px_var(--seg-thumb-border),var(--seg-thumb-shadow)]",
    "[&_svg]:pointer-events-none [&_svg]:shrink-0",
  ],
  {
    variants: {
      variant: {
        default: "bg-transparent",
        outline: "bg-transparent",
      },
      size: {
        default: "h-8 px-3 desk:h-7",
        sm: "h-7 px-[9px] text-small desk:h-6",
        lg: "h-9 px-3.5 desk:h-8",
      },
    },
    defaultVariants: { variant: "default", size: "default" },
  },
)

const Toggle = React.forwardRef<
  React.ElementRef<typeof TogglePrimitive.Root>,
  React.ComponentPropsWithoutRef<typeof TogglePrimitive.Root> & VariantProps<typeof toggleVariants>
>(({ className, variant, size, ...props }, ref) => (
  <TogglePrimitive.Root ref={ref} className={cn(toggleVariants({ variant, size }), className)} {...props} />
))
Toggle.displayName = TogglePrimitive.Root.displayName

export { Toggle, toggleVariants }
