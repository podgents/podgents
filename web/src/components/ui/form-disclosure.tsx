import { ChevronRight } from "lucide-react"
import { useId, useState, type ReactNode } from "react"
import { cn } from "@/lib/cn"

export interface FormDisclosureProps {
  label: ReactNode; summary?: ReactNode; defaultOpen?: boolean; open?: boolean
  onOpenChange?: (open: boolean) => void; children: ReactNode; className?: string
}

export function FormDisclosure({ label, summary, defaultOpen = false, open: controlledOpen, onOpenChange, children, className }: FormDisclosureProps) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(defaultOpen)
  const open = controlledOpen ?? uncontrolledOpen
  const setOpen = (next: boolean) => { if (controlledOpen === undefined) setUncontrolledOpen(next); onOpenChange?.(next) }
  const regionId = useId()
  return (
    <div className={cn("rounded-[10px] bg-surface-3", className)}>
      <button type="button" aria-expanded={open} aria-controls={regionId} onClick={() => setOpen(!open)} className="flex w-full items-center gap-2 rounded-[10px] px-3 py-2.5 text-left transition-colors duration-150 hover:bg-sunken focus-visible:outline-none focus-visible:shadow-ring desk:px-4 desk:py-3">
        <ChevronRight className={cn("ic h-3.5 w-3.5 flex-none text-ink-4 transition-transform duration-300 ease-spring", open && "rotate-90")} aria-hidden="true" />
        <span className="min-w-0 shrink text-small font-medium text-ink-2">{label}</span>
        {summary && !open ? <span className="ml-auto min-w-0 max-w-[55%] truncate pl-2 text-small text-ink-3">{summary}</span> : null}
      </button>
      <div id={regionId} inert={!open} aria-hidden={open ? undefined : true} className="grid transition-[grid-template-rows,opacity] duration-300 ease" style={{ gridTemplateRows: open ? "1fr" : "0fr", opacity: open ? 1 : 0 }}>
        <div className="min-h-0 overflow-hidden"><div className="flex flex-col gap-4 px-3 pb-3.5 pt-1 desk:px-4 desk:pb-4">{children}</div></div>
      </div>
    </div>
  )
}
