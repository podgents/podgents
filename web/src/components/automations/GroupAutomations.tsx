import { useEffect, useState } from "react";
import { ChevronRight, History, Plus, Sparkles } from "lucide-react";

import { WorkflowMark } from "@/components/automations/AutomationMark";
import { RunPanel } from "@/components/automations/RunPanel";
import { SectionCard } from "@/components/shell/ModulePage";
import { TriggerSummary } from "@/components/automations/TriggerPopover";
import { Button } from "@/components/ui/button";
import { StatusDot } from "@/components/ui/pill";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { listWorkflows, type Workflow } from "@/lib/workflows";

const STATUS_DOT = {
  succeeded: "ok",
  failed: "err",
  running: "run",
  waiting: "warn",
  queued: "warn",
  cancelled: "idle",
} as const;

/**
 * Work-group automation rules: the same recipes configured from the sidebar, listed here so a
 * group's operating rhythm lives next to its roster and handoff settings.
 */
export function GroupAutomations({ groupId, readOnly = false }: { groupId: string; readOnly?: boolean }) {
  const { t } = useI18n();
  const session = useSession();
  const [items, setItems] = useState<Workflow[]>([]);
  const [loaded, setLoaded] = useState(false);
  const [revision, setRevision] = useState(0);
  const [historyWorkflow, setHistoryWorkflow] = useState<Workflow | null>(null);

  const canManage = (item: Workflow) =>
    item.created_by === session.user?.id || session.can("collab.automation.manage");

  useEffect(() => {
    let cancelled = false;
    const workspaceId = session.config.workspaceId;
    if (!workspaceId) return;
    listWorkflows(session.config, workspaceId, groupId)
      .then((value) => {
        if (!cancelled) setItems(value);
      })
      .catch(() => {
        if (!cancelled) setItems([]);
      })
      .finally(() => {
        if (!cancelled) setLoaded(true);
      });
    return () => {
      cancelled = true;
    };
  }, [session.config, groupId, revision]);

  return (
    <>
    <SectionCard
      title={t("automation.groupSection")}
      count={loaded ? items.length : undefined}
      icon={
        <span className="grid size-7 flex-none place-items-center rounded-[8px] bg-sage-100 text-brand-500">
          <Sparkles className="ic" aria-hidden="true" />
        </span>
      }
      action={
        readOnly ? undefined : (
          <Button size="sm" variant="ghost" onClick={() => navigate("automations/new", { group: groupId })}>
            <Plus className="ic" aria-hidden="true" />
            {t("automation.groupNew")}
          </Button>
        )
      }
      bodyClassName="px-3 pb-3 pt-1.5"
    >
      {!loaded ? (
        <div className="px-1.5 py-2 text-small text-ink-3">{t("common.loading")}</div>
      ) : items.length === 0 ? (
        <p className="m-0 rounded-[9px] bg-surface-2 px-2.5 py-2 text-small text-ink-3">
          {t("automation.groupEmpty")}
        </p>
      ) : (
        <div className="flex flex-col gap-0.5">
          {items.map((item) => (
            <div
              key={item.id}
              className="flex items-center gap-1 rounded-[9px] transition-colors duration-150 hover:bg-surface-2"
            >
              <button
                type="button"
                onClick={() => navigate(`automations/${item.id}`)}
                className="flex min-w-0 flex-1 items-center gap-2 rounded-[9px] px-1.5 py-1.5 text-left focus-visible:outline-none focus-visible:shadow-ring"
              >
                <WorkflowMark icon={item.icon} color={item.color} size={26} />
                <span className="min-w-0 flex-1">
                  <b className="block truncate text-small font-semibold text-ink">{item.name}</b>
                  <TriggerSummary trigger={item.trigger} />
                </span>
              </button>
              <button
                type="button"
                aria-label={t("automation.run.history")}
                title={t("automation.run.history")}
                onClick={() => setHistoryWorkflow(item)}
                className="inline-flex h-7 flex-none items-center gap-1 rounded-pill px-1.5 text-ink-4 transition-colors duration-150 hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
              >
                {item.last_run_status ? <StatusDot tone={STATUS_DOT[item.last_run_status]} /> : null}
                <History className="h-3.5 w-3.5" aria-hidden="true" />
              </button>
              <ChevronRight className="mr-1.5 h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
            </div>
          ))}
        </div>
      )}
    </SectionCard>
      <RunPanel
        key={historyWorkflow?.id ?? "closed"}
        open={Boolean(historyWorkflow)}
        onClose={() => {
          setHistoryWorkflow(null);
          setRevision((value) => value + 1);
        }}
        config={session.config}
        workflowId={historyWorkflow?.id ?? ""}
        canManage={historyWorkflow ? canManage(historyWorkflow) : false}
        workflowName={historyWorkflow?.name || t("automation.title")}
      />
    </>
  );
}
