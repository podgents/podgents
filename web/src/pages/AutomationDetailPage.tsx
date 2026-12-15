import { useEffect, useMemo, useState } from "react";
import { Activity, Archive, ArchiveRestore, Boxes, Copy, History, Pencil, Play } from "lucide-react";

import { WorkflowMark } from "@/components/automations/AutomationMark";
import { AutomationEditorSheet } from "@/components/automations/AutomationEditorSheet";
import { RunPanel } from "@/components/automations/RunPanel";
import { collectExpandableStepIds, StepFlow } from "@/components/automations/StepFlow";
import { ErrorNotice } from "@/components/ErrorNotice";
import { BackLink, DetailHeader, DetailSplit, SectionCard } from "@/components/shell/ModulePage";
import { PagePad, PageScaffold, usePageCrumb } from "@/components/shell/AppShell";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, StatusDot } from "@/components/ui/pill";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { useAgents, useWorkGroups } from "@/hooks/useCatalog";
import { useVisiblePolling } from "@/hooks/usePolling";
import { ApiFailure } from "@/lib/errors";
import { useFormat } from "@/lib/useFormat";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import {
  countSteps,
  duplicateWorkflow,
  getWorkflow,
  runWorkflow,
  setWorkflowArchived,
  type Workflow,
  type WorkflowRunStatus,
} from "@/lib/workflows";

const STATUS_TONE: Record<WorkflowRunStatus, "ok" | "err" | "run" | "neutral" | "warn"> = {
  succeeded: "ok",
  failed: "err",
  running: "run",
  waiting: "warn",
  queued: "warn",
  cancelled: "neutral",
};

const STATUS_DOT: Record<WorkflowRunStatus, "ok" | "err" | "run" | "idle" | "warn"> = {
  succeeded: "ok",
  failed: "err",
  running: "run",
  waiting: "warn",
  queued: "warn",
  cancelled: "idle",
};

/**
 * Automation detail.
 *
 * One page shows what the recipe is and what it did: the steps as they will run, when it starts,
 * and the last outcome. Edits live in the side sheet and the step trace in a drawer, so the page
 * itself stays read-only.
 */
export function AutomationDetailPage({ workflowId }: { workflowId: string }) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { toast } = useToast();
  const workspaceId = session.config.workspaceId ?? "";
  const agentsState = useAgents(session.config);
  const groupsState = useWorkGroups(session.config);
  const [workflow, setWorkflow] = useState<Workflow | null>(null);
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [revision, setRevision] = useState(0);
  const [editingWorkflow, setEditingWorkflow] = useState<Workflow | null>(null);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [running, setRunning] = useState(false);
  const [duplicating, setDuplicating] = useState(false);
  const [archiving, setArchiving] = useState(false);
  const [expandedStepIds, setExpandedStepIds] = useState<Set<string>>(() => new Set());

  const current = workflow?.id === workflowId ? workflow : null;
  const expandableStepIds = useMemo(
    () => (current ? collectExpandableStepIds(current.steps) : []),
    [current],
  );
  const allStepsExpanded =
    expandableStepIds.length > 0 && expandableStepIds.every((id) => expandedStepIds.has(id));
  usePageCrumb(current ? [current.name] : null);

  useEffect(() => {
    setExpandedStepIds(new Set());
    setEditingWorkflow(null);
  }, [workflowId]);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    getWorkflow(session.config, workspaceId, workflowId)
      .then((item) => {
        if (cancelled) return;
        setWorkflow(item);
        setFailure(null);
      })
      .catch((error) => {
        if (!cancelled) setFailure(error instanceof ApiFailure ? error : null);
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [session.config, workspaceId, workflowId, revision]);

  const reload = () => setRevision((value) => value + 1);
  useVisiblePolling(
    reload,
    current?.last_run_status === "queued" ||
      current?.last_run_status === "running" ||
      current?.last_run_status === "waiting",
    3000,
  );
  const back = () => navigate("automations");
  const canManage = Boolean(
    current && (current.created_by === session.user?.id || session.can("collab.automation.manage")),
  );
  const group = groupsState.data?.find((item) => item.id === current?.work_group_id);
  const groupName = group?.name ?? current?.work_group_name ?? "";
  const isAdmin = session.role === "admin" || session.role === "superadmin";
  const canCopy = Boolean(
    current && (!current.work_group_id || (group && (group.created_by === session.user?.id || isAdmin))),
  );

  const duplicate = async () => {
    if (!current || duplicating || !canCopy) return;
    setDuplicating(true);
    try {
      const copy = await duplicateWorkflow(session.config, workspaceId, current.id);
      toast({ message: t("common.duplicateDone", { name: copy.name }) });
      navigate(`automations/${copy.id}`);
    } catch (error) {
      const api = error instanceof ApiFailure ? error : null;
      const message = api
        ? api.details.reason === "agent_unavailable" || api.details.reason === "handoff_target_not_in_roster"
          ? t("automation.duplicate.agentUnavailable")
          : t(api.messageKey)
        : t("error.internal_error");
      toast({ message, tone: "error" });
    } finally {
      setDuplicating(false);
    }
  };

  /** Archive stops the schedule and keeps the recipe; restore returns it paused, never firing on its own. */
  const toggleArchived = async () => {
    if (!current || !canManage || archiving) return;
    setArchiving(true);
    try {
      const saved = await setWorkflowArchived(session.config, workspaceId, current.id, !current.archived_at);
      setWorkflow(saved);
      toast({
        message: t(saved.archived_at ? "automation.archive.done" : "automation.restore.done", { name: saved.name }),
      });
    } catch (error) {
      const api = error instanceof ApiFailure ? error : null;
      toast({ message: api ? t(api.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setArchiving(false);
    }
  };

  const run = async () => {
    if (!current || !canManage) return;
    setRunning(true);
    try {
      await runWorkflow(session.config, workspaceId, current.id);
      toast({ message: t("automation.runQueued") });
      reload();
      setHistoryOpen(true);
    } catch (error) {
      const api = error instanceof ApiFailure ? error : null;
      toast({ message: api ? t(api.messageKey) || api.code : t("automation.runFailed"), tone: "error" });
    } finally {
      setRunning(false);
    }
  };

  if (loading && !current) {
    return (
      <PagePad wide>
        <StatePanel kind="loading" title={t("common.loading")} />
      </PagePad>
    );
  }

  if (failure && !current) {
    if (failure.code === "not_found") {
      return (
        <PagePad wide>
          <StatePanel
            kind="notFound"
            title={t("automation.notFound.title")}
            body={t("automation.notFound.body")}
            action={
              <Button size="sm" variant="primary" onClick={back}>
                {t("automation.back")}
              </Button>
            }
          />
        </PagePad>
      );
    }
    return (
      <PagePad wide>
        <ErrorNotice failure={failure} onRetry={reload} />
      </PagePad>
    );
  }

  if (!current) {
    return (
      <PagePad wide>
        <StatePanel kind="loading" title={t("common.loading")} />
      </PagePad>
    );
  }

  return (
    <>
      <PageScaffold
        wide
        fill
        header={
          <>
            <div className="mb-3 flex items-center gap-2">
              <BackLink label={t("automation.back")} onClick={back} />
            </div>

            <DetailHeader
              wash
              media={<WorkflowMark icon={current.icon} color={current.color} size={60} />}
              title={current.name}
              badges={
                current.archived_at ? (
                  <Pill tone="neutral" size="sm">
                    {t("automation.status.archived")}
                  </Pill>
                ) : current.enabled ? null : (
                  <Pill tone="neutral" size="sm">
                    {t("automation.disabled")}
                  </Pill>
                )
              }
              subtitle={current.description || undefined}
              meta={
                <>
                  {groupName ? (
                    <EntityLink
                      kind="group"
                      id={group?.id ?? current.work_group_id}
                      name={groupName}
                      className="gap-1.5"
                      icon={<Boxes className="ic h-3.5 w-3.5 flex-none" aria-hidden="true" />}
                    />
                  ) : null}
                  <span>{t("automation.updated", { time: format.relative(current.updated_at) })}</span>
                </>
              }
              actions={
                canManage ? (
                  current.archived_at ? (
                    <Button onClick={() => void toggleArchived()} disabled={archiving}>
                      <ArchiveRestore className="ic" aria-hidden="true" />
                      {t("common.restore")}
                    </Button>
                  ) : (
                    <>
                      {canCopy ? (
                        <Button onClick={() => void duplicate()} disabled={duplicating}>
                          <Copy className="ic" aria-hidden="true" />
                          {t("common.duplicate")}
                        </Button>
                      ) : null}
                      <Button onClick={() => setEditingWorkflow(current)}>
                        <Pencil className="ic" aria-hidden="true" />
                        {t("common.edit")}
                      </Button>
                      <Button variant="primary" onClick={() => void run()} disabled={running}>
                        <Play className="ic" aria-hidden="true" />
                        {t("automation.runNow")}
                      </Button>
                      <Button
                        size="icon"
                        variant="ghost"
                        aria-label={t("common.archive")}
                        title={t("common.archive")}
                        onClick={() => void toggleArchived()}
                        disabled={archiving}
                      >
                        <Archive className="ic" aria-hidden="true" />
                      </Button>
                    </>
                  )
                ) : null
              }
            />

            {failure ? <ErrorNotice failure={failure} onRetry={reload} className="mt-3" /> : null}
          </>
        }
      >
        <DetailSplit
          columns="desk:grid-cols-[minmax(0,1fr)_288px]"
          mainClassName="order-2 desk:order-1"
          railClassName="order-1 desk:order-2"
          main={
            <div className="flex min-w-0 flex-col gap-4">
              <SectionCard
                title={t("automation.section.steps")}
                count={countSteps(current.steps)}
                icon={
                  <span className="grid size-7 flex-none place-items-center rounded-[8px] bg-sage-100 text-brand-500">
                    <Activity className="ic" aria-hidden="true" />
                  </span>
                }
                action={
                  expandableStepIds.length > 0 ? (
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() =>
                        setExpandedStepIds(allStepsExpanded ? new Set() : new Set(expandableStepIds))
                      }
                    >
                      {t(allStepsExpanded ? "automation.step.collapseAll" : "automation.step.expandAll")}
                    </Button>
                  ) : undefined
                }
                bodyClassName="p-0"
              >
                <StepFlow
                  steps={current.steps}
                  agents={agentsState.data ?? []}
                  groupName={groupName}
                  groupScoped={Boolean(current.work_group_id)}
                  trigger={current.trigger}
                  nextRunAt={current.archived_at ? undefined : current.next_run_at}
                  workflowColor={current.color}
                  enabled={current.enabled && !current.archived_at}
                  expandedIds={expandedStepIds}
                  onToggleExpand={(id) =>
                    setExpandedStepIds((prev) => {
                      const next = new Set(prev);
                      if (next.has(id)) next.delete(id);
                      else next.add(id);
                      return next;
                    })
                  }
                  readOnly
                />
              </SectionCard>
            </div>
          }
          rail={
            <div className="flex min-w-0 flex-col gap-4">
              <SectionCard
                title={t("automation.section.runs")}
                icon={
                  <span className="grid size-7 flex-none place-items-center rounded-[8px] bg-sage-100 text-brand-500">
                    <History className="ic" aria-hidden="true" />
                  </span>
                }
                action={
                  <Button size="sm" variant="ghost" onClick={() => setHistoryOpen(true)}>
                    {t("automation.run.history")}
                  </Button>
                }
                bodyClassName="px-4 py-3.5"
              >
                <div className="flex flex-col gap-3">
                  <div className="flex min-w-0 items-center gap-2">
                    {current.last_run_status ? (
                      <Pill tone={STATUS_TONE[current.last_run_status]} size="sm">
                        <StatusDot tone={STATUS_DOT[current.last_run_status]} />
                        {t(`automation.run.status.${current.last_run_status}`)}
                      </Pill>
                    ) : (
                      <span className="text-small text-ink-4">{t("automation.neverRun")}</span>
                    )}
                    {current.last_run_status && current.last_run_at ? (
                      <span className="ml-auto flex-none text-micro text-ink-4">
                        {format.relative(current.last_run_at)}
                      </span>
                    ) : null}
                  </div>
                  <div className="flex items-baseline gap-2 border-t border-line-soft pt-2.5 text-small text-ink-3">
                    <span>{t("automation.runCount")}</span>
                    <b className="ml-auto text-body font-semibold tabular-nums text-ink">{current.run_count}</b>
                  </div>
                </div>
              </SectionCard>
            </div>
          }
        />
      </PageScaffold>

      <AutomationEditorSheet
        open={Boolean(editingWorkflow)}
        workflow={editingWorkflow}
        groupId={editingWorkflow?.work_group_id ?? current.work_group_id}
        onClose={() => setEditingWorkflow(null)}
        onSaved={(saved) => {
          setEditingWorkflow(null);
          setWorkflow(saved);
        }}
        onDeleted={() => {
          setEditingWorkflow(null);
          navigate("automations");
        }}
      />

      <RunPanel
        open={historyOpen}
        onClose={() => {
          setHistoryOpen(false);
          reload();
        }}
        config={session.config}
        workflowId={current.id}
        canManage={canManage}
        workflowName={current.name || t("automation.title")}
      />
    </>
  );
}
