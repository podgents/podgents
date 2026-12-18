import { useCallback, useEffect, useRef, type RefObject } from "react"
import { MosaicSpinner } from "@/components/gent/MosaicSpinner"
import { useI18n } from "@/lib/i18n"
import { cn } from "@/lib/cn"

export interface AutoLoadMoreProps { hasMore: boolean; loading: boolean; onLoadMore: () => void; root?: RefObject<HTMLElement | null>; className?: string }
export function AutoLoadMore({ hasMore, loading, onLoadMore, root, className }: AutoLoadMoreProps) {
  const { t } = useI18n(); const sentinel = useRef<HTMLDivElement | null>(null); const inFlight = useRef(false)
  const ref = useRef({ onLoadMore, hasMore, loading }); ref.current = { onLoadMore, hasMore, loading }
  useEffect(() => { if (!loading) inFlight.current = false }, [loading])
  const request = useCallback(() => {
    if (!ref.current.hasMore || ref.current.loading || inFlight.current) return
    inFlight.current = true; ref.current.onLoadMore()
  }, [])
  useEffect(() => {
    const node = sentinel.current; if (!node || !hasMore) return
    if (typeof IntersectionObserver === "undefined") { request(); return }
    const observer = new IntersectionObserver((es) => { if (es.some((e) => e.isIntersecting)) request() }, { root: root?.current ?? null, rootMargin: "240px 0px" })
    observer.observe(node); return () => observer.disconnect()
  }, [hasMore, root, request])
  if (!hasMore) return null
  return <div ref={sentinel} data-slot="auto-load-more" className={cn("grid min-h-3.5 place-items-center", className)}>{loading ? <MosaicSpinner size={14} label={t("common.loading")} /> : null}</div>
}
