import { createContext, forwardRef, useContext, type ComponentPropsWithoutRef, type ElementRef } from "react"
import * as TogglePrimitive from "@radix-ui/react-toggle"
import * as TG from "@radix-ui/react-toggle-group"
import { cva, type VariantProps } from "class-variance-authority"
import { cn } from "@/lib/cn"

export const toggleVariants = /*#__PURE__*/ cva(
  "inline-flex min-w-0 shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-[7px] text-mini font-medium text-ink-3 transition-[color,background-color,box-shadow] duration-200 ease-ease hover:text-ink focus-visible:outline-none focus-visible:shadow-ring disabled:pointer-events-none disabled:opacity-50 data-[state=on]:bg-[var(--seg-thumb)] data-[state=on]:font-semibold data-[state=on]:text-ink data-[state=on]:shadow-[0_0_0_1px_var(--seg-thumb-border),var(--seg-thumb-shadow)] [&_svg]:pointer-events-none [&_svg]:shrink-0",
  { variants: { variant: { default: "bg-transparent", outline: "bg-transparent" }, size: { default: "h-8 px-3 desk:h-7", sm: "h-7 px-[9px] text-small desk:h-6", lg: "h-9 px-3.5 desk:h-8" } }, defaultVariants: { variant: "default", size: "default" } },
)
export const Toggle = /*#__PURE__*/ forwardRef<ElementRef<typeof TogglePrimitive.Root>, ComponentPropsWithoutRef<typeof TogglePrimitive.Root> & VariantProps<typeof toggleVariants>>(
  ({ className, variant, size, ...props }, ref) => <TogglePrimitive.Root ref={ref} className={cn(toggleVariants({ variant, size }), className)} {...props} />,
)

const Ctx = /*#__PURE__*/ createContext<VariantProps<typeof toggleVariants>>({ size: "default", variant: "default" })
export const ToggleGroup = /*#__PURE__*/ forwardRef<ElementRef<typeof TG.Root>, ComponentPropsWithoutRef<typeof TG.Root> & VariantProps<typeof toggleVariants>>(
  ({ className, variant, size, children, ...props }, ref) => (
    <TG.Root ref={ref} data-slot="toggle-group" className={cn("strip-scroll inline-flex max-w-full items-center gap-0.5 overflow-x-auto rounded-[10px] border border-line/80 bg-[var(--seg-track)] p-[3px]", className)} {...props}>
      <Ctx.Provider value={{ variant, size }}>{children}</Ctx.Provider>
    </TG.Root>
  ),
)
export const ToggleGroupItem = /*#__PURE__*/ forwardRef<ElementRef<typeof TG.Item>, ComponentPropsWithoutRef<typeof TG.Item> & VariantProps<typeof toggleVariants>>(
  ({ className, children, variant, size, ...props }, ref) => {
    const ctx = useContext(Ctx)
    return <TG.Item ref={ref} className={cn(toggleVariants({ variant: ctx.variant ?? variant, size: ctx.size ?? size }), className)} {...props}>{children}</TG.Item>
  },
)
