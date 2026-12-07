import { useMemo, useState } from "react";
import { Check, CornerDownRight, Globe, Lock, Plus, X } from "lucide-react";

import { UserAvatar } from "@/components/avatars/UserAvatar";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { Button } from "@/components/ui/button";
import { FormDisclosure } from "@/components/ui/form-disclosure";
import { FormField } from "@/components/ui/form-field";
import { FormHero } from "@/components/ui/form-hero";
import { Modal } from "@/components/ui/modal";
import { Popover, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { RichTextInput } from "@/components/ui/rich-text-input";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { agentWho } from "@/lib/agentIdentity";
import { ApiFailure } from "@/lib/errors";
import { createSubtopic, postConclusion, type Topic } from "@/lib/conversation";
import { agentUsable, type Agent } from "@/lib/catalog";
import type { Member } from "@/lib/identity";
import type { ClientConfig } from "@/lib/api";
import { cn } from "@/lib/cn";

export interface SubtopicDialogProps {
  open: boolean;
  config: ClientConfig;
  topic: Topic;
  agents: Agent[];
  members: Member[];
  onClose: () => void;
  onCreated: (subtopic: Topic) => void;
}

/**
 * New subtopic: visibility comes from the parent topic; owner and participants must be set explicitly (the parent's people are not reused).
 * The server generates the title from the background and first message; the first message is persisted immediately, so no empty subtopic occurs.
 * Owner and avatars are edited in one row; background and source are collapsed.
 */
export function SubtopicDialog({ open, config, topic, agents, members, onClose, onCreated }: SubtopicDialogProps) {
  const { t } = useI18n();
  const [background, setBackground] = useState("");
  const [first, setFirst] = useState("");
  const [owner, setOwner] = useState("");
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [picking, setPicking] = useState(false);
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [missing, setMissing] = useState<{ first?: boolean; owner?: boolean }>({});

  const people = useMemo(
    () => [
      ...agents.filter(agentUsable).map((agent) => ({ key: `agent:${agent.id}`, kind: "agent" as const, id: agent.id, name: agent.name, avatar: agent.avatar })),
      ...members.map((member) => ({
        key: `user:${member.user_id}`,
        kind: "user" as const,
        id: member.user_id,
        name: member.display_name || member.email || member.user_id.slice(0, 8),
        avatar: member.avatar,
      })),
    ],
    [agents, members],
  );

  const reset = () => {
    setBackground("");
    setFirst("");
    setOwner("");
    setSelected(new Set());
    setPicking(false);
    setFailure(null);
    setMissing({});
    setSaving(false);
  };

  const ownerEntry = people.find((person) => person.key === owner);
  const selectedPeople = people.filter((person) => selected.has(person.key));

  const toggle = (key: string) => {
    if (key === owner) return;
    setSelected((current) => {
      const next = new Set(current);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  };

  const submit = async () => {
    if (saving) return;
    // Required fields match server validation: owner and first message. Show errors on the fields instead of disabling the button.
    const nextMissing = {
      first: first.trim().length === 0,
      owner: !ownerEntry,
    };
    if (nextMissing.first || nextMissing.owner) {
      setMissing(nextMissing);
      return;
    }
    setSaving(true);
    setFailure(null);
    try {
      const participants = people
        .filter((person) => selected.has(person.key) || person.key === owner)
        .map((person) => ({ kind: person.kind, id: person.id }));
      const subtopic = await createSubtopic(config, topic.id, {
        background: background.trim() || undefined,
        owner: { kind: ownerEntry!.kind, id: ownerEntry!.id },
        participants,
        first_message: { body_format: "markdown", body: first.trim() },
      });
      reset();
      onCreated(subtopic);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setSaving(false);
    }
  };

  const visibilityLabel = t(`topic.visibility.${topic.visibility}`);

  return (
    <Modal
      open={open}
      onClose={() => {
        reset();
        onClose();
      }}
      size="wide"
      parent={t("nav.topics")}
      title={t("subtopic.new")}
      lead={<CornerDownRight className="ic text-brand-500" aria-hidden="true" />}
      footer={
        <>
          <Button
            onClick={() => {
              reset();
              onClose();
            }}
          >
            {t("common.cancel")}
          </Button>
          <Button variant="primary" onClick={() => void submit()} disabled={saving}>
            {t("subtopic.create")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-5">
      <FormHero>
        <FormField
          label={t("subtopic.first")}
          labelHidden
          required
          error={failure ? t(failure.messageKey) : missing.first ? t("common.required") : undefined}
        >
          <RichTextInput
            rows={7}
            value={first}
            onChange={(next) => {
              setFirst(next);
              if (missing.first) setMissing((current) => ({ ...current, first: false }));
            }}
            ariaLabel={t("subtopic.first")}
            placeholder={t("topic.new.placeholder.first")}
            autoFocus
            frame="none"
            textareaClassName="min-h-[168px] px-0.5 text-base-lg"
          />
        </FormField>
      </FormHero>

      <div className="grid gap-4 desk:grid-cols-2">
        <FormField label={t("subtopic.owner")} required error={missing.owner ? t("common.required") : undefined}>
          <Select
            value={owner}
            onValueChange={(next) => {
              const value = next;
              setOwner(value);
              // The owner automatically becomes a participant and is not listed again as a regular member.
              setSelected((current) => {
                const rest = new Set(current);
                rest.delete(value);
                return rest;
              });
              if (missing.owner) setMissing((current) => ({ ...current, owner: false }));
            }}
          >
            <SelectTrigger aria-label={t("subtopic.owner")}>
              <SelectValue placeholder={t("subtopic.ownerPlaceholder")} />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                {people.map((person) => (
                  <SelectItem key={person.key} value={person.key}>
                    {person.name}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        </FormField>

        <FormField label={t("detail.visibility")}>
          <span className="flex h-9 items-center gap-1.5 text-base text-ink-2">
            {topic.visibility === "private" ? (
              <Lock className="ic text-ink-4" aria-hidden="true" />
            ) : (
              <Globe className="ic text-ink-4" aria-hidden="true" />
            )}
            {visibilityLabel}
          </span>
        </FormField>
      </div>

      <div className="flex flex-col gap-2.5">
        <span className="text-small text-ink-3">{t("subtopic.participants")}</span>
        <div className="flex flex-wrap items-center gap-1.5">
          {ownerEntry ? (
            <span className="inline-flex h-7 items-center gap-1.5 rounded-pill border border-brand-400/40 bg-sage-50 pl-1 pr-2.5 text-mini text-ink">
              {ownerEntry.kind === "agent" ? (
                <AgentAvatar who={agentWho(ownerEntry.id)} avatar={ownerEntry.avatar} size={20} name={ownerEntry.name} />
              ) : (
                <UserAvatar name={ownerEntry.name} avatar={ownerEntry.avatar} size={20} />
              )}
              <span className="max-w-[160px] truncate">{ownerEntry.name}</span>
            </span>
          ) : null}
          {selectedPeople.map((person) => (
            <span
              key={person.key}
              className="inline-flex h-7 items-center gap-1.5 rounded-pill border border-line bg-surface pl-1 pr-1 text-mini text-ink-2"
            >
              {person.kind === "agent" ? (
                <AgentAvatar who={agentWho(person.id)} avatar={person.avatar} size={20} name={person.name} />
              ) : (
                <UserAvatar name={person.name} avatar={person.avatar} size={20} />
              )}
              <span className="max-w-[160px] truncate">{person.name}</span>
              <button
                type="button"
                aria-label={`${t("common.remove")} ${person.name}`}
                onClick={() => toggle(person.key)}
                className="grid h-5 w-5 place-items-center rounded-pill text-ink-4 transition-colors duration-150 hover:bg-surface-3 hover:text-ink"
              >
                <X className="ic h-3 w-3" aria-hidden="true" />
              </button>
            </span>
          ))}
          <Popover open={picking} onOpenChange={setPicking}>
            <PopoverTrigger asChild>
              <button
                type="button"
                className={cn(
                  "inline-flex h-7 items-center gap-1 rounded-pill border border-dashed px-2.5 text-mini",
                  "transition-colors duration-150",
                  picking
                    ? "border-sage-300 bg-sage-50 text-ink"
                    : "border-line-2 text-ink-3 hover:border-sage-300 hover:text-ink",
                )}
              >
                <Plus className="ic h-3 w-3" aria-hidden="true" />
                {t("topic.new.addParticipants")}
              </button>
            </PopoverTrigger>
            <PopoverContent align="start" sideOffset={6} className="w-[272px] p-1">
              <div className="flex max-h-[248px] flex-col gap-0.5 overflow-auto">
                {people.map((person) => {
                  const active = selected.has(person.key) || person.key === owner;
                  return (
                    <button
                      key={person.key}
                      type="button"
                      aria-pressed={active}
                      disabled={person.key === owner}
                      onClick={() => toggle(person.key)}
                      className={cn(
                        "flex items-center gap-2 rounded-sm px-2 py-1.5 text-left text-base transition-colors duration-150",
                        active ? "bg-sage-50" : "hover:bg-surface-3",
                        person.key === owner && "cursor-default",
                      )}
                    >
                      {person.kind === "agent" ? (
                        <AgentAvatar who={agentWho(person.id)} avatar={person.avatar} size={22} name={person.name} />
                      ) : (
                        <UserAvatar name={person.name} avatar={person.avatar} size={22} />
                      )}
                      <span className="min-w-0 flex-1 truncate">{person.name}</span>
                      {active ? (
                        <Check className="ic text-brand-500" aria-hidden="true" />
                      ) : (
                        <Plus className="ic text-ink-4" aria-hidden="true" />
                      )}
                    </button>
                  );
                })}
              </div>
            </PopoverContent>
          </Popover>
        </div>
      </div>

      <FormDisclosure
        label={t("form.moreSettings")}
        summary={background.trim() ? background.trim().slice(0, 48) : undefined}
      >
        <FormField label={t("subtopic.background")}>
          <RichTextInput rows={4} value={background} onChange={setBackground} />
        </FormField>
      </FormDisclosure>
      </div>
    </Modal>
  );
}

export interface ConclusionDialogProps {
  open: boolean;
  config: ClientConfig;
  subtopicId: string;
  onClose: () => void;
  onPosted: () => void;
}

/** Posts the subtopic's conclusion back to the parent: the parent sees only this entry plus status, not all messages. */
export function ConclusionDialog({ open, config, subtopicId, onClose, onPosted }: ConclusionDialogProps) {
  const { t } = useI18n();
  const [body, setBody] = useState("");
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  // Permission failures need an actionable message: prefer the server reason (not a participant / parent not visible), falling back to the error code text for unknown reasons.
  const failureText = failure
    ? t(errorReasonKey(failure.code, failure.details?.reason) ?? failure.messageKey)
    : undefined;

  const submit = async () => {
    if (!body.trim() || saving) return;
    setSaving(true);
    setFailure(null);
    try {
      await postConclusion(config, subtopicId, body.trim());
      setBody("");
      onPosted();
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
      parent={t("nav.topics")}
      title={t("subtopic.conclusion")}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button variant="primary" onClick={() => void submit()} disabled={saving || !body.trim()}>
            {t("subtopic.conclusion")}
          </Button>
        </>
      }
    >
      <FormField
        hint={t("subtopic.conclusionPlaceholder")}
        error={failureText}
      >
        <RichTextInput rows={8} value={body} onChange={setBody} autoFocus />
      </FormField>
    </Modal>
  );
}
