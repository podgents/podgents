import { useState } from "react";
import { ChevronDown, ChevronUp, Minimize2, RotateCcw } from "lucide-react";

import { Markdown } from "@/components/topics/Markdown";
import { Button } from "@/components/ui/button";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import {
  compactBotContext,
  resetBotContext,
  type BotContextStatus,
  type BotContextView,
} from "@/lib/bot";
import { cn } from "@/lib/cn";
import { formatTokens } from "@/lib/conversationFormat";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";

/**
 * Compact session-continuity card mounted above MEMORY.md in the Memory tab.
 * Shows live context occupancy, cache hit ratio, collapsible rolling summary,
 * and one-click Compact / New session actions.
 */
export function BotContextCard({
  config,
  agentId,
  context,
  fallbackStatus,
  onUpdated,
}: {
  config: ClientConfig;
  agentId: string;
  context: BotContextView | null;
  fallbackStatus?: BotContextStatus | null;
  onUpdated: (next: BotContextView) => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const workspaceId = config.workspaceId ?? "";

  const status = context ?? fallbackStatus ?? null;
  const [summaryOpen, setSummaryOpen] = useState(false);
  const [busy, setBusy] = useState<"compact" | "reset" | null>(null);

  if (!status) return null;

  const limit = status.soft_limit_tokens > 0 ? status.soft_limit_tokens : Math.max(1, status.context_window);
  const ratio = Math.min(1, Math.max(0, status.context_tokens / limit));
  const barTone = ratio >= 0.85 ? "bg-err" : ratio >= 0.65 ? "bg-amber" : "bg-sage";
  const cachePct =
    typeof status.cache_hit_ratio === "number" && status.cache_hit_ratio > 0
      ? Math.round(status.cache_hit_ratio * 100)
      : null;
  const summaryText = (context?.summary ?? "").trim();

  const localizeError = (error: unknown) => {
    const err = error instanceof ApiFailure ? error : null;
    const reason = err ? errorReasonKey(err.code, err.details?.reason) : null;
    return t(reason ?? err?.messageKey ?? "error.internal_error");
  };

  const handleCompact = async () => {
    if (!workspaceId || busy) return;
    setBusy("compact");
    try {
      const next = await compactBotContext(config, workspaceId, agentId);
      onUpdated(next);
      toast({ message: t("bot.context.compacted") });
    } catch (error) {
      toast({ message: localizeError(error), tone: "error" });
    } finally {
      setBusy(null);
    }
  };

  const handleReset = async () => {
    if (!workspaceId || busy) return;
    setBusy("reset");
    try {
      const next = await resetBotContext(config, workspaceId, agentId);
      setSummaryOpen(false);
      onUpdated(next);
      toast({ message: t("bot.context.resetDone") });
    } catch (error) {
      toast({ message: localizeError(error), tone: "error" });
    } finally {
      setBusy(null);
    }
  };

  return (
    <div className="flex flex-col gap-2 rounded-[12px] border border-line-soft bg-surface px-3 py-2.5">
      <div className="flex items-center justify-between gap-2 text-micro tabular-nums">
        <div className="flex min-w-0 items-center gap-1.5">
          <span className="font-medium text-ink-2">{t("bot.context.title")}</span>
          {status.session_epoch > 1 ? (
            <span className="rounded-pill bg-surface-3 px-1.5 py-px font-mono text-[10px] text-ink-3">
              #{status.session_epoch}
            </span>
          ) : null}
          {cachePct !== null ? (
            <span className="rounded-pill bg-sage-100 px-1.5 py-px text-[10px] font-medium text-brand-500">
              {t("bot.context.cacheHit", { pct: cachePct })}
            </span>
          ) : null}
        </div>
        <span className="flex-none text-ink-3">
          {formatTokens(status.context_tokens)} / {formatTokens(limit)}
        </span>
      </div>

      <div className="h-1.5 w-full overflow-hidden rounded-full bg-surface-3">
        <div
          className={cn("h-full rounded-full transition-all duration-200", barTone)}
          style={{ width: `${Math.round(ratio * 100)}%` }}
        />
      </div>

      <div className="flex flex-wrap items-center justify-between gap-1.5">
        <div className="flex items-center gap-2 text-[11px] tabular-nums text-ink-4">
          {status.turn_count > 0 ? <span>{t("bot.context.turns", { count: status.turn_count })}</span> : null}
          {status.pending_rotation_reason && status.pending_rotation_reason !== "manual_reset" ? (
            <span className="rounded-pill bg-surface-2 px-1.5 py-px text-ink-2">
              {t("bot.context.pendingRotate")}
            </span>
          ) : null}
        </div>
        <div className="flex items-center gap-1">
          <Button
            size="sm"
            variant="ghost"
            disabled={busy !== null}
            onClick={() => void handleCompact()}
            className="h-6 gap-1 px-2 text-micro text-ink-2 hover:text-ink"
          >
            <Minimize2 className="h-3 w-3" aria-hidden="true" />
            {t("bot.context.compact")}
          </Button>
          <Button
            size="sm"
            variant="ghost"
            disabled={busy !== null}
            onClick={() => void handleReset()}
            className="h-6 gap-1 px-2 text-micro text-ink-2 hover:text-ink"
          >
            <RotateCcw className="h-3 w-3" aria-hidden="true" />
            {t("bot.context.reset")}
          </Button>
        </div>
      </div>

      {summaryText ? (
        <div className="border-t border-line-soft pt-2">
          <button
            type="button"
            onClick={() => setSummaryOpen((v) => !v)}
            className="flex w-full items-center justify-between gap-2 text-left text-micro font-medium text-ink-3 transition-colors hover:text-ink"
          >
            <span className="tabular-nums">
              {t("bot.context.summary")}
              {status.summary_covered_through > 0 ? ` · #${status.summary_covered_through}` : ""}
            </span>
            {summaryOpen ? (
              <ChevronUp className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
            ) : (
              <ChevronDown className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
            )}
          </button>
          {summaryOpen ? (
            <div className="mt-2 max-h-48 overflow-y-auto rounded-[8px] bg-surface-2/60 px-2.5 py-2 text-tiny text-ink-2">
              <Markdown source={summaryText} variant="doc" />
            </div>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
