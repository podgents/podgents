import { useRef, useState } from "react";
import {
  AlertCircle,
  AlertOctagon,
  AlertTriangle,
  ArrowUpRight,
  Check,
  CheckCircle2,
  ExternalLink,
  Hand,
  KeyRound,
  Lock,
  MessageSquarePlus,
  Monitor,
  RotateCw,
  X,
} from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { ConfirmBlockCard } from "@/components/topics/blocks/ConfirmAndActionsBlocks";
import { ChecklistBlockCard } from "@/components/topics/blocks/EngineeringBlocks";
import { InteractiveFormBlock } from "@/components/topics/blocks/InteractiveFormBlock";
import { Button } from "@/components/ui/button";
import { StatusDot } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { transitionAlertEvent } from "@/lib/alerting";
import {
  compactUrlLabel,
  completeBotTakeover,
  isSafeHttpUrl,
  releaseBotTakeover,
  skipBotTakeover,
  startBotTakeover,
} from "@/lib/bot";
import { cn } from "@/lib/cn";
import { decideOperation, retryRun, submitMessageInteraction } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey, type MessageKey } from "@/lib/messages";
import { PERMISSION_ITEMS } from "@/lib/permissions";
import type { ChecklistBlock, ConfirmBlock, FormBlock } from "@/lib/richBlocks";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { dismissTriageFailure, type TriageItem } from "@/lib/triage";
import { useFormat } from "@/lib/useFormat";
import { runWorkflow } from "@/lib/workflows";
import { useOptionalBotDock } from "@/providers/botDock";
import { useOptionalTriage } from "@/providers/triage";

const BLOCKED_REASON_KEYS: Record<string, MessageKey> = {
  expired: "elev.blocked.expired",
  already_decided: "elev.blocked.already_decided",
  already_applied: "elev.blocked.already_applied",
  voided: "elev.blocked.voided",
  not_decidable: "elev.blocked.not_decidable",
  role_insufficient: "elev.blocked.role_insufficient",
  app_not_authorized: "elev.blocked.app_not_authorized",
};

function blockedReasonKey(reason?: string): MessageKey {
  if (!reason) return "elev.blocked.not_decidable";
  return BLOCKED_REASON_KEYS[reason] ?? "elev.blocked.not_decidable";
}

function formatAlertMetric(value: number, operator: string, threshold: number): string {
  const fmt = (n: number) => (Number.isInteger(n) ? String(n) : n.toFixed(1));
  return `${fmt(value)} ${operator || ">"} ${fmt(threshold)}`;
}

export interface TriageCardProps {
  item: TriageItem;
  onResolved: (id: string) => void;
  onRefresh: () => Promise<void>;
  onNavigate?: () => void;
}

/**
 * Renders one actionable Needs You item with direct in-place controls (approve, reply, takeover,
 * acknowledge, retry) and a jump affordance to the owning workspace surface.
 */
export function TriageCard({
  item,
  onResolved,
  onRefresh,
  onNavigate,
}: TriageCardProps) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const triage = useOptionalTriage();
  const { toast } = useToast();
  const botDock = useOptionalBotDock();

  const [busyAction, setBusyAction] = useState<string | null>(null);
  const [noteOpen, setNoteOpen] = useState(false);
  const [note, setNote] = useState("");

  const actionConfig = triage?.config ?? session.config;
  const workspaceId = actionConfig.workspaceId ?? session.workspace?.id ?? "";
  const workspaceIdRef = useRef(workspaceId);
  workspaceIdRef.current = workspaceId;
  const currentUserId = session.user?.id ?? null;

  const showError = (err: unknown) => {
    const failure = err instanceof ApiFailure ? err : null;
    const reason = failure ? errorReasonKey(failure.code, failure.details?.reason) : null;
    toast({ message: t(reason ?? failure?.messageKey ?? "error.unknown"), tone: "error" });
  };

  const openLink = (path = item.link) => {
    onNavigate?.();
    navigate(path);
  };

  const runAction = async (key: string, fn: () => Promise<void>, successKey: MessageKey, clearOnSuccess = true) => {
    if (busyAction) return;
    const capturedWorkspaceId = workspaceId;
    setBusyAction(key);
    try {
      await fn();
      if (capturedWorkspaceId !== workspaceIdRef.current) return;
      if (clearOnSuccess) onResolved(item.id);
      toast({ message: t(successKey) });
      void onRefresh();
    } catch (err) {
      if (capturedWorkspaceId !== workspaceIdRef.current) return;
      showError(err);
      void onRefresh();
    } finally {
      if (capturedWorkspaceId === workspaceIdRef.current) {
        setBusyAction(null);
      }
    }
  };

  // Interactive message cards render the live rich block directly under a minimal provenance header.
  if (item.kind === "interaction" && item.interaction) {
    const inter = item.interaction;
    const block = inter.block;
    const submitBlock = async (payload: Record<string, unknown>) => {
      const capturedWorkspaceId = workspaceId;
      await submitMessageInteraction(session.config, inter.topic_id, inter.message_id, inter.block_id, payload);
      if (capturedWorkspaceId !== workspaceIdRef.current) return;
      onResolved(item.id);
      toast({ message: t("triage.toast.interactionSubmitted") });
      void onRefresh();
    };

    return (
      <article data-triage-item={item.id} data-triage-kind="interaction" className="flex flex-col gap-1.5">
        <div className="flex items-center gap-2 px-1 text-micro text-ink-3">
          {item.agent_id ? (
            <span className="inline-flex min-w-0 items-center gap-1.5">
              <EntityAvatar
                value={item.agent_avatar}
                name={item.agent_name || "?"}
                size={18}
                showTitle={false}
                fallback={<AgentMark agentId={item.agent_id} name={item.agent_name || "?"} size={18} showTitle={false} />}
              />
              {item.agent_name ? <span className="max-w-[120px] truncate font-medium text-ink-2">{item.agent_name}</span> : null}
            </span>
          ) : null}
          {item.topic_title ? (
            <button
              type="button"
              onClick={() => openLink(`topics/${inter.topic_id}`)}
              className="min-w-0 truncate text-left text-ink-3 transition-colors hover:text-ink"
            >
              {item.topic_title}
            </button>
          ) : null}
          <time className="ml-auto flex-none tabular-nums text-ink-4" dateTime={item.created_at} title={format.dateTime(item.created_at)}>
            {format.relative(item.created_at)}
          </time>
          <Button
            size="icon-xs"
            variant="ghost"
            aria-label={t("triage.action.open")}
            title={t("triage.action.open")}
            onClick={() => openLink()}
            className="flex-none text-ink-4 hover:text-ink"
          >
            <ArrowUpRight className="h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        </div>

        {block.type === "confirm" ? (
          <ConfirmBlockCard block={block as ConfirmBlock} isOwner={inter.can_respond} onSubmit={submitBlock} />
        ) : block.type === "form" ? (
          <InteractiveFormBlock block={block as FormBlock} config={session.config} isOwner={inter.can_respond} onSubmit={submitBlock} />
        ) : block.type === "checklist" ? (
          <ChecklistBlockCard block={block as ChecklistBlock} isOwner={inter.can_respond} onSubmit={submitBlock} />
        ) : null}
      </article>
    );
  }

  // Elevation approval card.
  if (item.kind === "elevation" && item.elevation) {
    const op = item.elevation;
    const perm = PERMISSION_ITEMS.find((entry) => entry.point === op.permission_point);
    const permLabel = perm ? t(perm.labelKey) : op.permission_point;
    const canDecide = op.can_decide !== false && item.can_act;
    const opTime = op.requested_at || item.created_at;

    return (
      <article
        data-triage-item={item.id}
        data-triage-kind="elevation"
        className={cn(
          "flex flex-col gap-2.5 rounded-[16px] border border-warn-line bg-surface shadow-xs transition-colors",
          "p-3",
        )}
      >
        <div className="flex items-start gap-2.5">
          <span className="grid size-8 flex-none place-items-center rounded-[10px] bg-warn-bg text-warn" aria-hidden="true">
            <KeyRound className="h-4 w-4" />
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              <b className="min-w-0 flex-1 truncate text-body font-semibold text-ink">{permLabel}</b>
              <time className="flex-none text-micro tabular-nums text-ink-4" dateTime={opTime} title={format.dateTime(opTime)}>
                {format.relative(opTime)}
              </time>
              <Button
                size="icon-xs"
                variant="ghost"
                aria-label={t("triage.action.open")}
                title={t("triage.action.open")}
                onClick={() => openLink()}
                className="flex-none text-ink-4 hover:text-ink"
              >
                <ArrowUpRight className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            </div>
            <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-micro text-ink-3">
              {op.agent_name ? (
                <span className="inline-flex items-center gap-1 text-ink-2">
                  <EntityAvatar
                    value={op.agent_avatar}
                    name={op.agent_name}
                    size={16}
                    showTitle={false}
                    fallback={<AgentMark agentId={op.agent_id || ""} name={op.agent_name} size={16} showTitle={false} />}
                  />
                  <span className="max-w-[140px] truncate font-medium">{op.agent_name}</span>
                </span>
              ) : null}
              {op.target_resource ? (
                <code className="max-w-[260px] truncate rounded-xs bg-surface-2 px-1.5 py-0.5 font-mono text-[11px] text-ink-2">
                  {op.target_resource}
                </code>
              ) : null}
              {op.topic_title ? (
                <button
                  type="button"
                  onClick={() => openLink(op.topic_id ? `topics/${op.topic_id}` : item.link)}
                  className="max-w-[200px] truncate text-ink-3 hover:text-ink"
                >
                  {op.topic_title}
                </button>
              ) : null}
            </div>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2 border-t border-line-soft pt-2.5">
          {canDecide ? (
            <div className="ml-auto flex items-center gap-1.5">
              <Button
                size="sm"
                variant="ghost"
                disabled={Boolean(busyAction)}
                onClick={() =>
                  void runAction(
                    "reject",
                    async () => {
                      await decideOperation(session.config, op.id, "rejected", op.params_digest);
                    },
                    "triage.toast.rejected",
                  )
                }
              >
                {busyAction === "reject" ? <MosaicSpinner size={13} /> : <X className="h-3.5 w-3.5" aria-hidden="true" />}
                {t("elev.deny")}
              </Button>
              <Button
                size="sm"
                variant="primary"
                disabled={Boolean(busyAction)}
                onClick={() =>
                  void runAction(
                    "approve",
                    async () => {
                      await decideOperation(session.config, op.id, "approved", op.params_digest);
                    },
                    "triage.toast.approved",
                  )
                }
              >
                {busyAction === "approve" ? <MosaicSpinner size={13} /> : <Check className="h-3.5 w-3.5" aria-hidden="true" />}
                {t("elev.approve")}
              </Button>
            </div>
          ) : (
            <span className="inline-flex items-center gap-1.5 text-micro text-ink-3">
              <Lock className="h-3.5 w-3.5 text-ink-4" aria-hidden="true" />
              {t(blockedReasonKey(op.decision_blocked_reason))}
            </span>
          )}
        </div>
      </article>
    );
  }

  // Bot human takeover card.
  if (item.kind === "takeover" && item.takeover) {
    const tk = item.takeover;
    const isInControl = tk.status === "in_control";
    const controlledByMe = isInControl && Boolean(currentUserId && tk.controller_user_id === currentUserId);
    const controlledByOther = isInControl && !controlledByMe;
    const safeUrl = isSafeHttpUrl(tk.target_url) ? tk.target_url : undefined;

    const handleTakeScreen = async () => {
      if (busyAction || !workspaceId) return;
      if (tk.status === "pending") {
        setBusyAction("screen");
        try {
          await startBotTakeover(session.config, workspaceId, tk.agent_id, tk.id);
          void onRefresh();
        } catch (err) {
          showError(err);
          setBusyAction(null);
          return;
        } finally {
          setBusyAction(null);
        }
      }
      onNavigate?.();
      if (botDock) botDock.openBot(tk.agent_id);
      else navigate(`agents/${tk.agent_id}/bot`);
    };

    return (
      <article
        data-triage-item={item.id}
        data-triage-kind="takeover"
        className={cn(
          "flex flex-col gap-2.5 rounded-[16px] border bg-surface shadow-xs transition-colors",
          isInControl ? "border-ok-line" : "border-warn-line",
          "p-3",
        )}
      >
        <div className="flex items-start gap-2.5">
          <span
            className={cn(
              "grid size-8 flex-none place-items-center rounded-[10px]",
              isInControl ? "bg-ok-bg text-ok" : "bg-warn-bg text-warn",
            )}
            aria-hidden="true"
          >
            <Hand className="h-4 w-4" />
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              <b className="min-w-0 flex-1 line-clamp-2 text-body font-semibold text-ink">{tk.reason}</b>
              <time className="flex-none text-micro tabular-nums text-ink-4" dateTime={tk.created_at} title={format.dateTime(tk.created_at)}>
                {format.relative(tk.created_at)}
              </time>
              <Button
                size="icon-xs"
                variant="ghost"
                aria-label={t("triage.action.open")}
                title={t("triage.action.open")}
                onClick={() => openLink()}
                className="flex-none text-ink-4 hover:text-ink"
              >
                <ArrowUpRight className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            </div>
            <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-micro text-ink-3">
              {tk.agent_name ? (
                <span className="inline-flex items-center gap-1 text-ink-2">
                  <EntityAvatar
                    value={tk.agent_avatar}
                    name={tk.agent_name}
                    size={16}
                    showTitle={false}
                    fallback={<AgentMark agentId={tk.agent_id} name={tk.agent_name} size={16} showTitle={false} />}
                  />
                  <span className="max-w-[140px] truncate font-medium">{tk.agent_name}</span>
                </span>
              ) : null}
              {isInControl ? (
                <span className="inline-flex items-center gap-1 rounded-pill bg-ok-bg px-2 py-0.5 text-[11px] font-medium text-ok">
                  <StatusDot tone="ok" className="h-1.5 w-1.5" aria-hidden="true" />
                  {controlledByOther && tk.controller_name
                    ? t("bot.takeover.controlledBy", { name: tk.controller_name })
                    : t("bot.takeover.status.in_control")}
                </span>
              ) : null}
              {safeUrl ? (
                <a
                  href={safeUrl}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="inline-flex max-w-[220px] items-center gap-1 rounded-pill bg-surface-2 px-2 py-0.5 font-mono text-[11px] text-ink-2 hover:bg-surface-3 hover:text-ink"
                >
                  <span className="truncate">{compactUrlLabel(safeUrl)}</span>
                  <ExternalLink className="h-2.5 w-2.5 flex-none text-ink-4" aria-hidden="true" />
                </a>
              ) : null}
            </div>
          </div>
        </div>

        {noteOpen ? (
          <input
            type="text"
            value={note}
            disabled={Boolean(busyAction)}
            maxLength={2000}
            onChange={(e) => setNote(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === "Enter" && !e.nativeEvent.isComposing && tk.can_act && !busyAction) {
                e.preventDefault();
                void runAction(
                  "complete",
                  async () => {
                    await completeBotTakeover(session.config, workspaceId, tk.agent_id, tk.id, note.trim() ? { note: note.trim() } : undefined);
                  },
                  "triage.toast.takeoverCompleted",
                );
              }
            }}
            placeholder={t("bot.takeover.notePlaceholder")}
            aria-label={t("bot.takeover.notePlaceholder")}
            className="h-8 w-full rounded-lg border border-line bg-surface-2 px-2.5 text-small text-ink placeholder:text-ink-4 focus:border-ok focus:outline-none"
          />
        ) : null}

        {tk.can_act ? (
          <div className="flex flex-wrap items-center gap-1.5 border-t border-line-soft pt-2.5">
            <Button size="sm" variant={isInControl ? "default" : "primary"} disabled={Boolean(busyAction)} onClick={() => void handleTakeScreen()}>
              {busyAction === "screen" ? <MosaicSpinner size={13} /> : isInControl ? <Monitor className="h-3.5 w-3.5" aria-hidden="true" /> : <Hand className="h-3.5 w-3.5" aria-hidden="true" />}
              {isInControl ? t("bot.takeover.openScreen") : t("triage.action.openBot")}
            </Button>
            {isInControl ? (
              <Button
                size="sm"
                variant="ghost"
                disabled={Boolean(busyAction)}
                onClick={() =>
                  void runAction(
                    "release",
                    async () => {
                      await releaseBotTakeover(session.config, workspaceId, tk.agent_id, tk.id);
                    },
                    "triage.toast.takeoverReleased",
                    false,
                  )
                }
              >
                {t("bot.takeover.release")}
              </Button>
            ) : null}
            <div className="ml-auto flex items-center gap-1.5">
              <Button
                size="icon-sm"
                variant="ghost"
                disabled={Boolean(busyAction)}
                aria-label={t("bot.takeover.addNote")}
                aria-pressed={noteOpen}
                title={t("bot.takeover.addNote")}
                onClick={() => setNoteOpen((prev) => !prev)}
                className={cn("text-ink-3 hover:text-ink", noteOpen && "bg-surface-3 text-ink")}
              >
                <MessageSquarePlus className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
              <Button
                size="sm"
                variant="ghost"
                disabled={Boolean(busyAction)}
                onClick={() =>
                  void runAction(
                    "skip",
                    async () => {
                      await skipBotTakeover(session.config, workspaceId, tk.agent_id, tk.id, note.trim() ? { note: note.trim() } : undefined);
                    },
                    "triage.toast.takeoverSkipped",
                  )
                }
              >
                {t("bot.takeover.skip")}
              </Button>
              <Button
                size="sm"
                variant={controlledByMe ? "primary" : "default"}
                disabled={Boolean(busyAction)}
                onClick={() =>
                  void runAction(
                    "complete",
                    async () => {
                      await completeBotTakeover(session.config, workspaceId, tk.agent_id, tk.id, note.trim() ? { note: note.trim() } : undefined);
                    },
                    "triage.toast.takeoverCompleted",
                  )
                }
              >
                {busyAction === "complete" ? <MosaicSpinner size={13} /> : <Check className="h-3.5 w-3.5" aria-hidden="true" />}
                {t("bot.takeover.complete")}
              </Button>
            </div>
          </div>
        ) : null}
      </article>
    );
  }

  // Firing alert card.
  if (item.kind === "alert" && item.alert) {
    const ev = item.alert;
    const isCritical = ev.severity === "critical";
    const isWarning = ev.severity === "warning";

    return (
      <article
        data-triage-item={item.id}
        data-triage-kind="alert"
        className={cn(
          "flex flex-col gap-2.5 rounded-[16px] border bg-surface shadow-xs transition-colors",
          isCritical ? "border-err-line" : isWarning ? "border-warn-line" : "border-line",
          "p-3",
        )}
      >
        <div className="flex items-start gap-2.5">
          <span
            className={cn(
              "grid size-8 flex-none place-items-center rounded-[10px]",
              isCritical ? "bg-err-bg text-err" : isWarning ? "bg-warn-bg text-warn" : "bg-surface-3 text-ink-2",
            )}
            aria-hidden="true"
          >
            {isCritical ? <AlertOctagon className="h-4 w-4" /> : <AlertTriangle className="h-4 w-4" />}
          </span>
          <div className="min-w-0 flex-1">
            <div className="flex items-center gap-2">
              <b className="min-w-0 flex-1 truncate text-body font-semibold text-ink">{ev.rule_name}</b>
              <time className="flex-none text-micro tabular-nums text-ink-4" dateTime={ev.started_at} title={format.dateTime(ev.started_at)}>
                {format.relative(ev.started_at)}
              </time>
              <Button
                size="icon-xs"
                variant="ghost"
                aria-label={t("triage.action.open")}
                title={t("triage.action.open")}
                onClick={() => openLink()}
                className="flex-none text-ink-4 hover:text-ink"
              >
                <ArrowUpRight className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            </div>
            <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-micro text-ink-3">
              {ev.target_name ? <span className="max-w-[180px] truncate font-medium text-ink-2">{ev.target_name}</span> : null}
              <code className="rounded-xs bg-surface-2 px-1.5 py-0.5 font-mono text-[11px] tabular-nums text-ink-2">
                {formatAlertMetric(ev.trigger_value, ev.operator, ev.threshold)}
              </code>
            </div>
          </div>
        </div>

        {item.can_act ? (
          <div className="flex items-center justify-end gap-1.5 border-t border-line-soft pt-2.5">
            <Button
              size="sm"
              variant="ghost"
              disabled={Boolean(busyAction)}
              onClick={() =>
                void runAction(
                  "ack",
                  async () => {
                    await transitionAlertEvent(session.config, workspaceId, ev.id, "ack");
                  },
                  "triage.toast.alertAcked",
                )
              }
            >
              {busyAction === "ack" ? <MosaicSpinner size={13} /> : null}
              {t("triage.action.ack")}
            </Button>
            <Button
              size="sm"
              variant="primary"
              disabled={Boolean(busyAction)}
              onClick={() =>
                void runAction(
                  "resolve",
                  async () => {
                    await transitionAlertEvent(session.config, workspaceId, ev.id, "resolve");
                  },
                  "triage.toast.alertResolved",
                )
              }
            >
              {busyAction === "resolve" ? <MosaicSpinner size={13} /> : <CheckCircle2 className="h-3.5 w-3.5" aria-hidden="true" />}
              {t("triage.action.resolve")}
            </Button>
          </div>
        ) : null}
      </article>
    );
  }

  // Pending failure card (agent run or automation workflow).
  const fail = item.failure;
  const isAutomation = fail?.source === "automation";
  const reasonLine = fail?.failure_detail || fail?.failure_reason || item.subtitle || "";
  const canDismiss = Boolean(fail?.run_id && (isAutomation ? fail.workflow_id : fail.failure_version));

  return (
    <article
      data-triage-item={item.id}
      data-triage-kind="failure"
      className={cn(
        "flex flex-col gap-2.5 rounded-[16px] border border-err-line/70 bg-surface shadow-xs transition-colors",
        "p-3",
      )}
    >
      <div className="flex items-start gap-2.5">
        <span className="grid size-8 flex-none place-items-center rounded-[10px] bg-err-bg text-err" aria-hidden="true">
          <AlertCircle className="h-4 w-4" />
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex items-center gap-2">
            <b className="min-w-0 flex-1 truncate text-body font-semibold text-ink">{item.title}</b>
            <time className="flex-none text-micro tabular-nums text-ink-4" dateTime={item.created_at} title={format.dateTime(item.created_at)}>
              {format.relative(item.created_at)}
            </time>
            <Button
              size="icon-xs"
              variant="ghost"
              aria-label={t("triage.action.open")}
              title={t("triage.action.open")}
              onClick={() => openLink()}
              className="flex-none text-ink-4 hover:text-ink"
            >
              <ArrowUpRight className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
          </div>
          <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1 text-micro text-ink-3">
            <span className="rounded-pill bg-err-bg px-2 py-0.5 text-[11px] font-medium text-err">
              {isAutomation
                ? t("triage.failure.automation")
                : fail?.state === "unknown"
                  ? t("triage.failure.unknown")
                  : t("triage.failure.run")}
            </span>
            {item.topic_title ? (
              <button
                type="button"
                onClick={() => openLink(item.topic_id ? `topics/${item.topic_id}` : item.link)}
                className="max-w-[220px] truncate text-ink-3 hover:text-ink"
              >
                {item.topic_title}
              </button>
            ) : null}
          </div>
          {reasonLine ? (
            <p className="m-0 mt-1.5 line-clamp-2 font-mono text-[11.5px] leading-snug text-ink-3">{reasonLine}</p>
          ) : null}
        </div>
      </div>

      {item.can_act && fail ? (
        <div className="flex items-center justify-end gap-1.5 border-t border-line-soft pt-2.5">
          {canDismiss ? (
            <Button
              size="sm"
              variant="ghost"
              disabled={Boolean(busyAction)}
              onClick={() =>
                void runAction(
                  "dismiss",
                  async () => {
                    await dismissTriageFailure(actionConfig, {
                      source: fail.source,
                      run_id: fail.run_id!,
                      workflow_id: fail.workflow_id,
                      failure_version: fail.failure_version,
                    });
                  },
                  "triage.toast.failureDismissed",
                )
              }
            >
              {busyAction === "dismiss" ? <MosaicSpinner size={13} /> : <X className="h-3.5 w-3.5" aria-hidden="true" />}
              {t("triage.action.dismiss")}
            </Button>
          ) : null}
          {isAutomation && fail.workflow_id ? (
            <Button
              size="sm"
              variant="default"
              disabled={Boolean(busyAction)}
              onClick={() =>
                void runAction(
                  "rerun",
                  async () => {
                    await runWorkflow(actionConfig, workspaceId, fail.workflow_id!);
                  },
                  "triage.toast.workflowRerun",
                )
              }
            >
              {busyAction === "rerun" ? <MosaicSpinner size={13} /> : <RotateCw className="h-3.5 w-3.5" aria-hidden="true" />}
              {t("triage.action.rerun")}
            </Button>
          ) : fail.run_id ? (
            <Button
              size="sm"
              variant="default"
              disabled={Boolean(busyAction)}
              onClick={() =>
                void runAction(
                  "retry",
                  async () => {
                    await retryRun(actionConfig, fail.run_id!);
                  },
                  "triage.toast.runRetried",
                )
              }
            >
              {busyAction === "retry" ? <MosaicSpinner size={13} /> : <RotateCw className="h-3.5 w-3.5" aria-hidden="true" />}
              {t("triage.action.retry")}
            </Button>
          ) : null}
        </div>
      ) : null}
    </article>
  );
}
