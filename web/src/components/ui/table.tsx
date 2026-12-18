import { forwardRef, useEffect, useRef, useState, type HTMLAttributes } from "react"
import { cn } from "@/lib/cn"
import { styled } from "./_factory"

export const Table = /*#__PURE__*/ forwardRef<HTMLTableElement, HTMLAttributes<HTMLTableElement>>(({ className, ...props }, ref) => {
  const scrollerRef = useRef<HTMLDivElement | null>(null); const [fadeRight, setFadeRight] = useState(false)
  useEffect(() => {
    const el = scrollerRef.current; if (!el) return
    const update = () => setFadeRight(el.scrollWidth - el.clientWidth - el.scrollLeft > 2)
    update(); el.addEventListener("scroll", update, { passive: true })
    const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(update) : null; ro?.observe(el)
    return () => { el.removeEventListener("scroll", update); ro?.disconnect() }
  }, [])
  return (
    <div className="relative w-full min-w-0">
      <div ref={scrollerRef} data-slot="table-container" className="strip-scroll w-full overflow-x-auto overscroll-x-contain">
        <table ref={ref} data-slot="table" className={cn("w-full border-separate border-spacing-0 text-body", className)} {...props} />
      </div>
      {fadeRight ? <div aria-hidden="true" className="pointer-events-none absolute inset-y-0 right-0 w-6 bg-gradient-to-l from-surface to-transparent desk:hidden" /> : null}
    </div>
  )
})
export const TableHeader = /*#__PURE__*/ styled("thead", "", { "data-slot": "table-header" }, "TableHeader")
export const TableBody = /*#__PURE__*/ styled("tbody", "[&_tr:last-child_td]:border-0", { "data-slot": "table-body" }, "TableBody")
export const TableFooter = /*#__PURE__*/ styled("tfoot", "bg-surface-2 font-medium", undefined, "TableFooter")
export const TableRow = /*#__PURE__*/ styled("tr", "transition-colors duration-150 data-[state=selected]:bg-surface-2 hover:bg-surface-2", { "data-slot": "table-row" }, "TableRow")
export const TableHead = /*#__PURE__*/ styled("th", "whitespace-nowrap border-b border-line bg-surface-2 px-2.5 py-2.5 text-left text-small font-medium text-ink-3 desk:px-3.5", { "data-slot": "table-head" }, "TableHead")
export const TableCell = /*#__PURE__*/ styled("td", "border-b border-line-soft px-2.5 py-2.5 align-middle text-body text-ink desk:px-3.5 desk:py-3", { "data-slot": "table-cell" }, "TableCell")
export const TableCaption = /*#__PURE__*/ styled("caption", "mt-4 text-small text-ink-3", undefined, "TableCaption")
