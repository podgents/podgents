import * as React from "react"
import * as CheckboxPrimitive from "@radix-ui/react-checkbox"
import { Check, Minus } from "lucide-react"

import { cn } from "@/lib/cn"

/**
 * shadcn Checkbox (Radix; supports checked / unchecked / indeterminate).
 * Visuals follow the `.cbx` prototype: 16px, 5px radius, 1.5px border; checked and
 * indeterminate fill with the brand color and swap the icon; enters with
 * `all .15s var(--spring)`. Radix provides keyboard and screen-reader semantics.
 */
const Checkbox = React.forwardRef<
  React.ElementRef<typeof CheckboxPrimitive.Root>,
  React.ComponentPropsWithoutRef<typeof CheckboxPrimitive.Root>
>(({ className, ...props }, ref) => (
  <CheckboxPrimitive.Root
    ref={ref}
    data-slot="checkbox"
    className={cn(
      "group/checkbox grid size-4 shrink-0 cursor-pointer place-content-center rounded-[5px] border-[1.5px] border-line-2 bg-surface",
      "transition-[background-color,border-color] duration-150 ease-spring",
      "focus-visible:outline-none focus-visible:shadow-ring",
      "disabled:cursor-not-allowed disabled:opacity-50",
      "data-[state=checked]:border-brand-solid data-[state=checked]:bg-brand-solid",
      "data-[state=indeterminate]:border-brand-solid data-[state=indeterminate]:bg-brand-solid",
      className,
    )}
    {...props}
  >
    <CheckboxPrimitive.Indicator data-slot="checkbox-indicator" className="grid place-content-center text-on-brand">
      <Check className="hidden h-[11px] w-[11px] group-data-[state=checked]/checkbox:block" strokeWidth={3} aria-hidden="true" />
      <Minus className="hidden h-[11px] w-[11px] group-data-[state=indeterminate]/checkbox:block" strokeWidth={3} aria-hidden="true" />
    </CheckboxPrimitive.Indicator>
  </CheckboxPrimitive.Root>
))
Checkbox.displayName = CheckboxPrimitive.Root.displayName

export { Checkbox }
