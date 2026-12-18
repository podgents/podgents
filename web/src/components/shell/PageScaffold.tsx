import { useLayoutEffect, useRef, type ReactNode } from "react";

import { usePageCrumb } from "@/components/shell/crumbs";
import { cn } from "@/lib/cn";

/**
 * The single post-login page skeleton: header (optional tabs) stays fixed, only content scrolls.
 * When `resetKey` changes (tab, settings section, entity switch) content scrolls back to top.
 */
export function PageScaffold({
  header,
  tabs,
  wide = false,
  bleed = false,
  fill = false,
  resetKey,
  children,
}: {
  /** Fixed header: toolbar (filters and actions) or entity info. */
  header?: ReactNode;
  /** Tab strip below the header; switching tabs replaces only the content area. */
  tabs?: ReactNode;
  /** Content width: 1360px when `wide`, otherwise 1180px (matches `PagePad`). */
  wide?: boolean;
  /** Full-width content: no centered max-width, only the page gutter. */
  bleed?: boolean;
  /** Gives the whole area below the header to the page; children scroll their own regions. */
  fill?: boolean;
  /** Content reset key: scrolls back to top when it changes. */
  resetKey?: string;
  children: ReactNode;
}) {
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const framed = Boolean(header || tabs);
  const width = bleed ? "w-full" : wide ? "max-w-[1360px]" : "max-w-[1180px]";
  const gutter = bleed ? "px-3.5 desk:px-5" : "px-3.5 desk:px-7";
  const margin = bleed ? undefined : "mx-auto";

  useLayoutEffect(() => {
    const node = scrollRef.current;
    if (node) node.scrollTop = 0;
  }, [resetKey]);

  return (
    <div className="flex h-full min-h-0 flex-col" data-page-scaffold="">
      {framed ? (
        <div className="flex-none">
          <div className={cn("flex flex-col pb-3 pt-4 desk:pb-4 desk:pt-6", margin, gutter, width)}>
            {header}
            {tabs}
          </div>
        </div>
      ) : null}
      <div
        ref={scrollRef}
        data-page-scroll=""
        className={cn(
          "min-h-0 flex-1 overflow-y-auto overflow-x-hidden overscroll-contain desk:[scrollbar-gutter:stable]",
          framed ? undefined : "pt-4 desk:pt-6",
          fill && "desk:overflow-hidden",
        )}
      >
        <div
          className={cn(
            "pb-[calc(2.5rem+var(--safe-bottom))] desk:pb-12",
            margin,
            gutter,
            width,
            fill && "desk:flex desk:h-full desk:min-h-0 desk:flex-col desk:pb-6 desk:pt-4",
          )}
        >
          {children}
        </div>
      </div>
    </div>
  );
}

/** Page padding container used by full pages without a declared header. */
export function PagePad({ children, className, wide = false }: { children: ReactNode; className?: string; wide?: boolean }) {
  return (
    <div
      className={cn(
        "mx-auto px-3.5 pb-[calc(2.5rem+var(--safe-bottom))] pt-4 desk:px-7 desk:pb-12 desk:pt-6",
        wide ? "max-w-[1360px]" : "max-w-[1180px]",
        className,
      )}
    >
      {children}
    </div>
  );
}

/** Page toolbar: filters on the left, actions on the right, in one row. */
export function PageToolbar({
  search,
  filters,
  actions,
}: {
  search?: ReactNode;
  filters?: ReactNode;
  actions?: ReactNode;
}) {
  const hasSearch = Boolean(search);
  const hasFilters = Boolean(filters);

  return (
    <div
      className="flex flex-wrap items-center gap-2 desk:flex-nowrap desk:items-center desk:gap-x-3"
      data-page-toolbar=""
    >
      {hasSearch ? (
        <div
          className="order-1 min-w-0 flex-1 basis-[180px] desk:order-none desk:w-[240px] desk:flex-none"
          data-page-toolbar-search=""
        >
          {search}
        </div>
      ) : null}
      {hasFilters ? (
        <div
          data-page-toolbar-filters=""
          className="strip-scroll order-3 -mx-3.5 flex w-[calc(100%+1.75rem)] min-w-0 flex-nowrap items-center gap-2 overflow-x-auto px-3.5 [&>*]:max-w-none [&>*]:shrink-0 desk:order-none desk:mx-0 desk:w-auto desk:flex-1 desk:flex-wrap desk:overflow-visible desk:px-0 desk:[&>*]:max-w-full"
        >
          {filters}
        </div>
      ) : null}
      {actions ? (
        <div
          data-page-toolbar-actions=""
          className="order-2 ml-auto flex max-w-full flex-wrap items-center justify-end gap-2 desk:order-none desk:shrink-0"
        >
          {actions}
        </div>
      ) : null}
    </div>
  );
}

export { usePageCrumb };
