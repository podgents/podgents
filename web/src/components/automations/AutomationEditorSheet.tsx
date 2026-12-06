import { useEffect, useState } from "react";
import { Pencil, Save, Trash2 } from "lucide-react";

import { WorkflowMark, WORKFLOW_COLOR_VARS, WORKFLOW_ICONS as WORKFLOW_ICON_COMPONENTS } from "@/components/automations/AutomationMark";
import { StepFlow } from "@/components/automations/StepFlow";
import { StepTuning } from "@/components/automations/StepTuning";
import { TriggerPopover } from "@/components/automations/TriggerPopover";
import { ErrorNotice } from "@/components/ErrorNotice";
import { ConfirmDialog } from "@/components/settings/shared";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { FormField } from "@/components/ui/form-field";
import { FormSection } from "@/components/ui/form-section";
import { FormHero, HeroInput } from "@/components/ui/form-hero";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { useAgents, useWorkGroups } from "@/hooks/useCatalog";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import {
  appendStep,
  blankStep,
  countSteps,
  createWorkflow,
  deleteWorkflow,
  moveStep,
  patchStep,
  removeStep,
  updateWorkflow,
  WORKFLOW_COLORS,
  WORKFLOW_ICONS,
  type Workflow,
  type WorkflowColor,
  type WorkflowIcon,
  type WorkflowStep,
  type WorkflowStepKind,
  type WorkflowWrite,
} from "@/lib/workflows";
import { cn } from "@/lib/cn";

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

/** Identity picker: the recipe's tile opens a small tray with icon and color. */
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
          className="group relative flex-none rounded-[13px] focus-visible:outline-none focus-visible:shadow-ring disabled:pointer-events-none disabled:opacity-60"
        >
          <WorkflowMark icon={icon} color={color} size={44} />
          <span className="absolute -bottom-1 -right-1 grid size-[18px] place-items-center rounded-full border border-line bg-surface text-ink-3 transition-colors duration-150 group-hover:text-ink">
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
 * Create and edit an automation in a side sheet.
 *
 * The identity, trigger, executor and step stream sit on one surface, so the recipe stays in
 * view while it is being written. Edits live in a local draft and submit once; a failed save
 * keeps the input, and closing with unsaved changes asks first.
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
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [confirmClose, setConfirmClose] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [deleteFailure, setDeleteFailure] = useState<ApiFailure | null>(null);
  const busyVisible = useMinimumVisible(saving, MIN_ACTION_MS);
  const deleteVisible = useMinimumVisible(deleting, MIN_ACTION_MS);

  useEffect(() => {
    if (!open) return;
    const next = workflow ? draftOf(workflow, groupId) : emptyDraft(groupId);
    setDraft(next);
    setBase(next);
    setSelectedStepId(null);
    setFailure(null);
    setProblem(null);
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
  // Deep compare is enough for a form draft: ids, order and text all matter for the recipe.
  const dirty = JSON.stringify(draft) !== JSON.stringify(base);
  const rootIndex = selectedStepId ? draft.steps.findIndex((step) => step.id === selectedStepId) : -1;

  const update = (patch: Partial<WorkflowWrite>) => {
    setDraft((current) => ({ ...current, ...patch }));
    setProblem(null);
  };

  const updateStep = (id: string, patch: Partial<WorkflowStep>) => {
    setDraft((current) => ({ ...current, steps: patchStep(current.steps, id, patch) }));
    setProblem(null);
  };

  const addStep = (parentId: string | null, container: "root" | "true" | "false" | "body", kind: WorkflowStepKind) => {
    const step = blankStep(kind, groupScoped);
    setDraft((current) => ({ ...current, steps: appendStep(current.steps, parentId, container, step) }));
    setProblem(null);
  };

  const removeStepById = (id: string) => {
    setDraft((current) => ({ ...current, steps: removeStep(current.steps, id) }));
    setProblem(null);
    if (selectedStepId === id) setSelectedStepId(null);
  };

  const moveStepById = (id: string, direction: -1 | 1) => {
    setDraft((current) => ({ ...current, steps: moveStep(current.steps, id, direction) }));
    setProblem(null);
  };

  const validate = (value: WorkflowWrite): string | null => {
    if (!value.name.trim()) return "automation.error.name";
    if ((value.trigger.kind === "schedule" || value.trigger.kind === "event") && value.steps.length === 0) {
      return "automation.error.steps";
    }
    if (value.trigger.kind === "event" && !value.work_group_id) return "automation.error.eventGroup";
    let error: string | null = null;
    const first = value.steps[0];
    if (first?.kind === "handoff") error = "automation.error.handoffFirst";
    if (first?.kind === "agent" && first.target === "rule") error = "automation.error.ruleFirst";
    const walk = (steps: WorkflowStep[]) => {
      for (const step of steps) {
        if (error) return;
        if (step.kind === "agent") {
          if (!value.work_group_id && !step.agent_id) error = "automation.error.agent";
          else if (value.work_group_id && step.target === "fixed" && !step.agent_id) error = "automation.error.agent";
          else if (!step.instruction?.trim()) error = "automation.error.instruction";
        }
        if (step.kind === "handoff" && !value.work_group_id) error = "automation.error.handoffGroup";
        if (step.kind === "condition" && !step.condition?.trim()) error = "automation.error.condition";
        if (step.kind === "loop") {
          if (!step.body || step.body.length === 0) error = "automation.error.loop";
          else walk(step.body);
        }
        walk(step.true_steps ?? []);
        walk(step.false_steps ?? []);
      }
    };
    walk(value.steps);
    return error;
  };

  const close = () => {
    if (dirty) setConfirmClose(true);
    else onClose();
  };

  const save = async () => {
    if (!canManage || saving) return;
    const next = validate(draft);
    if (next) {
      setProblem(next);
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
        <SheetContent side="right" aria-describedby={undefined} className="w-full gap-0 p-0 desk:w-[min(96vw,900px)]">
          <EditorSheetHeader
            parent={t("nav.automations")}
            title={t(workflow ? "automation.edit.title" : "automation.new.title")}
          />

          <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
            <div className="flex flex-col gap-6 px-5 py-5">
              <FormHero>
                <div className="flex items-center gap-3">
                  <MarkPicker
                    icon={draft.icon}
                    color={draft.color}
                    disabled={!canManage}
                    onChange={(patch) => update(patch)}
                  />
                  <FormField
                    label={t("automation.field.name")}
                    htmlFor="automation-name"
                    labelHidden
                    required
                    className="flex-1 gap-1"
                  >
                    <HeroInput
                      id="automation-name"
                      value={draft.name}
                      maxLength={80}
                      placeholder={t("automation.namePlaceholder")}
                      disabled={!canManage}
                      onChange={(event) => update({ name: event.target.value })}
                    />
                  </FormField>
                </div>
                <HeroInput
                  id="automation-description"
                  className="mt-2 border-t border-line-soft pt-2 text-base font-normal"
                  aria-label={t("automation.field.description")}
                  placeholder={t("automation.descriptionPlaceholder")}
                  value={draft.description}
                  maxLength={500}
                  disabled={!canManage}
                  onChange={(event) => update({ description: event.target.value })}
                />
              </FormHero>

              <FormSection
                title={t("automation.trigger")}
                action={
                  <label className="inline-flex items-center gap-2 text-small text-ink-3">
                    <Switch
                      checked={draft.enabled}
                      onCheckedChange={(enabled) => update({ enabled })}
                      disabled={!canManage}
                      aria-label={t("automation.enabled")}
                    />
                    {t(draft.enabled ? "automation.enabled" : "automation.disabled")}
                  </label>
                }
              >
                <TriggerPopover
                  trigger={draft.trigger}
                  nextRunAt={workflow?.next_run_at}
                  onChange={(trigger) => update({ trigger })}
                  disabled={!canManage}
                  groupScoped={groupScoped}
                />
              </FormSection>

              {draft.trigger.kind === "event" ? null : (
                <FormSection
                  title={t("automation.topic")}
                  action={
                    <label className="inline-flex items-center gap-2 text-small text-ink-3">
                      <Switch
                        checked={!draft.hide_topic}
                        onCheckedChange={(create) => update({ hide_topic: !create })}
                        disabled={!canManage}
                        aria-label={t("automation.topic.create")}
                      />
                      {t(draft.hide_topic ? "automation.topic.notCreate" : "automation.topic.create")}
                    </label>
                  }
                >
                  {draft.hide_topic ? (
                    <p className="m-0 text-small text-ink-3">{t("automation.topic.hiddenHint")}</p>
                  ) : null}
                </FormSection>
              )}

              <FormSection title={t("automation.executor")}>
                <FormField
                  label={t("automation.group")}
                  htmlFor="automation-group"
                  hint={groupScoped ? t("automation.groupLocked") : t("automation.groupHint")}
                >
                  <Select
                    value={draft.work_group_id || "__none__"}
                    onValueChange={(value) => update({ work_group_id: value === "__none__" ? "" : value })}
                    disabled={!canManage}
                  >
                    <SelectTrigger id="automation-group" className="max-w-[320px]">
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
                </FormField>
              </FormSection>

              <FormSection title={t("automation.section.steps")} count={countSteps(draft.steps)}>
                <StepFlow
                  steps={draft.steps}
                  agents={agents}
                  groupName={groupName}
                  groupScoped={groupScoped}
                  selectedId={selectedStepId}
                  onSelect={setSelectedStepId}
                  onAppend={addStep}
                  onPatch={updateStep}
                  onRemove={removeStepById}
                  onMove={moveStepById}
                  renderTuning={(step) => (
                    <StepTuning
                      step={step}
                      agents={agents}
                      groupMembers={groupMembers}
                      groupScoped={groupScoped}
                      firstStep={rootIndex === 0}
                      onChange={(patch) => updateStep(step.id, patch)}
                      onClose={() => setSelectedStepId(null)}
                      onRemove={() => removeStepById(step.id)}
                      onMove={(direction) => moveStepById(step.id, direction)}
                      canMoveUp={rootIndex > 0}
                      canMoveDown={rootIndex >= 0 && rootIndex < draft.steps.length - 1}
                    />
                  )}
                />
              </FormSection>

              {problem ? <p className="m-0 text-small text-err">{t(problem)}</p> : null}
              {failure ? <ErrorNotice failure={failure} /> : null}
            </div>
          </div>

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
