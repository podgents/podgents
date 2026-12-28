import { useEffect, useMemo, useState } from "react";
import { Check, Search, Send, Trash2 } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { AgentFillBack, AgentFillEntry } from "@/components/agents/AgentPicker";
import { AvatarPicker } from "@/components/avatars/AvatarPicker";
import { GroupMark } from "@/components/avatars/EntityMarks";
import { RoutingRulesEditor, routingRulesValid } from "@/components/groups/RoutingRulesEditor";
import { AgentDelegationStage, useAgentDelegation } from "@/components/create/delegation";
import { ErrorNotice } from "@/components/ErrorNotice";
import { ConfirmDialog } from "@/components/settings/shared";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { FormField } from "@/components/ui/form-field";
import { FormSection } from "@/components/ui/form-section";
import { FormHero, HeroInput } from "@/components/ui/form-hero";
import { Input } from "@/components/ui/input";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { useToast } from "@/components/ui/toast";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import { useBeforeUnloadGuard } from "@/hooks/useBeforeUnloadGuard";
import { agentUsable, createWorkGroup, deleteWorkGroup, updateWorkGroup, type Agent, type RoutingRule, type WorkGroup } from "@/lib/catalog";
import { listWorkflows } from "@/lib/workflows";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";

interface GroupDraft {
  name: string;
  description: string;
  group_prompt: string;
  members: string[];
  first_handler_agent_id: string;
  routing_rules: RoutingRule[];
  avatar: string;
}

const EMPTY_RULE: RoutingRule = {
  id: "default",
  when: { kind: "always" },
  then: { action: "choose", agent_ids: [] },
};

function draftOf(group: WorkGroup | null): GroupDraft {
  return {
    name: group?.name ?? "",
    description: group?.description ?? "",
    group_prompt: group?.group_prompt ?? "",
    members: group?.members.map((member) => member.id) ?? [],
    first_handler_agent_id: group?.first_handler_agent_id ?? "",
    routing_rules: group?.routing_rules ?? [EMPTY_RULE],
    avatar: group?.avatar ?? "",
  };
}

function sameDraft(a: GroupDraft, b: GroupDraft): boolean {
  return (
    a.name === b.name &&
    a.description === b.description &&
    a.group_prompt === b.group_prompt &&
    a.members.join(",") === b.members.join(",") &&
    a.first_handler_agent_id === b.first_handler_agent_id &&
    JSON.stringify(a.routing_rules) === JSON.stringify(b.routing_rules) &&
    a.avatar === b.avatar
  );
}

/**
 * Create and edit work groups in a side sheet.
 *
 * The identity, roster, routing rules and prompt are laid out as separate blocks on one surface,
 * so nothing is hidden behind tabs and the roster stays in view while the rules are set.
 * Changes land in a local draft and submit once; a failed save keeps the input.
 */
export function GroupEditorSheet({
  open,
  group,
  agents,
  onClose,
  onSaved,
  onDeleted,
}: {
  open: boolean;
  group: WorkGroup | null;
  agents: Agent[];
  onClose: () => void;
  onSaved: (group: WorkGroup) => void;
  onDeleted: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [draft, setDraft] = useState<GroupDraft>(() => draftOf(group));
  const [base, setBase] = useState<GroupDraft>(() => draftOf(group));
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [confirmClose, setConfirmClose] = useState(false);
  // Do not show validation errors when the form opens; prompt only after a field is touched or save is attempted.
  const [touched, setTouched] = useState(false);
  const [query, setQuery] = useState("");
  const [deleting, setDeleting] = useState(false);
  const [deleteBusy, setDeleteBusy] = useState(false);
  const [deleteFailure, setDeleteFailure] = useState<ApiFailure | null>(null);
  const [automations, setAutomations] = useState<{ id: string; name: string }[]>([]);
  // Creation can be delegated to an agent: pick an agent, then describe the collaboration and let it create the group.
  const delegation = useAgentDelegation();
  // Minimum visible duration for the saving spinner.
  const busyVisible = useMinimumVisible(busy, MIN_ACTION_MS);
  const deleteVisible = useMinimumVisible(deleteBusy, MIN_ACTION_MS);

  useEffect(() => {
    if (!open) return;
    const workspaceId = session.config.workspaceId;
    if (!workspaceId) return;
    let cancelled = false;
    listWorkflows(session.config, workspaceId)
      .then((items) => {
        if (cancelled) return;
        setAutomations(
          items
            .filter((item) => item.enabled && (!item.work_group_id || item.work_group_id === group?.id))
            .map((item) => ({ id: item.id, name: item.name })),
        );
      })
      .catch(() => {
        if (!cancelled) setAutomations([]);
      });
    return () => {
      cancelled = true;
    };
  }, [open, group?.id, session.config]);
  useEffect(() => {
    if (!open) return;
    const next = draftOf(group);
    setDraft(next);
    setBase(next);
    setFailure(null);
    setTouched(false);
    setQuery("");
    setDeleting(false);
    setDeleteFailure(null);
    delegation.reset();
  }, [open, group]);

  const dirty = !sameDraft(base, draft);
  useBeforeUnloadGuard(open && dirty);
  const errors = {
    name: !touched || draft.name.trim() ? undefined : t("groups.validation.name"),
    members: !touched || draft.members.length > 0 ? undefined : t("groups.validation.members"),
  };
  const canManage = Boolean(
    group && (group.created_by === session.user?.id || session.can("collab.work_group.manage")),
  );
  const memberAgents = useMemo(() => {
    const byId = new Map(agents.map((agent) => [agent.id, agent]));
    return draft.members
      .map((id) => byId.get(id))
      .filter((agent): agent is Agent => Boolean(agent));
  }, [agents, draft.members]);
  const rulesValid = routingRulesValid(draft.routing_rules, memberAgents, automations);
  const canSubmit = Boolean(draft.name.trim() && draft.members.length > 0 && rulesValid && !busy);

  // Roster search only narrows the pickable list; selected members stay visible through the count.
  const visibleAgents = useMemo(() => {
    const keyword = query.trim().toLowerCase();
    const eligible = agents.filter((agent) => agentUsable(agent) || draft.members.includes(agent.id));
    if (!keyword) return eligible;
    return eligible.filter((agent) => agent.name.toLowerCase().includes(keyword));
  }, [agents, draft.members, query]);

  const close = () => {
    if (dirty) setConfirmClose(true);
    else onClose();
  };

  const toggleMember = (agent: Agent) => {
    const included = draft.members.includes(agent.id);
    // Existing members that became unusable can still be removed; only new members need the eligibility check.
    if (!included && !agentUsable(agent)) return;
    setTouched(true);
    const members = included ? draft.members.filter((id) => id !== agent.id) : [...draft.members, agent.id];
    const first = members.includes(draft.first_handler_agent_id) ? draft.first_handler_agent_id : "";
    const rules = draft.routing_rules.map((rule) => ({
      ...rule,
      then: { ...rule.then, agent_ids: rule.then.agent_ids.filter((id) => members.includes(id)) },
    }));
    setDraft({ ...draft, members, first_handler_agent_id: first, routing_rules: rules });
  };

  const submit = async () => {
    if (!canSubmit) return;
    setBusy(true);
    setFailure(null);
    const workspaceId = session.config.workspaceId ?? "";
    try {
      const body = {
        name: draft.name.trim(),
        description: draft.description.trim(),
        group_prompt: draft.group_prompt,
        members: draft.members,
        first_handler_agent_id: draft.first_handler_agent_id || undefined,
        routing_rules: draft.routing_rules,
        avatar: draft.avatar,
      };
      const saved = group
        ? await updateWorkGroup(session.config, workspaceId, group.id, body, group.version)
        : await createWorkGroup(session.config, workspaceId, body);
      toast({ message: t(group ? "groups.saved" : "groups.created") });
      onSaved(saved);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(false);
    }
  };

  const remove = async () => {
    if (!group) return;
    setDeleteBusy(true);
    setDeleteFailure(null);
    try {
      await deleteWorkGroup(session.config, session.config.workspaceId ?? "", group.id);
      toast({ message: t("groups.deleted") });
      setDeleting(false);
      onDeleted();
    } catch (error) {
      setDeleteFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setDeleteBusy(false);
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
        <SheetContent side="right" aria-describedby={undefined} className="w-full gap-0 p-0 desk:w-[min(96vw,780px)]">
          <EditorSheetHeader
            parent={t("nav.groups")}
            title={t(group ? "groups.edit.title" : "groups.new.title")}
            action={
              delegation.stage === "manual" ? (
                <AgentFillEntry
                  onClick={delegation.openPicker}
                  disabled={busy}
                  label={group ? t("create.agentEditEntry") : undefined}
                />
              ) : (
                <AgentFillBack onClick={delegation.backToManual} disabled={delegation.busy} />
              )
            }
          />

          <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
            <div className="sheet-form flex flex-col gap-5 px-4 py-4 desk:gap-6 desk:px-5 desk:py-5">
              {delegation.stage !== "manual" ? (
                <AgentDelegationStage state={delegation} />
              ) : (
                <>
                  <FormHero>
                    <div className="flex items-center gap-3">
                      <AvatarPicker
                        value={draft.avatar}
                        name={draft.name.trim()}
                        size="lg"
                        fallback={<GroupMark size={44} />}
                        onChange={(avatar) => setDraft({ ...draft, avatar })}
                      />
                      <FormField
                        label={t("groups.field.name")}
                        htmlFor="group-name"
                        labelHidden
                        required
                        error={errors.name}
                        className="flex-1 gap-1"
                      >
                        <HeroInput
                          id="group-name"
                          value={draft.name}
                          maxLength={80}
                          placeholder={t("groups.placeholder.name")}
                          onChange={(event) => {
                            setDraft({ ...draft, name: event.target.value });
                            if (event.target.value.trim()) setTouched(true);
                          }}
                          onBlur={() => setTouched(true)}
                        />
                      </FormField>
                    </div>
                    <HeroInput
                      id="group-description"
                      className="mt-2 border-t border-line-soft pt-2 text-base font-normal"
                      aria-label={t("groups.field.description")}
                      placeholder={t("groups.placeholder.description")}
                      value={draft.description}
                      maxLength={500}
                      onChange={(event) => setDraft({ ...draft, description: event.target.value })}
                    />
                  </FormHero>

                  <FormSection
                    title={t("groups.field.members")}
                    count={draft.members.length}
                    action={
                      <div className="relative w-full sm:w-[220px]">
                        <Search
                          className="ic pointer-events-none absolute left-2.5 top-1/2 -translate-y-1/2 text-ink-3"
                          aria-hidden="true"
                        />
                        <Input
                          value={query}
                          onChange={(event) => setQuery(event.target.value)}
                          placeholder={t("groups.form.searchAgents")}
                          aria-label={t("groups.form.searchAgents")}
                          className="h-8 pl-8 text-mini"
                        />
                      </div>
                    }
                  >
                    {agents.length === 0 || (visibleAgents.length === 0 && draft.members.length === 0) ? (
                      <EmptyHint className="rounded-[10px] border border-dashed border-line-2 py-4" title={t("groups.field.noAgents")} />
                    ) : visibleAgents.length === 0 ? (
                      <EmptyHint className="py-3" title={t("groups.form.noAgentsMatch")} />
                    ) : (
                      <div className="sheet-pair grid gap-2" role="group" aria-label={t("groups.field.members")}>
                        {visibleAgents.map((agent) => {
                          const included = draft.members.includes(agent.id);
                          return (
                            <button
                              key={agent.id}
                              type="button"
                              aria-pressed={included}
                              onClick={() => toggleMember(agent)}
                              className={cn(
                                "group flex min-w-0 items-center gap-2.5 rounded-[10px] border px-2.5 py-2 text-left",
                                "transition-[border-color,background-color] duration-200",
                                "focus-visible:outline-none focus-visible:shadow-ring",
                                included
                                  ? "border-brand bg-sage-100/70"
                                  : "border-line bg-surface hover:border-sage-300 hover:bg-surface-2",
                              )}
                            >
                              <AgentMark agentId={agent.id} name={agent.name} size={28} />
                              <span className="min-w-0 flex-1">
                                <b className="block truncate text-body font-medium text-ink">{agent.name}</b>
                              </span>
                              <span
                                aria-hidden="true"
                                className={cn(
                                  "grid size-[18px] flex-none place-items-center rounded-full border transition-colors duration-150",
                                  included
                                    ? "border-brand-solid bg-brand-solid text-on-brand"
                                    : "border-line-2 text-transparent group-hover:border-sage-300",
                                )}
                              >
                                <Check className="h-3 w-3" />
                              </span>
                            </button>
                          );
                        })}
                      </div>
                    )}
                    {errors.members ? <p className="m-0 text-mini text-err">{errors.members}</p> : null}
                  </FormSection>

                  <FormSection title={t("groups.section.routing")}>
                    <div className="flex flex-col gap-4">
                      <FormField
                        label={t("groups.field.first")}
                        htmlFor="group-first"
                        hint={t("groups.field.firstHint")}
                        className="max-w-[320px]"
                      >
                        <Select
                          value={draft.first_handler_agent_id || "none"}
                          onValueChange={(next) =>
                            setDraft({ ...draft, first_handler_agent_id: next === "none" ? "" : next })
                          }
                        >
                          <SelectTrigger id="group-first">
                            <SelectValue />
                          </SelectTrigger>
                          <SelectContent>
                            <SelectGroup>
                              <SelectItem value="none">{t("groups.field.firstNone")}</SelectItem>
                              {memberAgents.map((agent) => (
                                <SelectItem key={agent.id} value={agent.id}>
                                  {agent.name}
                                </SelectItem>
                              ))}
                            </SelectGroup>
                          </SelectContent>
                        </Select>
                      </FormField>

                      <RoutingRulesEditor
                        rules={draft.routing_rules}
                        members={memberAgents.map((agent) => ({ id: agent.id, name: agent.name }))}
                        automations={automations}
                        disabled={busy}
                        onChange={(routing_rules) => setDraft({ ...draft, routing_rules })}
                      />
                    </div>
                  </FormSection>

                  <FormSection title={t("groups.prompt")}>
                    <RichTextInput
                      id="group-prompt"
                      rows={8}
                      maxLength={20000}
                      value={draft.group_prompt}
                      onChange={(group_prompt) => setDraft({ ...draft, group_prompt })}
                      placeholder={t("groups.field.groupPromptPlaceholder")}
                    />
                  </FormSection>

                  {failure ? <ErrorNotice failure={failure} /> : null}
                </>
              )}
            </div>
          </div>

          <div className="flex flex-none flex-wrap items-center gap-2 border-t border-line bg-surface px-4 py-3 pb-[calc(0.75rem+var(--safe-bottom))] desk:px-5 desk:py-3">
            {group && canManage ? (
              <Button
                variant="ghost"
                size="sm"
                className="text-err hover:bg-err-bg"
                onClick={() => setDeleting(true)}
                disabled={delegation.stage !== "manual"}
              >
                <Trash2 className="ic" aria-hidden="true" />
                {t("groups.delete.action")}
              </Button>
            ) : null}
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
                        kind: "group",
                        editing: Boolean(group),
                        title: draft.name.trim()
                          ? `${t("groups.new.title")}：${draft.name.trim()}`
                          : t("groups.new.title"),
                        fields: [
                          { label: t("groups.field.name"), value: draft.name },
                          { label: t("groups.field.description"), value: draft.description },
                          {
                            label: t("groups.field.members"),
                            value: draft.members.length ? String(draft.members.length) : "",
                          },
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
                  {t("common.save")}
                </Button>
              )}
            </div>
          </div>
        </SheetContent>
      </Sheet>

      <ConfirmDialog
        open={confirmClose}
        onClose={() => setConfirmClose(false)}
        parent={t("nav.groups")}
        title={t("agent.leave.title")}
        body={t("groups.leave.body")}
        confirmLabel={t("agent.leave.discard")}
        danger
        onConfirm={() => {
          setConfirmClose(false);
          onClose();
        }}
      />

      <ConfirmDialog
        open={deleting}
        onClose={() => {
          setDeleting(false);
          setDeleteFailure(null);
        }}
        parent={t("nav.groups")}
        title={t("groups.delete.title")}
        body={t("groups.delete.body", { name: group?.name ?? "" })}
        confirmLabel={t("common.delete")}
        danger
        busy={deleteVisible}
        failure={deleteFailure}
        onConfirm={() => void remove()}
      />
    </>
  );
}

