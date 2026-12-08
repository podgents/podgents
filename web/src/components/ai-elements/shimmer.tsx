import type { ElementType, ReactNode } from "react"

import { cn } from "@/lib/cn"

/**
 * Shimmer text (shadcn AI Elements · Shimmer).
 *
 * Keeps the label visible in a muted base color while sweeping a highlight across it
 * via `background-position`; global rules stop the motion under reduced motion.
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
  const base = "color-mix(in srgb, var(--ink) 52%, var(--surface))"
  return (
    <Component
      data-slot="ai-shimmer"
      className={cn("animate-shimmer inline-block bg-clip-text text-transparent", className)}
      style={{
        backgroundImage: `linear-gradient(90deg, ${base} 0%, ${base} 60%, var(--ink) 78%, ${base} 96%, ${base} 100%)`,
        backgroundSize: "200% 100%",
        backgroundRepeat: "repeat",
      }}
    >
      {children}
    </Component>
  )
}
