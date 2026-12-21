import type { ComponentProps } from "react"
import { ChevronRight } from "lucide-react"
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible"
import { cn } from "@/lib/cn"
import { styled } from "./_factory"

export const Trace = /*#__PURE__*/ styled("div", "flex w-full min-w-0 flex-col gap-1", { "data-slot": "trace" }, "Trace")
export const TraceIcon = /*#__PURE__*/ styled("span", "flex size-3 shrink-0 items-center justify-center [&_svg]:pointer-events-none [&_svg]:size-3", { "data-slot": "trace-icon", "aria-hidden": "true" }, "TraceIcon")
export const TraceTitle = /*#__PURE__*/ styled("span", "min-w-0 truncate", { "data-slot": "trace-title" }, "TraceTitle")
export const TraceDescription = /*#__PURE__*/ styled("span", "max-w-[45%] shrink-0 truncate tabular-nums text-ink-4", { "data-slot": "trace-description" }, "TraceDescription")
export const TraceCollapsible = /*#__PURE__*/ styled(Collapsible, "group/trace flex min-w-0 flex-col", { "data-slot": "trace-collapsible" }, "TraceCollapsible")

export const TraceLine = ({ className, status, ...props }: ComponentProps<"span"> & { status?: "running" | "error" | "pending" }) => (
  <span data-slot="trace-line" data-status={status} className={cn("flex w-fit max-w-full min-w-0 items-center gap-1.5 text-tiny text-ink-4 transition-colors data-[status=error]:text-err data-[status=running]:text-ink-3", className)} {...props} />
)

export const TraceCollapsibleTrigger = ({ className, children, ...props }: ComponentProps<typeof CollapsibleTrigger>) => (
  <CollapsibleTrigger data-slot="trace-collapsible-trigger" className={cn("group/trace-trigger flex min-h-8 w-fit max-w-full min-w-0 cursor-pointer items-center gap-1 rounded-xs py-1 text-left outline-none transition-colors duration-150 hover:text-ink-2 focus-visible:shadow-ring desk:min-h-0 desk:py-0.5", className)} {...props}>
    {children}
    <ChevronRight data-slot="process-chevron" className="size-3 shrink-0 text-ink-4 transition-transform duration-200 group-data-[state=open]/trace-trigger:rotate-90" aria-hidden="true" />
  </CollapsibleTrigger>
)

export const TraceCollapsibleContent = ({ className, children, ...props }: ComponentProps<typeof CollapsibleContent>) => (
  <CollapsibleContent data-slot="trace-collapsible-content" className={cn("min-w-0 overflow-hidden data-[state=open]:animate-rise", className)} {...props}>
    <div className="mt-1.5 ms-1 min-w-0 border-s border-line-soft ps-2.5 desk:ms-1.5 desk:ps-3">{children}</div>
  </CollapsibleContent>
)
