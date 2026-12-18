import type { ReactNode } from "react"

export function FormSection({ title, count, action, children }: { title: string; count?: number; action?: ReactNode; children: ReactNode }) {
  return (
    <section className="flex min-w-0 flex-col gap-3">
      <div className="flex min-h-8 flex-wrap items-center gap-x-2 gap-y-1.5">
        <h3 className="m-0 min-w-0 text-base-lg font-semibold text-ink">{title}</h3>
        {typeof count === "number" ? <span className="text-mini tabular-nums text-ink-4">{count}</span> : null}
        {action ? <div className="ml-auto flex max-w-full flex-wrap items-center gap-2">{action}</div> : null}
      </div>
      {children}
    </section>
  )
}
