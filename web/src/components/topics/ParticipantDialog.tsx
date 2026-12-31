import { useEffect, useMemo, useState } from "react";
import { Bot, Check, Plus } from "lucide-react";

import { UserAvatar } from "@/components/avatars/UserAvatar";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { useI18n } from "@/lib/i18n";
import { agentWho } from "@/lib/agentIdentity";
import { ApiFailure } from "@/lib/errors";
import { updateTopic, type Topic } from "@/lib/conversation";
import { agentUsable, type Agent } from "@/lib/catalog";
import type { Member } from "@/lib/identity";
import type { ClientConfig } from "@/lib/api";
import { cn } from "@/lib/cn";

export interface ParticipantDialogProps {
  open: boolean;
  config: ClientConfig;
  topic: Topic;
  agents: Agent[];
  members: Member[];
  /** Current user: excluded from the selectable list when inviting. */
  currentUserId: string | null;
  onClose: () => void;
  onUpdated: (topic: Topic) => void;
  /** Callback on failure; keeps the current selection and shows an error. */
  onFailure: (failure: ApiFailure | null) => void;
}

/**
 * Participant management.
 *
 * Submits the full participant set; the server keeps the owner and cancels
 * unstarted free responses without affecting explicit work or in-flight runs.
 * On a stale version it keeps the selection and prompts a reload.
 */
export function ParticipantDialog({ open, config, topic, agents, members, currentUserId, onClose, onUpdated, onFailure }: ParticipantDialogProps) {
  const { t } = useI18n();
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [saving, setSaving] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  useEffect(() => {
    if (!open) return;
    const next = new Set<string>();
    for (const participant of topic.participants) next.add(`${participant.kind}:${participant.id}`);
    setSelected(next);
    setFailure(null);
  }, [open, topic]);

  const people = useMemo(() => {
    const list: Array<{ key: string; kind: "user" | "agent"; id: string; name: string; avatar?: string; isBot?: boolean; usable: boolean }> = [
      ...agents.map((agent) => ({
        key: `agent:${agent.id}`,
        kind: "agent" as const,
        id: agent.id,
        name: agent.name,
        avatar: agent.avatar,
        isBot: Boolean(agent.bot?.enabled),
        usable: agentUsable(agent),
      })),
      ...members.map((member) => ({
        key: `user:${member.user_id}`,
        kind: "user" as const,
        id: member.user_id,
        name: member.display_name || member.email || member.user_id.slice(0, 8),
        avatar: member.avatar,
        usable: true,
      })),
    ];
    // Self is already in the topic: only pick others, never treat self as toggleable.
    return list.filter((person) => !(person.kind === "user" && person.id === currentUserId));
  }, [agents, members, currentUserId]);

  // Unusable agents stay only while they are current participants, so they can be removed.
  const visiblePeople = people.filter((person) => person.usable || selected.has(person.key));

  const save = async () => {
    setSaving(true);
    setFailure(null);
    onFailure(null);
    try {
      const participants = people
        .filter((person) => selected.has(person.key))
        .map((person) => ({ kind: person.kind, id: person.id }));
      // Keep self in the list when already a participant, so inviting never removes self.
      if (currentUserId && selected.has(`user:${currentUserId}`)) {
        participants.push({ kind: "user", id: currentUserId });
      }
      // Preserve topic-scoped direct-model participants excluded from the standard agent catalog.
      for (const participant of topic.participants) {
        if (participant.is_direct_model && !participants.some((p) => p.kind === participant.kind && p.id === participant.id)) {
          participants.push({ kind: participant.kind, id: participant.id });
        }
      }
      const updated = await updateTopic(config, topic.id, { participants }, topic.version);
      onUpdated(updated);
      onClose();
    } catch (error) {
      const parsed = error instanceof ApiFailure ? error : null;
      setFailure(parsed);
      onFailure(parsed);
    } finally {
      setSaving(false);
    }
  };

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("nav.topics")}
      title={t("detail.invite")}
      footer={
        <>
          <Button onClick={onClose}>{t("common.cancel")}</Button>
          <Button variant="primary" onClick={() => void save()} disabled={saving}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <div className="flex max-h-[320px] flex-col gap-1 overflow-auto rounded-sm border border-line p-1.5">
        {visiblePeople.map((person) => {
          const active = selected.has(person.key);
          const isOwner = topic.owner.kind === person.kind && topic.owner.id === person.id;
          return (
            <button
              key={person.key}
              type="button"
              aria-pressed={active}
              onClick={() =>
                setSelected((current) => {
                  const next = new Set(current);
                  if (active) next.delete(person.key);
                  else next.add(person.key);
                  return next;
                })
              }
              className={cn(
                "flex items-center gap-2 rounded-sm px-2 py-1.5 text-left text-base transition-colors",
                active ? "bg-sage-50" : "hover:bg-surface-2",
              )}
            >
              {person.kind === "agent" ? <AgentAvatar who={agentWho(person.id)} avatar={person.avatar} size={22} name={person.name} /> : <UserAvatar name={person.name} avatar={person.avatar} size={22} />}
              <span className="min-w-0 flex-1 truncate">{person.name}</span>
              {person.isBot ? (
                <span className="inline-flex flex-none items-center gap-0.5 rounded-pill bg-sage-100 px-1.5 py-0.5 text-[10px] font-medium leading-none text-brand-500">
                  <Bot className="h-2.5 w-2.5" aria-hidden="true" />
                  {t("bot.badge")}
                </span>
              ) : null}
              {isOwner ? <span className="tag">{t("detail.role.owner")}</span> : null}
              {active ? <Check className="ic text-brand-500" aria-hidden="true" /> : <Plus className="ic text-ink-4" aria-hidden="true" />}
            </button>
          );
        })}
      </div>
      {failure ? <p className="m-0 text-small text-err">{t(failure.messageKey)}</p> : null}
    </Modal>
  );
}
