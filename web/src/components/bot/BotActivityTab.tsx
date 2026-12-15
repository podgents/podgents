import { useState } from "react";

import { AgentTaskFeed } from "@/components/agents/AgentTaskFeed";
import { AgentOpsSection } from "@/components/ops/AgentOpsSection";
import { useToast } from "@/components/ui/toast";
import { useAgentRuns, useAgentStats } from "@/hooks/useAgentActivity";
import type { ClientConfig } from "@/lib/api";
import { cancelRun } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import type { StatsRunRow } from "@/lib/stats";
import { formatStatsCount, formatStatsPercent, formatTokenAmount } from "@/lib/statsFormat";

/**
 * Cross-topic execution feed and ops summary inside the Bot Core Hub inspector.
 */
export function BotActivityTab({
  config,
  agentId,
  onOpenRun,
  onMutated,
}: {
  config: ClientConfig;
  agentId: string;
  onOpenRun: (run: StatsRunRow) => void;
  onMutated?: () => void;
}) {
  const { t, locale } = useI18n();
  const { toast } = useToast();
  const statsState = useAgentStats(config, agentId);
  const feed = useAgentRuns(config, agentId);
  const [stoppingAll, setStoppingAll] = useState(false);

  const stopAllRuns = async () => {
    if (stoppingAll || feed.active.length === 0) return;
    setStoppingAll(true);
    try {
      const results = await Promise.allSettled(feed.active.map((run) => cancelRun(config, run.id)));
      feed.reload();
      onMutated?.();
      const rejected = results.find((result): result is PromiseRejectedResult => result.status === "rejected");
      if (rejected) {
        const failure = rejected.reason instanceof ApiFailure ? rejected.reason : null;
        const reason = failure ? errorReasonKey(failure.code, failure.details?.reason) : null;
        toast({
          message: t(reason ?? failure?.messageKey ?? "agent.studio.tasks.stopAllFailed"),
          tone: "error",
        });
      }
    } finally {
      setStoppingAll(false);
    }
  };

  const overview = statsState.data;
  const totalRuns = overview?.runs.total ?? 0;
  const tokens = overview?.runs.tokens.total ?? 0;

  return (
    <div className="flex flex-col gap-3">
      {overview && totalRuns > 0 ? (
        <div className="grid grid-cols-3 divide-x divide-line-soft overflow-hidden rounded-[12px] border border-line-soft bg-surface">
          <div className="px-3 py-2.5 text-center">
            <span className="block font-mono text-base font-semibold tabular-nums text-ink">
              {formatStatsCount(totalRuns, locale)}
            </span>
            <span className="mt-0.5 block text-[11px] text-ink-4">{t("agent.studio.vitals.runs")}</span>
          </div>
          <div className="px-3 py-2.5 text-center">
            <span className="block font-mono text-base font-semibold tabular-nums text-ink">
              {formatStatsPercent(overview.runs.success_rate, locale, 0)}
            </span>
            <span className="mt-0.5 block text-[11px] text-ink-4">{t("agent.studio.vitals.success")}</span>
          </div>
          <div className="px-3 py-2.5 text-center">
            <span className="block font-mono text-base font-semibold tabular-nums text-ink">
              {formatTokenAmount(tokens, locale)}
            </span>
            <span className="mt-0.5 block text-[11px] text-ink-4">{t("agent.studio.vitals.tokens")}</span>
          </div>
        </div>
      ) : null}

      <AgentTaskFeed
        feed={feed}
        onOpenRun={onOpenRun}
        onStopAll={() => void stopAllRuns()}
        stopping={stoppingAll}
      />

      <AgentOpsSection agentId={agentId} />
    </div>
  );
}
