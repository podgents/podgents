import { useEffect, useMemo, useRef, useState } from "react";
import { Boxes, ChevronsDownUp, ChevronsUpDown, Pencil, Save, Trash2 } from "lucide-react";

import {
  WorkflowMark,
  WORKFLOW_COLOR_VARS,
  WORKFLOW_ICONS as WORKFLOW_ICON_COMPONENTS,
} from "@/components/automations/AutomationMark";
import { collectContainerStepIds, StepFlow } from "@/components/automations/StepFlow";
import { ShadowRunButton } from "@/components/automations/ShadowRun";
import { StepTuning, TriggerInspector } from "@/components/automations/StepTuning";
import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { ConfirmDialog } from "@/components/settings/shared";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Button } from "@/components/ui/button";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { useAgents, useWorkGroups } from "@/hooks/useCatalog";
import { useBeforeUnloadGuard } from "@/hooks/useBeforeUnloadGuard";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import {
  blankStep,
  canRelocateStep,
  cloneStep,
  countSteps,
  createWorkflow,
  deleteWorkflow,
  findStepLocation,
  insertStep,
  moveStep,
  newStepId,
  patchStep,
  relocateStep,
  removeStep,
  updateWorkflow,
  WORKFLOW_COLORS,
  WORKFLOW_ICONS,
  type StepContainer,
  type Workflow,
  type WorkflowColor,
  type WorkflowIcon,
  type WorkflowStep,
  type WorkflowStepKind,
  type WorkflowWrite,
} from "@/lib/workflows";

const TRIGGER_SELECTION = "__trigger__";

function emptyDraft(groupId?: string): WorkflowWrite {
  return {
    work_group_id: groupId ?? "",
    name: "",
    description: "",
    icon: "sparkles",
    color: "terra",
    enabled: true,
    hide_topic: false,
    trigger: { kind: "manual" },
    steps: [],
  };
}

function draftOf(workflow: Workflow, groupId?: string): WorkflowWrite {
  return {
    work_group_id: workflow.work_group_id || groupId || "",
    name: workflow.name,
    description: workflow.description,
    icon: workflow.icon,
    color: workflow.color,
    enabled: workflow.enabled,
    hide_topic: workflow.hide_topic ?? false,
    trigger: workflow.trigger,
    steps: workflow.steps,
  };
}

interface ValidationResult {
  problem: string | null;
  firstStepId: string | null;
  stepErrors: Map<string, string>;
  triggerError: string | undefined;
  focusName: boolean;
}

/** Validates the workflow draft and records per-step and trigger errors so the flowchart can highlight them. */
function validateDraft(value: WorkflowWrite): ValidationResult {
  const stepErrors = new Map<string, string>();
  let problem: string | null = null;
  let firstStepId: string | null = null;
  let triggerError: string | undefined;
  let focusName = false;

  const recordStep = (id: string, key: string) => {
    if (!stepErrors.has(id)) stepErrors.set(id, key);
    if (!problem) problem = key;
    if (!firstStepId) firstStepId = id;
  };

  if (!value.name.trim()) {
    problem = "automation.error.name";
    focusName = true;
  }
  if (value.trigger.kind === "event" && !value.work_group_id) {
    triggerError = "automation.error.eventGroup";
    if (!problem) problem = triggerError;
  }
  if (!problem && (value.trigger.kind === "schedule" || value.trigger.kind === "event") && value.steps.length === 0) {
    problem = "automation.error.steps";
  }

  const first = value.steps[0];
  if (first?.kind === "handoff") recordStep(first.id, "automation.error.handoffFirst");
  if (first?.kind === "agent" && first.target === "rule") recordStep(first.id, "automation.error.ruleFirst");

  const walk = (steps: WorkflowStep[]) => {
    for (const step of steps) {
      if (step.kind === "agent") {
        if (!value.work_group_id && !step.agent_id) {
          recordStep(step.id, "automation.error.agent");
        } else if (value.work_group_id && step.target === "fixed" && !step.agent_id) {
          recordStep(step.id, "automation.error.agent");
        } else if (!step.instruction?.trim()) {
          recordStep(step.id, "automation.error.instruction");
        }
      }
      if (step.kind === "human_gate") {
        const gate = step.gate;
        if (!gate?.title.trim()) recordStep(step.id, "automation.error.gateTitle");
        if (gate?.type === "form" && gate.fields.some((field) => !field.label.trim())) {
          recordStep(step.id, "automation.error.gateField");
        }
      }
      if (step.kind === "handoff" && !value.work_group_id) {
        recordStep(step.id, "automation.error.handoffGroup");
      }
      if (step.kind === "condition" && !step.condition?.trim()) {
        recordStep(step.id, "automation.error.condition");
      }
      if (step.kind === "loop") {
        if (!step.body || step.body.length === 0) {
          recordStep(step.id, "automation.error.loop");
        } else {
          walk(step.body);
        }
      }
      walk(step.true_steps ?? []);
      walk(step.false_steps ?? []);
    }
  };
  walk(value.steps);

  return { problem, firstStepId, stepErrors, triggerError, focusName };
}

/** Identity picker: icon and color palette anchored to the workflow's mark tile. */
function MarkPicker({
  icon,
  color,
  disabled,
  onChange,
}: {
  icon: WorkflowIcon;
  color: WorkflowColor;
  disabled?: boolean;
  onChange: (patch: { icon?: WorkflowIcon; color?: WorkflowColor }) => void;
}) {
  const { t } = useI18n();
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button
          type="button"
          disabled={disabled}
          aria-label={t("automation.appearance")}
          className="group relative flex-none rounded-[12px] focus-visible:outline-none focus-visible:shadow-ring disabled:pointer-events-none disabled:opacity-60"
        >
          <WorkflowMark icon={icon} color={color} size={40} />
          <span className="absolute -bottom-1 -right-1 grid size-4 place-items-center rounded-full border border-line bg-surface text-ink-3 transition-colors duration-150 group-hover:text-ink">
            <Pencil className="h-2.5 w-2.5" aria-hidden="true" />
          </span>
        </button>
      </PopoverTrigger>
      <PopoverContent align="start" className="w-[272px] p-3">
        <div className="mb-2 text-tiny font-semibold text-ink-3">{t("automation.icon")}</div>
        <div className="grid grid-cols-8 gap-1">
          {WORKFLOW_ICONS.map((value) => {
            const Icon = WORKFLOW_ICON_COMPONENTS[value];
            return (
              <button
                key={value}
                type="button"
                onClick={() => onChange({ icon: value })}
                aria-label={value}
                aria-pressed={icon === value}
                className={cn(
                  "grid size-7 place-items-center rounded-[8px] border transition-colors duration-150",
                  icon === value
                    ? "border-ink-4 bg-surface-3 text-ink"
                    : "border-transparent text-ink-3 hover:bg-surface-3 hover:text-ink",
                )}
              >
                <Icon className="h-3.5 w-3.5" aria-hidden="true" />
              </button>
            );
          })}
        </div>
        <div className="mb-1.5 mt-3 text-tiny font-semibold text-ink-3">{t("automation.color")}</div>
        <div className="flex gap-1.5">
          {WORKFLOW_COLORS.map((value) => (
            <button
              key={value}
              type="button"
              onClick={() => onChange({ color: value })}
              aria-label={value}
              aria-pressed={color === value}
              className={cn(
                "size-6 rounded-full border-2 transition-transform duration-150 hover:scale-110",
                color === value ? "border-ink-4" : "border-transparent",
              )}
              style={{ background: WORKFLOW_COLOR_VARS[value] }}
            />
          ))}
        </div>
      </PopoverContent>
    </Popover>
  );
}

/**
 * Visual flow-based automation editor sheet.
 *
 * A centered structured flowchart takes the primary stage on the left, starting from the trigger node
 * through tasks, branches, and loops; clicking any node opens its focused inspector on the right.
 */
export function AutomationEditorSheet({
  open,
  workflow,
  groupId,
  onClose,
  onSaved,
  onDeleted,
}: {
  open: boolean;
  workflow: Workflow | null;
  /** Group preselected when a new recipe is created from a group page. */
  groupId?: string;
  onClose: () => void;
  onSaved: (workflow: Workflow) => void;
  onDeleted: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const agentsState = useAgents(session.config);
  const groupsState = useWorkGroups(session.config);
  const workspaceId = session.config.workspaceId ?? "";

  const [draft, setDraft] = useState<WorkflowWrite>(() => emptyDraft(groupId));
  const [base, setBase] = useState<WorkflowWrite>(() => emptyDraft(groupId));
  const [selectedId, setSelectedId] = useState<string | null>(TRIGGER_SELECTION);
  const [autoFocusKey, setAutoFocusKey] = useState<string | null>(null);
  const [mobilePane, setMobilePane] = useState<"flow" | "inspector">("flow");
  const [collapsedIds, setCollapsedIds] = useState<Set<string>>(() => new Set());
  const [showValidation, setShowValidation] = useState(false);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [confirmClose, setConfirmClose] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteFailure, setDeleteFailure] = useState<ApiFailure | null>(null);
  const nameInputRef = useRef<HTMLInputElement | null>(null);
  const stageRef = useRef<HTMLDivElement | null>(null);
  const busyVisible = useMinimumVisible(saving, MIN_ACTION_MS);
  const deleteVisible = useMinimumVisible(deleting, MIN_ACTION_MS);

  useEffect(() => {
    if (!open) return;
    const next = workflow ? draftOf(workflow, groupId) : emptyDraft(groupId);
    setDraft(next);
    setBase(next);
    setSelectedId(next.steps[0]?.id ?? TRIGGER_SELECTION);
    setAutoFocusKey(null);
    setMobilePane("flow");
    setCollapsedIds(new Set());
    setShowValidation(false);
    setFailure(null);
    setConfirmClose(false);
    setConfirmDelete(false);
    setDeleteFailure(null);
  }, [open, workflow, groupId]);

  const agents = agentsState.data ?? [];
  const groups = groupsState.data ?? [];
  const canManage = !workflow || workflow.created_by === session.user?.id || session.can("collab.automation.manage");
  const groupScoped = Boolean(draft.work_group_id);
  const selectedGroup = groups.find((item) => item.id === draft.work_group_id);
  const groupName = selectedGroup?.name ?? workflow?.work_group_name ?? "";
  const groupMembers = (selectedGroup?.members ?? []).map((member) => ({ id: member.id, name: member.name }));
  const dirty = useMemo(() => JSON.stringify(draft) !== JSON.stringify(base), [draft, base]);
  useBeforeUnloadGuard(open && dirty);
  const effectiveNextRunAt = useMemo(() => {
    if (!workflow?.next_run_at || !draft.enabled || draft.trigger.kind !== "schedule") return undefined;
    return JSON.stringify(draft.trigger) === JSON.stringify(workflow.trigger) ? workflow.next_run_at : undefined;
  }, [workflow?.next_run_at, workflow?.trigger, draft.enabled, draft.trigger]);

  const isTriggerSelected = selectedId === TRIGGER_SELECTION;
  const selectedLocation = useMemo(
    () => (selectedId && selectedId !== TRIGGER_SELECTION ? findStepLocation(draft.steps, selectedId) : null),
    [draft.steps, selectedId],
  );
  const validation = useMemo(() => validateDraft(draft), [draft]);
  const activeStepErrors = showValidation ? validation.stepErrors : undefined;
  const activeTriggerError = showValidation ? validation.triggerError : undefined;
  const activeProblem = showValidation ? validation.problem : null;
  const totalSteps = useMemo(() => countSteps(draft.steps), [draft.steps]);
  const containerIds = useMemo(() => collectContainerStepIds(draft.steps), [draft.steps]);
  const allContainersCollapsed =
    containerIds.length > 0 && containerIds.every((id) => collapsedIds.has(id));

  const scrollNodeIntoView = (stepId: string) => {
    requestAnimationFrame(() => {
      const escaped =
        typeof CSS !== "undefined" && typeof CSS.escape === "function"
          ? CSS.escape(stepId)
          : stepId.replace(/["\\]/g, "\\$&");
      const target = stageRef.current?.querySelector(`[data-step-id="${escaped}"]`);
      if (target && typeof target.scrollIntoView === "function") {
        target.scrollIntoView({ behavior: "smooth", block: "nearest" });
      }
    });
  };

  const expandAncestors = (steps: WorkflowStep[], stepId: string, includeSelf = false) => {
    const loc = findStepLocation(steps, stepId);
    if (!loc) return;
    const ids = loc.path.map((segment) => segment.step.id);
    if (includeSelf) ids.push(stepId);
    if (ids.length === 0) return;
    setCollapsedIds((current) => {
      let changed = false;
      const next = new Set(current);
      for (const id of ids) {
        if (next.delete(id)) changed = true;
      }
      return changed ? next : current;
    });
  };

  const toggleCollapse = (id: string) => {
    setCollapsedIds((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const selectTrigger = () => {
    setSelectedId(TRIGGER_SELECTION);
    setAutoFocusKey(null);
    setMobilePane("inspector");
  };

  const selectStep = (id: string) => {
    setSelectedId(id);
    setAutoFocusKey(null);
    setMobilePane("inspector");
    expandAncestors(draft.steps, id);
  };

  const update = (patch: Partial<WorkflowWrite>) => {
    setDraft((current) => ({ ...current, ...patch }));
  };

  const updateStep = (id: string, patch: Partial<WorkflowStep>) => {
    setDraft((current) => ({ ...current, steps: patchStep(current.steps, id, patch) }));
  };

  const handleInsertStep = (
    parentId: string | null,
    container: StepContainer,
    index: number,
    kind: WorkflowStepKind,
  ) => {
    const step = blankStep(kind, groupScoped);
    setDraft((current) => ({ ...current, steps: insertStep(current.steps, parentId, container, index, step) }));
    if (parentId) expandAncestors(draft.steps, parentId, true);
    setSelectedId(step.id);
    setAutoFocusKey(step.id);
    setMobilePane("inspector");
    scrollNodeIntoView(step.id);
  };

  const handleDuplicateStep = (id: string) => {
    if (!findStepLocation(draft.steps, id)) return;
    const copyId = newStepId();
    setDraft((current) => {
      const latest = findStepLocation(current.steps, id);
      if (!latest) return current;
      const copy = { ...cloneStep(latest.step), id: copyId };
      return {
        ...current,
        steps: insertStep(current.steps, latest.parentId, latest.container, latest.index + 1, copy),
      };
    });
    setSelectedId(copyId);
    setAutoFocusKey(copyId);
    setMobilePane("inspector");
    scrollNodeIntoView(copyId);
  };

  const handleRemoveStep = (id: string) => {
    const loc = findStepLocation(draft.steps, id);
    const preview = removeStep(draft.steps, id);
    setDraft((current) => ({ ...current, steps: removeStep(current.steps, id) }));
    if (selectedId === id || (selectedId && selectedId !== TRIGGER_SELECTION && !findStepLocation(preview, selectedId))) {
      const fallback =
        loc?.siblings[loc.index + 1]?.id ??
        loc?.siblings[loc.index - 1]?.id ??
        loc?.parentId ??
        preview[0]?.id ??
        TRIGGER_SELECTION;
      setSelectedId(fallback);
      if (fallback === TRIGGER_SELECTION) setMobilePane("flow");
    }
  };

  const handleMoveStep = (id: string, direction: -1 | 1) => {
    setDraft((current) => ({ ...current, steps: moveStep(current.steps, id, direction) }));
  };

  const handleRelocateStep = (id: string, parentId: string | null, container: StepContainer, index: number) => {
    const canMove = canRelocateStep(draft.steps, id, parentId, container, index);
    setDraft((current) => {
      const nextSteps = relocateStep(current.steps, id, parentId, container, index);
      return nextSteps === current.steps ? current : { ...current, steps: nextSteps };
    });
    if (canMove && parentId) expandAncestors(draft.steps, parentId, true);
    setSelectedId(id);
  };

  const close = () => {
    if (dirty) setConfirmClose(true);
    else onClose();
  };

  const save = async () => {
    if (!canManage || saving) return;
    const result = validateDraft(draft);
    if (result.problem) {
      setShowValidation(true);
      if (result.focusName) {
        nameInputRef.current?.focus();
      } else if (result.triggerError) {
        setSelectedId(TRIGGER_SELECTION);
        setMobilePane("inspector");
      } else if (result.firstStepId) {
        expandAncestors(draft.steps, result.firstStepId);
        setSelectedId(result.firstStepId);
        setMobilePane("inspector");
        scrollNodeIntoView(result.firstStepId);
      }
      return;
    }
    setSaving(true);
    setFailure(null);
    try {
      const body = { ...draft, name: draft.name.trim(), description: draft.description.trim() };
      const saved = workflow
        ? await updateWorkflow(session.config, workspaceId, workflow.id, body, workflow.version)
        : await createWorkflow(session.config, workspaceId, body);
      toast({ message: t(workflow ? "automation.saved" : "automation.created") });
      onSaved(saved);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  const remove = async () => {
    if (!workflow) return;
    setDeleting(true);
    setDeleteFailure(null);
    try {
      await deleteWorkflow(session.config, workspaceId, workflow.id);
      toast({ message: t("automation.deleted") });
      setConfirmDelete(false);
      onDeleted();
    } catch (error) {
      setDeleteFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setDeleting(false);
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
        <SheetContent
          side="right"
          aria-describedby={undefined}
          className="w-full gap-0 bg-surface p-0 desk:w-[min(96vw,1240px)]"
          onKeyDown={(event) => {
            if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "s") {
              event.preventDefault();
              void save();
            }
          }}
        >
          <EditorSheetHeader
            parent={t("nav.automations")}
            title={t(workflow ? "automation.edit.title" : "automation.new.title")}
            action={workflow && canManage && workflow.run_count > 0 ? (
              <ShadowRunButton config={session.config} workflowId={workflow.id} workflowName={draft.name} draft={draft} />
            ) : undefined}
          />

          {/* Compact identity and scope bar */}
          <div className="flex-none border-b border-line bg-surface px-4 py-3 desk:px-5">
            <div className="flex items-start gap-3">
              <MarkPicker
                icon={draft.icon}
                color={draft.color}
                disabled={!canManage}
                onChange={(patch) => update(patch)}
              />
              <div className="min-w-0 flex-1">
                <input
                  ref={nameInputRef}
                  id="automation-name"
                  type="text"
                  value={draft.name}
                  maxLength={80}
                  disabled={!canManage}
                  aria-label={t("automation.field.name")}
                  aria-required="true"
                  aria-invalid={showValidation && !draft.name.trim() ? true : undefined}
                  placeholder={t("automation.namePlaceholder")}
                  onChange={(event) => update({ name: event.target.value })}
                  className="w-full min-w-0 border-0 bg-transparent p-0 text-title-lg font-semibold tracking-[-0.01em] text-ink outline-none placeholder:font-normal placeholder:text-ink-4 focus-visible:shadow-none disabled:cursor-not-allowed disabled:opacity-60"
                />
                <input
                  id="automation-description"
                  type="text"
                  value={draft.description}
                  maxLength={500}
                  disabled={!canManage}
                  aria-label={t("automation.field.description")}
                  placeholder={t("automation.descriptionPlaceholder")}
                  onChange={(event) => update({ description: event.target.value })}
                  className="mt-0.5 w-full min-w-0 truncate border-0 bg-transparent p-0 text-small text-ink-3 outline-none placeholder:text-ink-4 focus-visible:shadow-none disabled:cursor-not-allowed disabled:opacity-60"
                />
              </div>
              <label className="mt-1 inline-flex flex-none cursor-pointer items-center gap-2 text-small text-ink-3">
                <Switch
                  checked={draft.enabled}
                  onCheckedChange={(enabled) => update({ enabled })}
                  disabled={!canManage}
                  aria-label={t("automation.enabled")}
                />
                <span className="hidden sm:inline">{t(draft.enabled ? "automation.enabled" : "automation.disabled")}</span>
              </label>
            </div>

            <div className="mt-2.5 flex flex-wrap items-center gap-2">
              <Select
                value={draft.work_group_id || "__none__"}
                onValueChange={(value) => update({ work_group_id: value === "__none__" ? "" : value })}
                disabled={!canManage}
              >
                <SelectTrigger
                  id="automation-group"
                  aria-label={t("automation.group")}
                  className="h-8 w-auto min-w-[144px] max-w-[240px] gap-1.5 rounded-[9px] border-line bg-surface-2 px-2.5 text-small hover:border-line-2 hover:bg-surface"
                >
                  <Boxes className="h-3.5 w-3.5 flex-none text-ink-3" aria-hidden="true" />
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="__none__">{t("automation.noGroup")}</SelectItem>
                  {groups.map((group) => (
                    <SelectItem key={group.id} value={group.id}>
                      {group.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>

              {draft.trigger.kind === "event" ? null : (
                <label
                  title={draft.hide_topic ? t("automation.topic.hiddenHint") : undefined}
                  className="inline-flex h-8 cursor-pointer items-center gap-2 rounded-[9px] border border-line bg-surface-2 px-2.5 text-small text-ink-2 transition-colors hover:border-line-2 hover:bg-surface"
                >
                  <span className="text-ink-3">{t("automation.topic")}</span>
                  <Switch
                    checked={!draft.hide_topic}
                    onCheckedChange={(create) => update({ hide_topic: !create })}
                    disabled={!canManage}
                    aria-label={t("automation.topic.create")}
                  />
                  <span className="text-micro text-ink-3">
                    {t(draft.hide_topic ? "automation.topic.notCreate" : "automation.topic.create")}
                  </span>
                </label>
              )}

              <div className="ml-auto flex items-center gap-1.5">
                {totalSteps > 0 ? (
                  <span className="rounded-pill bg-surface-2 px-2 py-0.5 text-micro tabular-nums text-ink-3 ring-1 ring-line-soft">
                    {t("automation.steps", { count: totalSteps })}
                  </span>
                ) : null}
                {containerIds.length > 0 ? (
                  <Button
                    size="icon-xs"
                    variant="ghost"
                    onClick={() =>
                      setCollapsedIds(allContainersCollapsed ? new Set() : new Set(containerIds))
                    }
                    aria-label={t(
                      allContainersCollapsed ? "automation.step.expandAll" : "automation.step.collapseAll",
                    )}
                    title={t(
                      allContainersCollapsed ? "automation.step.expandAll" : "automation.step.collapseAll",
                    )}
                  >
                    {allContainersCollapsed ? (
                      <ChevronsUpDown className="h-3.5 w-3.5" aria-hidden="true" />
                    ) : (
                      <ChevronsDownUp className="h-3.5 w-3.5" aria-hidden="true" />
                    )}
                  </Button>
                ) : null}
              </div>
            </div>
          </div>

          {/* Flow stage + docked contextual inspector */}
          <div className="min-h-0 flex-1 overflow-hidden desk:grid desk:grid-cols-[minmax(0,1fr)_372px] xl:grid-cols-[minmax(0,1fr)_408px]">
            <div
              ref={stageRef}
              className={cn(
                "h-full min-h-0 min-w-0 overflow-y-auto overscroll-contain",
                mobilePane === "inspector" ? "hidden desk:block" : "block",
              )}
            >
              <StepFlow
                steps={draft.steps}
                agents={agents}
                groupName={groupName}
                groupScoped={groupScoped}
                trigger={draft.trigger}
                nextRunAt={effectiveNextRunAt}
                workflowColor={draft.color}
                enabled={draft.enabled}
                triggerSelected={isTriggerSelected}
                triggerError={activeTriggerError}
                onSelectTrigger={selectTrigger}
                selectedId={selectedLocation?.step.id ?? null}
                errors={activeStepErrors}
                collapsedIds={collapsedIds}
                onToggleCollapse={toggleCollapse}
                onSelect={selectStep}
                onInsert={handleInsertStep}
                onRemove={handleRemoveStep}
                onMove={handleMoveStep}
                onRelocate={handleRelocateStep}
                readOnly={!canManage}
              />
            </div>

            <aside
              className={cn(
                "h-full min-h-0 min-w-0 flex-col bg-surface desk:border-l desk:border-line",
                mobilePane === "inspector" ? "flex" : "hidden desk:flex",
              )}
            >
              {selectedLocation ? (
                <StepTuning
                  location={selectedLocation}
                  agents={agents}
                  groupMembers={groupMembers}
                  groupScoped={groupScoped}
                  autoFocusKey={autoFocusKey}
                  errorKey={activeStepErrors?.get(selectedLocation.step.id)}
                  disabled={!canManage}
                  onChange={(patch) => updateStep(selectedLocation.step.id, patch)}
                  onSelectStep={selectStep}
                  onInsertChild={(parentId, container, kind) => {
                    const parent = findStepLocation(draft.steps, parentId)?.step;
                    const list =
                      container === "true"
                        ? parent?.true_steps
                        : container === "false"
                          ? parent?.false_steps
                          : parent?.body;
                    handleInsertStep(parentId, container, list?.length ?? 0, kind);
                  }}
                  onDuplicate={() => handleDuplicateStep(selectedLocation.step.id)}
                  onRemove={() => handleRemoveStep(selectedLocation.step.id)}
                  onMove={(direction) => handleMoveStep(selectedLocation.step.id, direction)}
                  onBack={() => setMobilePane("flow")}
                />
              ) : (
                <TriggerInspector
                  trigger={draft.trigger}
                  nextRunAt={effectiveNextRunAt}
                  workflowColor={draft.color}
                  groupScoped={groupScoped}
                  errorKey={activeTriggerError}
                  disabled={!canManage}
                  onChange={(trigger) => update({ trigger })}
                  onBack={() => setMobilePane("flow")}
                />
              )}
            </aside>
          </div>

          {failure ? (
            <div className="flex-none border-t border-line-soft px-4 py-2.5 desk:px-5">
              <ErrorNotice failure={failure} />
            </div>
          ) : null}

          <div className="flex flex-none flex-wrap items-center gap-2 border-t border-line bg-surface px-4 py-3 pb-[calc(0.75rem+var(--safe-bottom))] desk:px-5">
            {workflow && canManage ? (
              <Button
                variant="ghost"
                size="sm"
                className="text-err hover:bg-err-bg"
                onClick={() => setConfirmDelete(true)}
                disabled={saving}
              >
                <Trash2 className="ic" aria-hidden="true" />
                {t("automation.delete")}
              </Button>
            ) : null}
            {activeProblem ? (
              <span role="alert" className="min-w-0 truncate text-small text-err">
                {t(activeProblem)}
              </span>
            ) : null}
            <div className="ml-auto flex items-center gap-2">
              <Button onClick={close} disabled={busyVisible}>
                {t("common.cancel")}
              </Button>
              <Button variant="primary" onClick={() => void save()} disabled={!canManage || busyVisible}>
                {busyVisible ? <MosaicSpinner size={14} /> : <Save className="ic" aria-hidden="true" />}
                {busyVisible ? t("automation.saving") : t("automation.save")}
              </Button>
            </div>
          </div>
        </SheetContent>
      </Sheet>

      <ConfirmDialog
        open={confirmClose}
        onClose={() => setConfirmClose(false)}
        parent={t("automation.title")}
        title={t("agent.leave.title")}
        body={t("automation.leave.body")}
        confirmLabel={t("agent.leave.discard")}
        danger
        onConfirm={() => {
          setConfirmClose(false);
          onClose();
        }}
      />

      <ConfirmDialog
        open={confirmDelete}
        onClose={() => {
          setConfirmDelete(false);
          setDeleteFailure(null);
        }}
        parent={workflow?.name}
        title={t("automation.delete")}
        body={t("automation.deleteConfirm", { name: workflow?.name ?? "" })}
        confirmLabel={t("automation.delete")}
        danger
        busy={deleteVisible}
        failure={deleteFailure}
        onConfirm={() => void remove()}
      />
    </>
  );
}
