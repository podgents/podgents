import { useEffect, useMemo, useRef, useState } from "react";
import { Boxes, Pencil, Plus, Save, Trash2 } from "lucide-react";

import {
  WorkflowMark,
  WORKFLOW_COLOR_VARS,
  WORKFLOW_ICONS as WORKFLOW_ICON_COMPONENTS,
} from "@/components/automations/AutomationMark";
import { AddStepMenu, STEP_TONES, StepFlow } from "@/components/automations/StepFlow";
import { StepTuning } from "@/components/automations/StepTuning";
import { TriggerPopover } from "@/components/automations/TriggerPopover";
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
  focusName: boolean;
}

/** Validates the workflow draft and records per-step errors so the editor can highlight them. */
function validateDraft(value: WorkflowWrite): ValidationResult {
  const stepErrors = new Map<string, string>();
  let problem: string | null = null;
  let firstStepId: string | null = null;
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
  if (!problem && (value.trigger.kind === "schedule" || value.trigger.kind === "event") && value.steps.length === 0) {
    problem = "automation.error.steps";
  }
  if (!problem && value.trigger.kind === "event" && !value.work_group_id) {
    problem = "automation.error.eventGroup";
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

  return { problem, firstStepId, stepErrors, focusName };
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
 * Split-pane automation editor sheet.
 *
 * Compact identity and trigger controls sit in a single top band; below it, the step outline
 * and dedicated step editor scroll side by side on desktop (and switch cleanly on narrow viewports).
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
  const [selectedStepId, setSelectedStepId] = useState<string | null>(null);
  const [autoFocusKey, setAutoFocusKey] = useState<string | null>(null);
  const [mobilePane, setMobilePane] = useState<"list" | "detail">("list");
  const [collapsedIds, setCollapsedIds] = useState<Set<string>>(() => new Set());
  const [showValidation, setShowValidation] = useState(false);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [confirmClose, setConfirmClose] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteFailure, setDeleteFailure] = useState<ApiFailure | null>(null);
  const nameInputRef = useRef<HTMLInputElement | null>(null);
  const busyVisible = useMinimumVisible(saving, MIN_ACTION_MS);
  const deleteVisible = useMinimumVisible(deleting, MIN_ACTION_MS);

  useEffect(() => {
    if (!open) return;
    const next = workflow ? draftOf(workflow, groupId) : emptyDraft(groupId);
    setDraft(next);
    setBase(next);
    setSelectedStepId(next.steps[0]?.id ?? null);
    setAutoFocusKey(null);
    setMobilePane("list");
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
  const selectedLocation = useMemo(
    () => (selectedStepId ? findStepLocation(draft.steps, selectedStepId) : null),
    [draft.steps, selectedStepId],
  );
  const validation = useMemo(() => validateDraft(draft), [draft]);
  const activeStepErrors = showValidation ? validation.stepErrors : undefined;
  const activeProblem = showValidation ? validation.problem : null;
  const totalSteps = useMemo(() => countSteps(draft.steps), [draft.steps]);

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

  const selectStep = (id: string) => {
    setSelectedStepId(id);
    setAutoFocusKey(null);
    setMobilePane("detail");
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
    setSelectedStepId(step.id);
    setAutoFocusKey(step.id);
    setMobilePane("detail");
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
    setSelectedStepId(copyId);
    setAutoFocusKey(copyId);
    setMobilePane("detail");
  };

  const handleRemoveStep = (id: string) => {
    const loc = findStepLocation(draft.steps, id);
    const preview = removeStep(draft.steps, id);
    setDraft((current) => ({ ...current, steps: removeStep(current.steps, id) }));
    if (selectedStepId === id || (selectedStepId && !findStepLocation(preview, selectedStepId))) {
      const fallback =
        loc?.siblings[loc.index + 1]?.id ??
        loc?.siblings[loc.index - 1]?.id ??
        loc?.parentId ??
        preview[0]?.id ??
        null;
      setSelectedStepId(fallback);
      if (!fallback) setMobilePane("list");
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
    setSelectedStepId(id);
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
      } else if (result.firstStepId) {
        expandAncestors(draft.steps, result.firstStepId);
        setSelectedStepId(result.firstStepId);
        setMobilePane("detail");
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

  const starterKinds: WorkflowStepKind[] = ["agent", "condition", "loop"];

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
          className="w-full gap-0 bg-surface p-0 desk:w-[min(96vw,1120px)]"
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
          />

          <div className="flex-none border-b border-line bg-surface px-4 py-3.5 desk:px-5">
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

            <div className="mt-3 flex flex-wrap items-center gap-2">
              <TriggerPopover
                compact
                trigger={draft.trigger}
                nextRunAt={workflow?.next_run_at}
                onChange={(trigger) => update({ trigger })}
                disabled={!canManage}
                groupScoped={groupScoped}
              />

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
            </div>
          </div>

          {draft.steps.length === 0 ? (
            <div className="flex min-h-0 flex-1 flex-col items-center justify-center overflow-y-auto bg-surface-2 px-6 py-10">
              {canManage ? (
                <div className="flex w-full max-w-[360px] flex-col gap-2">
                  <span className="mb-1 text-center text-small text-ink-3">{t("automation.step.pickHint")}</span>
                  {starterKinds.map((kind) => {
                    const tone = STEP_TONES[kind];
                    const Icon = tone.icon;
                    return (
                      <button
                        key={kind}
                        type="button"
                        onClick={() => handleInsertStep(null, "root", 0, kind)}
                        className="flex items-center gap-3 rounded-[11px] border border-line bg-surface px-3.5 py-3 text-left transition-colors duration-150 hover:border-line-2 hover:bg-surface-3 focus-visible:outline-none focus-visible:shadow-ring"
                      >
                        <span
                          className="grid size-8 flex-none place-items-center rounded-[8px] border"
                          style={{
                            color: tone.color,
                            borderColor: `color-mix(in srgb, ${tone.color} 24%, var(--line))`,
                            background: `color-mix(in srgb, ${tone.color} 10%, var(--surface))`,
                          }}
                          aria-hidden="true"
                        >
                          <Icon className="h-4 w-4" strokeWidth={1.9} />
                        </span>
                        <span className="min-w-0 flex-1">
                          <b className="block text-body font-semibold text-ink">{t(`automation.step.${kind}`)}</b>
                          <span className="block truncate text-micro text-ink-3">
                            {t(`automation.step.${kind}Hint`)}
                          </span>
                        </span>
                        <Plus className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
                      </button>
                    );
                  })}
                </div>
              ) : (
                <span className="text-small text-ink-3">{t("automation.step.none")}</span>
              )}
            </div>
          ) : (
            <div className="min-h-0 flex-1 overflow-hidden desk:grid desk:grid-cols-[minmax(300px,380px)_minmax(0,1fr)] xl:grid-cols-[410px_minmax(0,1fr)]">
              <aside
                className={cn(
                  "flex h-full min-h-0 flex-col bg-surface-2 desk:border-r desk:border-line",
                  mobilePane === "detail" && selectedLocation ? "hidden desk:flex" : "flex",
                )}
              >
                <div className="flex h-11 flex-none items-center justify-between border-b border-line-soft px-4">
                  <div className="flex items-baseline gap-1.5">
                    <span className="text-small font-semibold text-ink">{t("automation.section.steps")}</span>
                    <span className="text-micro tabular-nums text-ink-4">{totalSteps}</span>
                  </div>
                  {canManage ? (
                    <AddStepMenu
                      align="end"
                      allowBreak={false}
                      allowHandoff={draft.steps.length > 0}
                      groupScoped={groupScoped}
                      onAdd={(kind) => handleInsertStep(null, "root", draft.steps.length, kind)}
                      trigger={
                        <button
                          type="button"
                          className="inline-flex h-7 items-center gap-1 rounded-[7px] px-2 text-small text-ink-2 transition-colors hover:bg-surface-3 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring"
                        >
                          <Plus className="h-3.5 w-3.5" aria-hidden="true" />
                          {t("automation.step.addShort")}
                        </button>
                      }
                    />
                  ) : null}
                </div>

                <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain px-2.5 py-2.5">
                  <StepFlow
                    steps={draft.steps}
                    agents={agents}
                    groupName={groupName}
                    groupScoped={groupScoped}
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
              </aside>

              <section
                className={cn(
                  "h-full min-h-0 min-w-0 flex-col bg-surface",
                  mobilePane === "detail" && selectedLocation ? "flex" : "hidden desk:flex",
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
                    onBack={() => setMobilePane("list")}
                  />
                ) : (
                  <div className="grid h-full place-items-center px-6 text-small text-ink-4">
                    {t("automation.step.selectHint")}
                  </div>
                )}
              </section>
            </div>
          )}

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
