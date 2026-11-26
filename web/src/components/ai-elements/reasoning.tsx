import { createContext, useContext, useState, type ReactNode } from "react"
import { Brain, ChevronRight } from "lucide-react"

import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { useI18nOptional } from "@/lib/i18n"
import { formatDuration } from "@/lib/conversationFormat"
import { cn } from "@/lib/cn"
import { Shimmer } from "./shimmer"

/**
 * Reasoning segment (shadcn AI Elements · Reasoning).
 *
 * Narrative the agent writes between two tool calls, collapsed into an expandable "thought":
 * collapsed it is a single line of "Thought + content preview + duration"; expanded it renders
 * the original text as a blockquote. Duration comes from the time delta between adjacent
 * transcript segments at runtime, not measured in the frontend.
 */
type ReasoningContextValue = {
  isStreaming: boolean
  isOpen: boolean
  durationMs?: number
}

const ReasoningContext = createContext<ReasoningContextValue | null>(null)

export function Reasoning({
  className,
  isStreaming = false,
  durationMs,
  open,
  defaultOpen = false,
  onOpenChange,
  children,
}: {
  className?: string
  isStreaming?: boolean
  durationMs?: number
  open?: boolean
  defaultOpen?: boolean
  onOpenChange?: (open: boolean) => void
  children: ReactNode
}) {
  const [internalOpen, setInternalOpen] = useState(defaultOpen)
  const isOpen = open ?? internalOpen

  return (
    <ReasoningContext.Provider value={{ isStreaming, isOpen, durationMs }}>
      <Collapsible
        data-slot="ai-reasoning"
        data-streaming={isStreaming || undefined}
        className={cn("group/reasoning flex min-w-0 flex-col", className)}
        open={isOpen}
        onOpenChange={(next) => {
          setInternalOpen(next)
          onOpenChange?.(next)
        }}
      >
        {children}
      </Collapsible>
    </ReasoningContext.Provider>
  )
}

/**
 * Collapsed row: icon + label + one-line preview + duration + chevron. The whole row is the trigger.
 *
 * The label says what this step is (thought/output); the preview says what it wrote. Preview and
 * label share one line, truncated on overflow, so long text is not pushed back into the collapsed row.
 */
export function ReasoningTrigger({
  className,
  label,
  icon,
  preview,
  children,
}: {
  className?: string
  label?: string
  /** Leading icon; defaults to a thought icon. */
  icon?: ReactNode
  /** One-line content preview when collapsed; empty content takes no space. */
  preview?: string
  children?: ReactNode
}) {
  const i18n = useI18nOptional()
  const context = useContext(ReasoningContext)
  const isStreaming = context?.isStreaming ?? false
  const durationMs = context?.durationMs
  const text = label ?? i18n?.t("chat.process.thought") ?? "Thought"
  const streamingText = i18n?.t("chat.process.thinking") ?? "Thinking"
  const duration = durationMs && durationMs > 0 ? formatDuration(durationMs) : null

  return (
    <CollapsibleTrigger
      data-slot="ai-reasoning-trigger"
      className={cn(
        "flex w-full max-w-full min-w-0 cursor-pointer items-center gap-1.5 rounded-xs py-1 text-left text-tiny text-ink-3 outline-none",
        "transition-colors duration-150 hover:text-ink focus-visible:shadow-ring",
        className,
      )}
    >
      {children ?? (
        <>
          {icon ?? <Brain className="size-3 shrink-0 text-ink-4" aria-hidden="true" />}
          {isStreaming ? (
            <Shimmer className="shrink-0 text-left font-medium">{streamingText}</Shimmer>
          ) : (
            <span className="shrink-0 text-left font-medium text-ink-2">{text}</span>
          )}
          {preview ? (
            <span data-slot="process-preview" className="min-w-0 flex-1 truncate text-ink-3" title={preview}>
              {preview}
            </span>
          ) : (
            <span className="min-w-0 flex-1" aria-hidden="true" />
          )}
          {!isStreaming && duration ? <span className="flex-none text-tiny text-ink-4 tabular-nums">{duration}</span> : null}
          <ChevronRight data-slot="process-chevron"
            className="size-3 shrink-0 text-ink-4 transition-transform duration-200 group-data-[state=open]/reasoning:rotate-90"
            aria-hidden="true"
          />
        </>
      )}
    </CollapsibleTrigger>
  )
}

/** Expanded content aligns with tool output; the process container supplies the guide line. */
export function ReasoningContent({ className, children }: { className?: string; children: ReactNode }) {
  return (
    <CollapsibleContent
      data-slot="ai-reasoning-content"
      className={cn("min-w-0 overflow-hidden outline-none", className)}
    >
      <div className="my-1 ms-5 animate-rise text-mini leading-relaxed text-ink-2">
        {children}
      </div>
    </CollapsibleContent>
  )
}

