import * as React from "react"
import { Slot } from "@radix-ui/react-slot"
import { cva, type VariantProps } from "class-variance-authority"

import { cn } from "@/lib/cn"

/**
 * shadcn Button (upstream source + asChild); variants and sizes follow the `.btn` prototype:
 * 1px border on solid background, 8px radius, no shadow; heights 32/28/40 map to default/sm/lg,
 * `icon-sm`/`icon-xs` are for inline message actions (attachments, copy code).
 * Icons use `.ic` (16px, 1.8 stroke); sizes are not overridden here.
 */
const buttonVariants = cva(
  [
    "inline-flex items-center justify-center gap-1.5 whitespace-nowrap rounded-sm border",
    "text-body font-medium transition-colors duration-150",
    "focus-visible:outline-none focus-visible:shadow-ring",
    "disabled:pointer-events-none disabled:opacity-55",
    "[&_svg]:pointer-events-none [&_svg]:shrink-0",
  ],
  {
    variants: {
      variant: {
        default: "border-line-2 bg-surface text-ink hover:border-ink-4 hover:bg-surface-2 active:bg-surface-3",
        primary: "border-brand-solid bg-brand-solid text-on-brand hover:border-brand-solid-hover hover:bg-brand-solid-hover",
        accent: "border-terra-solid bg-terra-solid text-white hover:border-terra-solid-hover hover:bg-terra-solid-hover",
        destructive: "border-line-2 bg-surface text-err hover:border-err-line hover:bg-err-bg",
        danger: "border-line-2 bg-surface text-err hover:border-err-line hover:bg-err-bg",
        outline: "border-line-2 bg-transparent text-ink hover:bg-surface-2",
        secondary: "border-line-soft bg-surface-3 text-ink hover:bg-surface-2",
        ghost: "border-transparent bg-transparent text-ink-2 shadow-none hover:bg-surface-3",
        link: "border-transparent bg-transparent text-brand-500 shadow-none hover:underline",
      },
      size: {
        default: "h-8 px-3",
        sm: "h-7 rounded-[7px] px-2.5 text-mini",
        lg: "h-10 rounded-[9px] px-[18px] text-base",
        icon: "size-8 rounded-[9px] border-transparent bg-transparent p-0 text-ink-3 hover:bg-surface-3 hover:text-ink",
        "icon-sm": "size-7 rounded-[7px] border-transparent bg-transparent p-0 text-ink-3 hover:bg-surface-3 hover:text-ink",
        "icon-xs": "size-6 rounded-[6px] border-transparent bg-transparent p-0 text-ink-3 hover:bg-surface-3 hover:text-ink",
      },
    },
    defaultVariants: { variant: "default", size: "default" },
  },
)

export interface ButtonProps
  extends React.ButtonHTMLAttributes<HTMLButtonElement>,
    VariantProps<typeof buttonVariants> {
  asChild?: boolean
}

const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(
  ({ className, variant, size, asChild = false, type = "button", ...props }, ref) => {
    const Comp = asChild ? Slot : "button"
    return (
      <Comp
        ref={ref}
        type={asChild ? undefined : type}
        className={cn(buttonVariants({ variant, size }), className)}
        {...props}
      />
    )
  },
)
Button.displayName = "Button"

export { Button, buttonVariants }
