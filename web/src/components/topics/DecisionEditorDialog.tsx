import { useEffect, useMemo, useRef, useState } from "react";
import { CornerUpLeft, Plus, Trash2, X } from "lucide-react";

import { UserAvatar } from "@/components/avatars/UserAvatar";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Modal } from "@/components/ui/modal";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { agentWho } from "@/lib/agentIdentity";
import type { ClientConfig } from "@/lib/api";
import { cn } from "@/lib/cn";
import {
  createTopicDecision,
  deleteTopicDecision,
  updateTopicDecision,
  type ParticipantKind,
  type TopicDecision,
  type TopicDecisionReference,
  type TopicDecisionStatus,
} from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { isImeComposing } from "@/lib/ime";
import { errorReasonKey } from "@/lib/messages";
import type { DecisionDraftFromMessage } from "./decisionDisplay";
import { parseDecisionReferenceUrl } from "./decisionDisplay";
import { describeResourceLink } from "./resourceDisplay";
import { linkIcon } from "./TopicResources";

export interface DecisionPersonOption {
  kind: ParticipantKind;
  id: string;
  name: string;
  avatar?: string | null;
}

export interface DecisionEditorDialogProps {
  open: boolean;
  config: ClientConfig;
  topicId: string;
  topicTitle: string;
  currentUserId: string | null;
  people: DecisionPersonOption[];
  /** Existing decision when editing; null when recording a new decision. */
  decision: TopicDecision | null;
  /** Prefilled provenance draft when recording from a message or subtopic conclusion. */
  draft: DecisionDraftFromMessage | null;
  onClose: () => void;
  onSaved: (saved: TopicDecision, created: boolean, scope: string) => void;
  onDeleted: (decisionId: string, scope: string) => void;
}

const STATUS_OPTIONS: TopicDecisionStatus[] = ["active", "superseded", "reverted"];

/**
 * Create or edit a topic decision entry.
 *
 * Keeps provenance, title, optional rationale, decider, status, and PR/resource links
 * in one compact modal without unnecessary helper copy.
 */
export function DecisionEditorDialog({
  open,
  config,
  topicId,
  topicTitle,
  currentUserId,
  people,
  decision,
  draft,
  onClose,
  onSaved,
  onDeleted,
}: DecisionEditorDialogProps) {
  const { t } = useI18n();
  const isEditing = Boolean(decision);

  const [title, setTitle] = useState("");
  const [rationale, setRationale] = useState("");
  const [status, setStatus] = useState<TopicDecisionStatus>("active");
  const [deciderKey, setDeciderKey] = useState("");
  const [sourceMessageId, setSourceMessageId] = useState<string>("");
  const [sourceSequence, setSourceSequence] = useState<number | undefined>(undefined);
  const [sourceTopicTitle, setSourceTopicTitle] = useState<string>("");
  const [sourceExcerpt, setSourceExcerpt] = useState<string>("");
  const [sourceCleared, setSourceCleared] = useState(false);
  const [references, setReferences] = useState<TopicDecisionReference[]>([]);
  const [refInput, setRefInput] = useState("");
  const [refError, setRefError] = useState(false);
  const [missingTitle, setMissingTitle] = useState(false);
  const [saving, setSaving] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const scope = `${config.baseUrl}|${config.workspaceId}|${config.token}|${topicId}`;
  const scopeRef = useRef(scope);
  scopeRef.current = scope;
  const sessionRef = useRef(0);

  const actorOptions = useMemo(() => {
    const map = new Map<string, DecisionPersonOption>();
    for (const person of people) {
      map.set(`${person.kind}:${person.id}`, person);
    }
    if (decision) {
      const key = `${decision.decided_by.kind}:${decision.decided_by.id}`;
      if (!map.has(key)) {
        map.set(key, {
          kind: decision.decided_by.kind,
          id: decision.decided_by.id,
          name: decision.decided_by.name || decision.decided_by.id.slice(0, 8),
          avatar: decision.decided_by.avatar,
        });
      }
    }
    return [...map.values()];
  }, [people, decision]);

  useEffect(() => {
    sessionRef.current += 1;
    if (!open) return;
    setFailure(null);
    setMissingTitle(false);
    setRefInput("");
    setRefError(false);
    setSourceCleared(false);
    setSaving(false);
    setDeleting(false);

    if (decision) {
      setTitle(decision.title);
      setRationale(decision.rationale ?? "");
      setStatus(decision.status);
      setDeciderKey(`${decision.decided_by.kind}:${decision.decided_by.id}`);
      setSourceMessageId(decision.source_message_id ?? "");
      setSourceSequence(decision.source_sequence);
      setSourceTopicTitle(decision.source_topic_title ?? "");
      setSourceExcerpt(decision.source_excerpt ?? "");
      setReferences(decision.references ?? []);
      return;
    }

    setTitle(draft?.title ?? "");
    setRationale("");
    setStatus("active");
    const defaultActor = draft?.decidedBy
      ? `${draft.decidedBy.kind}:${draft.decidedBy.id}`
      : currentUserId
        ? `user:${currentUserId}`
        : actorOptions[0]
          ? `${actorOptions[0].kind}:${actorOptions[0].id}`
          : "";
    setDeciderKey(defaultActor);
    setSourceMessageId(draft?.sourceMessageId ?? "");
    setSourceSequence(draft?.sourceSequence);
    setSourceTopicTitle("");
    setSourceExcerpt(draft?.sourceExcerpt ?? "");
    setReferences(draft?.references ?? []);
  }, [open, scope, decision, draft, currentUserId, actorOptions]);

  const addReference = () => {
    const parsed = parseDecisionReferenceUrl(refInput);
    if (!parsed) {
      setRefError(true);
      return;
    }
    setRefError(false);
    setReferences((current) => {
      if (current.some((item) => item.url === parsed.url) || current.length >= 10) return current;
      return [...current, parsed];
    });
    setRefInput("");
  };

  const removeReference = (url: string) => {
    setReferences((current) => current.filter((item) => item.url !== url));
  };

  const parseActorKey = (key: string): { kind: ParticipantKind; id: string } | undefined => {
    const [kind, id] = key.split(":", 2);
    if ((kind === "user" || kind === "agent") && id) return { kind, id };
    return undefined;
  };

  const submit = async () => {
    if (saving || deleting) return;
    const trimmedTitle = title.trim();
    if (!trimmedTitle) {
      setMissingTitle(true);
      return;
    }
    // Include an unsubmitted valid URL still sitting in the link box.
    let finalRefs = references;
    if (refInput.trim()) {
      const pendingRef = parseDecisionReferenceUrl(refInput);
      if (!pendingRef) {
        setRefError(true);
        return;
      }
      if (!finalRefs.some((item) => item.url === pendingRef.url) && finalRefs.length < 10) {
        finalRefs = [...finalRefs, pendingRef];
      }
    }

    const requestScope = scopeRef.current;
    const requestSession = sessionRef.current;
    setSaving(true);
    setFailure(null);
    try {
      const decidedBy = parseActorKey(deciderKey);
      if (decision) {
        const updated = await updateTopicDecision(config, topicId, decision.id, {
          title: trimmedTitle,
          rationale: rationale.trim(),
          status,
          decided_by: decidedBy,
          ...(sourceCleared ? { source_message_id: "" } : {}),
          references: finalRefs,
        });
        if (requestScope !== scopeRef.current || requestSession !== sessionRef.current) return;
        onSaved(updated, false, requestScope);
      } else {
        const created = await createTopicDecision(config, topicId, {
          title: trimmedTitle,
          rationale: rationale.trim() || undefined,
          status,
          decided_by: decidedBy,
          source_message_id: !sourceCleared && sourceMessageId ? sourceMessageId : undefined,
          source_excerpt: !sourceCleared && sourceMessageId ? sourceExcerpt.trim() || undefined : undefined,
          references: finalRefs,
        });
        if (requestScope !== scopeRef.current || requestSession !== sessionRef.current) return;
        onSaved(created, true, requestScope);
      }
    } catch (error) {
      if (requestScope !== scopeRef.current || requestSession !== sessionRef.current) return;
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      if (requestScope === scopeRef.current && requestSession === sessionRef.current) {
        setSaving(false);
      }
    }
  };

  const handleDelete = async () => {
    if (!decision || saving || deleting) return;
    const requestScope = scopeRef.current;
    const requestSession = sessionRef.current;
    setDeleting(true);
    setFailure(null);
    try {
      await deleteTopicDecision(config, topicId, decision.id);
      if (requestScope !== scopeRef.current || requestSession !== sessionRef.current) return;
      onDeleted(decision.id, requestScope);
    } catch (error) {
      if (requestScope !== scopeRef.current || requestSession !== sessionRef.current) return;
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      if (requestScope === scopeRef.current && requestSession === sessionRef.current) {
        setDeleting(false);
      }
    }
  };

  const failureText = failure
    ? t(errorReasonKey(failure.code, failure.details?.reason) ?? failure.messageKey)
    : null;
  const selectedActor = actorOptions.find((person) => `${person.kind}:${person.id}` === deciderKey);
  const showProvenance = !sourceCleared && Boolean(sourceMessageId || sourceSequence);
  const provenanceLabel = sourceSequence
    ? sourceTopicTitle
      ? `${sourceTopicTitle} #${sourceSequence}`
      : `#${sourceSequence}`
    : "";

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={topicTitle || t("detail.decisions")}
      title={isEditing ? t("decision.editTitle") : t("decision.newTitle")}
      footer={
        <>
          {isEditing ? (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              className="me-auto text-err hover:bg-err-bg hover:text-err"
              disabled={saving || deleting}
              onClick={() => void handleDelete()}
            >
              <Trash2 className="ic" aria-hidden="true" />
              {t("common.delete")}
            </Button>
          ) : null}
          <Button type="button" variant="ghost" size="sm" disabled={saving || deleting} onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button type="button" size="sm" disabled={saving || deleting} onClick={() => void submit()}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3">
        {showProvenance ? (
          <div
            data-slot="decision-editor-provenance"
            className="flex items-start gap-2 rounded-lg border border-line-soft bg-surface-2 px-3 py-2 text-tiny"
          >
            <span className="mt-0.5 inline-flex flex-none items-center gap-1 rounded-pill bg-sage-100 px-1.5 py-0.5 font-mono text-[11px] font-medium text-brand-600">
              <CornerUpLeft className="size-2.5" aria-hidden="true" />
              {provenanceLabel}
            </span>
            <p className="m-0 min-w-0 flex-1 line-clamp-2 text-ink-2">
              {sourceExcerpt || provenanceLabel}
            </p>
            <button
              type="button"
              aria-label={t("decision.clearProvenance")}
              title={t("decision.clearProvenance")}
              onClick={() => {
                setSourceCleared(true);
                setSourceMessageId("");
                setSourceSequence(undefined);
                setSourceExcerpt("");
              }}
              className="flex-none rounded p-0.5 text-ink-4 transition-colors hover:bg-surface-3 hover:text-ink"
            >
              <X className="size-3.5" aria-hidden="true" />
            </button>
          </div>
        ) : null}

        <div className="flex flex-col gap-1">
          <textarea
            data-autofocus
            value={title}
            maxLength={200}
            rows={2}
            aria-label={t("decision.field.title")}
            aria-invalid={missingTitle || undefined}
            placeholder={t("decision.placeholder.title")}
            onChange={(event) => {
              setTitle(event.target.value.replace(/[\r\n]+/g, " "));
              if (missingTitle) setMissingTitle(false);
            }}
            onKeyDown={(event) => {
              if (isImeComposing(event)) return;
              if (event.key === "Enter" && !event.shiftKey) {
                event.preventDefault();
                void submit();
              }
            }}
            className={cn(
              "min-h-[54px] w-full resize-none rounded-lg border border-line bg-surface px-3 py-2 text-small font-medium leading-snug text-ink placeholder:font-normal placeholder:text-ink-4 outline-none transition-colors focus:border-brand-400 focus:shadow-ring",
              missingTitle && "border-err",
            )}
          />
          {missingTitle ? <span className="text-micro text-err">{t("decision.needTitle")}</span> : null}
        </div>

        <textarea
          value={rationale}
          maxLength={4000}
          rows={3}
          aria-label={t("decision.field.rationale")}
          placeholder={t("decision.placeholder.rationale")}
          onChange={(event) => setRationale(event.target.value)}
          className="min-h-[76px] w-full resize-y rounded-lg border border-line bg-surface px-3 py-2 text-small text-ink placeholder:text-ink-4 outline-none transition-colors focus:border-brand-400 focus:shadow-ring"
        />

        <div className="flex flex-wrap items-center gap-2">
          {actorOptions.length > 0 ? (
            <Select value={deciderKey} onValueChange={setDeciderKey}>
              <SelectTrigger aria-label={t("decision.field.decidedBy")} className="h-8 w-auto min-w-[160px] max-w-full">
                <SelectValue placeholder={t("decision.field.decidedBy")}>
                  {selectedActor ? (
                    <span className="inline-flex items-center gap-1.5 truncate">
                      {selectedActor.kind === "agent" ? (
                        <AgentAvatar
                          who={agentWho(selectedActor.id)}
                          avatar={selectedActor.avatar}
                          size={16}
                          name={selectedActor.name}
                        />
                      ) : (
                        <UserAvatar name={selectedActor.name} avatar={selectedActor.avatar} size={16} />
                      )}
                      <span className="truncate">{selectedActor.name}</span>
                    </span>
                  ) : null}
                </SelectValue>
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {actorOptions.map((person) => (
                    <SelectItem key={`${person.kind}:${person.id}`} value={`${person.kind}:${person.id}`}>
                      <span className="inline-flex items-center gap-1.5">
                        {person.kind === "agent" ? (
                          <AgentAvatar
                            who={agentWho(person.id)}
                            avatar={person.avatar}
                            size={16}
                            name={person.name}
                          />
                        ) : (
                          <UserAvatar name={person.name} avatar={person.avatar} size={16} />
                        )}
                        <span>{person.name}</span>
                      </span>
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          ) : null}

          {isEditing ? (
            <Segmented
              size="sm"
              label={t("decision.field.status")}
              value={status}
              onValueChange={setStatus}
              options={STATUS_OPTIONS.map((item) => ({
                value: item,
                label: t(`decision.status.${item}`),
              }))}
            />
          ) : null}
        </div>

        <div className="flex flex-col gap-1.5">
          {references.length > 0 ? (
            <div className="flex flex-wrap gap-1.5">
              {references.map((ref) => {
                const view = describeResourceLink({ url: ref.url, title: ref.title });
                const Icon = linkIcon(ref.kind ?? view.kind);
                return (
                  <span
                    key={ref.url}
                    className="inline-flex max-w-full items-center gap-1 rounded-pill border border-line bg-surface-2 px-2 py-0.5 text-tiny text-ink-2"
                  >
                    <Icon className="size-3 flex-none text-ink-3" aria-hidden="true" />
                    <span className="truncate">{view.title}</span>
                    <button
                      type="button"
                      aria-label={t("common.delete")}
                      onClick={() => removeReference(ref.url)}
                      className="flex-none rounded-full p-0.5 text-ink-4 hover:bg-surface-3 hover:text-ink"
                    >
                      <X className="size-2.5" aria-hidden="true" />
                    </button>
                  </span>
                );
              })}
            </div>
          ) : null}

          <div className="flex items-center gap-1.5">
            <Input
              value={refInput}
              aria-label={t("decision.field.references")}
              aria-invalid={refError || undefined}
              placeholder={t("decision.placeholder.reference")}
              onChange={(event) => {
                setRefInput(event.target.value);
                if (refError) setRefError(false);
              }}
              onKeyDown={(event) => {
                if (isImeComposing(event)) return;
                if (event.key === "Enter") {
                  event.preventDefault();
                  addReference();
                }
              }}
              className={cn("h-8 flex-1 text-tiny", refError && "border-err")}
            />
            <Button
              type="button"
              size="sm"
              variant="secondary"
              className="h-8 px-2.5"
              disabled={!refInput.trim()}
              onClick={addReference}
            >
              <Plus className="size-3.5" aria-hidden="true" />
            </Button>
          </div>
          {refError ? <span className="text-micro text-err">{t("decision.invalidReference")}</span> : null}
        </div>

        {failureText ? <p className="m-0 text-tiny text-err">{failureText}</p> : null}
      </div>
    </Modal>
  );
}
