import { useEffect, useMemo, useState } from "react";
import { ArrowLeft } from "lucide-react";

import { AgentAspects } from "@/components/agents/AgentAspects";
import type { ConfigSection } from "@/components/agents/AgentConfigSheet";
import { AgentSettingsDrawer } from "@/components/agents/AgentSettingsDrawer";
import { AgentStage, type ActiveTask } from "@/components/agents/AgentStage";
import { AgentTaskFeed } from "@/components/agents/AgentTaskFeed";
import { botConfigDraftChanges, type BotConfigDraftSession } from "@/components/agents/BotConfigPane";
import { draftFrom, toAgentWrite } from "@/components/agents/draft";
import { ErrorNotice } from "@/components/ErrorNotice";
import { AgentOpsSection } from "@/components/ops/AgentOpsSection";
import { ConfirmDialog, memberName } from "@/components/settings/shared";
import { PagePad, PageScaffold, usePageCrumb } from "@/components/shell/AppShell";
import { DetailSplit } from "@/components/shell/ModulePage";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { useAgentDailyRuns, useAgentRuns, useAgentStats } from "@/hooks/useAgentActivity";
import { useAgent, useMachines } from "@/hooks/useCatalog";
import { useMembers } from "@/hooks/useMembers";
import { duplicateAgent, setAgentArchived, updateAgent } from "@/lib/catalog";
import { cancelRun } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { navigate, replaceHash } from "@/lib/router";
import { useSession } from "@/lib/session";
import type { StatsRunRow } from "@/lib/stats";
import { useFormat } from "@/lib/useFormat";

/**
 * Agent detail page for regular (and archived) Agents.
 * Once Bot mode is enabled on a live Agent, it becomes a unified Bot and renders its Core Hub directly.
 */
export function AgentDetailPage({ agentId }: { agentId: string }) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { toast } = useToast();
  const agentState = useAgent(session.config, agentId);
  const machinesState = useMachines(session.config);
  const { members } = useMembers(session.config);
  const agent = agentState.data?.id === agentId ? agentState.data : null;
  const isUnifiedBot = Boolean(agent && agent.bot?.enabled && !agent.archived_at);

  usePageCrumb(!isUnifiedBot && agent ? [agent.name] : null);

  useEffect(() => {
    if (isUnifiedBot && agent) {
      replaceHash(`agents/${agent.id}/bot`);
    }
  }, [isUnifiedBot, agent?.id]);

  const [section, setSection] = useState<ConfigSection>("basic");
  const [configOpen, setConfigOpen] = useState(false);
  const [agentDraftChanges, setAgentDraftChanges] = useState(0);
  const [botConfigDraft, setBotConfigDraft] = useState<BotConfigDraftSession | null>(null);
  const [openRun, setOpenRun] = useState<StatsRunRow | null>(null);
  const [stoppingAll, setStoppingAll] = useState(false);
  const [actionFailure, setActionFailure] = useState<ApiFailure | null>(null);
  const [enableOpen, setEnableOpen] = useState(false);
  const [enableBusy, setEnableBusy] = useState(false);
  const [archiveOpen, setArchiveOpen] = useState(false);
  const [archiveBusy, setArchiveBusy] = useState(false);
  const [duplicating, setDuplicating] = useState(false);
  const [leaveTo, setLeaveTo] = useState<string | null>(null);

  const statsState = useAgentStats(session.config, isUnifiedBot ? "" : agentId);
  const dailyState = useAgentDailyRuns(session.config, isUnifiedBot ? "" : agentId);
  const feed = useAgentRuns(session.config, isUnifiedBot ? "" : agentId);

  const botChanges = botConfigDraftChanges(botConfigDraft, agentId);
  const totalPendingChanges = agentDraftChanges + botChanges;
  const dirty = !isUnifiedBot && totalPendingChanges > 0;

  useEffect(() => {
    if (!dirty) return;
    const guard = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = "";
    };
    window.addEventListener("beforeunload", guard);
    return () => window.removeEventListener("beforeunload", guard);
  }, [dirty]);

  useEffect(() => {
    if (!dirty) return;
    const onClick = (event: MouseEvent) => {
      if (event.defaultPrevented || event.button !== 0) return;
      if (event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
      const anchor = (event.target as HTMLElement | null)?.closest?.('a[href^="#/"]');
      if (!(anchor instanceof HTMLAnchorElement)) return;
      const href = anchor.getAttribute("href");
      if (!href || href === window.location.hash) return;
      event.preventDefault();
      event.stopPropagation();
      setLeaveTo(href.replace(/^#\/?/, ""));
    };
    document.addEventListener("click", onClick, true);
    return () => document.removeEventListener("click", onClick, true);
  }, [dirty]);

  const machines = machinesState.data;
  const canManage = Boolean(
    agent && (agent.created_by === session.user?.id || session.can("workspace.agent.manage_any")),
  );
  const machine = machines?.find((item) => item.id === (agent?.machine_id ?? ""));

  const creator = useMemo(() => {
    const member = members.find((item) => item.user_id === agent?.created_by);
    return member ? memberName(member) : agent?.created_by ?? "";
  }, [members, agent?.created_by]);

  const toggleEnabled = async () => {
    if (!agent) return;
    setEnableBusy(true);
    setActionFailure(null);
    try {
      const saved = await updateAgent(
        session.config,
        session.config.workspaceId ?? "",
        agent.id,
        toAgentWrite({ ...draftFrom(agent), enabled: !agent.enabled }),
        agent.config_version,
      );
      setEnableOpen(false);
      toast({ message: t(saved.enabled ? "agent.status.enabledToast" : "agent.status.disabledToast") });
      agentState.reload();
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setEnableBusy(false);
    }
  };

  const toggleArchived = async () => {
    if (!agent) return;
    const archived = !agent.archived_at;
    setArchiveBusy(true);
    setActionFailure(null);
    try {
      const saved = await setAgentArchived(session.config, session.config.workspaceId ?? "", agent.id, archived);
      setArchiveOpen(false);
      const rename = !archived && saved.name !== agent.name;
      toast({
        message: t(rename ? "agent.restore.renamed" : archived ? "agent.archive.done" : "agent.restore.done", {
          name: saved.name,
        }),
      });
      agentState.reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      if (agent.archived_at) toast({ message: failure ? t(failure.messageKey) : t("error.internal_error"), tone: "error" });
      setActionFailure(failure);
    } finally {
      setArchiveBusy(false);
    }
  };

  const requestLeave = (target: string) => {
    if (dirty) setLeaveTo(target);
    else navigate(target);
  };

  const duplicate = async () => {
    if (!agent || duplicating) return;
    setDuplicating(true);
    setActionFailure(null);
    try {
      const copy = await duplicateAgent(session.config, session.config.workspaceId ?? "", agent.id);
      toast({ message: t("common.duplicateDone", { name: copy.name }) });
      requestLeave(`agents/${copy.id}`);
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setDuplicating(false);
    }
  };

  const back = () => requestLeave("agents");

  const openSection = (next: ConfigSection) => {
    if (!canManage) return;
    setSection(next);
    setConfigOpen(true);
  };

  const activeRun = feed.active[0];

  const stopAllRuns = async () => {
    if (stoppingAll || feed.active.length === 0) return;
    setStoppingAll(true);
    try {
      const results = await Promise.allSettled(feed.active.map((run) => cancelRun(session.config, run.id)));
      feed.reload();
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

  const active: ActiveTask | undefined = activeRun
    ? {
        id: activeRun.id,
        topicTitle: activeRun.topic_title || t("agent.studio.tasks.untitled"),
        state: activeRun.state,
        since: activeRun.created_at,
      }
    : undefined;

  if (agentState.loading && !agent) {
    return (
      <PagePad wide>
        <StatePanel kind="loading" title={t("common.loading")} />
      </PagePad>
    );
  }

  if (agentState.failure && !agent) {
    if (agentState.failure.code === "forbidden") {
      return (
        <PagePad wide>
          <StatePanel
            kind="permission"
            title={t("agent.noAccess.title")}
            body={t("agent.noAccess.body")}
            action={
              <Button size="sm" variant="default" onClick={back}>
                {t("agent.back")}
              </Button>
            }
          />
        </PagePad>
      );
    }
    if (agentState.failure.code === "not_found") {
      return (
        <PagePad wide>
          <StatePanel
            kind="notFound"
            title={t("agent.notFound.title")}
            body={t("agent.notFound.body")}
            action={
              <Button size="sm" variant="primary" onClick={back}>
                {t("agent.back")}
              </Button>
            }
          />
        </PagePad>
      );
    }
    return (
      <PagePad wide>
        <ErrorNotice failure={agentState.failure} onRetry={agentState.reload} />
      </PagePad>
    );
  }

  if (!agent) {
    return (
      <PagePad wide>
        <StatePanel kind="loading" title={t("common.loading")} />
      </PagePad>
    );
  }

  if (isUnifiedBot) {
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
              <button
                type="button"
                onClick={back}
                className="inline-flex items-center gap-1.5 rounded-xs text-small text-ink-3 transition-colors duration-150 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
              >
                <ArrowLeft className="ic h-3.5 w-3.5" aria-hidden="true" />
                {t("agent.back")}
              </button>
              <span className="text-small text-ink-4">·</span>
              <span className="text-small text-ink-4">{t("agent.meta.line", { creator, time: format.relative(agent.updated_at) })}</span>
            </div>

            <AgentStage
              agent={agent}
              machine={machine}
              active={active}
              overview={statsState.data}
              statsFailure={Boolean(statsState.failure)}
              buckets={dailyState.data?.buckets ?? []}
              canManage={canManage}
              pendingChanges={totalPendingChanges}
              duplicating={duplicating}
              onConfigure={() => openSection("basic")}
              onToggleEnabled={() => setEnableOpen(true)}
              onToggleArchived={() => (agent.archived_at ? void toggleArchived() : setArchiveOpen(true))}
              onDuplicate={() => void duplicate()}
            />

            {agentState.failure ? <ErrorNotice failure={agentState.failure} onRetry={agentState.reload} className="mt-3" /> : null}
          </>
        }
      >
        <DetailSplit
          main={<AgentTaskFeed feed={feed} onOpenRun={setOpenRun} onStopAll={() => void stopAllRuns()} stopping={stoppingAll} />}
          rail={
            <div className="flex flex-col gap-4">
              <AgentOpsSection agentId={agent.id} />
              <AgentAspects
                agent={agent}
                editable={canManage}
                onEdit={(aspect) => {
                  if (aspect === "prompt") openSection("prompt");
                  if (aspect === "skills") openSection("skills");
                  if (aspect === "extensions") openSection("extensions");
                  if (aspect === "permissions") openSection("permissions");
                  if (aspect === "integrations") openSection("integrations");
                }}
              />
            </div>
          }
        />
      </PageScaffold>

      <AgentSettingsDrawer
        agent={agent}
        members={members}
        machines={machines}
        canManage={canManage}
        open={configOpen}
        section={section}
        onOpenChange={setConfigOpen}
        onSectionChange={setSection}
        botConfigDraft={botConfigDraft}
        onBotConfigDraftChange={setBotConfigDraft}
        showOpenWorkbench={false}
        onAgentDraftChangesChange={setAgentDraftChanges}
        onAgentMutated={() => agentState.reload()}
        onBotChanged={(next) => {
          agentState.reload();
          if (next.enabled && !agent.archived_at) {
            setConfigOpen(false);
            replaceHash(`agents/${agent.id}/bot`);
          }
        }}
      />

      {openRun ? (
        <RunDetailDialog
          topicId={openRun.topic_id}
          runId={openRun.id}
          config={session.config}
          participants={agent ? [{ kind: "agent", id: agent.id, name: agent.name, avatar: agent.avatar, role: "member" }] : undefined}
          onClose={() => setOpenRun(null)}
        />
      ) : null}

      <ConfirmDialog
        open={enableOpen}
        onClose={() => setEnableOpen(false)}
        title={t(agent.enabled ? "agent.disable.title" : "agent.enable.title")}
        body={
          <>
            <p className="m-0">{t(agent.enabled ? "agent.disable.body" : "agent.enable.body")}</p>
            {agentDraftChanges > 0 ? <p className="m-0 mt-2 text-small text-warn">{t("agent.disable.dirtyNote")}</p> : null}
          </>
        }
        confirmLabel={t(agent.enabled ? "agent.action.disable" : "agent.action.enable")}
        danger={agent.enabled}
        busy={enableBusy}
        failure={actionFailure}
        onConfirm={() => void toggleEnabled()}
      />

      <ConfirmDialog
        open={archiveOpen}
        onClose={() => setArchiveOpen(false)}
        title={t("agent.archive.title")}
        body={t("agent.archive.body")}
        confirmLabel={t("agent.action.archive")}
        busy={archiveBusy}
        failure={actionFailure}
        onConfirm={() => void toggleArchived()}
      />

      <Modal
        open={Boolean(leaveTo)}
        onClose={() => setLeaveTo(null)}
        parent={t("nav.agents")}
        title={t("agent.leave.title")}
        description={t("agent.leave.body", { count: totalPendingChanges })}
        footer={
          <>
            <Button onClick={() => setLeaveTo(null)}>{t("agent.leave.stay")}</Button>
            <Button
              variant="accent"
              onClick={() => {
                if (!leaveTo) return;
                const target = leaveTo;
                setLeaveTo(null);
                navigate(target.replace(/^#?\/?/, ""));
              }}
            >
              {t("agent.leave.discard")}
            </Button>
          </>
        }
      >
        <p className="m-0 text-body text-ink-2">{t("agent.leave.hint")}</p>
      </Modal>
    </>
  );
}
