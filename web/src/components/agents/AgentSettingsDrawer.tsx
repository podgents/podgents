import { useEffect, useMemo, useRef, useState } from "react";
import { Archive, ArchiveRestore, Copy, Globe, KeyRound, Pause, Play, ShieldAlert } from "lucide-react";

import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import { AgentConfigSheet, type ConfigSection } from "@/components/agents/AgentConfigSheet";
import { AgentIntegrationsPane } from "@/components/agents/AgentIntegrationsPane";
import { AgentSaveBar } from "@/components/agents/AgentSaveBar";
import { BotConfigPane, botConfigDraftChanges, type BotConfigDraftSession } from "@/components/agents/BotConfigPane";
import { ExtensionsPane } from "@/components/agents/ExtensionsPane";
import { PermissionGrantPane } from "@/components/agents/PermissionGrantPane";
import { SkillsPane } from "@/components/agents/SkillsPane";
import { VersionHistoryPane } from "@/components/agents/VersionHistoryPane";
import {
  applyDraftPatch,
  countChanges,
  draftFrom,
  toAgentWrite,
  variableIssues,
  type AgentDraft,
} from "@/components/agents/draft";
import { launchArgsIssue } from "@/components/agents/launchArgs";
import { capabilityOf, desktopBuiltinSkills, isDesktopPiTarget } from "@/components/agents/runtime";
import { ConfirmDialog, memberName } from "@/components/settings/shared";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { useToast } from "@/components/ui/toast";
import {
  catalogKey,
  useAgentVersions,
  useMachines,
  useMcpConnections,
  useModelService,
  useRuntimeMCPServers,
  useRuntimeSkills,
  useSkills,
} from "@/hooks/useCatalog";
import { useMeta } from "@/hooks/useControlPlane";
import { useToolProbe } from "@/hooks/useToolProbe";
import type { BotView } from "@/lib/bot";
import { duplicateAgent, setAgentArchived, updateAgent, type Agent, type Machine } from "@/lib/catalog";
import { localRuntimeBridge } from "@/lib/desktop";
import { ApiFailure, isAgentNameConflict } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import { errorReasonKey } from "@/lib/messages";
import { invalidateShared } from "@/lib/resourceCache";
import { useSession } from "@/lib/session";

export interface AgentSettingsDrawerProps {
  agent: Agent;
  members: Member[];
  machines?: Machine[] | null;
  canManage: boolean;
  open: boolean;
  section: ConfigSection;
  onOpenChange: (open: boolean) => void;
  onSectionChange: (section: ConfigSection) => void;
  /** Optional preloaded BotView when hosted inside the Bot Core Hub. */
  botView?: BotView | null;
  onReloadBot?: () => void;
  botConfigDraft: BotConfigDraftSession | null;
  onBotConfigDraftChange: (next: BotConfigDraftSession | null) => void;
  showOpenWorkbench?: boolean;
  /** Show compact duplicate / enable / archive controls in the drawer header. */
  showLifecycleActions?: boolean;
  /** Reports the number of unsaved Agent draft changes (excluding BotConfigPane). */
  onAgentDraftChangesChange?: (count: number) => void;
  /** Invoked after saving, restoring a version, enabling/disabling, or archiving the Agent. */
  onAgentMutated: (updated?: Agent) => void;
  /** Invoked after toggling or updating Bot configuration. */
  onBotChanged?: (next: BotView) => void;
  /** Invoked after duplicating the Agent with the newly created copy. */
  onDuplicated?: (copy: Agent) => void;
}

/**
 * Full 8-section Agent/Bot configuration drawer shared by `AgentDetailPage` and `BotWorkbench`.
 * Holds the local Agent draft and save bar so unsaved edits persist across section switches and drawer toggles.
 */
export function AgentSettingsDrawer({
  agent,
  members,
  machines: propMachines,
  canManage,
  open,
  section,
  onOpenChange,
  onSectionChange,
  botView,
  onReloadBot,
  botConfigDraft,
  onBotConfigDraftChange,
  showOpenWorkbench = false,
  showLifecycleActions = false,
  onAgentDraftChangesChange,
  onAgentMutated,
  onBotChanged,
  onDuplicated,
}: AgentSettingsDrawerProps) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const workspaceId = session.config.workspaceId ?? "";

  const skillsState = useSkills(session.config);
  const fetchedMachines = useMachines(session.config);
  const machines = propMachines !== undefined ? propMachines : fetchedMachines.data;
  const modelServiceState = useModelService(session.config);
  const metaState = useMeta(session.config);
  const officialRuntimeEnabled = metaState.meta?.features.official_runtime !== false;
  const connectionsState = useMcpConnections(session.config);

  const [base, setBase] = useState<AgentDraft>(() => draftFrom(agent));
  const [draft, setDraft] = useState<AgentDraft>(() => draftFrom(agent));
  const [version, setVersion] = useState(agent.config_version);
  const [draftFor, setDraftFor] = useState(agent.id);
  const [saving, setSaving] = useState(false);
  const [saveFailure, setSaveFailure] = useState<ApiFailure | null>(null);
  const [actionFailure, setActionFailure] = useState<ApiFailure | null>(null);
  const [enableOpen, setEnableOpen] = useState(false);
  const [enableBusy, setEnableBusy] = useState(false);
  const [archiveOpen, setArchiveOpen] = useState(false);
  const [archiveBusy, setArchiveBusy] = useState(false);
  const [duplicating, setDuplicating] = useState(false);
  const keepDraftRef = useRef(false);

  const runtimeSkillsState = useRuntimeSkills(session.config, open ? (draft.machine_id ?? "") : "");
  const runtimeMcpState = useRuntimeMCPServers(session.config, open ? (draft.machine_id ?? "") : "");
  const versionsState = useAgentVersions(session.config, agent.id, open && section === "versions");

  const applyAgent = (next: Agent) => {
    const fresh = draftFrom(next);
    setBase(fresh);
    setDraft(fresh);
    setVersion(next.config_version);
    setDraftFor(next.id);
  };

  useEffect(() => {
    if (keepDraftRef.current && draftFor === agent.id) {
      keepDraftRef.current = false;
      setBase(draftFrom(agent));
      setVersion(agent.config_version);
      return;
    }
    applyAgent(agent);
    setSaveFailure(null);
  }, [agent.id, agent.config_version]);

  const changes = draftFor === agent.id ? countChanges(base, draft) : 0;
  const botChanges = botConfigDraftChanges(botConfigDraft, agent.id);
  const botEnabled = Boolean(botView ? botView.enabled : agent.bot?.enabled);
  const nameTaken = isAgentNameConflict(saveFailure);

  useEffect(() => {
    onAgentDraftChangesChange?.(changes);
  }, [changes, onAgentDraftChangesChange]);

  const modelService = modelServiceState.data;
  const officialModels = modelService?.models ?? [];
  const modelServiceReady = Boolean(modelService?.api_key_configured && modelService.models.length > 0);
  const localRuntimeAvailable =
    Boolean(localRuntimeBridge()) && (session.can("infra.runtime.local") || agent.runtime_kind === "local");

  const [localMachineId, setLocalMachineId] = useState("");
  useEffect(() => {
    const bridge = localRuntimeBridge();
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
  }, [workspaceId]);

  const agentSkills = agent.skills ?? [];
  const unavailableSkills = agentSkills.filter((skill) => !skill.available).map((skill) => skill.id);
  const unavailableMcp = (agent.mcp_servers ?? [])
    .filter((server) => !server.available)
    .map((server) => server.connection_id);

  const machine = machines?.find((item) => item.id === (draft.machine_id ?? ""));
  const toolProbe = useToolProbe(
    session.config,
    draft.machine_id ?? "",
    machine?.tools_probed_at,
    fetchedMachines.reload,
  );
  const tool = machine?.tools.find((item) => item.tool === draft.tool);
  const skillsCapability = capabilityOf(tool?.capabilities ?? [], "skills");
  const skillsDisabled = Boolean(skillsCapability && skillsCapability.status !== "supported");

  const blockedReason = useMemo(() => {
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
    if (draft.skills.some((id) => unavailableSkills.includes(id))) return t("agent.save.blockedSkill");
    if (draft.mcp.some((id) => unavailableMcp.includes(id))) return t("agent.save.blockedMcp");
    if (variableIssues(draft.variables).length > 0) return t("agent.save.blockedVariables");
    if (launchArgsIssue(draft.launchArgs)) return t("agent.save.blockedLaunchArgs");
    return undefined;
  }, [draft, unavailableSkills, unavailableMcp, modelServiceReady, officialRuntimeEnabled, t]);

  const actorName = (userId: string) => {
    const member = members.find((item) => item.user_id === userId);
    return member ? memberName(member) : userId;
  };

  const invalidateCaches = () => {
    invalidateShared(catalogKey(session.config, "agents"));
    invalidateShared(catalogKey(session.config, "agents:paged"));
    invalidateShared(catalogKey(session.config, `agent:${agent.id}`));
  };

  const update = (patch: Partial<AgentDraft>) => {
    if (patch.name !== undefined && isAgentNameConflict(saveFailure)) setSaveFailure(null);
    setDraft((current) => {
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
      const targetChanged = merged.machine_id !== current.machine_id || merged.tool !== current.tool;
      return {
        ...merged,
        skills: nextSkills,
        ...(targetChanged ? { runtimeSkills: [] } : {}),
      };
    });
  };

  const save = async () => {
    if (!workspaceId || blockedReason) return;
    setSaving(true);
    setSaveFailure(null);
    try {
      const saved = await updateAgent(session.config, workspaceId, agent.id, toAgentWrite(draft), version);
      applyAgent(saved);
      setVersion(saved.config_version);
      invalidateCaches();
      toast({ message: t("agent.save.saved") });
      onAgentMutated(saved);
      skillsState.reload();
      connectionsState.reload();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      setSaveFailure(failure);
      if (failure?.code === "precondition_failed") {
        keepDraftRef.current = true;
        onAgentMutated();
      } else if (failure) {
        const reason = errorReasonKey(failure.code, failure.details?.reason);
        if (reason) toast({ message: t(reason), tone: "error" });
      }
    } finally {
      setSaving(false);
    }
  };

  const discard = () => {
    applyAgent(agent);
    setSaveFailure(null);
  };

  const toggleEnabled = async () => {
    if (!workspaceId || enableBusy) return;
    setEnableBusy(true);
    setActionFailure(null);
    try {
      const saved = await updateAgent(
        session.config,
        workspaceId,
        agent.id,
        toAgentWrite({ ...draftFrom(agent), enabled: !agent.enabled }),
        version,
      );
      setBase(draftFrom(saved));
      setDraft((current) => ({ ...current, enabled: saved.enabled }));
      setVersion(saved.config_version);
      setEnableOpen(false);
      invalidateCaches();
      toast({ message: t(saved.enabled ? "agent.status.enabledToast" : "agent.status.disabledToast") });
      onAgentMutated(saved);
    } catch (error) {
      setActionFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setEnableBusy(false);
    }
  };

  const toggleArchived = async () => {
    if (!workspaceId || archiveBusy) return;
    const archived = !agent.archived_at;
    setArchiveBusy(true);
    setActionFailure(null);
    try {
      const saved = await setAgentArchived(session.config, workspaceId, agent.id, archived);
      setArchiveOpen(false);
      invalidateCaches();
      const rename = !archived && saved.name !== agent.name;
      toast({
        message: t(rename ? "agent.restore.renamed" : archived ? "agent.archive.done" : "agent.restore.done", {
          name: saved.name,
        }),
      });
      onAgentMutated(saved);
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      if (agent.archived_at) {
        toast({ message: failure ? t(failure.messageKey) : t("error.internal_error"), tone: "error" });
      }
      setActionFailure(failure);
    } finally {
      setArchiveBusy(false);
    }
  };

  const duplicate = async () => {
    if (!workspaceId || duplicating) return;
    setDuplicating(true);
    setActionFailure(null);
    try {
      const copy = await duplicateAgent(session.config, workspaceId, agent.id);
      invalidateCaches();
      toast({ message: t("common.duplicateDone", { name: copy.name }) });
      onOpenChange(false);
      onDuplicated?.(copy);
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) : t("error.internal_error"), tone: "error" });
    } finally {
      setDuplicating(false);
    }
  };

  const dirtySections = useMemo(() => {
    const map: Partial<Record<ConfigSection, boolean>> = {};
    if (botChanges > 0) map.bot = true;
    if (changes > 0) {
      if (base.role_prompt !== draft.role_prompt) map.prompt = true;
      if (
        base.skills.join(",") !== draft.skills.join(",") ||
        base.followLatestSkills !== draft.followLatestSkills ||
        base.runtimeSkills.join(",") !== draft.runtimeSkills.join(",")
      ) {
        map.skills = true;
      }
      if (
        base.mcp.join(",") !== draft.mcp.join(",") ||
        JSON.stringify(base.variables) !== JSON.stringify(draft.variables)
      ) {
        map.extensions = true;
      }
      if (
        base.name !== draft.name ||
        base.avatar !== draft.avatar ||
        base.description !== draft.description ||
        base.visibility !== draft.visibility ||
        base.runtime_kind !== draft.runtime_kind ||
        base.machine_id !== draft.machine_id ||
        base.tool !== draft.tool ||
        base.model !== draft.model ||
        base.thinking_level !== draft.thinking_level ||
        base.fast_mode !== draft.fast_mode ||
        base.work_dir !== draft.work_dir ||
        base.launchArgs !== draft.launchArgs ||
        JSON.stringify(base.runtime_pool) !== JSON.stringify(draft.runtime_pool)
      ) {
        map.basic = true;
      }
    }
    return Object.keys(map).length > 0 ? map : undefined;
  }, [base, draft, changes, botChanges]);

  const headerAction =
    showLifecycleActions && canManage ? (
      <>
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={t("common.duplicate")}
          title={t("common.duplicate")}
          disabled={duplicating}
          onClick={() => void duplicate()}
          className="text-ink-3 hover:text-ink"
        >
          <Copy className="ic h-3.5 w-3.5" aria-hidden="true" />
        </Button>
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={t(agent.enabled ? "agent.action.disable" : "agent.action.enable")}
          title={t(agent.enabled ? "agent.action.disable" : "agent.action.enable")}
          disabled={enableBusy}
          onClick={() => setEnableOpen(true)}
          className="text-ink-3 hover:text-ink"
        >
          {agent.enabled ? (
            <Pause className="ic h-3.5 w-3.5" aria-hidden="true" />
          ) : (
            <Play className="ic h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
          )}
        </Button>
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={t(agent.archived_at ? "agent.action.restore" : "agent.action.archive")}
          title={t(agent.archived_at ? "agent.action.restore" : "agent.action.archive")}
          disabled={archiveBusy}
          onClick={() => (agent.archived_at ? void toggleArchived() : setArchiveOpen(true))}
          className="text-ink-3 hover:text-ink"
        >
          {agent.archived_at ? (
            <ArchiveRestore className="ic h-3.5 w-3.5" aria-hidden="true" />
          ) : (
            <Archive className="ic h-3.5 w-3.5" aria-hidden="true" />
          )}
        </Button>
      </>
    ) : undefined;

  return (
    <>
      <AgentConfigSheet
        agent={agent}
        open={open}
        section={section}
        onOpenChange={onOpenChange}
        onSectionChange={onSectionChange}
        dirtySections={dirtySections}
        headerAction={headerAction}
        footer={
          changes > 0 &&
          section !== "bot" &&
          section !== "integrations" &&
          section !== "permissions" &&
          section !== "versions" ? (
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
              botEnabled={botEnabled}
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
            botView={botView}
            virtualDesktopEnabled={Boolean(
              machines?.find((item) => item.id === agent.machine_id)?.virtual_desktop?.enabled,
            )}
            workspacePoolEnabled={Boolean(
              botView?.status.virtual_desktop?.pool_ready ||
                machines?.some((item) => item.virtual_desktop_pool?.enabled),
            )}
            machines={machines ?? []}
            draftSession={botConfigDraft}
            onDraftSessionChange={onBotConfigDraftChange}
            onReloadBot={onReloadBot}
            showOpenWorkbench={showOpenWorkbench}
            onChanged={(next) => {
              onBotChanged?.(next);
              onAgentMutated();
            }}
          />
        ) : null}

        {section === "integrations" ? (
          <AgentIntegrationsPane
            agent={agent}
            members={members}
            canManage={canManage}
            onChanged={() => onAgentMutated()}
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
              botEnabled={botEnabled}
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
            <PermissionGrantPane agent={agent} onSaved={() => onAgentMutated()} />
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
              applyAgent(next);
              setVersion(next.config_version);
              invalidateCaches();
              onAgentMutated(next);
              versionsState.reload();
            }}
          />
        ) : null}
      </AgentConfigSheet>

      {showLifecycleActions ? (
        <>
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
        </>
      ) : null}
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
