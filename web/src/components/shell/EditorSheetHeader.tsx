import type { ReactNode } from "react";

import { SheetTitle } from "@/components/ui/sheet";

/**
 * Top bar of an editor sheet.
 *
 * The parent module and the sheet's own title read as one breadcrumb line, the same locator
 * the dialogs use, so a sheet never needs a second title row. The close button is drawn by
 * the sheet itself; the right padding keeps the action clear of it.
 */
export function EditorSheetHeader({
  parent,
  title,
  action,
}: {
  /** Module the sheet belongs to, e.g. "Work groups". */
  parent?: string;
  title: string;
  /** Sheet-level entry such as "let an agent fill it in". */
  action?: ReactNode;
}) {
  return (
    <header className="flex flex-none items-center gap-2 border-b border-line px-4 pb-3.5 pt-[calc(0.875rem+var(--safe-top))] pr-12 desk:px-5 desk:pr-14">
      <SheetTitle className="flex min-w-0 flex-1 items-baseline gap-1.5 overflow-hidden text-small font-normal text-ink-2">
        {parent ? (
          <>
            <span className={action ? "hidden truncate text-ink-4 desk:inline" : "truncate text-ink-4"}>{parent}</span>
            <span aria-hidden="true" className={action ? "hidden text-ink-4 desk:inline" : "text-ink-4"}>
              /
            </span>
          </>
        ) : null}
        <span className="truncate">{title}</span>
      </SheetTitle>
      {action ? <div className="flex flex-none items-center gap-1">{action}</div> : null}
    </header>
  );
}
