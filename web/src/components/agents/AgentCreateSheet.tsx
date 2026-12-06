import { useEffect, useMemo, useRef, useState } from "react";
import { Send } from "lucide-react";

import { AgentBasicFields } from "@/components/agents/AgentBasicFields";
import { AgentNameConflictNotice } from "@/components/agents/AgentNameConflictNotice";
import { AgentFillBack, AgentFillEntry } from "@/components/agents/AgentPicker";
import { AgentDelegationStage, useAgentDelegation } from "@/components/create/delegation";
import { ErrorNotice } from "@/components/ErrorNotice";
import { ConfirmDialog } from "@/components/settings/shared";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { useMachines, useModelService, useSkills } from "@/hooks/useCatalog";
import { useMeta } from "@/hooks/useControlPlane";
import { useToolProbe } from "@/hooks/useToolProbe";
import { applyDraftPatch, countChanges, emptyDraft, toAgentWrite, type AgentDraft } from "@/components/agents/draft";
import { launchArgsIssue } from "@/components/agents/launchArgs";
import { activeMachines, desktopBuiltinSkills, isDesktopPiTarget, usableTools } from "@/components/agents/runtime";
import { TOOL_META, createAgent, type Agent } from "@/lib/catalog";
import { localRuntimeBridge } from "@/lib/desktop";
import { ApiFailure, isAgentNameConflict } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";

/**
 * Create an agent in a side sheet.
 *
 * Creation fills in only the basic fields: permissions, skills and variables are expanded on the
 * agent page so the form is not overloaded at once. Machines and tools reflect real connections;
 * when no machine is available, no fake default machine is offered. Visibility and the working
 * directory stay under "More settings".
 */
export function AgentCreateSheet({ open, onClose }: { open: boolean; onClose: () => void }) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const machinesState = useMachines(session.config);
  const machines = useMemo(() => activeMachines(machinesState.data), [machinesState.data]);
  const modelServiceState = useModelService(session.config);
  const skillsState = useSkills(session.config, open);
  const metaState = useMeta(session.config);
  const officialRuntimeEnabled = metaState.meta?.features.official_runtime !== false;
  const officialModels = modelServiceState.data?.models ?? [];
  const modelServiceReady = Boolean(
    modelServiceState.data?.api_key_configured && modelServiceState.data.models.length > 0,
  );
  // The desktop shell is the only place that can start a local runtime, and only members allowed to
  // enable it may choose it; the web build never offers it.
  const localRuntime = Boolean(localRuntimeBridge()) && session.can("infra.runtime.local");
  const [localMachineId, setLocalMachineId] = useState("");
  const workspaceId = session.config.workspaceId ?? "";
  const userId = session.user?.id ?? "";
  const runtimeTouched = useRef(false);
  const skillsTouched = useRef(false);
  const justOpened = useRef(false);
  const [draft, setDraft] = useState<AgentDraft>(emptyDraft);
  const [base, setBase] = useState<AgentDraft>(emptyDraft);
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [confirmClose, setConfirmClose] = useState(false);
  const [nameTouched, setNameTouched] = useState(false);
  // Alternatively, skip the form: pick an agent first, then write a brief for it.
  const delegation = useAgentDelegation();
  const busyVisible = useMinimumVisible(busy, MIN_ACTION_MS);

  useEffect(() => {
    const bridge = localRuntimeBridge();
    if (!open || !bridge || !workspaceId) {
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
  }, [open, workspaceId]);

  useEffect(() => {
    if (!open) {
      justOpened.current = false;
      return;
    }
    const initial: AgentDraft =
      localRuntime && modelServiceReady
        ? { ...emptyDraft(), runtime_kind: "local", tool: "pi", visibility: "private" }
        : emptyDraft();
    runtimeTouched.current = localRuntime && modelServiceReady;
    skillsTouched.current = false;
    justOpened.current = true;
    setDraft(initial);
    setBase(initial);
    setFailure(null);
    setNameTouched(false);
    delegation.reset();
    // The default runtime is fixed when the sheet opens; later data loads must not rewrite the form.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  // Once machines arrive, select the first usable one instead of leaving an unsavable empty
  // choice; auto-selection does not count as a user edit.
  useEffect(() => {
    if (justOpened.current) {
      justOpened.current = false;
      return;
    }
    if (!open || !machines || draft.machine_id) return;
    if (draft.runtime_kind === "local") {
      const ownDesktops = machines.filter(
        (item) => item.kind === "desktop" && (!userId || !item.owner_user_id || item.owner_user_id === userId),
      );
      const preferred =
        ownDesktops.find((item) => item.id === localMachineId) ??
        ownDesktops.find((item) => item.daemon_state === "online") ??
        ownDesktops[0];
      if (!preferred) return;
      const next = applyDraftPatch(draft, { machine_id: preferred.id });
      setDraft(next);
      setBase(next);
      return;
    }
    // A draft that already picked official must not be rewritten when the machine list arrives later.
    if (draft.runtime_kind !== "machine") return;
    // Desktop default: a new Agent runs on the bundled Pi unless the user chose otherwise.
    if (localRuntime && modelServiceReady && !runtimeTouched.current) {
      const ownDesktops = machines.filter(
        (item) => item.kind === "desktop" && (!userId || !item.owner_user_id || item.owner_user_id === userId),
      );
      const preferred =
        ownDesktops.find((item) => item.id === localMachineId) ??
        ownDesktops.find((item) => item.daemon_state === "online") ??
        ownDesktops[0];
      const next = applyDraftPatch(draft, {
        runtime_kind: "local" as const,
        tool: "pi" as const,
        visibility: "private" as const,
        machine_id: preferred?.id ?? "",
      });
      runtimeTouched.current = true;
      setDraft(next);
      setBase(next);
      return;
    }
    const candidates = machines.filter((machine) => usableTools(machine).length > 0);
    if (candidates.length === 0) {
      // No usable machine: the platform host can still run the Agent, so start there instead of
      // showing an empty form the user cannot submit.
      if (!modelServiceReady || !officialRuntimeEnabled) return;
      const next = applyDraftPatch(draft, { runtime_kind: "official" as const, tool: "pi" as const, machine_id: "", model: "" });
      setDraft(next);
      setBase(next);
      return;
    }
    const first = candidates.find((machine) => machine.daemon_state === "online") ?? candidates[0];
    const tool = usableTools(first)[0]?.tool ?? draft.tool;
    const next = applyDraftPatch(draft, { machine_id: first?.id ?? "", tool });
    setDraft(next);
    setBase(next);
  }, [open, machines, draft, modelServiceReady, officialRuntimeEnabled, localRuntime, localMachineId, userId]);

  const selectedMachine = machines?.find((machine) => machine.id === draft.machine_id);
  const desktopPi = isDesktopPiTarget(draft.runtime_kind, draft.tool, selectedMachine);
  const builtinSkills = useMemo(() => desktopBuiltinSkills(skillsState.data), [skillsState.data]);
  const builtinSkillIds = useMemo(() => builtinSkills.map((item) => item.id), [builtinSkills]);

  useEffect(() => {
    if (!open || skillsTouched.current || skillsState.data === null) return;
    const target = desktopPi ? builtinSkillIds : [];
    const same =
      draft.skills.length === target.length && draft.skills.every((id, index) => id === target[index]);
    if (same) return;
    setDraft((current) => ({ ...current, skills: target }));
    setBase((current) => ({ ...current, skills: target }));
  }, [open, desktopPi, builtinSkillIds, skillsState.data, draft.skills]);

  const toolProbe = useToolProbe(
    session.config,
    draft.machine_id,
    selectedMachine?.tools_probed_at,
    machinesState.reload,
  );

  const dirty = countChanges(base, draft) > 0;
  const availableMachines = machines?.filter((machine) => usableTools(machine).length > 0) ?? [];
  const bundled = draft.runtime_kind !== "machine";
  const officialReady = draft.runtime_kind !== "official" || officialRuntimeEnabled;
  const targetReady = bundled
    ? officialReady && modelServiceReady && Boolean(draft.model)
    : Boolean(draft.machine_id);
  const nameTaken = isAgentNameConflict(failure);
  const errors = {
    name: draft.name.trim()
      ? nameTaken
        ? t("agent.validation.nameTaken")
        : undefined
      : nameTouched
        ? t("agent.validation.nameRequired")
        : undefined,
    machine: bundled || draft.machine_id ? undefined : t("agent.validation.machineRequired"),
    model: bundled && !draft.model ? t("agent.validation.modelRequired") : undefined,
  };
  const canSubmit = Boolean(draft.name.trim() && targetReady && !busy && !launchArgsIssue(draft.launchArgs));

  const close = () => {
    if (dirty) setConfirmClose(true);
    else onClose();
  };

  const submit = async () => {
    if (!canSubmit) return;
    setBusy(true);
    setFailure(null);
    try {
      const write = toAgentWrite(draft);
      const created: Agent = await createAgent(session.config, session.config.workspaceId ?? "", {
        ...write,
        skills:
          skillsState.data !== null || skillsTouched.current
            ? write.skills
            : desktopPi
              ? undefined
              : [],
        mcp_servers: [],
        variables: [],
      });
      toast({ message: t("agent.create.created") });
      onClose();
      navigate(`agents/${created.id}`);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  return (
    <>
      <Sheet
        open={open}
        onOpenChange={(next) => {
          if (!next) close();
        }}
      >
        <SheetContent side="right" aria-describedby={undefined} className="w-full gap-0 p-0 desk:w-[min(96vw,760px)]">
          <EditorSheetHeader
            parent={t("nav.agents")}
            title={t("agent.create.title")}
            action={
              delegation.stage === "manual" ? (
                <AgentFillEntry onClick={delegation.openPicker} disabled={busy} />
              ) : (
                <AgentFillBack onClick={delegation.backToManual} disabled={delegation.busy} />
              )
            }
          />

          <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
            <div className="flex flex-col gap-5 px-4 py-4 desk:px-5 desk:py-5">
              {delegation.stage !== "manual" ? (
                <AgentDelegationStage state={delegation} />
              ) : machinesState.loading ? (
                <StatePanel kind="loading" title={t("common.loading")} />
              ) : machinesState.failure ? (
                <ErrorNotice failure={machinesState.failure} onRetry={machinesState.reload} />
              ) : availableMachines.length === 0 && !modelServiceReady && !localRuntime ? (
                <StatePanel
                  kind="unavailable"
                  title={t("agent.create.noMachineTitle")}
                  body={t("agent.create.noMachineBody")}
                  prop="plug"
                  expression="calm"
                  size="sm"
                />
              ) : (
                <AgentBasicFields
                  layout="create"
                  draft={draft}
                  machines={machines}
                  models={officialModels}
                  modelServiceConfigured={modelServiceReady}
                  officialRuntimeEnabled={officialRuntimeEnabled}
                  localRuntimeAvailable={localRuntime}
                  localMachineId={localMachineId}
                  localOwnerId={userId}
                  errors={errors}
                  onNameBlur={() => setNameTouched(true)}
                  probingTools={toolProbe.probing}
                  onProbeTools={() => void toolProbe.probe()}
                  builtinSkills={builtinSkills}
                  onToggleBuiltinSkill={(skillId) => {
                    skillsTouched.current = true;
                    setDraft((current) => {
                      const next = current.skills.includes(skillId)
                        ? current.skills.filter((id) => id !== skillId)
                        : [...current.skills, skillId];
                      return { ...current, skills: next };
                    });
                  }}
                  onChange={(patch) => {
                    if (patch.runtime_kind) runtimeTouched.current = true;
                    if (patch.name !== undefined && nameTaken) setFailure(null);
                    setDraft((current) => applyDraftPatch(current, patch));
                  }}
                />
              )}
              {failure ? (
                nameTaken ? (
                  <AgentNameConflictNotice failure={failure} />
                ) : (
                  <ErrorNotice failure={failure} />
                )
              ) : null}
            </div>
          </div>

          <div className="flex flex-none items-center gap-2 border-t border-line bg-surface px-5 py-3">
            <div className="ml-auto flex items-center gap-2">
              <Button onClick={close} disabled={busyVisible}>
                {t("common.cancel")}
              </Button>
              {delegation.stage === "brief" ? (
                <Button
                  variant="primary"
                  disabled={!delegation.ready || delegation.busy}
                  onClick={() =>
                    void delegation
                      .submit({
                        kind: "agent",
                        title: draft.name.trim()
                          ? `${t("agent.create.title")}：${draft.name.trim()}`
                          : t("agent.create.title"),
                        fields: [
                          { label: t("agent.field.name"), value: draft.name },
                          { label: t("agent.field.runtime"), value: t(`agent.runtime.${draft.runtime_kind}`) },
                          ...(bundled
                            ? []
                            : [
                                {
                                  label: t("agent.field.machine"),
                                  value: machines?.find((item) => item.id === draft.machine_id)?.name ?? "",
                                },
                                { label: t("agent.field.tool"), value: TOOL_META[draft.tool]?.name ?? draft.tool },
                              ]),
                          { label: t("agent.field.prompt"), value: draft.role_prompt.slice(0, 200) },
                        ],
                      })
                      .then(onClose)
                  }
                >
                  <Send className="ic" aria-hidden="true" />
                  {t("create.submit")}
                </Button>
              ) : delegation.stage === "pick" ? null : (
                <Button variant="primary" onClick={() => void submit()} disabled={!canSubmit}>
                  {busyVisible ? <MosaicSpinner size={14} /> : null}
                  {t("agent.create.submit")}
                </Button>
              )}
            </div>
          </div>
        </SheetContent>
      </Sheet>

      <ConfirmDialog
        open={confirmClose}
        onClose={() => setConfirmClose(false)}
        parent={t("nav.agents")}
        title={t("agent.leave.title")}
        body={t("agent.leave.body", { count: countChanges(base, draft) })}
        confirmLabel={t("agent.leave.discard")}
        danger
        onConfirm={() => {
          setConfirmClose(false);
          onClose();
        }}
      />
    </>
  );
}
