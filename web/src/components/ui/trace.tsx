import * as React from "react"
import { ChevronRight } from "lucide-react"

import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { cn } from "@/lib/cn"

/**
 * Execution trace (shadcn chat primitives).
 *
 * A `TraceLine` reports one minor thing that happened: run, tool, wait, failure.
 * Status states facts only (running / error) rather than dimming the whole row to
 * signal "unimportant"; opening details is handled by a real button outside, and
 * the row itself is not a trigger.
 */
function Trace({ className, ...props }: React.ComponentProps<"div">) {
  return <div data-slot="trace" className={cn("flex w-full min-w-0 flex-col gap-1", className)} {...props} />
}

function TraceLine({
  className,
  status,
  ...props
}: React.ComponentProps<"span"> & { status?: "running" | "error" | "pending" }) {
  return (
    <span
      data-slot="trace-line"
      data-status={status}
      className={cn(
        "flex w-fit max-w-full min-w-0 items-center gap-1.5 text-tiny text-ink-4 transition-colors",
        "data-[status=error]:text-err data-[status=running]:text-ink-3",
        className,
      )}
      {...props}
    />
  )
}

function TraceIcon({ className, ...props }: React.ComponentProps<"span">) {
  return (
    <span
      data-slot="trace-icon"
      aria-hidden="true"
      className={cn(
        "flex size-3 shrink-0 items-center justify-center [&_svg]:pointer-events-none [&_svg]:size-3",
        className,
      )}
      {...props}
    />
  )
}

function TraceTitle({ className, ...props }: React.ComponentProps<"span">) {
  return <span data-slot="trace-title" className={cn("min-w-0 truncate", className)} {...props} />
}

function TraceDescription({ className, ...props }: React.ComponentProps<"span">) {
  return (
    <span
      data-slot="trace-description"
      className={cn("max-w-[45%] shrink-0 truncate tabular-nums text-ink-4", className)}
      {...props}
    />
  )
}

/**
 * An expandable item: the behavior wraps the row, and the trigger is still a real button.
 * Radix handles open/collapse, and the chevron rotates with `data-state`.
 */
function TraceCollapsible({ className, ...props }: React.ComponentProps<typeof Collapsible>) {
  return <Collapsible data-slot="trace-collapsible" className={cn("group/trace flex min-w-0 flex-col", className)} {...props} />
}

function TraceCollapsibleTrigger({ className, children, ...props }: React.ComponentProps<typeof CollapsibleTrigger>) {
  return (
    <CollapsibleTrigger
      data-slot="trace-collapsible-trigger"
      className={cn(
        "group/trace-trigger flex min-h-8 w-fit max-w-full min-w-0 cursor-pointer items-center gap-1 rounded-xs py-1 text-left outline-none desk:min-h-0 desk:py-0.5",
        "transition-colors duration-150 hover:text-ink-2 focus-visible:shadow-ring",
        className,
      )}
      {...props}
    >
      {children}
      <ChevronRight data-slot="process-chevron"
        className="size-3 shrink-0 text-ink-4 transition-transform duration-200 group-data-[state=open]/trace-trigger:rotate-90"
        aria-hidden="true"
      />
    </CollapsibleTrigger>
  )
}

function TraceCollapsibleContent({ className, children, ...props }: React.ComponentProps<typeof CollapsibleContent>) {
  return (
    <CollapsibleContent
      data-slot="trace-collapsible-content"
      className={cn("min-w-0 overflow-hidden data-[state=open]:animate-rise", className)}
      {...props}
    >
      <div className="mt-1.5 ms-1 min-w-0 border-s border-line-soft ps-2.5 desk:ms-1.5 desk:ps-3">{children}</div>
    </CollapsibleContent>
  )
}

export {
  Trace,
  TraceLine,
  TraceIcon,
  TraceTitle,
  TraceDescription,
  TraceCollapsible,
  TraceCollapsibleTrigger,
  TraceCollapsibleContent,
}
