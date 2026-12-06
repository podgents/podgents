import * as React from "react"

import { cn } from "@/lib/cn"

/**
 * shadcn Input (upstream source), styled to match the prototype's `.input`:
 * 36px tall, 10px radius, 1px border; focus uses `brand-400` + `--ring`;
 * invalid state turns the border to the error semantic color.
 */
const Input = React.forwardRef<HTMLInputElement, React.ComponentProps<"input">>(
  ({ className, type, ...props }, ref) => {
    return (
      <input
        ref={ref}
        type={type}
        data-slot="input"
        className={cn(
          "flex h-9 w-full min-w-0 rounded-[10px] border border-line-2 bg-surface px-3 text-[16px] text-ink outline-none desk:text-base",
          "transition-[border-color,box-shadow] duration-150",
          "placeholder:text-ink-4 selection:bg-terra-200",
          "file:border-0 file:bg-transparent file:text-mini file:font-medium file:text-ink-2",
          "focus-visible:border-brand-400 focus-visible:shadow-ring",
          "aria-invalid:border-err aria-invalid:shadow-[0_0_0_3px_var(--err-bg)]",
          "disabled:cursor-not-allowed disabled:opacity-60",
          type === "password" && "tracking-[0.08em]",
          className,
        )}
        {...props}
      />
    )
  },
)
Input.displayName = "Input"

export { Input }
