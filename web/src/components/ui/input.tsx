import * as React from "react"
import { cn } from "@/lib/cn"
import { FIELD_INPUT_CLS } from "./_factory"

export const Input = /*#__PURE__*/ React.forwardRef<HTMLInputElement, React.ComponentProps<"input">>(({ className, type, ...props }, ref) => (
  <input
    ref={ref} type={type} data-slot="input"
    className={cn(FIELD_INPUT_CLS, "h-9 selection:bg-terra-200 file:border-0 file:bg-transparent file:text-mini file:font-medium file:text-ink-2", type === "password" && "tracking-[0.08em]", className)}
    {...props}
  />
))
Input.displayName = "Input"
