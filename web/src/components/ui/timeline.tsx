import { createContext, useCallback, useContext, useState, type HTMLAttributes } from "react"
import { cn } from "@/lib/cn"
import { styled, styledSlot } from "./_factory"

const Ctx = /*#__PURE__*/ createContext<{ activeStep: number; setActiveStep: (step: number) => void } | undefined>(undefined)
export interface TimelineProps extends HTMLAttributes<HTMLDivElement> { defaultValue?: number; value?: number; onValueChange?: (value: number) => void; orientation?: "horizontal" | "vertical" }

export function Timeline({ defaultValue = 1, value, onValueChange, orientation = "vertical", className, children, ...props }: TimelineProps) {
  const [activeStep, setInternalStep] = useState(defaultValue)
  const setActiveStep = useCallback((step: number) => { if (value === undefined) setInternalStep(step); onValueChange?.(step) }, [value, onValueChange])
  return <Ctx.Provider value={{ activeStep: value ?? activeStep, setActiveStep }}><div role="list" data-orientation={orientation} data-slot="timeline" className={cn("group/timeline flex data-[orientation=horizontal]:w-full data-[orientation=horizontal]:flex-row data-[orientation=vertical]:flex-col", className)} {...props}>{children}</div></Ctx.Provider>
}
export function TimelineItem({ step, className, ...props }: HTMLAttributes<HTMLDivElement> & { step: number }) {
  const ctx = useContext(Ctx); if (!ctx) throw new Error("useTimeline must be used within a Timeline")
  return <div role="listitem" data-completed={step <= ctx.activeStep || undefined} data-slot="timeline-item" className={cn("group/timeline-item relative flex flex-1 flex-col gap-0.5 group-data-[orientation=horizontal]/timeline:mt-8 group-data-[orientation=horizontal]/timeline:pe-8 group-data-[orientation=horizontal]/timeline:last:pe-0 group-data-[orientation=vertical]/timeline:ms-8 group-data-[orientation=vertical]/timeline:pb-6 group-data-[orientation=vertical]/timeline:last:pb-0 [&:has(+[data-completed])_[data-slot=timeline-separator]]:bg-primary", className)} {...props} />
}
export const TimelineContent = /*#__PURE__*/ styled("div", "text-small text-muted-foreground", { "data-slot": "timeline-content" }, "TimelineContent")
export const TimelineDate = /*#__PURE__*/ styledSlot("time", "mb-1 block text-micro font-medium tabular-nums text-muted-foreground group-data-[orientation=vertical]/timeline:max-sm:h-4", { "data-slot": "timeline-date" }, "TimelineDate")
export const TimelineHeader = /*#__PURE__*/ styled("div", "", { "data-slot": "timeline-header" }, "TimelineHeader")
export const TimelineIndicator = /*#__PURE__*/ styledSlot("div", "absolute size-4 rounded-full border-2 border-line-2 group-data-[completed]/timeline-item:border-primary group-data-[orientation=horizontal]/timeline:-top-6 group-data-[orientation=horizontal]/timeline:left-0 group-data-[orientation=horizontal]/timeline:-translate-y-1/2 group-data-[orientation=vertical]/timeline:-left-6 group-data-[orientation=vertical]/timeline:top-0 group-data-[orientation=vertical]/timeline:-translate-x-1/2", { "aria-hidden": "true", "data-slot": "timeline-indicator" }, "TimelineIndicator")
export const TimelineSeparator = /*#__PURE__*/ styled(
  "div",
  "absolute self-start bg-line group-last/timeline-item:hidden group-data-[orientation=horizontal]/timeline:-top-6 group-data-[orientation=horizontal]/timeline:h-0.5 group-data-[orientation=horizontal]/timeline:w-[calc(100%-1rem-0.25rem)] group-data-[orientation=horizontal]/timeline:translate-x-4.5 group-data-[orientation=horizontal]/timeline:-translate-y-1/2 group-data-[orientation=vertical]/timeline:-left-6 group-data-[orientation=vertical]/timeline:h-[calc(100%-1rem-0.25rem)] group-data-[orientation=vertical]/timeline:w-px group-data-[orientation=vertical]/timeline:-translate-x-1/2 group-data-[orientation=vertical]/timeline:translate-y-4.5",
  { "aria-hidden": "true", "data-slot": "timeline-separator" }, "TimelineSeparator",
)
export const TimelineTitle = /*#__PURE__*/ styled("h3", "m-0 text-small font-medium text-ink", { "data-slot": "timeline-title" }, "TimelineTitle")
