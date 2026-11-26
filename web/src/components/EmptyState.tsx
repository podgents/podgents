import type { ReactNode } from "react"

import { GentFigure, type GentPose } from "@/components/gent/GentFigure"
import type { GentExpression, GentProp, GentWho } from "@/components/gent/geometry"
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty"
import { cn } from "@/lib/cn"

/** `md` fills a page area; `sm` fits inside cards, dialogs and side panels. */
export type EmptyStateSize = "md" | "sm"

const FIGURE_WIDTH: Record<EmptyStateSize, number> = { md: 132, sm: 96 }

export interface EmptyStateProps {
  title: string
  /** One line the title and action do not already say; most empty states leave it out. */
  body?: string
  /** Which character plays the scene; `ghost` fits secondary and create areas. */
  who?: GentWho
  /** Illustration prop describing the scene (plug = not connected, magnifier = no results, puzzle piece = 404, etc.). */
  prop?: GentProp | ""
  expression?: GentExpression
  pose?: GentPose
  size?: EmptyStateSize
  missing?: boolean
  action?: ReactNode
  className?: string
}

/**
 * Empty state (prototype `.empty`): Gent illustration + title + one action.
 * Built on shadcn Empty; the description is only for facts the title cannot carry,
 * never for explaining how the feature works.
 */
export function EmptyState({
  title,
  body,
  who,
  prop = "",
  expression = "idle",
  pose = "idle",
  size = "md",
  missing,
  action,
  className,
}: EmptyStateProps) {
  return (
    <Empty className={cn("animate-[rise_0.25s_var(--ease)_both]", className)}>
      <EmptyHeader>
        <EmptyMedia>
          <GentFigure who={who} prop={prop} expression={expression} pose={pose} width={FIGURE_WIDTH[size]} missing={missing} />
        </EmptyMedia>
        <EmptyTitle>{title}</EmptyTitle>
        {body ? <EmptyDescription>{body}</EmptyDescription> : null}
      </EmptyHeader>
      {action ? <EmptyContent>{action}</EmptyContent> : null}
    </Empty>
  )
}
