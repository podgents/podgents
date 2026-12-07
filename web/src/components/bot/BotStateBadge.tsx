import { Clock3 } from "lucide-react";

import { StatusDot } from "@/components/ui/pill";
import { useNow } from "@/hooks/useNow";
import { botStateTone, type BotState } from "@/lib/bot";
import { cn } from "@/lib/cn";
import { formatDuration } from "@/lib/conversationFormat";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";

function elapsedMs(iso: string, now: number): number | null {
  const start = Date.parse(iso);
  if (!Number.isFinite(start)) return null;
  return Math.max(0, now - start);
}

/**
 * Compact live Bot status indicator combining a semantic dot, localized state,
 * and either the active run's elapsed time or the next scheduled wakeup time.
 */
export function BotStateBadge({
  state,
  activeRunStartedAt,
  nextWakeAt,
  showNextWake = true,
  compact = false,
  className,
}: {
  state: BotState;
  activeRunStartedAt?: string;
  nextWakeAt?: string;
  showNextWake?: boolean;
  compact?: boolean;
  className?: string;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const isRunning = state === "working" && Boolean(activeRunStartedAt);
  const now = useNow(isRunning);
  const elapsed = isRunning && activeRunStartedAt ? elapsedMs(activeRunStartedAt, now) : null;
  const showNext =
    showNextWake &&
    !isRunning &&
    Boolean(nextWakeAt) &&
    state !== "disabled" &&
    state !== "offline" &&
    state !== "paused";
  const tone = botStateTone(state);
  const stateLabel = t(`bot.state.${state}`);

  return (
    <span className={cn("inline-flex min-w-0 items-center gap-1.5 text-micro tabular-nums", className)}>
      <span
        className={cn(
          "inline-flex flex-none items-center gap-1.5 rounded-pill font-medium",
          compact ? "px-1.5 py-0.5 text-[11px]" : "px-2 py-0.5 text-micro",
          tone === "run" && "bg-terra-100 text-terra-600",
          tone === "ok" && "bg-sage-100 text-brand-500",
          tone === "warn" && "bg-warn-bg text-warn",
          (tone === "idle" || tone === "off") && "bg-surface-3 text-ink-3",
        )}
      >
        <StatusDot tone={tone} className={cn(compact && "h-1.5 w-1.5")} aria-hidden="true" />
        <span>{stateLabel}</span>
        {elapsed !== null ? <span className="font-mono opacity-85">{formatDuration(elapsed)}</span> : null}
      </span>

      {showNext && nextWakeAt ? (
        <span
          className="inline-flex min-w-0 items-center gap-1 truncate text-ink-3"
          title={format.dateTime(nextWakeAt)}
        >
          <Clock3 className="h-3 w-3 flex-none text-ink-4" aria-hidden="true" />
          <span className="truncate">{t("bot.meta.nextWake", { time: format.relative(nextWakeAt) })}</span>
        </span>
      ) : null}
    </span>
  );
}
