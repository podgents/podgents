import type { ComponentProps, ReactNode } from "react"

import { cn } from "@/lib/cn"

/**
 * Primary field area at the top of a form: holds the content users fill in first,
 * such as a title, body, or name, and takes up most of the form. The border and
 * background deepen only on focus; the input control has no border of its own.
 */
export interface FormHeroProps {
  children: ReactNode
  className?: string
}

export function FormHero({ children, className }: FormHeroProps) {
  return (
    <div
      className={cn(
        "min-w-0 rounded-xl bg-surface-2 px-3.5 py-3 desk:px-4 desk:py-3.5",
        "transition-[box-shadow,background-color] duration-200",
        "focus-within:bg-surface focus-within:shadow-ring",
        className,
      )}
    >
      {children}
    </div>
  )
}

/**
 * Hero input: no input chrome (no border, no focus ring of its own); FormHero
 * provides the focus styling. Use this instead of overriding Input so two focus
 * rings never stack.
 */
export function HeroInput({ className, ...props }: ComponentProps<"input">) {
  return (
    <input
      {...props}
      className={cn(
        "w-full min-w-0 border-0 bg-transparent p-0 text-heading-sm font-medium tracking-[-0.01em] text-ink outline-none",
        // Focus styling comes from the outer FormHero; the control draws no second ring.
        "focus-visible:shadow-none",
        "placeholder:font-normal placeholder:text-ink-4",
        "disabled:cursor-not-allowed disabled:opacity-60",
        className,
      )}
    />
  )
}

