import type { ElementType, ReactNode } from "react"

import { cn } from "@/lib/cn"

/**
 * Shimmer text (shadcn AI Elements · Shimmer).
 *
 * Use where something is "in progress": a thinking label, a step title still being written.
 * The animation only moves `background-position`; global rules stop it under reduced motion, and the text stays readable.
 */
export function Shimmer({
  children,
  as: Component = "span",
  className,
}: {
  children: ReactNode
  as?: ElementType
  className?: string
}) {
  return (
    <Component
      data-slot="ai-shimmer"
      className={cn("animate-shimmer inline-block bg-clip-text text-transparent", className)}
      style={{
        backgroundImage:
          "linear-gradient(90deg, var(--ink-4) 0%, var(--ink-4) 35%, var(--ink) 50%, var(--ink-4) 65%, var(--ink-4) 100%)",
        backgroundSize: "400px 100%",
        backgroundRepeat: "no-repeat",
      }}
    >
      {children}
    </Component>
  )
}
