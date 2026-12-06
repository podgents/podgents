import * as React from "react"

import { cn } from "@/lib/cn"

/**
 * shadcn Textarea with the same border and focus styling as `Input`:
 * no extra border ring, and the field grows taller as content wraps.
 */
const Textarea = React.forwardRef<HTMLTextAreaElement, React.ComponentProps<"textarea">>(
  ({ className, ...props }, ref) => (
    <textarea
      ref={ref}
      data-slot="textarea"
      className={cn(
        "flex w-full min-w-0 resize-none rounded-[10px] border border-line-2 bg-surface px-3 py-2 text-[16px] text-ink outline-none desk:text-base",
        "transition-[border-color,box-shadow] duration-150",
        "placeholder:text-ink-4",
        "focus-visible:border-brand-400 focus-visible:shadow-ring",
        "aria-invalid:border-err aria-invalid:shadow-[0_0_0_3px_var(--err-bg)]",
        "disabled:cursor-not-allowed disabled:opacity-60",
        className,
      )}
      {...props}
    />
  ),
)
Textarea.displayName = "Textarea"

export { Textarea }
