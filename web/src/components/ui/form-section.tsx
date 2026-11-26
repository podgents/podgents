import type { ReactNode } from "react";

/**
 * One titled block inside an editor sheet.
 *
 * Blocks give a long form a readable rhythm (identity, trigger, roster …) without adding a
 * second card surface; the count and the block action sit on the title line.
 */
export function FormSection({
  title,
  count,
  action,
  children,
}: {
  title: string;
  /** Record count next to the title; omitted when the number adds nothing. */
  count?: number;
  action?: ReactNode;
  children: ReactNode;
}) {
  return (
    <section className="flex flex-col gap-3">
      <div className="flex min-h-8 items-center gap-2">
        <h3 className="m-0 text-base-lg font-semibold text-ink">{title}</h3>
        {typeof count === "number" ? <span className="text-mini tabular-nums text-ink-4">{count}</span> : null}
        {action ? <div className="ml-auto flex items-center gap-2">{action}</div> : null}
      </div>
      {children}
    </section>
  );
}
