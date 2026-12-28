import { useMemo, useState } from "react";
import {
  BellRing,
  Check,
  Clock3,
  Copy,
  HeartPulse,
  KeyRound,
  MoreHorizontal,
  Pencil,
  Play,
  Plus,
  Radar,
  Repeat2,
  Send,
  Trash2,
  Webhook,
  Zap,
} from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { triggerLabel } from "@/components/automations/TriggerPopover";
import { BotRoutineDialog } from "@/components/bot/BotRoutineDialog";
import { BotWatcherDialog } from "@/components/bot/BotWatcherDialog";
import { BotWebhookDialog, resolveWebhookUrl } from "@/components/bot/BotWebhookDialog";
import { copyTextToClipboard } from "@/lib/clipboard";
import { ConfirmDialog } from "@/components/settings/shared";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { StatusDot } from "@/components/ui/pill";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import {
  deleteBotWatcher,
  deleteBotWebhook,
  formatWatcherInterval,
  isSkippedWakeup,
  rotateBotWebhookSecret,
  runBotWatcher,
  testBotWebhook,
  updateBotWatcher,
  updateBotWebhook,
  type BotWakeup,
  type BotWakeupSource,
  type BotWakeupStatus,
  type BotWatcher,
  type BotWebhook,
  type BotWebhookWithSecret,
} from "@/lib/bot";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { useFormat } from "@/lib/useFormat";
import { deleteWorkflow, runWorkflow, updateWorkflow, type Workflow } from "@/lib/workflows";

type TriggerFilterTab = "all" | "routine" | "watcher" | "webhook";
type WakeupFilterTab = "all" | "silent" | "skipped";

type DeleteTarget =
  | { kind: "routine"; item: Workflow }
  | { kind: "watcher"; item: BotWatcher }
  | { kind: "webhook"; item: BotWebhook };

function sourceIcon(source: BotWakeupSource) {
  switch (source) {
    case "routine":
      return <Repeat2 className="h-3.5 w-3.5" aria-hidden="true" />;
    case "watcher":
      return <Radar className="h-3.5 w-3.5" aria-hidden="true" />;
    case "webhook":
      return <Webhook className="h-3.5 w-3.5" aria-hidden="true" />;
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
    case "skipped_unchanged":
    case "skipped_filtered":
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
 * Right-panel tab presenting all Bot triggers uniformly (schedules, zero-token watchers,
 * signed inbound webhooks) above the recent wakeup timeline.
 */
export function BotRoutinesTab({
  config,
  agent,
  homeTopicId,
  canManageAutomation,
  canManageBot = false,
  routines,
  routinesLoading,
  routinesFailure,
  onReloadRoutines,
  watchers = [],
  watchersLoading = false,
  watchersFailure = null,
  onReloadWatchers,
  webhooks = [],
  webhooksLoading = false,
  webhooksFailure = null,
  onReloadWebhooks,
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
  canManageBot?: boolean;
  routines: Workflow[];
  routinesLoading: boolean;
  routinesFailure: ApiFailure | null;
  onReloadRoutines: () => void;
  watchers?: BotWatcher[];
  watchersLoading?: boolean;
  watchersFailure?: ApiFailure | null;
  onReloadWatchers?: () => void;
  webhooks?: BotWebhook[];
  webhooksLoading?: boolean;
  webhooksFailure?: ApiFailure | null;
  onReloadWebhooks?: () => void;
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

  const [triggerTab, setTriggerTab] = useState<TriggerFilterTab>("all");
  const [routineDialogOpen, setRoutineDialogOpen] = useState(false);
  const [editingRoutine, setEditingRoutine] = useState<Workflow | null>(null);
  const [watcherDialogOpen, setWatcherDialogOpen] = useState(false);
  const [editingWatcher, setEditingWatcher] = useState<BotWatcher | null>(null);
  const [webhookDialogOpen, setWebhookDialogOpen] = useState(false);
  const [editingWebhook, setEditingWebhook] = useState<BotWebhook | null>(null);
  const [revealedWebhook, setRevealedWebhook] = useState<BotWebhookWithSecret | null>(null);
  const [rotatingWebhook, setRotatingWebhook] = useState<BotWebhook | null>(null);
  const [rotateBusy, setRotateBusy] = useState(false);
  const [rotateFailure, setRotateFailure] = useState<ApiFailure | null>(null);
  const [deleting, setDeleting] = useState<DeleteTarget | null>(null);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [deleteFailure, setDeleteFailure] = useState<ApiFailure | null>(null);
  const [busyId, setBusyId] = useState<string | null>(null);
  const [copiedWebhookId, setCopiedWebhookId] = useState<string | null>(null);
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

  const triggerRoutineNow = async (routine: Workflow) => {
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

  const toggleWatcher = async (watcher: BotWatcher, enabled: boolean) => {
    if (!workspaceId || busyId) return;
    setBusyId(watcher.id);
    try {
      await updateBotWatcher(config, workspaceId, agent.id, watcher.id, { enabled }, watcher.version);
      onReloadWatchers?.();
      onMutated();
    } catch (error) {
      showError(error);
    } finally {
      setBusyId(null);
    }
  };

  const checkWatcherNow = async (watcher: BotWatcher) => {
    if (!workspaceId || busyId) return;
    setBusyId(watcher.id);
    try {
      const res = await runBotWatcher(config, workspaceId, agent.id, watcher.id);
      if (res.status === "dispatched") {
        toast({ message: t("bot.watchers.dispatched") });
      } else if (res.status === "skipped_unchanged") {
        toast({ message: t("bot.watchers.unchanged") });
      } else if (res.status === "skipped_filtered") {
        toast({ message: t("bot.watchers.filtered") });
      } else if (res.status === "error") {
        toast({ message: t("bot.watchers.checkError", { error: res.error ?? "" }), tone: "error" });
      } else {
        toast({ message: t("bot.watchers.triggered") });
      }
      onReloadWatchers?.();
      onReloadWakeups();
      onMutated();
    } catch (error) {
      showError(error);
    } finally {
      setBusyId(null);
    }
  };

  const toggleWebhook = async (webhook: BotWebhook, enabled: boolean) => {
    if (!workspaceId || busyId) return;
    setBusyId(webhook.id);
    try {
      await updateBotWebhook(config, workspaceId, agent.id, webhook.id, { enabled }, webhook.version);
      onReloadWebhooks?.();
      onMutated();
    } catch (error) {
      showError(error);
    } finally {
      setBusyId(null);
    }
  };

  const copyWebhookUrl = async (webhook: BotWebhook) => {
    const fullUrl = resolveWebhookUrl(config, webhook);
    if (!fullUrl) return;
    const ok = await copyTextToClipboard(fullUrl);
    if (!ok) {
      toast({ message: t("common.copyFailed"), tone: "error" });
      return;
    }
    setCopiedWebhookId(webhook.id);
    toast({ message: t("bot.webhooks.copied") });
    window.setTimeout(() => {
      setCopiedWebhookId((cur) => (cur === webhook.id ? null : cur));
    }, 1800);
  };

  const sendWebhookTest = async (webhook: BotWebhook) => {
    if (!workspaceId || busyId) return;
    setBusyId(webhook.id);
    try {
      const res = await testBotWebhook(config, workspaceId, agent.id, webhook.id);
      if (res.status === "queued") {
        toast({ message: t("bot.webhooks.testQueued") });
      } else if (res.status === "skipped_filtered") {
        toast({ message: t("bot.webhooks.testFiltered") });
      } else {
        toast({ message: t("bot.webhooks.testDone", { status: res.status }) });
      }
      onReloadWebhooks?.();
      onReloadWakeups();
      onMutated();
    } catch (error) {
      showError(error);
    } finally {
      setBusyId(null);
    }
  };

  const confirmRotateSecret = async () => {
    if (!rotatingWebhook || !workspaceId || rotateBusy) return;
    setRotateBusy(true);
    setRotateFailure(null);
    try {
      const rotated = await rotateBotWebhookSecret(config, workspaceId, agent.id, rotatingWebhook.id);
      toast({ message: t("bot.webhooks.rotated") });
      setRotatingWebhook(null);
      setEditingWebhook(null);
      setRevealedWebhook(rotated);
      setWebhookDialogOpen(true);
      onReloadWebhooks?.();
      onMutated();
    } catch (error) {
      setRotateFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setRotateBusy(false);
    }
  };

  const confirmDelete = async () => {
    if (!deleting || !workspaceId || deleteBusy) return;
    setDeleteBusy(true);
    setDeleteFailure(null);
    try {
      if (deleting.kind === "routine") {
        await deleteWorkflow(config, workspaceId, deleting.item.id);
        toast({ message: t("bot.routines.deleted") });
        onReloadRoutines();
      } else if (deleting.kind === "watcher") {
        await deleteBotWatcher(config, workspaceId, agent.id, deleting.item.id);
        toast({ message: t("bot.watchers.deleted") });
        onReloadWatchers?.();
      } else {
        await deleteBotWebhook(config, workspaceId, agent.id, deleting.item.id);
        toast({ message: t("bot.webhooks.deleted") });
        onReloadWebhooks?.();
      }
      setDeleting(null);
      onMutated();
    } catch (error) {
      setDeleteFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setDeleteBusy(false);
    }
  };

  const totalZeroTokenSkips = useMemo(() => {
    const watcherSkips = watchers.reduce((sum, w) => sum + w.skip_unchanged_count + w.skip_filtered_count, 0);
    const webhookSkips = webhooks.reduce((sum, wh) => sum + wh.skip_filtered_count, 0);
    return watcherSkips + webhookSkips;
  }, [watchers, webhooks]);

  const showRoutines = triggerTab === "all" || triggerTab === "routine";
  const showWatchers = triggerTab === "all" || triggerTab === "watcher";
  const showWebhooks = triggerTab === "all" || triggerTab === "webhook";
  const visibleCount =
    (showRoutines ? routines.length : 0) +
    (showWatchers ? watchers.length : 0) +
    (showWebhooks ? webhooks.length : 0);
  const triggersLoading =
    (showRoutines && routinesLoading) ||
    (showWatchers && watchersLoading) ||
    (showWebhooks && webhooksLoading);

  const silentCount = useMemo(() => wakeups.filter((item) => item.status === "silent").length, [wakeups]);
  const skippedCount = useMemo(() => wakeups.filter((item) => isSkippedWakeup(item.status)).length, [wakeups]);

  const visibleWakeups = useMemo(() => {
    if (wakeupFilter === "silent") return wakeups.filter((item) => item.status === "silent");
    if (wakeupFilter === "skipped") return wakeups.filter((item) => isSkippedWakeup(item.status));
    return wakeups;
  }, [wakeups, wakeupFilter]);

  const openNewRoutine = () => {
    setEditingRoutine(null);
    setRoutineDialogOpen(true);
  };
  const openNewWatcher = () => {
    setEditingWatcher(null);
    setWatcherDialogOpen(true);
  };
  const openNewWebhook = () => {
    setEditingWebhook(null);
    setRevealedWebhook(null);
    setWebhookDialogOpen(true);
  };

  const renderNewTriggerButton = () => {
    if (triggerTab === "routine") {
      if (!canManageAutomation) return null;
      return (
        <Button size="sm" variant="ghost" className="h-7 gap-1 px-2 text-micro text-ink-2 hover:text-ink" onClick={openNewRoutine}>
          <Plus className="h-3.5 w-3.5" aria-hidden="true" />
          {t("bot.routines.new")}
        </Button>
      );
    }
    if (triggerTab === "watcher") {
      if (!canManageBot) return null;
      return (
        <Button size="sm" variant="ghost" className="h-7 gap-1 px-2 text-micro text-ink-2 hover:text-ink" onClick={openNewWatcher}>
          <Plus className="h-3.5 w-3.5" aria-hidden="true" />
          {t("bot.routines.new")}
        </Button>
      );
    }
    if (triggerTab === "webhook") {
      if (!canManageBot) return null;
      return (
        <Button size="sm" variant="ghost" className="h-7 gap-1 px-2 text-micro text-ink-2 hover:text-ink" onClick={openNewWebhook}>
          <Plus className="h-3.5 w-3.5" aria-hidden="true" />
          {t("bot.routines.new")}
        </Button>
      );
    }
    if (!canManageAutomation && !canManageBot) return null;
    if (canManageAutomation && !canManageBot) {
      return (
        <Button size="sm" variant="ghost" className="h-7 gap-1 px-2 text-micro text-ink-2 hover:text-ink" onClick={openNewRoutine}>
          <Plus className="h-3.5 w-3.5" aria-hidden="true" />
          {t("bot.routines.new")}
        </Button>
      );
    }
    return (
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button size="sm" variant="ghost" className="h-7 gap-1 px-2 text-micro text-ink-2 hover:text-ink">
            <Plus className="h-3.5 w-3.5" aria-hidden="true" />
            {t("bot.routines.new")}
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="min-w-[148px]">
          {canManageAutomation ? (
            <DropdownMenuItem onSelect={openNewRoutine}>
              <Repeat2 className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
              {t("bot.triggers.newRoutine")}
            </DropdownMenuItem>
          ) : null}
          {canManageBot ? (
            <>
              <DropdownMenuItem onSelect={openNewWatcher}>
                <Radar className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
                {t("bot.triggers.newWatcher")}
              </DropdownMenuItem>
              <DropdownMenuItem onSelect={openNewWebhook}>
                <Webhook className="h-3.5 w-3.5 text-ink-3" aria-hidden="true" />
                {t("bot.triggers.newWebhook")}
              </DropdownMenuItem>
            </>
          ) : null}
        </DropdownMenuContent>
      </DropdownMenu>
    );
  };

  const deleteDialogMeta = deleting
    ? deleting.kind === "routine"
      ? {
          title: t("bot.routines.deleteTitle"),
          body: t("bot.routines.deleteBody", { name: deleting.item.name }),
        }
      : deleting.kind === "watcher"
        ? {
            title: t("bot.watchers.deleteTitle"),
            body: t("bot.watchers.deleteBody", { name: deleting.item.name }),
          }
        : {
            title: t("bot.webhooks.deleteTitle"),
            body: t("bot.webhooks.deleteBody", { name: deleting.item.name }),
          }
    : { title: "", body: "" };

  const emptyMessage =
    triggerTab === "routine"
      ? t("bot.routines.empty")
      : triggerTab === "watcher"
        ? t("bot.watchers.empty")
        : triggerTab === "webhook"
          ? t("bot.webhooks.empty")
          : canManageBot || watchers.length > 0 || webhooks.length > 0
            ? t("bot.triggers.empty")
            : t("bot.routines.empty");

  const showFilterTabs = canManageBot || watchers.length > 0 || webhooks.length > 0;

  return (
    <div className="flex flex-col gap-5">
      <section className="flex flex-col gap-2">
        <div className="flex items-center justify-between gap-2">
          <div className="flex min-w-0 items-center gap-2">
            <h3 className="m-0 text-micro font-semibold uppercase tracking-wide text-ink-3">
              {showFilterTabs ? t("bot.triggers.title") : t("bot.routines.title")}
            </h3>
            {totalZeroTokenSkips > 0 ? (
              <span className="inline-flex items-center rounded-pill bg-surface-3 px-1.5 py-0.5 font-mono text-[10px] leading-none text-ink-3 tabular-nums">
                {t("bot.triggers.zeroTokenSkips", { count: totalZeroTokenSkips })}
              </span>
            ) : null}
          </div>
          {renderNewTriggerButton()}
        </div>

        {showFilterTabs ? (
          <div
            className="grid grid-cols-4 gap-0.5 rounded-[10px] bg-surface-3/80 p-0.5"
            role="group"
            aria-label={t("bot.triggers.title")}
          >
            {(
              [
                { key: "all", label: t("bot.triggers.all"), count: routines.length + watchers.length + webhooks.length },
                { key: "routine", label: t("bot.triggers.routine"), count: routines.length },
                { key: "watcher", label: t("bot.triggers.watcher"), count: watchers.length },
                { key: "webhook", label: t("bot.triggers.webhook"), count: webhooks.length },
              ] as const
            ).map((item) => (
              <button
                key={item.key}
                type="button"
                aria-pressed={triggerTab === item.key}
                onClick={() => setTriggerTab(item.key)}
                className={cn(
                  "inline-flex h-6 items-center justify-center gap-1 rounded-[8px] px-1.5 text-[11px] tabular-nums transition-colors",
                  triggerTab === item.key
                    ? "bg-surface font-medium text-ink shadow-xs"
                    : "text-ink-3 hover:text-ink",
                )}
              >
                <span className="truncate">{item.label}</span>
                {item.key !== "all" && item.count > 0 ? (
                  <span className="font-mono text-[10px] text-ink-4">{item.count}</span>
                ) : null}
              </button>
            ))}
          </div>
        ) : null}

        {showRoutines && routinesFailure ? <ErrorNotice failure={routinesFailure} onRetry={onReloadRoutines} /> : null}
        {showWatchers && watchersFailure ? <ErrorNotice failure={watchersFailure} onRetry={onReloadWatchers} /> : null}
        {showWebhooks && webhooksFailure ? <ErrorNotice failure={webhooksFailure} onRetry={onReloadWebhooks} /> : null}

        {triggersLoading && visibleCount === 0 ? (
          <div className="space-y-2">
            <div className="h-14 animate-pulse rounded-[12px] bg-surface-3/60" />
            <div className="h-14 animate-pulse rounded-[12px] bg-surface-3/40" />
          </div>
        ) : visibleCount === 0 ? (
          <div className="rounded-[12px] border border-dashed border-line bg-surface/50 px-3 py-5 text-center text-tiny text-ink-4">
            {emptyMessage}
          </div>
        ) : (
          <div className="flex flex-col gap-1.5">
            {showRoutines
              ? routines.map((routine) => {
                  const busy = busyId === routine.id;
                  return (
                    <div
                      key={`routine-${routine.id}`}
                      className={cn(
                        "group flex items-start gap-2.5 rounded-[12px] border border-line-soft bg-surface px-3 py-2.5 transition-colors hover:border-line",
                        !routine.enabled && "opacity-70",
                      )}
                    >
                      <Repeat2 className="mt-0.5 h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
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
                                  setEditingRoutine(routine);
                                  setRoutineDialogOpen(true);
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
                                  setDeleting({ kind: "routine", item: routine });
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
                              onClick={() => void triggerRoutineNow(routine)}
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
                })
              : null}

            {showWatchers
              ? watchers.map((watcher) => {
                  const busy = busyId === watcher.id;
                  const skipped = watcher.skip_unchanged_count + watcher.skip_filtered_count;
                  return (
                    <div
                      key={`watcher-${watcher.id}`}
                      className={cn(
                        "group flex items-start gap-2.5 rounded-[12px] border border-line-soft bg-surface px-3 py-2.5 transition-colors hover:border-line",
                        !watcher.enabled && "opacity-70",
                      )}
                    >
                      <Radar className="mt-0.5 h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-1.5">
                          <span className="truncate text-small font-medium text-ink">{watcher.name}</span>
                          <span className="flex-none rounded-xs bg-surface-2 px-1 py-0.5 font-mono text-[10px] leading-none text-ink-3">
                            {t(`bot.watchers.kindBadge.${watcher.kind}`)}
                          </span>
                          {watcher.slot_id ? (
                            <span className="flex-none rounded-xs bg-surface-2 px-1 py-0.5 font-mono text-[10px] leading-none text-ink-3">
                              {watcher.slot_id}
                            </span>
                          ) : null}
                          {watcher.last_error ? (
                            <span title={watcher.last_error} className="flex-none">
                              <StatusDot tone="err" className="h-1.5 w-1.5" aria-label={watcher.last_error} />
                            </span>
                          ) : null}
                        </div>
                        <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-micro text-ink-3 tabular-nums">
                          <span className="font-mono">{formatWatcherInterval(watcher.interval_minutes)}</span>
                          {watcher.last_checked_at || skipped > 0 ? (
                            <span className="inline-flex items-center gap-1.5 whitespace-nowrap text-ink-4">
                              {watcher.last_checked_at ? (
                                <span title={format.dateTime(watcher.last_checked_at)}>
                                  {format.relative(watcher.last_checked_at)}
                                </span>
                              ) : null}
                              {watcher.last_checked_at && skipped > 0 ? <span aria-hidden="true">·</span> : null}
                              {skipped > 0 ? (
                                <span>{t("bot.triggers.skippedCount", { count: skipped })}</span>
                              ) : null}
                            </span>
                          ) : null}
                        </div>
                      </div>

                      <div className="flex flex-none items-center gap-1 pt-0.5">
                        {canManageBot ? (
                          <>
                            <Button
                              size="icon-xs"
                              variant="ghost"
                              disabled={busy}
                              aria-label={t("bot.watchers.checkNow")}
                              title={t("bot.watchers.checkNow")}
                              onClick={() => void checkWatcherNow(watcher)}
                            >
                              <Play className="h-3 w-3" aria-hidden="true" />
                            </Button>
                            <DropdownMenu>
                              <DropdownMenuTrigger asChild>
                                <Button
                                  size="icon-xs"
                                  variant="ghost"
                                  disabled={busy}
                                  aria-label={t("common.more")}
                                  title={t("common.more")}
                                >
                                  <MoreHorizontal className="h-3 w-3" aria-hidden="true" />
                                </Button>
                              </DropdownMenuTrigger>
                              <DropdownMenuContent align="end">
                                <DropdownMenuItem
                                  onSelect={() => {
                                    setEditingWatcher(watcher);
                                    setWatcherDialogOpen(true);
                                  }}
                                >
                                  <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
                                  {t("common.edit")}
                                </DropdownMenuItem>
                                <DropdownMenuItem
                                  className="text-err focus:text-err"
                                  onSelect={() => {
                                    setDeleteFailure(null);
                                    setDeleting({ kind: "watcher", item: watcher });
                                  }}
                                >
                                  <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                                  {t("common.delete")}
                                </DropdownMenuItem>
                              </DropdownMenuContent>
                            </DropdownMenu>
                            <Switch
                              checked={watcher.enabled}
                              disabled={busy}
                              aria-label={watcher.name}
                              onCheckedChange={(checked) => void toggleWatcher(watcher, checked)}
                              className="ml-0.5 scale-90"
                            />
                          </>
                        ) : null}
                      </div>
                    </div>
                  );
                })
              : null}

            {showWebhooks
              ? webhooks.map((webhook) => {
                  const busy = busyId === webhook.id;
                  const eventSummary =
                    webhook.event_types.length === 0
                      ? t("bot.webhooks.anyEvent")
                      : webhook.event_types.length === 1
                        ? webhook.event_types[0]
                        : `${webhook.event_types[0]} +${webhook.event_types.length - 1}`;
                  const hasUrl = Boolean(webhook.webhook_url || webhook.ingest_path);
                  return (
                    <div
                      key={`webhook-${webhook.id}`}
                      className={cn(
                        "group flex items-start gap-2.5 rounded-[12px] border border-line-soft bg-surface px-3 py-2.5 transition-colors hover:border-line",
                        !webhook.enabled && "opacity-70",
                      )}
                    >
                      <Webhook className="mt-0.5 h-3.5 w-3.5 flex-none text-terra-600" aria-hidden="true" />
                      <div className="min-w-0 flex-1">
                        <div className="flex items-center gap-1.5">
                          <span className="truncate text-small font-medium text-ink">{webhook.name}</span>
                          <span className="flex-none rounded-xs bg-surface-2 px-1 py-0.5 font-mono text-[10px] leading-none text-ink-3 tabular-nums">
                            v{webhook.secret_version}
                          </span>
                          {webhook.slot_id ? (
                            <span className="flex-none rounded-xs bg-surface-2 px-1 py-0.5 font-mono text-[10px] leading-none text-ink-3">
                              {webhook.slot_id}
                            </span>
                          ) : null}
                        </div>
                        <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-micro text-ink-3 tabular-nums">
                          <span
                            className="max-w-full truncate font-mono"
                            title={webhook.event_types.length > 0 ? webhook.event_types.join(", ") : undefined}
                          >
                            {eventSummary}
                          </span>
                          {webhook.last_received_at || webhook.skip_filtered_count > 0 ? (
                            <span className="inline-flex items-center gap-1.5 whitespace-nowrap text-ink-4">
                              {webhook.last_received_at ? (
                                <span title={format.dateTime(webhook.last_received_at)}>
                                  {format.relative(webhook.last_received_at)}
                                </span>
                              ) : null}
                              {webhook.last_received_at && webhook.skip_filtered_count > 0 ? (
                                <span aria-hidden="true">·</span>
                              ) : null}
                              {webhook.skip_filtered_count > 0 ? (
                                <span>{t("bot.triggers.skippedCount", { count: webhook.skip_filtered_count })}</span>
                              ) : null}
                            </span>
                          ) : null}
                        </div>
                      </div>

                      <div className="flex flex-none items-center gap-1 pt-0.5">
                        {canManageBot ? (
                          <>
                            {hasUrl ? (
                              <Button
                                size="icon-xs"
                                variant="ghost"
                                disabled={busy}
                                aria-label={t("bot.webhooks.copyUrl")}
                                title={t("bot.webhooks.copyUrl")}
                                onClick={() => void copyWebhookUrl(webhook)}
                              >
                                {copiedWebhookId === webhook.id ? (
                                  <Check className="h-3 w-3 text-brand-500" aria-hidden="true" />
                                ) : (
                                  <Copy className="h-3 w-3" aria-hidden="true" />
                                )}
                              </Button>
                            ) : null}
                            <Button
                              size="icon-xs"
                              variant="ghost"
                              disabled={busy || !webhook.enabled}
                              aria-label={t("bot.webhooks.sendTest")}
                              title={t("bot.webhooks.sendTest")}
                              onClick={() => void sendWebhookTest(webhook)}
                            >
                              <Send className="h-3 w-3" aria-hidden="true" />
                            </Button>
                            <DropdownMenu>
                              <DropdownMenuTrigger asChild>
                                <Button
                                  size="icon-xs"
                                  variant="ghost"
                                  disabled={busy}
                                  aria-label={t("common.more")}
                                  title={t("common.more")}
                                >
                                  <MoreHorizontal className="h-3 w-3" aria-hidden="true" />
                                </Button>
                              </DropdownMenuTrigger>
                              <DropdownMenuContent align="end">
                                <DropdownMenuItem
                                  onSelect={() => {
                                    setRevealedWebhook(null);
                                    setEditingWebhook(webhook);
                                    setWebhookDialogOpen(true);
                                  }}
                                >
                                  <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
                                  {t("common.edit")}
                                </DropdownMenuItem>
                                <DropdownMenuItem
                                  onSelect={() => {
                                    setRotateFailure(null);
                                    setRotatingWebhook(webhook);
                                  }}
                                >
                                  <KeyRound className="h-3.5 w-3.5" aria-hidden="true" />
                                  {t("bot.webhooks.rotateAction")}
                                </DropdownMenuItem>
                                <DropdownMenuItem
                                  className="text-err focus:text-err"
                                  onSelect={() => {
                                    setDeleteFailure(null);
                                    setDeleting({ kind: "webhook", item: webhook });
                                  }}
                                >
                                  <Trash2 className="h-3.5 w-3.5" aria-hidden="true" />
                                  {t("common.delete")}
                                </DropdownMenuItem>
                              </DropdownMenuContent>
                            </DropdownMenu>
                            <Switch
                              checked={webhook.enabled}
                              disabled={busy}
                              aria-label={webhook.name}
                              onCheckedChange={(checked) => void toggleWebhook(webhook, checked)}
                              className="ml-0.5 scale-90"
                            />
                          </>
                        ) : null}
                      </div>
                    </div>
                  );
                })
              : null}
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
        open={routineDialogOpen}
        config={config}
        agent={agent}
        homeTopicId={homeTopicId}
        editing={editingRoutine}
        onClose={() => setRoutineDialogOpen(false)}
        onSaved={() => {
          onReloadRoutines();
          onMutated();
        }}
      />

      <BotWatcherDialog
        open={watcherDialogOpen}
        config={config}
        agent={agent}
        editing={editingWatcher}
        onClose={() => setWatcherDialogOpen(false)}
        onSaved={() => {
          onReloadWatchers?.();
          onMutated();
        }}
      />

      <BotWebhookDialog
        open={webhookDialogOpen}
        config={config}
        agent={agent}
        editing={editingWebhook}
        revealed={revealedWebhook}
        onClose={() => {
          setWebhookDialogOpen(false);
          setRevealedWebhook(null);
        }}
        onSaved={() => {
          onReloadWebhooks?.();
          onMutated();
        }}
        onTested={() => {
          onReloadWebhooks?.();
          onReloadWakeups();
          onMutated();
        }}
      />

      <ConfirmDialog
        open={Boolean(rotatingWebhook)}
        onClose={() => setRotatingWebhook(null)}
        title={t("bot.webhooks.rotateTitle")}
        body={t("bot.webhooks.rotateBody", { name: rotatingWebhook?.name ?? "" })}
        confirmLabel={t("bot.webhooks.rotateAction")}
        danger
        busy={rotateBusy}
        failure={rotateFailure}
        onConfirm={() => void confirmRotateSecret()}
      />

      <ConfirmDialog
        open={Boolean(deleting)}
        onClose={() => setDeleting(null)}
        title={deleteDialogMeta.title}
        body={deleteDialogMeta.body}
        confirmLabel={t("common.delete")}
        danger
        busy={deleteBusy}
        failure={deleteFailure}
        onConfirm={() => void confirmDelete()}
      />
    </div>
  );
}
