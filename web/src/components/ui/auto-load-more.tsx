import { useCallback, useEffect, useRef, type RefObject } from "react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";

export interface AutoLoadMoreProps {
  /** Whether the server reports another page. */
  hasMore: boolean;
  /** Whether a page is already in flight; the sentinel stays quiet while it is. */
  loading: boolean;
  onLoadMore: () => void;
  /** Scroll container that owns the list; the viewport is used when the page itself scrolls. */
  root?: RefObject<HTMLElement | null>;
  className?: string;
}

/**
 * End-of-list sentinel for paged content.
 *
 * Requests the next page as soon as it enters the viewport (or the list's own scroll
 * container), so lists extend themselves while the reader scrolls. It renders a spinner
 * while that page is in flight and nothing once the list is complete; there is no button.
 */
export function AutoLoadMore({ hasMore, loading, onLoadMore, root, className }: AutoLoadMoreProps) {
  const { t } = useI18n();
  const sentinel = useRef<HTMLDivElement | null>(null);
  /** Guards an observer callback burst before the parent's loading state commits. */
  const inFlight = useRef(false);
  const handler = useRef(onLoadMore);
  handler.current = onLoadMore;
  const more = useRef(hasMore);
  more.current = hasMore;
  const busy = useRef(loading);
  busy.current = loading;

  useEffect(() => {
    if (!loading) inFlight.current = false;
  }, [loading]);

  const request = useCallback(() => {
    if (!more.current || busy.current || inFlight.current) return;
    inFlight.current = true;
    handler.current();
  }, []);

  useEffect(() => {
    const node = sentinel.current;
    if (!node || !hasMore) return;
    if (typeof IntersectionObserver === "undefined") {
      // No observation means no scroll signal; read one more page so the list still grows.
      request();
      return;
    }
    const observer = new IntersectionObserver(
      (entries) => {
        if (entries.some((entry) => entry.isIntersecting)) request();
      },
      { root: root?.current ?? null, rootMargin: "240px 0px" },
    );
    observer.observe(node);
    return () => observer.disconnect();
  }, [hasMore, root, request]);

  if (!hasMore) return null;
  return (
    <div ref={sentinel} data-slot="auto-load-more" className={cn("grid min-h-3.5 place-items-center", className)}>
      {loading ? <MosaicSpinner size={14} label={t("common.loading")} /> : null}
    </div>
  );
}
