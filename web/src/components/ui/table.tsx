import * as React from "react"

import { cn } from "@/lib/cn"

/**
 * shadcn Table. Styled after the `.table` prototype: surface-2 header background, 12px text;
 * rows hover to surface-2; last row has no bottom border; the table scrolls itself on
 * horizontal overflow.
 */
const Table = React.forwardRef<HTMLTableElement, React.HTMLAttributes<HTMLTableElement>>(
  ({ className, ...props }, ref) => {
    const scrollerRef = React.useRef<HTMLDivElement | null>(null)
    const [fadeRight, setFadeRight] = React.useState(false)

    React.useEffect(() => {
      const el = scrollerRef.current
      if (!el) return
      const update = () => setFadeRight(el.scrollWidth - el.clientWidth - el.scrollLeft > 2)
      update()
      el.addEventListener("scroll", update, { passive: true })
      const ro = typeof ResizeObserver !== "undefined" ? new ResizeObserver(update) : null
      ro?.observe(el)
      return () => {
        el.removeEventListener("scroll", update)
        ro?.disconnect()
      }
    }, [])

    return (
      <div className="relative w-full min-w-0">
        <div
          ref={scrollerRef}
          data-slot="table-container"
          className="strip-scroll w-full overflow-x-auto overscroll-x-contain"
        >
          <table
            ref={ref}
            data-slot="table"
            className={cn("w-full border-separate border-spacing-0 text-body", className)}
            {...props}
          />
        </div>
        {fadeRight ? (
          <div
            aria-hidden="true"
            className="pointer-events-none absolute inset-y-0 right-0 w-6 bg-gradient-to-l from-surface to-transparent desk:hidden"
          />
        ) : null}
      </div>
    )
  },
)
Table.displayName = "Table"

const TableHeader = React.forwardRef<HTMLTableSectionElement, React.HTMLAttributes<HTMLTableSectionElement>>(
  ({ className, ...props }, ref) => <thead ref={ref} data-slot="table-header" className={className} {...props} />,
)
TableHeader.displayName = "TableHeader"

const TableBody = React.forwardRef<HTMLTableSectionElement, React.HTMLAttributes<HTMLTableSectionElement>>(
  ({ className, ...props }, ref) => (
    <tbody
      ref={ref}
      data-slot="table-body"
      className={cn("[&_tr:last-child_td]:border-0", className)}
      {...props}
    />
  ),
)
TableBody.displayName = "TableBody"

const TableFooter = React.forwardRef<HTMLTableSectionElement, React.HTMLAttributes<HTMLTableSectionElement>>(
  ({ className, ...props }, ref) => (
    <tfoot ref={ref} className={cn("bg-surface-2 font-medium", className)} {...props} />
  ),
)
TableFooter.displayName = "TableFooter"

const TableRow = React.forwardRef<HTMLTableRowElement, React.HTMLAttributes<HTMLTableRowElement>>(
  ({ className, ...props }, ref) => (
    <tr
      ref={ref}
      data-slot="table-row"
      className={cn("transition-colors duration-150 data-[state=selected]:bg-surface-2 hover:bg-surface-2", className)}
      {...props}
    />
  ),
)
TableRow.displayName = "TableRow"

const TableHead = React.forwardRef<HTMLTableCellElement, React.ThHTMLAttributes<HTMLTableCellElement>>(
  ({ className, ...props }, ref) => (
    <th
      ref={ref}
      data-slot="table-head"
      className={cn(
        "whitespace-nowrap border-b border-line bg-surface-2 px-2.5 py-2.5 text-left text-small font-medium text-ink-3 desk:px-3.5",
        className,
      )}
      {...props}
    />
  ),
)
TableHead.displayName = "TableHead"

const TableCell = React.forwardRef<HTMLTableCellElement, React.TdHTMLAttributes<HTMLTableCellElement>>(
  ({ className, ...props }, ref) => (
    <td
      ref={ref}
      data-slot="table-cell"
      className={cn("border-b border-line-soft px-2.5 py-2.5 align-middle text-body text-ink desk:px-3.5 desk:py-3", className)}
      {...props}
    />
  ),
)
TableCell.displayName = "TableCell"

const TableCaption = React.forwardRef<HTMLTableCaptionElement, React.HTMLAttributes<HTMLTableCaptionElement>>(
  ({ className, ...props }, ref) => (
    <caption ref={ref} className={cn("mt-4 text-small text-ink-3", className)} {...props} />
  ),
)
TableCaption.displayName = "TableCaption"

export { Table, TableHeader, TableBody, TableFooter, TableHead, TableRow, TableCell, TableCaption }
