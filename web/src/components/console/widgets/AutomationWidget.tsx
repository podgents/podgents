import { useState } from "react";
import { ArchiveRestore, Boxes, Copy, History, Pencil, Play } from "lucide-react";

import { WorkflowMark } from "@/components/automations/AutomationMark";
import { RecipeBeads } from "@/components/automations/RecipeBeads";
import { RunPanel } from "@/components/automations/RunPanel";
import { triggerIcon, triggerLabel } from "@/components/automations/TriggerPopover";
import { useConsoleData } from "@/components/console/ConsoleDataContext";
import { ModuleCard, useModuleViewMode } from "@/components/shell/ModulePage";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, StatusDot } from "@/components/ui/pill";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { useNow } from "@/hooks/useNow";
import type { WidgetSize } from "@/lib/console";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { cn } from "@/lib/cn";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import {
  countSteps,
  runWorkflow,
  updateWorkflow,
  type Workflow,
  type WorkflowRunStatus,
  type WorkflowTrigger,
} from "@/lib/workflows";

export const RUN_TONE: Record<WorkflowRunStatus, "ok" | "err" | "run" | "warn" | "idle"> = {
  succeeded: "ok",
  failed: "err",
  running: "run",
  waiting: "warn",
  queued: "warn",
  cancelled: "idle",
};

function TriggerGlyph({ trigger }: { trigger: WorkflowTrigger }) {
  const Icon = triggerIcon(trigger);
  return <Icon className="ic h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />;
}

/**
 * Shared inline enable/disable switch and tactile Run pill for an automation card, row or widget.
 */
export function AutomationActionControls({
  workflow,
  canRun,
  compact = false,
  showSwitch = true,
  onReload,
}: {
  workflow: Workflow;
  canRun: boolean;
  compact?: boolean;
  showSwitch?: boolean;
  onReload: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [running, setRunning] = useState(false);
  const [toggling, setToggling] = useState(false);
  const disabled = running || toggling;

  if (!canRun) return null;

  const run = async () => {
    if (disabled) return;
    setRunning(true);
    try {
      await runWorkflow(session.config, session.config.workspaceId ?? "", workflow.id);
      toast({ message: t("console.automations.queued") });
      onReload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) || failure.code : t("console.automations.runFailed"), tone: "error" });
    } finally {
      setRunning(false);
    }
  };

  const toggle = async (enabled: boolean) => {
    if (disabled) return;
    setToggling(true);
    try {
      await updateWorkflow(
        session.config,
        session.config.workspaceId ?? "",
        workflow.id,
        {
          work_group_id: workflow.work_group_id ?? "",
          name: workflow.name,
          description: workflow.description,
          icon: workflow.icon,
          color: workflow.color,
          enabled,
          hide_topic: workflow.hide_topic,
          trigger: workflow.trigger,
          steps: workflow.steps,
        },
        workflow.version,
      );
      toast({
        message: t(enabled ? "console.automations.enabled" : "console.automations.disabled", {
          name: workflow.name,
        }),
      });
      onReload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) || failure.code : t("console.automations.toggleFailed"), tone: "error" });
    } finally {
      setToggling(false);
    }
  };

  return (
    <div className="pointer-events-auto relative z-20 flex flex-none items-center gap-1.5">
      {showSwitch ? (
        <Switch
          checked={workflow.enabled}
          disabled={disabled}
          aria-label={t("console.automations.toggle", {
            name: workflow.name,
            state: t(workflow.enabled ? "console.automations.disable" : "console.automations.enable"),
          })}
          onCheckedChange={(checked) => void toggle(checked)}
        />
      ) : null}
      <button
        type="button"
        aria-label={t("console.automations.run")}
        title={t("console.automations.run")}
        disabled={disabled}
        onClick={(event) => {
          event.stopPropagation();
          void run();
        }}
        className={cn(
          "console-action-pill inline-flex items-center justify-center gap-1 rounded-pill font-medium focus-visible:outline-none focus-visible:shadow-ring",
          compact ? "size-7" : "h-7 px-2.5 text-micro",
        )}
      >
        {running ? <MosaicSpinner size={12} /> : <Play className="h-3 w-3 fill-current" aria-hidden="true" />}
        {compact ? null : <span>{t("console.action.run")}</span>}
      </button>
    </div>
  );
}

/**
 * Canonical unified Automation card shared between the Console desktop (2x2, 3x2, 4x2)
 * and the Automations module list page (Card and List modes).
 */
export function AutomationCard({
  workflow,
  groupName,
  canManage,
  canCopy = false,
  duplicating = false,
  restoring = false,
  embedded = false,
  onEdit,
  onDuplicate,
  onRestore,
  onOpenHistory,
  onReload,
}: {
  workflow: Workflow;
  groupName?: string;
  canManage: boolean;
  canCopy?: boolean;
  duplicating?: boolean;
  restoring?: boolean;
  embedded?: boolean;
  onEdit?: () => void;
  onDuplicate?: () => void;
  onRestore?: () => void;
  onOpenHistory?: () => void;
  onReload: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const view = useModuleViewMode();
  useNow(Boolean(workflow.next_run_at), 60_000);
  const archived = Boolean(workflow.archived_at);
  const isListRow = !embedded && view === "list";
  const showNarrowListHistory = isListRow && Boolean(onOpenHistory);

  const runSummary = workflow.last_run_status ? (
    <>
      <StatusDot tone={RUN_TONE[workflow.last_run_status]} />
      <span className="truncate">
        {t(`automation.run.status.${workflow.last_run_status}`)}
        {workflow.last_run_at ? <span className="text-ink-4"> · {format.relative(workflow.last_run_at)}</span> : null}
      </span>
    </>
  ) : (
    <span className="truncate text-ink-4">{t("automation.neverRun")}</span>
  );

  return (
    <ModuleCard
      href={`#/automations/${workflow.id}`}
      label={workflow.name}
      overlay
      embedded={embedded}
      actions={
        showNarrowListHistory || (!archived && ((canManage && onEdit) || (canCopy && onDuplicate))) ? (
          <>
            {showNarrowListHistory && onOpenHistory ? (
              <Button
                size="icon-xs"
                variant="ghost"
                className="console-icon-pill size-7 rounded-full desk:hidden"
                aria-label={t("automation.run.history")}
                title={t("automation.run.history")}
                onClick={(event) => {
                  event.stopPropagation();
                  onOpenHistory();
                }}
              >
                <History className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            ) : null}
            {!archived && canManage && onEdit ? (
              <Button
                size="icon-xs"
                variant="ghost"
                className="console-icon-pill size-7 rounded-full"
                aria-label={t("common.edit")}
                title={t("common.edit")}
                onClick={onEdit}
              >
                <Pencil className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            ) : null}
            {!archived && canCopy && onDuplicate ? (
              <Button
                size="icon-xs"
                variant="ghost"
                className="console-icon-pill size-7 rounded-full"
                aria-label={t("common.duplicate")}
                title={t("common.duplicate")}
                onClick={onDuplicate}
                disabled={duplicating}
              >
                <Copy className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
            ) : null}
          </>
        ) : undefined
      }
      media={<WorkflowMark icon={workflow.icon} color={workflow.color} size={42} />}
      title={workflow.name}
      badges={
        archived ? (
          <Pill tone="neutral" size="sm">
            {t("automation.status.archived")}
          </Pill>
        ) : (
          <StatusDot tone={workflow.enabled ? "ok" : "off"} />
        )
      }
      subtitle={workflow.description || triggerLabel(workflow.trigger, t, format.dateTime)}
      meta={
        <>
          <TriggerGlyph trigger={workflow.trigger} />
          <span className="flex-none whitespace-nowrap">{triggerLabel(workflow.trigger, t, format.dateTime)}</span>
          <span className="text-ink-4">·</span>
          <span className="flex-none whitespace-nowrap tabular-nums">
            {t("automation.steps", { count: countSteps(workflow.steps ?? []) })}
          </span>
          {groupName ? (
            <>
              <span className="text-ink-4">·</span>
              <EntityLink
                kind="group"
                id={workflow.work_group_id}
                name={groupName}
                variant="inline"
                icon={<Boxes className="ic h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />}
              />
            </>
          ) : null}
          {!archived && workflow.next_run_at ? (
            <span className="ml-auto flex-none font-mono text-micro text-ink-4">
              {format.time(workflow.next_run_at)}
            </span>
          ) : null}
        </>
      }
      footer={
        onOpenHistory ? (
          <button
            type="button"
            aria-label={t("automation.run.history")}
            title={t("automation.run.history")}
            onClick={(event) => {
              event.stopPropagation();
              onOpenHistory();
            }}
            className={cn(
              "group/history inline-flex h-7 min-w-0 max-w-full cursor-pointer items-center gap-1.5 rounded-pill border border-line-soft bg-surface-2/70 px-2.5 text-left text-micro text-ink-2 transition-colors duration-150 hover:border-line hover:bg-surface-2 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring",
              !isListRow && "-ml-1",
            )}
          >
            {runSummary}
            <History
              className="h-3.5 w-3.5 flex-none text-ink-3 transition-colors duration-150 group-hover/history:text-ink"
              aria-hidden="true"
            />
          </button>
        ) : (
          <span className="inline-flex min-w-0 flex-1 items-center gap-1.5">{runSummary}</span>
        )
      }
      footerActions={
        archived ? (
          canManage && onRestore ? (
            <button
              type="button"
              onClick={onRestore}
              disabled={restoring}
              className="console-action-pill inline-flex h-7 flex-none items-center gap-1 rounded-pill px-2.5 text-micro font-medium focus-visible:outline-none focus-visible:shadow-ring disabled:opacity-60"
            >
              <ArchiveRestore className="h-3.5 w-3.5" aria-hidden="true" />
              {t("common.restore")}
            </button>
          ) : undefined
        ) : (
          <AutomationActionControls
            workflow={workflow}
            canRun={canManage}
            onReload={onReload}
          />
        )
      }
    >
      <RecipeBeads steps={workflow.steps ?? []} />
    </ModuleCard>
  );
}

/**
 * Single-automation desktop widget across 1x1, 2x1, 2x2, 3x2 and 4x2 proportions.
 * Styled like an iOS Shortcuts tile with prominent schedule readout, recipe beads and tactile Run/Toggle controls.
 */
export function AutomationWidget({ workflow, size }: { workflow: Workflow; size: WidgetSize }) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { workflowsState, groupsById } = useConsoleData();
  const [historyOpen, setHistoryOpen] = useState(false);
  useNow(Boolean(workflow.next_run_at), 60_000);

  const canRun = session.can("collab.automation.manage") || workflow.created_by === session.user?.id;
  const next = workflow.next_run_at;
  const groupName = workflow.work_group_name || (workflow.work_group_id ? groupsById.get(workflow.work_group_id)?.name : undefined);

  if (size === "1x1") {
    return (
      <div className="relative flex h-full flex-col justify-between p-3">
        <a
          href={`#/automations/${workflow.id}`}
          aria-label={t("console.automations.open", { name: workflow.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <div className="pointer-events-none relative z-10 flex items-start justify-between">
          <WorkflowMark icon={workflow.icon} color={workflow.color} size={36} />
          <AutomationActionControls
            workflow={workflow}
            canRun={canRun}
            compact
            showSwitch={false}
            onReload={workflowsState.reload}
          />
        </div>
        <b className="pointer-events-none relative z-10 line-clamp-2 text-tiny font-semibold leading-snug text-ink">
          {workflow.name}
        </b>
      </div>
    );
  }

  if (size === "2x1") {
    return (
      <div className="relative flex h-full items-center gap-3 px-3.5 py-2.5">
        <a
          href={`#/automations/${workflow.id}`}
          aria-label={t("console.automations.open", { name: workflow.name })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <WorkflowMark icon={workflow.icon} color={workflow.color} size={38} className="pointer-events-none relative z-10" />
        <div className="pointer-events-none relative z-10 min-w-0 flex-1">
          <b className="block truncate text-body font-semibold text-ink">{workflow.name}</b>
          <span className="mt-0.5 block truncate text-micro text-ink-3">
            {next ? `${format.time(next)} · ${format.relative(next)}` : triggerLabel(workflow.trigger, t, format.dateTime)}
          </span>
        </div>
        <AutomationActionControls
          workflow={workflow}
          canRun={canRun}
          compact
          onReload={workflowsState.reload}
        />
      </div>
    );
  }

  return (
    <>
      <AutomationCard
        workflow={workflow}
        groupName={groupName}
        canManage={canRun}
        embedded
        onOpenHistory={() => setHistoryOpen(true)}
        onReload={workflowsState.reload}
      />
      <RunPanel
        open={historyOpen}
        onClose={() => {
          setHistoryOpen(false);
          workflowsState.reload();
        }}
        config={session.config}
        workflowId={workflow.id}
        canManage={canRun}
        workflowName={workflow.name || t("automation.title")}
      />
    </>
  );
}
