import { ExternalLink, EyeOff, Maximize2, Monitor } from "lucide-react";

import { ToolBadge } from "@/components/agents/AgentMark";
import { agentRuntimeLabel } from "@/components/agents/runtime";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { StatusDot } from "@/components/ui/pill";
import { Switch } from "@/components/ui/switch";
import type { LiveStageController } from "@/hooks/useBot";
import { useNow } from "@/hooks/useNow";
import type { BotStatus } from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import { formatDuration } from "@/lib/conversationFormat";
import { useI18n } from "@/lib/i18n";

/**
 * Right-panel Desktop tab.
 * In the Electron desktop shell it launches and controls the existing floating Live Stage window;
 * in a web browser it presents the bound runtime and persistent browser session summary.
 */
export function BotDesktopTab({
  agent,
  machine,
  status,
  liveStage,
  onOpenRun,
}: {
  agent: Agent;
  machine?: Machine;
  status: BotStatus;
  liveStage: LiveStageController;
  onOpenRun?: (runId: string) => void;
}) {
  const { t } = useI18n();
  const runtimeState = machine?.daemon_state ?? agent.runtime?.machine_state ?? "unknown";
  const runtimeLabel = agentRuntimeLabel(agent, machine?.name, t);
  const runtimeTone = runtimeState === "online" ? "ok" : runtimeState === "offline" ? "off" : "warn";
  const runtimeStateText =
    runtimeState === "online"
      ? t("bot.desktop.online")
      : runtimeState === "offline"
        ? t("bot.desktop.offline")
        : t("bot.desktop.unknown");

  const hasActiveRun = Boolean(status.active_run_id && status.active_run_started_at);
  const now = useNow(hasActiveRun);
  const activeElapsed =
    hasActiveRun && status.active_run_started_at
      ? formatDuration(Math.max(0, now - Date.parse(status.active_run_started_at)))
      : null;

  const stage = liveStage.status;

  return (
    <div className="flex flex-col gap-3">
      {liveStage.supported ? (
        <section className="overflow-hidden rounded-[12px] border border-line-soft bg-surface">
          <div className="flex items-center justify-between gap-2 border-b border-line-soft px-3.5 py-3">
            <div className="flex min-w-0 items-center gap-2">
              <Monitor className="h-4 w-4 flex-none text-brand-500" aria-hidden="true" />
              <b className="truncate text-small font-semibold text-ink">{t("bot.desktop.stageTitle")}</b>
            </div>
            {stage ? (
              <span className="inline-flex flex-none items-center gap-1.5 rounded-pill bg-surface-2 px-2 py-0.5 text-[11px] font-medium text-ink-2">
                <StatusDot tone={stage.visible ? "run" : stage.sessionCount > 0 ? "ok" : "idle"} className="h-1.5 w-1.5" />
                {t(`bot.desktop.mode.${stage.mode}`)}
              </span>
            ) : null}
          </div>

          <div className="flex flex-col gap-3 px-3.5 py-3">
            <div className="flex items-center justify-between text-micro text-ink-3 tabular-nums">
              <span>
                {stage && stage.sessionCount > 0
                  ? t("bot.desktop.sessions", { count: stage.sessionCount })
                  : t("bot.desktop.noSessions")}
              </span>
            </div>

            <div className="flex flex-wrap items-center gap-1.5">
              {stage?.visible ? (
                <>
                  {stage.mode !== "expanded" ? (
                    <Button
                      size="sm"
                      variant="primary"
                      disabled={liveStage.busy}
                      onClick={() => void liveStage.open("expanded")}
                      className="flex-1 gap-1.5"
                    >
                      <Maximize2 className="h-3.5 w-3.5" aria-hidden="true" />
                      {t("bot.desktop.expand")}
                    </Button>
                  ) : null}
                  <Button
                    size="sm"
                    variant="default"
                    disabled={liveStage.busy}
                    onClick={() => void liveStage.hide()}
                    className="flex-1 gap-1.5"
                  >
                    <EyeOff className="h-3.5 w-3.5" aria-hidden="true" />
                    {t("bot.desktop.hide")}
                  </Button>
                </>
              ) : (
                <>
                  <Button
                    size="sm"
                    variant="primary"
                    disabled={liveStage.busy}
                    onClick={() => void liveStage.open("mini")}
                    className="flex-1 gap-1.5"
                  >
                    <Monitor className="h-3.5 w-3.5" aria-hidden="true" />
                    {t("bot.desktop.openMini")}
                  </Button>
                  <Button
                    size="sm"
                    variant="default"
                    disabled={liveStage.busy}
                    aria-label={t("bot.desktop.expand")}
                    title={t("bot.desktop.expand")}
                    onClick={() => void liveStage.open("expanded")}
                  >
                    <Maximize2 className="h-3.5 w-3.5" aria-hidden="true" />
                  </Button>
                </>
              )}
            </div>

            {stage ? (
              <div className="flex flex-col gap-2.5 border-t border-line-soft pt-3">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-micro font-medium text-ink-2">{t("bot.desktop.autoShow")}</span>
                  <Switch
                    checked={stage.enabled}
                    disabled={liveStage.busy}
                    aria-label={t("bot.desktop.autoShow")}
                    onCheckedChange={(checked) => void liveStage.setEnabled(checked)}
                    className="scale-90"
                  />
                </div>
                {stage.supportsDesktopCursorOverlay ? (
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-micro font-medium text-ink-2">{t("bot.desktop.cursorOverlay")}</span>
                    <Switch
                      checked={stage.desktopCursorOverlay}
                      disabled={liveStage.busy}
                      aria-label={t("bot.desktop.cursorOverlay")}
                      onCheckedChange={(checked) => void liveStage.setCursorOverlay(checked)}
                      className="scale-90"
                    />
                  </div>
                ) : null}
              </div>
            ) : null}
          </div>
        </section>
      ) : null}

      <section className="divide-y divide-line-soft overflow-hidden rounded-[12px] border border-line-soft bg-surface">
        <div className="flex items-center justify-between gap-3 px-3.5 py-2.5">
          <span className="text-micro text-ink-3">{t("bot.desktop.runtime")}</span>
          <span className="inline-flex min-w-0 items-center gap-1.5 text-small font-medium text-ink">
            <StatusDot tone={runtimeTone} />
            {agent.runtime_kind !== "official" && (machine?.id || agent.machine_id) ? (
              <EntityLink
                kind="machine"
                id={machine?.id ?? agent.machine_id}
                name={runtimeLabel}
                variant="inline"
                className="truncate text-ink"
              />
            ) : (
              <span className="truncate">{runtimeLabel}</span>
            )}
            <span className="flex-none text-micro font-normal text-ink-4">{runtimeStateText}</span>
          </span>
        </div>

        <div className="flex items-center justify-between gap-3 px-3.5 py-2.5">
          <ToolBadge tool={agent.tool} />
          <span className="min-w-0 truncate font-mono text-micro text-ink-2">
            {agent.model || t("agent.meta.defaultModel")}
          </span>
        </div>

        {status.browser_session ? (
          <div className="flex items-center justify-between gap-3 px-3.5 py-2.5">
            <span className="text-micro text-ink-3">{t("bot.desktop.browserSession")}</span>
            <code className="rounded-xs bg-surface-2 px-1.5 py-0.5 font-mono text-[11px] text-ink-2">
              {status.browser_session}
            </code>
          </div>
        ) : null}

        {status.active_run_id ? (
          <div className="flex items-center justify-between gap-3 px-3.5 py-2.5">
            <span className="inline-flex items-center gap-1.5 text-micro text-ink-3">
              <StatusDot tone="run" className="h-1.5 w-1.5" />
              {t("bot.desktop.activeRun")}
            </span>
            {onOpenRun ? (
              <button
                type="button"
                onClick={() => onOpenRun(status.active_run_id!)}
                className="inline-flex items-center gap-1 font-mono text-micro text-terra transition-opacity hover:opacity-80"
              >
                <span>{activeElapsed ?? status.active_run_id.slice(0, 8)}</span>
                <ExternalLink className="h-3 w-3" aria-hidden="true" />
              </button>
            ) : (
              <span className="font-mono text-micro text-ink-2 tabular-nums">
                {activeElapsed ?? status.active_run_id.slice(0, 8)}
              </span>
            )}
          </div>
        ) : null}
      </section>

      {!liveStage.supported ? (
        <div className="flex items-center gap-2 rounded-[10px] border border-dashed border-line px-3 py-2 text-micro text-ink-4">
          <Monitor className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
          <span>{t("bot.desktop.desktopOnly")}</span>
        </div>
      ) : null}
    </div>
  );
}
