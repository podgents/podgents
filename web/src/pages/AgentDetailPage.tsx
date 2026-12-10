import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowLeft, Globe, KeyRound, ShieldAlert } from "lucide-react";

import { AgentAspects } from "@/components/agents/AgentAspects";
import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import { usePageCrumb } from "@/components/shell/AppShell";
import { AgentSaveBar } from "@/components/agents/AgentSaveBar";
import { AgentStage, type ActiveTask } from "@/components/agents/AgentStage";
import { AgentTaskFeed } from "@/components/agents/AgentTaskFeed";
import { AgentConfigSheet, type ConfigSection } from "@/components/agents/AgentConfigSheet";
import { AgentIntegrationsPane } from "@/components/agents/AgentIntegrationsPane";
import { BotConfigPane, botConfigDraftChanges, type BotConfigDraftSession } from "@/components/agents/BotConfigPane";
import { ExtensionsPane } from "@/components/agents/ExtensionsPane";
import { PermissionGrantPane } from "@/components/agents/PermissionGrantPane";
import { SkillsPane } from "@/components/agents/SkillsPane";
import { VersionHistoryPane } from "@/components/agents/VersionHistoryPane";
import {
  applyDraftPatch,
  countChanges,
  draftFrom,
  isDirty as draftIsDirty,
  toAgentWrite,
  variableIssues,
  type AgentDraft,
} from "@/components/agents/draft";
import { capabilityOf, desktopBuiltinSkills, isDesktopPiTarget } from "@/components/agents/runtime";
import { useToolProbe } from "@/hooks/useToolProbe";
import { useAgentDailyRuns, useAgentRuns, useAgentStats } from "@/hooks/useAgentActivity";
import { launchArgsIssue } from "@/components/agents/launchArgs";
import { ErrorNotice } from "@/components/ErrorNotice";
import { ConfirmDialog } from "@/components/settings/shared";
import { DetailSplit } from "@/components/shell/ModulePage";
import { AgentOpsSection } from "@/components/ops/AgentOpsSection";
import { PagePad, PageScaffold } from "@/components/shell/AppShell";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Modal } from "@/components/ui/modal";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import {
  useAgent,
  useAgentVersions,
  useMcpConnections,
  useMachines,
  useModelService,
  useRuntimeMCPServers,
  useRuntimeSkills,
  useSkills,
} from "@/hooks/useCatalog";
import { useMembers } from "@/hooks/useMembers";
import { useMeta } from "@/hooks/useControlPlane";
import { duplicateAgent, updateAgent, setAgentArchived, type Agent } from "@/lib/catalog";
import { cancelRun } from "@/lib/conversation";
import { ApiFailure, isAgentNameConflict } from "@/lib/errors";
import { errorReasonKey } from "@/lib/messages";
import { useFormat } from "@/lib/useFormat";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { localRuntimeBridge } from "@/lib/desktop";
import { memberName } from "@/components/settings/shared";
import type { StatsRunRow } from "@/lib/stats";

/**
 * Agent console.
 *
 * The page answers what the agent is doing, what it did, and what it is made of;
 * configuration lives in a drawer that opens on the part being edited. Edits land in a
 * local draft and submit once, producing a new config version; the unsaved diff is
 * computed from the real draft and a failed save keeps the input.
 */
export function AgentDetailPage({ agentId }: { agentId: string }) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { toast } = useToast();
  const agentState = useAgent(session.config, agentId);
  const skillsState = useSkills(session.config);
  const machinesState = useMachines(session.config);
  const modelServiceState = useModelService(session.config);
  const metaState = useMeta(session.config);
  // Missing meta (still loading or an older control plane) keeps the option available; only an
  // explicit false hides it.
  const officialRuntimeEnabled = metaState.meta?.features.official_runtime !== false;
  const connectionsState = useMcpConnections(session.config);
  const { members } = useMembers(session.config);
  // A different agent never borrows the previous one's data while its own request is in flight.
  const agent = agentState.data?.id === agentId ? agentState.data : null;
  usePageCrumb(agent ? [agent.name] : null);
  const [base, setBase] = useState<AgentDraft | null>(null);
  const [draft, setDraft] = useState<AgentDraft | null>(null);
  const [version, setVersion] = useState(0);
  /** Agent whose saved config the draft was built from; keeps one agent's draft from rendering under another. */
  const [draftFor, setDraftFor] = useState<string | null>(null);
  const [section, setSection] = useState<ConfigSection>("basic");
  const [configOpen, setConfigOpen] = useState(false);
  const [botConfigDraft, setBotConfigDraft] = useState<BotConfigDraftSession | null>(null);
  const [openRun, setOpenRun] = useState<StatsRunRow | null>(null);
  /** Kept out of the feed so the header control can report its own request state. */
  const [stoppingAll, setStoppingAll] = useState(false);
  const [saving, setSaving] = useState(false);
  const [saveFailure, setSaveFailure] = useState<ApiFailure | null>(null);
  const [actionFailure, setActionFailure] = useState<ApiFailure | null>(null);
  const [enableOpen, setEnableOpen] = useState(false);
  const [enableBusy, setEnableBusy] = useState(false);
  const [archiveOpen, setArchiveOpen] = useState(false);
  const [archiveBusy, setArchiveBusy] = useState(false);
  const [duplicating, setDuplicating] = useState(false);
  const [leaveTo, setLeaveTo] = useState<string | null>(null);
  const keepDraftRef = useRef(false);
  const runtimeSkillsState = useRuntimeSkills(session.config, draft?.machine_id ?? "");
  const runtimeMcpState = useRuntimeMCPServers(session.config, draft?.machine_id ?? "");
  // Version history loads on demand, only when its section is open.
  const versionsState = useAgentVersions(session.config, agentId, configOpen && section === "versions");

  const statsState = useAgentStats(session.config, agentId);
  const dailyState = useAgentDailyRuns(session.config, agentId);
  const feed = useAgentRuns(session.config, agentId);

  const applyAgent = (next: Agent) => {
    const fresh = draftFrom(next);
    setBase(fresh);
    setDraft(fresh);
    setVersion(next.config_version);
    setDraftFor(next.id);
  };

  useEffect(() => {
    if (!agent) return;
    if (keepDraftRef.current) {
      // After a version conflict, load the latest version while keeping local input.
      keepDraftRef.current = false;
      setBase(draftFrom(agent));
      setVersion(agent.config_version);
      return;
    }
    applyAgent(agent);
  }, [agent?.id, agent?.config_version]);

  const changes = base && draft ? countChanges(base, draft) : 0;
  const botChanges = botConfigDraftChanges(botConfigDraft, agentId);
  const totalPendingChanges = changes + botChanges;
  const dirty = (base && draft ? draftIsDirty(base, draft) : false) || botChanges > 0;
  const nameTaken = isAgentNameConflict(saveFailure);

  // Unsaved changes are blocked both on tab close and on in-app navigation.
  useEffect(() => {
    if (!dirty) return;
    const guard = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = "";
    };
    window.addEventListener("beforeunload", guard);
    return () => window.removeEventListener("beforeunload", guard);
  }, [dirty]);

  // In-app links are intercepted on pointer down, before the route swaps and unmounts.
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
  const modelService = modelServiceState.data;
  const officialModels = modelService?.models ?? [];
  const modelServiceReady = Boolean(modelService?.api_key_configured && modelService.models.length > 0);
  const localRuntimeAvailable =
    Boolean(localRuntimeBridge()) && (session.can("infra.runtime.local") || agent?.runtime_kind === "local");
  const [localMachineId, setLocalMachineId] = useState("");
  useEffect(() => {
    const bridge = localRuntimeBridge();
    const workspaceId = session.config.workspaceId ?? "";
    if (!bridge || !workspaceId) {
      setLocalMachineId("");
      return;
    }
    let active = true;
    void bridge
      .status()
      .then((status) => {
        if (active) setLocalMachineId(status.machineIds?.[workspaceId] ?? "");
      })
      .catch(() => {
        if (active) setLocalMachineId("");
      });
    return () => {
      active = false;
    };
  }, [session.config.workspaceId]);
  const canManage = Boolean(
    agent && (agent.created_by === session.user?.id || session.can("workspace.agent.manage_any")),
  );
  const agentSkills = agent?.skills ?? [];
  const unavailableSkills = agentSkills.filter((skill) => !skill.available).map((skill) => skill.id);
  const unavailableMcp = (agent?.mcp_servers ?? []).filter((server) => !server.available).map((server) => server.connection_id);

  const machine = machines?.find((item) => item.id === (draft?.machine_id ?? ""));
  const toolProbe = useToolProbe(
    session.config,
    draft?.machine_id ?? "",
    machine?.tools_probed_at,
    machinesState.reload,
  );
  const tool = machine?.tools.find((item) => item.tool === draft?.tool);
  const skillsCapability = capabilityOf(tool?.capabilities ?? [], "skills");
  const skillsDisabled = Boolean(skillsCapability && skillsCapability.status !== "supported");

  const blockedReason = useMemo(() => {
    if (!draft) return undefined;
    if (!draft.name.trim()) return t("agent.validation.nameRequired");
    if (draft.runtime_kind === "official") {
      if (!officialRuntimeEnabled) return t("agent.runtime.disabled");
      if (!modelServiceReady) return t("agent.runtime.modelServiceMissing");
      if (!draft.model) return t("agent.validation.modelRequired");
    } else if (draft.runtime_kind === "local") {
      if (!modelServiceReady) return t("agent.runtime.modelServiceMissing");
      if (!draft.model) return t("agent.validation.modelRequired");
    } else if (!draft.machine_id) {
      return t("agent.validation.machineRequired");
    }
    const selectedUnavailable = draft.skills.filter((id) => unavailableSkills.includes(id));
    if (selectedUnavailable.length > 0) return t("agent.save.blockedSkill");
    const selectedMcp = draft.mcp.filter((id) => unavailableMcp.includes(id));
    if (selectedMcp.length > 0) return t("agent.save.blockedMcp");
    if (variableIssues(draft.variables).length > 0) return t("agent.save.blockedVariables");
    if (launchArgsIssue(draft.launchArgs)) return t("agent.save.blockedLaunchArgs");
    return undefined;
  }, [draft, unavailableSkills, unavailableMcp, modelServiceReady, officialRuntimeEnabled, t]);

  const creator = useMemo(() => {
    const member = members.find((item) => item.user_id === agent?.created_by);
    return member ? memberName(member) : agent?.created_by ?? "";
  }, [members, agent?.created_by]);

  // Version creators resolve from user ids to display names.
  const actorName = (userId: string) => {
    const member = members.find((item) => item.user_id === userId);
    return member ? memberName(member) : userId;
  };

  const update = (patch: Partial<AgentDraft>) => {
    // Renaming answers a name conflict, so the notice goes away as soon as the field changes.
    if (patch.name !== undefined && isAgentNameConflict(saveFailure)) setSaveFailure(null);
    setDraft((current) => {
      if (!current) return current;
      const wasDesktopPi = isDesktopPiTarget(
        current.runtime_kind,
        current.tool,
        machines?.find((item) => item.id === current.machine_id),
      );
      const merged = applyDraftPatch(current, patch);
      const nowDesktopPi = isDesktopPiTarget(
        merged.runtime_kind,
        merged.tool,
        machines?.find((item) => item.id === merged.machine_id),
      );
      let nextSkills = merged.skills;
      if (!wasDesktopPi && nowDesktopPi) {
        const defaults = desktopBuiltinSkills(skillsState.data).map((skill) => skill.id);
        nextSkills = Array.from(new Set([...merged.skills, ...defaults]));
      }
      // Switching machine or tool invalidates the old runtime skill switches.
      const targetChanged =
        merged.machine_id !== current.machine_id || merged.tool !== current.tool;
      return {
        ...merged,
        skills: nextSkills,
        ...(targetChanged ? { runtimeSkills: [] } : {}),
      };
    });
  };

  const save = async () => {
    if (!draft || !agent || blockedReason) return;
    setSaving(true);
    setSaveFailure(null);
    try {
      const saved = await updateAgent(session.config, session.config.workspaceId ?? "", agent.id, toAgentWrite(draft), version);
      applyAgent(saved);
      setVersion(saved.config_version);
      toast({ message: t("agent.save.saved") });
      agentState.reload();
      skillsState.reload();
      connectionsState.reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      setSaveFailure(failure);
      if (failure?.code === "precondition_failed") {
        keepDraftRef.current = true;
        agentState.reload();
      }
    } finally {
      setSaving(false);
    }
  };

  const discard = () => {
    if (!agent) return;
    setDraft(draftFrom(agent));
    setBase(draftFrom(agent));
    setSaveFailure(null);
  };

  /** Disabling or enabling writes only this field, applied to the saved config. */
  const toggleEnabled = async () => {
    if (!agent || !draft) return;
    setEnableBusy(true);
    setActionFailure(null);
    try {
      const saved = await updateAgent(
        session.config,
        session.config.workspaceId ?? "",
        agent.id,
        toAgentWrite({ ...draftFrom(agent), enabled: !agent.enabled }),
        version,
      );
      setBase(draftFrom(saved));
      setDraft((current) => (current ? { ...current, enabled: saved.enabled } : draftFrom(saved)));
      setVersion(saved.config_version);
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
      // A restore can hand back another name when the old one was taken while it was archived.
      const rename = !archived && saved.name !== agent.name;
      toast({
        message: t(rename ? "agent.restore.renamed" : archived ? "agent.archive.done" : "agent.restore.done", {
          name: saved.name,
        }),
      });
      agentState.reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      // Restoring runs without a dialog, so its failure needs somewhere else to land.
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

  // One click settles every open run of this agent: queued runs stop in the control plane,
  // running ones record a cancel request that the executor picks up on its next poll.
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

  if (!agent || !draft || !base || draftFor !== agent.id) {
    // One commit between a loaded agent and its draft: show the same waiting view rather than an empty page.
    return (
      <PagePad wide>
        <StatePanel kind="loading" title={t("common.loading")} />
      </PagePad>
    );
  }

  return (
    <>
      <PageScaffold wide fill header={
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
            onOpenBot={() => requestLeave(`agents/${agent.id}/bot`)}
            onToggleEnabled={() => setEnableOpen(true)}
            onToggleArchived={() => (agent.archived_at ? void toggleArchived() : setArchiveOpen(true))}
            onDuplicate={() => void duplicate()}
          />

          {agentState.failure ? <ErrorNotice failure={agentState.failure} onRetry={agentState.reload} className="mt-3" /> : null}
        </>
      }>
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

      <AgentConfigSheet
        agent={agent}
        open={configOpen}
        section={section}
        onOpenChange={setConfigOpen}
        onSectionChange={setSection}
        dirtySections={botChanges > 0 ? { bot: true } : undefined}
        footer={
          changes > 0 && section !== "bot" && section !== "integrations" && section !== "permissions" && section !== "versions" ? (
            <AgentSaveBar
              changes={changes}
              saving={saving}
              failure={saveFailure}
              blockedReason={blockedReason}
              onSave={() => void save()}
              onDiscard={discard}
            />
          ) : null
        }
      >
        {section === "basic" ? (
          <Card className="p-5">
            <AgentBasicFields
              agentId={agent.id}
              draft={draft}
              liveSlots={agent.runtime_pool?.slots}
              machines={machines}
              disabled={!canManage}
              only="runtime"
              probingTools={toolProbe.probing}
              onProbeTools={() => void toolProbe.probe()}
              models={officialModels}
              modelServiceConfigured={modelServiceReady}
              officialRuntimeEnabled={officialRuntimeEnabled}
              localRuntimeAvailable={localRuntimeAvailable}
              localMachineId={localMachineId}
              localOwnerId={agent.created_by}
              errors={{
                name: draft.name.trim()
                  ? nameTaken
                    ? t("agent.validation.nameTaken")
                    : undefined
                  : t("agent.validation.nameRequired"),
                machine:
                  draft.runtime_kind !== "machine" || draft.machine_id
                    ? undefined
                    : t("agent.validation.machineRequired"),
                model:
                  draft.runtime_kind !== "machine" && !draft.model
                    ? t("agent.validation.modelRequired")
                    : undefined,
              }}
              onChange={update}
            />
          </Card>
        ) : null}

        {section === "bot" ? (
          <BotConfigPane
            agent={agent}
            members={members}
            canManage={canManage}
            virtualDesktopEnabled={Boolean(
              machines?.find((item) => item.id === agent.machine_id)?.virtual_desktop?.enabled,
            )}
            workspacePoolEnabled={Boolean(
              machines?.some((item) => item.virtual_desktop_pool?.enabled),
            )}
            machines={machines ?? []}
            draftSession={botConfigDraft}
            onDraftSessionChange={setBotConfigDraft}
            onChanged={() => agentState.reload()}
          />
        ) : null}

        {section === "integrations" ? (
          <AgentIntegrationsPane
            agent={agent}
            members={members}
            canManage={canManage}
            onChanged={() => agentState.reload()}
          />
        ) : null}

        {section === "prompt" ? (
          <Card className="p-5">
            <AgentBasicFields
              agentId={agent.id}
              draft={draft}
              liveSlots={agent.runtime_pool?.slots}
              machines={machines}
              disabled={!canManage}
              only="prompt"
              promptRows={16}
              models={officialModels}
              modelServiceConfigured={modelServiceReady}
              officialRuntimeEnabled={officialRuntimeEnabled}
              localRuntimeAvailable={localRuntimeAvailable}
              localMachineId={localMachineId}
              localOwnerId={agent.created_by}
              errors={{}}
              onChange={update}
            />
          </Card>
        ) : null}

        {section === "permissions" ? (
          <div className="flex flex-col gap-4">
            <PermissionGrantPane agent={agent} onSaved={() => agentState.reload()} />
            <PermissionRulesCard />
          </div>
        ) : null}

        {section === "skills" ? (
          <SkillsPane
            config={session.config}
            catalog={skillsState.data ?? []}
            loading={skillsState.loading}
            failure={skillsState.failure}
            onReload={skillsState.reload}
            readOnly={!canManage}
            selected={draft.skills}
            onChange={(next) => update({ skills: next })}
            followLatest={draft.followLatestSkills}
            onFollowLatestChange={(next) => update({ followLatestSkills: next })}
            disabled={skillsDisabled}
            disabledReason={skillsCapability?.note}
            canManage={session.can("workspace.agent.manage_any")}
            boundRefs={agentSkills}
            tool={draft.tool}
            runtimeSkills={runtimeSkillsState.data}
            runtimeLoading={runtimeSkillsState.loading}
            runtimeFailure={runtimeSkillsState.failure}
            onRuntimeReload={runtimeSkillsState.reload}
            runtimeSelected={draft.runtimeSkills}
            onRuntimeChange={(next) => update({ runtimeSkills: next })}
          />
        ) : null}

        {section === "extensions" ? (
          <ExtensionsPane
            mcp={draft.mcp}
            onMcpChange={(next) => update({ mcp: next })}
            connections={connectionsState.data}
            connectionsLoading={connectionsState.loading}
            connectionsFailure={connectionsState.failure}
            onConnectionsReload={connectionsState.reload}
            boundRefs={agent.mcp_servers ?? []}
            readOnly={!canManage}
            tool={draft.tool}
            runtimeMcpServers={runtimeMcpState.data}
            runtimeMcpLoading={runtimeMcpState.loading}
            runtimeMcpFailure={runtimeMcpState.failure}
            onRuntimeMcpReload={runtimeMcpState.reload}
            variables={draft.variables}
            onVariablesChange={(next) => update({ variables: next })}
          />
        ) : null}

        {section === "versions" ? (
          <VersionHistoryPane
            agent={agent}
            versions={versionsState}
            actorName={actorName}
            canManage={canManage}
            dirtyChanges={changes}
            onRestored={(next) => {
              // Restore returns the new effective config: refresh the draft and version number,
              // then re-read the list so the "current" marker and history count follow.
              applyAgent(next);
              setVersion(next.config_version);
              agentState.reload();
              versionsState.reload();
            }}
          />
        ) : null}
      </AgentConfigSheet>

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
            {changes > 0 ? <p className="m-0 mt-2 text-small text-warn">{t("agent.disable.dirtyNote")}</p> : null}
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

function PermissionRulesCard() {
  const { t } = useI18n();
  return (
    <Card>
      <div className="flex items-center gap-2.5 border-b border-line-soft px-[18px] py-3.5">
        <ShieldAlert className="ic text-brand-500" aria-hidden="true" />
        <h3 className="m-0 text-base-lg font-semibold text-ink">{t("agent.perm.rules.title")}</h3>
      </div>
      <div className="flex flex-col gap-3 px-[18px] py-4 text-small leading-relaxed text-ink-2">
        <div className="flex items-start gap-2.5">
          <Globe className="ic mt-0.5 flex-none text-brand-500" aria-hidden="true" />
          <span>{t("agent.perm.rules.public")}</span>
        </div>
        <div className="flex items-start gap-2.5">
          <KeyRound className="ic mt-0.5 flex-none text-amber" aria-hidden="true" />
          <span>{t("agent.perm.rules.elevation")}</span>
        </div>
      </div>
    </Card>
  );
}
