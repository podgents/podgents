import { createContext, useContext, useState, type ComponentProps, type ReactNode } from "react"
import { Ban, Check, ChevronRight, Circle, TriangleAlert } from "lucide-react"

import { CodeBlock, CodeBlockContent } from "@/components/ui/code-block"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { useI18nOptional } from "@/lib/i18n"
import { formatDuration } from "@/lib/conversationFormat"
import { cn } from "@/lib/cn"
import { MosaicSpinner } from "@/components/gent/MosaicSpinner"

/**
 * Tool call (shadcn AI Elements · Tool).
 *
 * Collapsed, it shows one line of fact: what ran, how it ended, how long it took;
 * expanded, it shows this call's output.
 * Argument summaries come from the runtime transcript rather than being re-parsed
 * in the frontend; output is rendered as plain monospace text.
 */
export type ToolState = "pending" | "running" | "completed" | "error" | "denied"

const ToolContext = createContext<{ state: ToolState } | null>(null)

export function Tool({
  className,
  state = "completed",
  open,
  defaultOpen = false,
  onOpenChange,
  children,
  ...props
}: ComponentProps<typeof Collapsible> & { state?: ToolState }) {
  const [internalOpen, setInternalOpen] = useState(defaultOpen)
  const isOpen = open ?? internalOpen

  return (
    <ToolContext.Provider value={{ state }}>
      <Collapsible
        data-slot="ai-tool"
        data-state-name={state}
        className={cn("group/tool flex min-w-0 flex-col", className)}
        open={isOpen}
        onOpenChange={(next) => {
          setInternalOpen(next)
          onOpenChange?.(next)
        }}
        {...props}
      >
        {children}
      </Collapsible>
    </ToolContext.Provider>
  )
}

/** Collapsed row: icon + name + summary + state + duration + chevron. */
export function ToolHeader({
  className,
  icon,
  name,
  summary,
  state,
  durationMs,
  expandable = true,
  children,
  ...props
}: Omit<ComponentProps<typeof CollapsibleTrigger>, "children"> & {
  icon?: ReactNode
  name: ReactNode
  summary?: string
  state?: ToolState
  durationMs?: number
  expandable?: boolean
  children?: ReactNode
}) {
  const context = useContext(ToolContext)
  const resolved = state ?? context?.state ?? "completed"

  const content = children ?? (
    <>
      <span className="flex size-3 shrink-0 items-center justify-center text-ink-4 [&_svg]:size-3" aria-hidden="true">
        {icon}
      </span>
      <span className="flex min-w-0 flex-1 items-baseline gap-1.5">
        <span className="max-w-32 shrink-0 truncate text-tiny font-medium text-ink-2">{name}</span>
        {summary ? <span className="min-w-0 flex-1 truncate text-tiny text-ink-3" title={summary}>{summary}</span> : null}
      </span>
      <ToolStateMark state={resolved} />
      {durationMs && durationMs > 0 ? (
        <span className="flex-none text-tiny text-ink-3 tabular-nums">{formatDuration(durationMs)}</span>
      ) : null}
      {expandable ? <ChevronRight data-slot="process-chevron"
        className="size-3 shrink-0 text-ink-3 transition-transform duration-200 group-data-[state=open]/tool:rotate-90"
        aria-hidden="true"
      /> : null}
    </>
  )
  const classes = cn("flex min-w-0 max-w-full items-center gap-1.5 rounded-xs py-1 text-left text-ink-3", className)
  if (!expandable) return <div data-slot="ai-tool-line" className={classes}>{content}</div>
  return <CollapsibleTrigger data-slot="ai-tool-trigger" className={cn(classes, "w-full cursor-pointer outline-none transition-colors duration-150 hover:text-ink focus-visible:shadow-ring")} {...props}>{content}</CollapsibleTrigger>
}

/** State mark: text only where it matters to the user (failed/denied); otherwise icon and color. */
function ToolStateMark({ state, className }: { state: ToolState; className?: string }) {
  const i18n = useI18nOptional()
  const label = (key: string) => i18n?.t(key) ?? key

  if (state === "completed") {
    return (
      <span data-slot="ai-tool-state" data-state-name="completed" className={cn("flex-none text-ok", className)} title={label("chat.process.completed")}>
        <Check className="size-3" aria-hidden="true" />
        <span className="sr-only">{label("chat.process.completed")}</span>
      </span>
    )
  }
  if (state === "error" || state === "denied") {
    return (
      <span
        data-slot="ai-tool-state"
        data-state-name={state}
        className={cn("flex flex-none items-center gap-1 text-tiny font-medium", state === "denied" ? "text-warn" : "text-err", className)}
      >
        {state === "denied" ? <Ban className="size-3" aria-hidden="true" /> : <TriangleAlert className="size-3" aria-hidden="true" />}
        {state === "denied" ? label("chat.process.denied") : label("chat.process.failed")}
      </span>
    )
  }
  if (state === "running") {
    return (
      <span
        data-slot="ai-tool-state"
        data-state-name="running"
        className={cn("flex size-3 flex-none items-center justify-center text-brand-500", className)}
      >
        <MosaicSpinner size={12} />
        <span className="sr-only">{label("chat.process.running")}</span>
      </span>
    )
  }
  return (
    <span data-slot="ai-tool-state" data-state-name={state} className={cn("flex-none text-ink-4", className)}>
      <Circle className="size-3" aria-hidden="true" />
      <span className="sr-only">{label("chat.process.pending")}</span>
    </span>
  )
}

/** Expanded content aligns with the tool name. */
export function ToolContent({ className, children }: { className?: string; children: ReactNode }) {
  return (
    <CollapsibleContent data-slot="ai-tool-content" className={cn("min-w-0 overflow-hidden outline-none", className)}>
      <div className="my-1 ms-5 flex animate-rise flex-col gap-2">{children}</div>
    </CollapsibleContent>
  )
}

/** Tool output (or arguments): monospace text; long content scrolls instead of stretching the message column. */
export function ToolBlock({
  label,
  value,
  error,
  className,
}: {
  label: string
  value: string
  error?: boolean
  className?: string
}) {
  return (
    <div data-slot="ai-tool-block" className={cn("flex min-w-0 flex-col gap-1", className)}>
      <span className="sr-only">{label}</span>
      <CodeBlock size="sm" variant={error ? "destructive" : "default"} className="rounded-md">
        <CodeBlockContent wrap className={cn("max-h-[320px] py-2 text-mini", error && "text-err")}>
          {value}
        </CodeBlockContent>
      </CodeBlock>
    </div>
  )
}
