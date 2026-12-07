import { useEffect, useState } from "react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { TriggerPopover } from "@/components/automations/TriggerPopover";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import type { Agent } from "@/lib/catalog";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  createWorkflow,
  newStepId,
  updateWorkflow,
  type Workflow,
  type WorkflowStep,
  type WorkflowTrigger,
  type WorkflowWrite,
} from "@/lib/workflows";
import { usePreferences } from "@/providers/preferences";

const DEFAULT_SLOT = "__default__";

function extractInstruction(steps: WorkflowStep[]): string {
  for (const step of steps) {
    if (step.kind === "agent" && step.instruction?.trim()) return step.instruction;
    const nested =
      extractInstruction(step.true_steps ?? []) ||
      extractInstruction(step.false_steps ?? []) ||
      extractInstruction(step.body ?? []);
    if (nested) return nested;
  }
  return "";
}

function replaceFirstInstruction(steps: WorkflowStep[], agentId: string, instruction: string): WorkflowStep[] {
  let replaced = false;
  const walk = (list: WorkflowStep[]): WorkflowStep[] =>
    list.map((step) => {
      if (!replaced && step.kind === "agent") {
        replaced = true;
        return { ...step, agent_id: step.agent_id || agentId, instruction };
      }
      return {
        ...step,
        ...(step.true_steps ? { true_steps: walk(step.true_steps) } : {}),
        ...(step.false_steps ? { false_steps: walk(step.false_steps) } : {}),
        ...(step.body ? { body: walk(step.body) } : {}),
      };
    });
  const next = walk(steps);
  if (replaced) return next;
  return [{ id: newStepId(), kind: "agent", agent_id: agentId, instruction }];
}

/**
 * Compact dialog for creating or editing an automation routine bound to a single Bot.
 */
export function BotRoutineDialog({
  open,
  config,
  agent,
  homeTopicId,
  editing,
  onClose,
  onSaved,
}: {
  open: boolean;
  config: ClientConfig;
  agent: Agent;
  homeTopicId?: string;
  editing: Workflow | null;
  onClose: () => void;
  onSaved: (workflow: Workflow) => void;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const { timeZone: profileZone } = usePreferences();
  const workspaceId = config.workspaceId ?? "";
  const slots = agent.runtime_pool?.slots ?? [];

  const [name, setName] = useState("");
  const [instruction, setInstruction] = useState("");
  const [trigger, setTrigger] = useState<WorkflowTrigger>({
    kind: "schedule",
    mode: "cron",
    cron: "0 9 * * 1-5",
    timezone: profileZone || "UTC",
  });
  const [slotId, setSlotId] = useState("");
  const [silent, setSilent] = useState(true);
  const [enabled, setEnabled] = useState(true);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    setFailure(null);
    if (editing) {
      setName(editing.name);
      setInstruction(extractInstruction(editing.steps));
      setTrigger(editing.trigger);
      setSlotId(editing.slot_id ?? "");
      setSilent(editing.silent_on_no_reply ?? true);
      setEnabled(editing.enabled);
    } else {
      setName("");
      setInstruction("");
      setTrigger({
        kind: "schedule",
        mode: "cron",
        cron: "0 9 * * 1-5",
        timezone: profileZone || "UTC",
      });
      setSlotId("");
      setSilent(true);
      setEnabled(true);
    }
  }, [open, editing, profileZone]);

  const canSave = Boolean(name.trim() && instruction.trim() && !saving);

  const submit = async () => {
    if (!canSave || !workspaceId) return;
    setSaving(true);
    setFailure(null);
    const body: WorkflowWrite = {
      work_group_id: "",
      bot_agent_id: agent.id,
      target_topic_id: editing?.target_topic_id || homeTopicId || "",
      silent_on_no_reply: silent,
      slot_id: slotId,
      name: name.trim(),
      description: editing?.description ?? "",
      icon: editing?.icon ?? "bot",
      color: editing?.color ?? "sage",
      enabled,
      hide_topic: editing?.hide_topic ?? true,
      trigger,
      steps: editing
        ? replaceFirstInstruction(editing.steps, agent.id, instruction.trim())
        : [{ id: newStepId(), kind: "agent", agent_id: agent.id, instruction: instruction.trim() }],
    };
    try {
      const saved = editing
        ? await updateWorkflow(config, workspaceId, editing.id, body, editing.version)
        : await createWorkflow(config, workspaceId, body);
      toast({ message: t(editing ? "bot.routines.saved" : "bot.routines.created") });
      onSaved(saved);
      onClose();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={agent.name}
      title={t(editing ? "bot.routines.edit" : "bot.routines.create")}
      footer={
        <>
          <Button variant="default" onClick={onClose} disabled={saving}>
            {t("common.cancel")}
          </Button>
          <Button variant="primary" onClick={() => void submit()} disabled={!canSave}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3.5">
        {failure ? <ErrorNotice failure={failure} /> : null}

        <div className="flex flex-col gap-1.5">
          <label htmlFor="bot-routine-name" className="text-small font-medium text-ink">
            {t("bot.routines.name")}
          </label>
          <Input
            id="bot-routine-name"
            autoFocus
            value={name}
            placeholder={t("bot.routines.namePlaceholder")}
            onChange={(event) => setName(event.target.value)}
          />
        </div>

        <div className="flex flex-col gap-1.5">
          <span className="text-small font-medium text-ink">{t("bot.routines.schedule")}</span>
          <TriggerPopover
            trigger={trigger}
            onChange={setTrigger}
            nextRunAt={editing?.next_run_at}
            groupScoped={false}
          />
        </div>

        <div className="flex flex-col gap-1.5">
          <label htmlFor="bot-routine-instruction" className="text-small font-medium text-ink">
            {t("bot.routines.instruction")}
          </label>
          <Textarea
            id="bot-routine-instruction"
            rows={4}
            value={instruction}
            placeholder={t("bot.routines.instructionPlaceholder")}
            onChange={(event) => setInstruction(event.target.value)}
          />
        </div>

        {slots.length > 1 || slotId ? (
          <div className="flex flex-col gap-1.5">
            <span className="text-small font-medium text-ink">{t("bot.routines.slot")}</span>
            <Select
              value={slotId || DEFAULT_SLOT}
              onValueChange={(value) => setSlotId(value === DEFAULT_SLOT ? "" : value)}
            >
              <SelectTrigger aria-label={t("bot.routines.slot")}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={DEFAULT_SLOT}>{t("bot.config.wakeSlotDefault")}</SelectItem>
                {slots.map((slot) => (
                  <SelectItem key={slot.id} value={slot.id}>
                    {slot.id} · {slot.tool}
                    {slot.model ? ` · ${slot.model}` : ""}
                  </SelectItem>
                ))}
                {slotId && !slots.some((slot) => slot.id === slotId) ? (
                  <SelectItem value={slotId}>{slotId}</SelectItem>
                ) : null}
              </SelectContent>
            </Select>
          </div>
        ) : null}

        <div className="flex items-center justify-between gap-4 border-t border-line-soft pt-3">
          <label className="flex items-center gap-2 text-small text-ink-2">
            <Switch checked={silent} onCheckedChange={setSilent} aria-label={t("bot.routines.silent")} />
            <span>{t("bot.routines.silent")}</span>
          </label>
          <label className="flex items-center gap-2 text-small text-ink-2">
            <Switch checked={enabled} onCheckedChange={setEnabled} aria-label={t("bot.routines.enabled")} />
            <span>{t("bot.routines.enabled")}</span>
          </label>
        </div>
      </div>
    </Modal>
  );
}
