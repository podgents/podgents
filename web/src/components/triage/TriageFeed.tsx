import { useMemo } from "react";
import { AlertTriangle, CheckCircle2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { TriageCard } from "@/components/triage/TriageCard";
import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import type { MessageKey } from "@/lib/messages";
import type { TriageCounts, TriageFilter, TriageItem, TriageKind } from "@/lib/triage";
import type { ApiFailure } from "@/lib/errors";

const KIND_LABEL_KEY: Record<TriageKind, MessageKey> = {
  elevation: "triage.filter.elevation",
  takeover: "triage.filter.takeover",
  interaction: "triage.filter.interaction",
  alert: "triage.filter.alert",
  failure: "triage.filter.failure",
};

const FILTER_ORDER: { value: TriageFilter; labelKey: MessageKey }[] = [
  { value: "all", labelKey: "triage.filter.all" },
  { value: "elevation", labelKey: "triage.filter.elevation" },
  { value: "takeover", labelKey: "triage.filter.takeover" },
  { value: "interaction", labelKey: "triage.filter.interaction" },
  { value: "alert", labelKey: "triage.filter.alert" },
  { value: "failure", labelKey: "triage.filter.failure" },
];

export function countForFilter(filter: TriageFilter, total: number, counts: TriageCounts): number {
  if (filter === "all") return total;
  return counts[filter];
}

/** Category filter strip with inline live counts. */
export function TriageFilterBar({
  value,
  total,
  counts,
  onChange,
}: {
  value: TriageFilter;
  total: number;
  counts: TriageCounts;
  onChange: (next: TriageFilter) => void;
}) {
  const { t } = useI18n();

  return (
    <div
      role="tablist"
      aria-label={t("triage.filter")}
      className="strip-scroll flex items-center gap-1.5 overflow-x-auto pb-0.5"
    >
      {FILTER_ORDER.map((tab) => {
        const count = countForFilter(tab.value, total, counts);
        const active = value === tab.value;
        return (
          <button
            key={tab.value}
            type="button"
            role="tab"
            aria-selected={active}
            onClick={() => onChange(tab.value)}
            className={cn(
              "inline-flex h-7 flex-none items-center gap-1.5 rounded-pill border px-2.5 text-tiny font-medium transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring",
              active
                ? "border-brand bg-brand-solid text-on-brand shadow-xs"
                : count > 0
                  ? "border-line bg-surface text-ink-2 hover:border-line-2 hover:text-ink"
                  : "border-transparent bg-surface-2 text-ink-4 hover:text-ink-2",
            )}
          >
            <span>{t(tab.labelKey)}</span>
            {count > 0 ? (
              <span
                className={cn(
                  "rounded-pill px-1.5 font-mono text-[10.5px] font-semibold leading-4 tabular-nums",
                  active ? "bg-white/20 text-on-brand" : "bg-surface-3 text-ink-2",
                )}
              >
                {count}
              </span>
            ) : null}
          </button>
        );
      })}
    </div>
  );
}

/** Needs You triage list rendered inside the inbox drawer. */
export function TriageFeed({
  items,
  filter,
  loading,
  failure,
  unavailableKinds = [],
  hasMore = false,
  loadingMore = false,
  onResolved,
  onRefresh,
  onLoadMore,
  onNavigate,
}: {
  items: TriageItem[];
  filter: TriageFilter;
  loading: boolean;
  failure: ApiFailure | null;
  unavailableKinds?: TriageKind[];
  hasMore?: boolean;
  loadingMore?: boolean;
  onResolved: (id: string) => void;
  onRefresh: () => Promise<void>;
  onLoadMore?: () => Promise<void>;
  onNavigate?: () => void;
}) {
  const { t } = useI18n();

  const visibleItems = useMemo(
    () => (filter === "all" ? items : items.filter((item) => item.kind === filter)),
    [items, filter],
  );

  const affectedUnavailable = useMemo(
    () =>
      filter === "all"
        ? unavailableKinds
        : unavailableKinds.filter((kind) => kind === filter),
    [unavailableKinds, filter],
  );

  const partialNotice =
    affectedUnavailable.length > 0 ? (
      <div
        role="alert"
        data-triage-partial-warning=""
        className="flex items-center justify-between gap-3 rounded-xl border border-warn-line bg-warn-bg/60 px-3.5 py-2.5 text-tiny text-ink"
      >
        <div className="flex min-w-0 items-center gap-2">
          <AlertTriangle className="h-4 w-4 flex-none text-warn" aria-hidden="true" />
          <span className="truncate">
            {t("triage.partialUnavailable", {
              kinds: affectedUnavailable.map((k) => t(KIND_LABEL_KEY[k])).join(" / "),
            })}
          </span>
        </div>
        <Button size="sm" variant="default" className="h-7 flex-none px-2.5" onClick={() => void onRefresh()}>
          {t("triage.action.retry")}
        </Button>
      </div>
    ) : null;

  if (loading && items.length === 0) {
    return (
      <div className="flex items-center justify-center gap-2 py-16 text-small text-ink-3">
        <MosaicSpinner size={14} />
        {t("common.loading")}
      </div>
    );
  }

  if (failure && items.length === 0) {
    return (
      <div className="py-4">
        <ErrorNotice failure={failure} onRetry={() => void onRefresh()} />
      </div>
    );
  }

  if (visibleItems.length === 0) {
    if (partialNotice) {
      return <div className="py-2">{partialNotice}</div>;
    }
    return (
      <EmptyHint
        className="py-14"
        title={filter === "all" ? t("triage.empty.title") : t("triage.empty.filtered")}
        action={
          <span className="grid size-11 place-items-center rounded-[14px] bg-ok-bg text-ok">
            <CheckCircle2 className="h-5 w-5" aria-hidden="true" />
          </span>
        }
      />
    );
  }

  return (
    <div className="flex flex-col gap-2.5">
      {partialNotice}
      {visibleItems.map((item) => (
        <TriageCard
          key={item.id}
          item={item}
          onResolved={onResolved}
          onRefresh={onRefresh}
          onNavigate={onNavigate}
        />
      ))}
      {hasMore && onLoadMore ? (
        <div className="flex justify-center pt-1">
          <Button
            size="sm"
            variant="default"
            disabled={loadingMore}
            onClick={() => void onLoadMore()}
            data-triage-load-more=""
          >
            {loadingMore ? <MosaicSpinner size={12} /> : null}
            {t("triage.loadMore")}
          </Button>
        </div>
      ) : null}
    </div>
  );
}
