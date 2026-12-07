import { useMemo, useState } from "react";
import {
  BellRing,
  Clock3,
  HeartPulse,
  Pencil,
  Play,
  Plus,
  Repeat2,
  Trash2,
  Zap,
} from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { triggerLabel } from "@/components/automations/TriggerPopover";
import { BotRoutineDialog } from "@/components/bot/BotRoutineDialog";
import { ConfirmDialog } from "@/components/settings/shared";
import { Button } from "@/components/ui/button";
import { StatusDot } from "@/components/ui/pill";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import { isSkippedWakeup, type BotWakeup, type BotWakeupSource, type BotWakeupStatus } from "@/lib/bot";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { useFormat } from "@/lib/useFormat";
import { deleteWorkflow, runWorkflow, updateWorkflow, type Workflow } from "@/lib/workflows";

type WakeupFilterTab = "all" | "silent" | "skipped";

function sourceIcon(source: BotWakeupSource) {
  switch (source) {
    case "routine":
      return <Repeat2 className="h-3.5 w-3.5" aria-hidden="true" />;
    case "followup":
      return <Clock3 className="h-3.5 w-3.5" aria-hidden="true" />;
    case "heartbeat":
      return <HeartPulse className="h-3.5 w-3.5" aria-hidden="true" />;
    case "alert":
      return <BellRing className="h-3.5 w-3.5" aria-hidden="true" />;
    case "manual_wake":
    default:
      return <Zap className="h-3.5 w-3.5" aria-hidden="true" />;
  }
}

function wakeupStatusStyle(status: BotWakeupStatus): { dot: "ok" | "run" | "warn" | "err" | "idle" | "off"; chip: string } {
  switch (status) {
    case "completed":
      return { dot: "ok", chip: "bg-sage-100 text-brand-500" };
    case "running":
    case "queued":
      return { dot: "run", chip: "bg-terra-100 text-terra-600" };
    case "silent":
      return { dot: "idle", chip: "bg-surface-3 text-ink-3" };
    case "skipped_quiet_hours":
    case "skipped_budget":
      return { dot: "warn", chip: "bg-warn-bg text-warn" };
    case "skipped_done":
      return { dot: "off", chip: "bg-surface-2 text-ink-3 ring-1 ring-line-soft" };
    case "failed":
      return { dot: "err", chip: "bg-err-bg text-err" };
    case "cancelled":
      return { dot: "off", chip: "bg-surface-2 text-ink-4 line-through" };
    case "scheduled":
    default:
      return { dot: "off", chip: "bg-surface-2 text-ink-2 ring-1 ring-line-soft" };
  }
}

/**
 * Right-panel tab combining a Bot's bound automation routines and its recent wakeup timeline.
 */
export function BotRoutinesTab({
  config,
  agent,
  homeTopicId,
  canManageAutomation,
  routines,
  routinesLoading,
  routinesFailure,
  onReloadRoutines,
  wakeups,
  wakeupsLoading,
  wakeupsFailure,
  onReloadWakeups,
  onMutated,
  onOpenRun,
}: {
  config: ClientConfig;
  agent: Agent;
  homeTopicId?: string;
  canManageAutomation: boolean;
  routines: Workflow[];
  routinesLoading: boolean;
  routinesFailure: ApiFailure | null;
  onReloadRoutines: () => void;
  wakeups: BotWakeup[];
  wakeupsLoading: boolean;
  wakeupsFailure: ApiFailure | null;
  onReloadWakeups: () => void;
  onMutated: () => void;
  onOpenRun?: (runId: string) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const { toast } = useToast();
  const workspaceId = config.workspaceId ?? "";

  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<Workflow | null>(null);
  const [deleting, setDeleting] = useState<Workflow | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [deleteFailure, setDeleteFailure] = useState<ApiFailure | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [wakeupFilter, setWakeupFilter] = useState<WakeupFilterTab>("all");

  const showError = (error: unknown) => {
    const failure = error instanceof ApiFailure ? error : null;
    const reason = failure ? errorReasonKey(failure.code, failure.details?.reason) : null;
    toast({ message: t(reason ?? failure?.messageKey ?? "error.internal_error"), tone: "error" });
  };

  const toggleRoutine = async (routine: Workflow, enabled: boolean) => {
    if (!workspaceId || busyId) return;
    setBusyId(routine.id);
    try {
      await updateWorkflow(
        config,
        workspaceId,
        routine.id,
        {
          work_group_id: routine.work_group_id ?? "",
          bot_agent_id: routine.bot_agent_id || agent.id,
          target_topic_id: routine.target_topic_id || homeTopicId || "",
          silent_on_no_reply: routine.silent_on_no_reply ?? true,
          slot_id: routine.slot_id ?? "",
          name: routine.name,
          description: routine.description,
          icon: routine.icon,
          color: routine.color,
          enabled,
          hide_topic: routine.hide_topic ?? true,
          trigger: routine.trigger,
          steps: routine.steps,
        },
        routine.version,
      );
      onReloadRoutines();
      onMutated();
    } catch (error) {
      showError(error);
    } finally {
      setBusyId(null);
    }
  };

  const triggerNow = async (routine: Workflow) => {
    if (!workspaceId || busyId) return;
    setBusyId(routine.id);
    try {
      await runWorkflow(config, workspaceId, routine.id);
      toast({ message: t("bot.routines.runToast") });
      onReloadRoutines();
      onReloadWakeups();
      onMutated();
    } catch (error) {
      showError(error);
    } finally {
      setBusyId(null);
    }
  };

  const confirmDelete = async () => {
    if (!deleting || !workspaceId || deleteBusy) return;
    setDeleteBusy(true);
    setDeleteFailure(null);
    try {
      await deleteWorkflow(config, workspaceId, deleting.id);
      toast({ message: t("bot.routines.deleted") });
      setDeleting(null);
      onReloadRoutines();
      onMutated();
    } catch (error) {
      setDeleteFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setDeleteBusy(false);
    }
  };

  const silentCount = useMemo(() => wakeups.filter((item) => item.status === "silent").length, [wakeups]);
  const skippedCount = useMemo(() => wakeups.filter((item) => isSkippedWakeup(item.status)).length, [wakeups]);

  const visibleWakeups = useMemo(() => {
    if (wakeupFilter === "silent") return wakeups.filter((item) => item.status === "silent");
    if (wakeupFilter === "skipped") return wakeups.filter((item) => isSkippedWakeup(item.status));
    return wakeups;
  }, [wakeups, wakeupFilter]);

  return (
    <div className="flex flex-col gap-5">
      <section className="flex flex-col gap-2">
        <div className="flex items-center justify-between gap-2">
          <h3 className="m-0 text-micro font-semibold uppercase tracking-wide text-ink-3">
            {t("bot.routines.title")}
          </h3>
          {canManageAutomation ? (
            <Button
              size="sm"
              variant="ghost"
              className="h-7 gap-1 px-2 text-micro text-ink-2 hover:text-ink"
              onClick={() => {
                setEditing(null);
                setDialogOpen(true);
              }}
            >
              <Plus className="h-3.5 w-3.5" aria-hidden="true" />
              {t("bot.routines.new")}
            </Button>
          ) : null}
        </div>

        {routinesFailure ? <ErrorNotice failure={routinesFailure} onRetry={onReloadRoutines} /> : null}

        {routinesLoading && routines.length === 0 ? (
          <div className="space-y-2">
            <div className="h-14 animate-pulse rounded-[12px] bg-surface-3/60" />
            <div className="h-14 animate-pulse rounded-[12px] bg-surface-3/40" />
          </div>
        ) : routines.length === 0 ? (
          <div className="rounded-[12px] border border-dashed border-line bg-surface/50 px-3 py-5 text-center text-tiny text-ink-4">
            {t("bot.routines.empty")}
          </div>
        ) : (
          <div className="flex flex-col gap-1.5">
            {routines.map((routine) => {
              const busy = busyId === routine.id;
              return (
                <div
                  key={routine.id}
                  className={cn(
                    "group flex items-start gap-2.5 rounded-[12px] border border-line-soft bg-surface px-3 py-2.5 transition-colors hover:border-line",
                    !routine.enabled && "opacity-70",
                  )}
                >
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5">
                      <span className="truncate text-small font-medium text-ink">{routine.name}</span>
                      {routine.slot_id ? (
                        <span className="flex-none rounded-xs bg-surface-2 px-1 py-0.5 font-mono text-[10px] text-ink-3">
                          {routine.slot_id}
                        </span>
                      ) : null}
                    </div>
                    <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-micro text-ink-3 tabular-nums">
                      <span className="truncate">{triggerLabel(routine.trigger, t, format.dateTime)}</span>
                      {routine.enabled && routine.next_run_at ? (
                        <span title={format.dateTime(routine.next_run_at)} className="text-ink-4">
                          · {format.relative(routine.next_run_at)}
                        </span>
                      ) : null}
                    </div>
                  </div>

                  <div className="flex flex-none items-center gap-1 pt-0.5">
                    {canManageAutomation ? (
                      <>
                        <span className="inline-flex items-center gap-0.5 desk:hidden desk:group-hover:inline-flex desk:group-focus-within:inline-flex">
                          <Button
                            size="icon-xs"
                            variant="ghost"
                            disabled={busy}
                            aria-label={t("common.edit")}
                            title={t("common.edit")}
                            onClick={() => {
                              setEditing(routine);
                              setDialogOpen(true);
                            }}
                          >
                            <Pencil className="h-3 w-3" aria-hidden="true" />
                          </Button>
                          <Button
                            size="icon-xs"
                            variant="ghost"
                            disabled={busy}
                            aria-label={t("common.delete")}
                            title={t("common.delete")}
                            className="text-ink-3 hover:text-err"
                            onClick={() => {
                              setDeleteFailure(null);
                              setDeleting(routine);
                            }}
                          >
                            <Trash2 className="h-3 w-3" aria-hidden="true" />
                          </Button>
                        </span>
                        <Button
                          size="icon-xs"
                          variant="ghost"
                          disabled={busy}
                          aria-label={t("bot.routines.runNow")}
                          title={t("bot.routines.runNow")}
                          onClick={() => void triggerNow(routine)}
                        >
                          <Play className="h-3 w-3" aria-hidden="true" />
                        </Button>
                        <Switch
                          checked={routine.enabled}
                          disabled={busy}
                          aria-label={routine.name}
                          onCheckedChange={(checked) => void toggleRoutine(routine, checked)}
                          className="ml-0.5 scale-90"
                        />
                      </>
                    ) : null}
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </section>

      <section className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 className="m-0 text-micro font-semibold uppercase tracking-wide text-ink-3">
            {t("bot.wakeups.title")}
          </h3>
          {silentCount > 0 || skippedCount > 0 ? (
            <div className="flex items-center gap-1" role="group" aria-label={t("bot.wakeups.title")}>
              {(
                [
                  { key: "all", label: t("bot.wakeups.filter.all"), count: wakeups.length },
                  ...(silentCount > 0
                    ? [{ key: "silent" as const, label: t("bot.wakeups.filter.silent"), count: silentCount }]
                    : []),
                  ...(skippedCount > 0
                    ? [{ key: "skipped" as const, label: t("bot.wakeups.filter.skipped"), count: skippedCount }]
                    : []),
                ] as const
              ).map((item) => (
                <button
                  key={item.key}
                  type="button"
                  aria-pressed={wakeupFilter === item.key}
                  onClick={() => setWakeupFilter(item.key)}
                  className={cn(
                    "inline-flex h-5 items-center gap-1 rounded-pill px-2 text-[11px] tabular-nums transition-colors",
                    wakeupFilter === item.key
                      ? "bg-surface-3 font-medium text-ink"
                      : "text-ink-4 hover:text-ink-2",
                  )}
                >
                  <span>{item.label}</span>
                  {item.key !== "all" ? <span>{item.count}</span> : null}
                </button>
              ))}
            </div>
          ) : null}
        </div>

        {wakeupsFailure ? <ErrorNotice failure={wakeupsFailure} onRetry={onReloadWakeups} /> : null}

        {wakeupsLoading && wakeups.length === 0 ? (
          <div className="space-y-1.5">
            <div className="h-10 animate-pulse rounded-[10px] bg-surface-3/50" />
            <div className="h-10 animate-pulse rounded-[10px] bg-surface-3/35" />
          </div>
        ) : visibleWakeups.length === 0 ? (
          <div className="rounded-[12px] border border-dashed border-line bg-surface/50 px-3 py-4 text-center text-tiny text-ink-4">
            {t("bot.wakeups.empty")}
          </div>
        ) : (
          <ol className="m-0 flex list-none flex-col gap-1 p-0">
            {visibleWakeups.map((item) => {
              const style = wakeupStatusStyle(item.status);
              const timestamp = item.finished_at ?? item.scheduled_at ?? item.created_at;
              const clickable = Boolean(item.run_id && onOpenRun);
              const content = (
                <>
                  <span className="mt-0.5 flex-none text-ink-4">{sourceIcon(item.source)}</span>
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5">
                      <span className="text-micro font-medium text-ink">
                        {t(`bot.wakeups.source.${item.source}`)}
                      </span>
                      <span
                        className={cn(
                          "inline-flex items-center gap-1 rounded-pill px-1.5 py-0.5 text-[10px] font-medium leading-none",
                          style.chip,
                        )}
                      >
                        <StatusDot tone={style.dot} className="h-1.5 w-1.5" aria-hidden="true" />
                        {t(`bot.wakeups.status.${item.status}`)}
                      </span>
                      <span
                        className="ml-auto flex-none text-[11px] text-ink-4 tabular-nums"
                        title={format.dateTime(timestamp)}
                      >
                        {format.relative(timestamp)}
                      </span>
                    </div>
                    {item.prompt || item.reason ? (
                      <p className="m-0 mt-0.5 truncate text-micro text-ink-3">{item.prompt || item.reason}</p>
                    ) : null}
                  </div>
                </>
              );

              return (
                <li key={item.id}>
                  {clickable ? (
                    <button
                      type="button"
                      onClick={() => onOpenRun?.(item.run_id!)}
                      title={t("bot.wakeups.openRun")}
                      className="flex w-full items-start gap-2 rounded-[10px] px-2.5 py-2 text-left transition-colors hover:bg-surface focus-visible:outline-none focus-visible:shadow-ring"
                    >
                      {content}
                    </button>
                  ) : (
                    <div className="flex items-start gap-2 rounded-[10px] px-2.5 py-2">{content}</div>
                  )}
                </li>
              );
            })}
          </ol>
        )}
      </section>

      <BotRoutineDialog
        open={dialogOpen}
        config={config}
        agent={agent}
        homeTopicId={homeTopicId}
        editing={editing}
        onClose={() => setDialogOpen(false)}
        onSaved={() => {
          onReloadRoutines();
          onMutated();
        }}
      />

      <ConfirmDialog
        open={Boolean(deleting)}
        onClose={() => setDeleting(null)}
        title={t("bot.routines.deleteTitle")}
        body={t("bot.routines.deleteBody", { name: deleting?.name ?? "" })}
        confirmLabel={t("common.delete")}
        danger
        busy={deleteBusy}
        failure={deleteFailure}
        onConfirm={() => void confirmDelete()}
      />
    </div>
  );
}
