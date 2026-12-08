import type { BotContextStatus } from "@/lib/bot";
import { cn } from "@/lib/cn";
import { formatTokens } from "@/lib/conversationFormat";
import { useI18n } from "@/lib/i18n";

/**
 * Quiet circular context-occupancy indicator for the Bot workbench header.
 * Only renders once a session has recorded tokens or has a pending rotation.
 */
export function BotContextRing({
  context,
  onClick,
  className,
}: {
  context?: BotContextStatus | null;
  onClick?: () => void;
  className?: string;
}) {
  const { t } = useI18n();
  if (!context) return null;
  if (context.context_tokens <= 0 && !context.pending_rotation_reason) return null;

  const limit = context.soft_limit_tokens > 0 ? context.soft_limit_tokens : Math.max(1, context.context_window);
  const ratio = Math.min(1, Math.max(0, context.context_tokens / limit));
  const pct = Math.round(ratio * 100);
  const radius = 5.5;
  const circumference = 2 * Math.PI * radius;
  const dashOffset = circumference * (1 - ratio);

  const strokeTone =
    ratio >= 0.85 ? "stroke-err" : ratio >= 0.65 ? "stroke-amber" : "stroke-sage";
  const label = `${formatTokens(context.context_tokens)} / ${formatTokens(limit)}`;

  return (
    <button
      type="button"
      onClick={onClick}
      aria-label={`${t("bot.context.title")} ${pct}% (${label})`}
      title={label}
      className={cn(
        "inline-flex h-7 items-center gap-1.5 rounded-pill border border-line-soft bg-surface-2/70 px-2 text-micro font-medium tabular-nums text-ink-2 transition-colors hover:border-line hover:bg-surface-2 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring",
        className,
      )}
    >
      <svg className="h-3.5 w-3.5 -rotate-90" viewBox="0 0 14 14" aria-hidden="true">
        <circle cx="7" cy="7" r={radius} fill="none" strokeWidth="1.75" className="stroke-surface-3" />
        <circle
          cx="7"
          cy="7"
          r={radius}
          fill="none"
          strokeWidth="1.75"
          strokeLinecap="round"
          strokeDasharray={circumference}
          strokeDashoffset={dashOffset}
          className={cn("transition-[stroke-dashoffset] duration-200", strokeTone)}
        />
      </svg>
      <span>{pct}%</span>
    </button>
  );
}
