import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";

/**
 * Placeholder for the detail column while a topic is loading.
 *
 * Keeps the column width and the card rhythm, so the panel does not collapse and
 * snap back when the topic arrives; the pulse is purely a loading placeholder.
 */
export function TopicDetailSkeleton({ className }: { className?: string }) {
  const { t } = useI18n();
  return (
    <aside className={cn("detail", className)} data-slot="topic-detail-skeleton" aria-busy="true">
      <div role="status" aria-label={t("common.loading")} className="flex flex-col gap-2.5">
        <section className="detail-sec detail-who" aria-hidden="true">
          <div className="flex flex-wrap gap-1.5">
            <span className="h-7 w-24 animate-pulse-soft rounded-pill bg-surface-3" />
            <span className="h-7 w-28 animate-pulse-soft rounded-pill bg-surface-3" />
          </div>
          <div className="flex items-center gap-2 py-1">
            <span className="size-3.5 animate-pulse-soft rounded-xs bg-surface-3" />
            <span className="h-2.5 w-16 animate-pulse-soft rounded-xs bg-surface-3" />
            <span className="size-3.5 animate-pulse-soft rounded-xs bg-surface-3" />
            <span className="h-2.5 w-12 animate-pulse-soft rounded-xs bg-surface-3" />
          </div>
        </section>

        <section className="detail-sec" aria-hidden="true">
          <div className="mb-3 flex items-center gap-2">
            <span className="h-2.5 w-16 animate-pulse-soft rounded-xs bg-surface-3" />
            <span className="ms-auto h-2.5 w-10 animate-pulse-soft rounded-xs bg-surface-3" />
          </div>
          <div className="flex flex-col gap-2.5">
            {[0, 1, 2].map((index) => (
              <div key={index} className="flex items-center gap-2.5">
                <span className="size-7 flex-none animate-pulse-soft rounded-full bg-surface-3" />
                <span className="h-2.5 min-w-0 flex-1 animate-pulse-soft rounded-xs bg-surface-3" />
              </div>
            ))}
          </div>
        </section>

        <section className="detail-sec" aria-hidden="true">
          <div className="mb-3 flex items-center gap-2">
            <span className="h-2.5 w-14 animate-pulse-soft rounded-xs bg-surface-3" />
            <span className="ms-auto h-2.5 w-8 animate-pulse-soft rounded-xs bg-surface-3" />
          </div>
          <div className="flex flex-col gap-2">
            <span className="h-2.5 w-full animate-pulse-soft rounded-xs bg-surface-3" />
            <span className="h-2.5 w-4/5 animate-pulse-soft rounded-xs bg-surface-3" />
            <span className="h-2.5 w-2/3 animate-pulse-soft rounded-xs bg-surface-3" />
          </div>
        </section>
      </div>
    </aside>
  );
}
