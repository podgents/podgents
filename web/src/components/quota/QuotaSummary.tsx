import { Clock, Coins, Gauge } from "lucide-react";

import { useNow } from "@/hooks/useNow";
import type { QuotaBalance, QuotaStatus, QuotaWindow, ToolQuota } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

/** Pick the highest-utilization (lowest remaining) window first for compact rows. */
export function primaryQuotaWindow(windows: QuotaWindow[] | undefined): QuotaWindow | undefined {
  if (!windows || windows.length === 0) return undefined;
  return [...windows].sort((a, b) => {
    const aUsed = windowUsedPercent(a) ?? -1;
    const bUsed = windowUsedPercent(b) ?? -1;
    return bUsed - aUsed;
  })[0];
}

export function windowUsedPercent(win: QuotaWindow): number | null {
  if (typeof win.used_percent === "number" && Number.isFinite(win.used_percent)) {
    return Math.min(100, Math.max(0, win.used_percent));
  }
  if (typeof win.remaining_percent === "number" && Number.isFinite(win.remaining_percent)) {
    return Math.min(100, Math.max(0, 100 - win.remaining_percent));
  }
  if (typeof win.used === "number" && typeof win.limit === "number" && win.limit > 0) {
    return Math.min(100, Math.max(0, (win.used / win.limit) * 100));
  }
  return null;
}

export function windowRemainingPercent(win: QuotaWindow): number | null {
  if (typeof win.remaining_percent === "number" && Number.isFinite(win.remaining_percent)) {
    return Math.min(100, Math.max(0, win.remaining_percent));
  }
  const used = windowUsedPercent(win);
  return used === null ? null : Math.max(0, 100 - used);
}

export function formatResetCountdown(resetsAt: string | undefined, nowMs: number, locale: "zh-CN" | "en"): string | null {
  if (!resetsAt) return null;
  const target = new Date(resetsAt).getTime();
  if (!Number.isFinite(target)) return null;
  const diffSec = Math.max(0, Math.floor((target - nowMs) / 1000));
  const days = Math.floor(diffSec / 86400);
  const hours = Math.floor((diffSec % 86400) / 3600);
  const mins = Math.floor((diffSec % 3600) / 60);
  if (days > 0) {
    return locale === "zh-CN" ? `${days}天${hours}时` : `${days}d ${hours}h`;
  }
  if (hours > 0) {
    return locale === "zh-CN" ? `${hours}时${mins}分` : `${hours}h ${mins}m`;
  }
  return locale === "zh-CN" ? `${Math.max(1, mins)}分` : `${Math.max(1, mins)}m`;
}

export function formatQuotaBalance(balance: QuotaBalance): string {
  if (balance.unlimited) return "∞";
  const cur = balance.currency?.trim() || "$";
  const prefix = cur === "USD" ? "$" : cur === "CNY" ? "¥" : cur.length <= 2 ? cur : `${cur} `;
  const fmt = (value: number) =>
    Number.isInteger(value) ? String(value) : value >= 100 ? value.toFixed(0) : value.toFixed(2);
  if (typeof balance.limit === "number" && balance.limit > 0) {
    return `${prefix}${fmt(balance.amount)} / ${prefix}${fmt(balance.limit)}`;
  }
  return `${prefix}${fmt(balance.amount)}`;
}

function statusDotClass(status: QuotaStatus): string {
  switch (status) {
    case "ok":
      return "bg-ok";
    case "warning":
      return "bg-warn";
    case "exhausted":
      return "bg-err";
    case "unavailable":
    case "unconfigured":
    default:
      return "bg-ink-4";
  }
}

function barFillClass(usedPct: number, status?: QuotaStatus): string {
  if (status === "exhausted" || usedPct >= 95) return "bg-err";
  if (status === "warning" || usedPct >= 75) return "bg-warn";
  return "bg-ok";
}

function windowDisplayLabel(win: QuotaWindow, t: (key: string) => string): string {
  if (win.label) return win.label;
  if (win.key === "5h" || win.window_seconds === 18000) return t("quota.window.5h");
  if (win.key === "7d" || win.window_seconds === 604800) return t("quota.window.7d");
  if (win.key === "monthly") return t("quota.window.monthly");
  return win.key;
}

/**
 * Ultra-compact single-row quota indicator for list rows and runtime slot cards.
 * Uses visual progress + numerals without verbose helper paragraphs.
 */
export function QuotaCompactStrip({
  quota,
  className,
}: {
  quota?: ToolQuota;
  className?: string;
}) {
  const { t, locale } = useI18n();
  const win = primaryQuotaWindow(quota?.windows);
  const now = useNow(Boolean(win?.resets_at));

  if (!quota) return null;

  const usedPct = win ? windowUsedPercent(win) : null;
  const reset = formatResetCountdown(win?.resets_at, now, locale);

  return (
    <span className={cn("inline-flex items-center gap-2 text-micro tabular-nums", className)}>
      <span className={cn("h-1.5 w-1.5 flex-none rounded-full", statusDotClass(quota.status))} aria-hidden="true" />
      {win && usedPct !== null ? (
        <span className="inline-flex items-center gap-1.5">
          <span className="font-mono text-ink-3">{windowDisplayLabel(win, t)}</span>
          <span className="relative h-1.5 w-14 overflow-hidden rounded-pill bg-surface-3">
            <span
              className={cn("block h-full rounded-pill transition-[width] duration-300", barFillClass(usedPct, quota.status))}
              style={{ width: `${usedPct}%` }}
            />
          </span>
          <span className="font-mono text-ink-2">{Math.round(usedPct)}%</span>
          {reset ? (
            <span className="inline-flex items-center gap-0.5 text-ink-4">
              <Clock className="h-2.5 w-2.5" aria-hidden="true" />
              {reset}
            </span>
          ) : null}
        </span>
      ) : quota.balance ? (
        <span className="inline-flex items-center gap-1 font-mono text-ink-2">
          <Coins className="h-3 w-3 text-ink-4" aria-hidden="true" />
          {formatQuotaBalance(quota.balance)}
        </span>
      ) : (
        <span className="text-ink-3">{t(`quota.status.${quota.status}`)}</span>
      )}
    </span>
  );
}

/**
 * Structured multi-window quota panel used inside RuntimeDetailDialog and Stats Quota cards.
 */
export function QuotaWindowGrid({ quota }: { quota: ToolQuota }) {
  const { t, locale } = useI18n();
  const hasResets = quota.windows.some((win) => Boolean(win.resets_at));
  const now = useNow(hasResets);

  if (quota.windows.length === 0 && !quota.balance) {
    return (
      <div className="flex items-center justify-between gap-2 rounded-[10px] border border-line-soft bg-surface-2 px-3 py-2 text-mini text-ink-3">
        <span className="inline-flex items-center gap-1.5">
          <span className={cn("h-2 w-2 rounded-full", statusDotClass(quota.status))} />
          {t(`quota.status.${quota.status}`)}
        </span>
        {quota.plan ? <span className="font-mono text-micro text-ink-4">{quota.plan}</span> : null}
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-2">
      {quota.windows.map((win) => {
        const usedPct = windowUsedPercent(win);
        const reset = formatResetCountdown(win.resets_at, now, locale);
        return (
          <div
            key={win.key}
            className="flex flex-col gap-1.5 rounded-[10px] border border-line-soft bg-surface px-3 py-2"
          >
            <div className="flex items-center justify-between gap-2 text-micro">
              <span className="inline-flex items-center gap-1.5 font-medium text-ink-2">
                <Gauge className="h-3 w-3 text-ink-4" aria-hidden="true" />
                {windowDisplayLabel(win, t)}
              </span>
              <span className="inline-flex items-center gap-2 font-mono tabular-nums text-ink-3">
                {win.used !== undefined && win.limit !== undefined ? (
                  <span className="font-semibold text-ink">
                    {win.used.toLocaleString(locale)} / {win.limit.toLocaleString(locale)}
                    {win.unit ? ` ${win.unit}` : ""}
                  </span>
                ) : usedPct !== null ? (
                  <span className="font-semibold text-ink">{Math.round(usedPct)}%</span>
                ) : null}
                {reset ? (
                  <span className="inline-flex items-center gap-0.5 text-ink-4">
                    <Clock className="h-3 w-3" aria-hidden="true" />
                    {reset}
                  </span>
                ) : null}
              </span>
            </div>
            {usedPct !== null ? (
              <div className="h-1.5 w-full overflow-hidden rounded-pill bg-surface-3">
                <div
                  className={cn(
                    "h-full rounded-pill transition-[width] duration-300",
                    barFillClass(usedPct, quota.status),
                  )}
                  style={{ width: `${usedPct}%` }}
                />
              </div>
            ) : null}
          </div>
        );
      })}

      {quota.balance ? (
        <div className="flex items-center justify-between gap-2 rounded-[10px] border border-line-soft bg-surface px-3 py-2 text-micro">
          <span className="inline-flex items-center gap-1.5 font-medium text-ink-2">
            <Coins className="h-3.5 w-3.5 text-ink-4" aria-hidden="true" />
            {t("quota.balance")}
          </span>
          <span className="font-mono font-semibold tabular-nums text-ink">
            {formatQuotaBalance(quota.balance)}
          </span>
        </div>
      ) : null}
    </div>
  );
}
