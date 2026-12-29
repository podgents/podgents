import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowUp, Bot, Check, Folder, Globe, Lock, Paperclip, Search, SquareSlash, UserCheck, Users, X } from "lucide-react";

import { UserAvatar } from "@/components/avatars/UserAvatar";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { Popover, PopoverAnchor, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import { useSlashMenuData } from "@/hooks/useSlashMenuData";
import { agentWho } from "@/lib/agentIdentity";
import type { ClientConfig } from "@/lib/api";
import { agentUsable, type Agent, type DirectModelConfig, type Machine, type ModelService, type Project, type WorkGroup } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import {
  NEW_TOPIC_DRAFT,
  draftAttachmentsOf,
  hasLocalDraftAttachment,
  readDraft,
  reconcileComposerAttachments,
  resolveUploadedAttachmentRefs,
  scopedDraftKey,
  stripAttachmentRef,
  writeDraft,
} from "@/lib/composerDraft";
import { createTopic, type Topic } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";
import { readNewTopicDefaults, writeNewTopicDefaults, type NewTopicDefaults } from "@/lib/newTopicDefaults";
import { attachmentMarkdownRef, extractSlashQuery, replaceSlashToken, type SlashItem, type SlashTab } from "@/lib/slashMenu";
import { ComposerEditor, type ComposerEditorHandle } from "./ComposerEditor";
import { DirectModelToolbarControl } from "./DirectModelToolbarControl";
import { resolveDirectModelDraft, toDirectModelInput, type DirectModelDraft } from "./directModelResolve";
import { FailedAttachmentStrip } from "./FailedAttachmentStrip";
import { SlashMenuContent, buildVisibleSlashLayout, handleSlashKeyDown } from "./SlashMenu";

export interface NewTopicStageProps {
  config: ClientConfig;
  currentUserId: string | null;
  currentUserName?: string | null;
  agents: Agent[];
  members: Member[];
  machines?: Machine[];
  directModels?: DirectModelConfig | null;
  directModelsLoading?: boolean;
  modelService?: ModelService | null;
  groups: WorkGroup[];
  projects: Project[];
  onCreated: (topic: Topic) => void;
}

type Participant = { kind: "user" | "agent"; id: string; name: string; avatar?: string; isBot?: boolean };

const personKey = (person: { kind: "user" | "agent"; id: string }) => `${person.kind}:${person.id}`;

/**
 * Centered single-page composer for creating a new topic directly in the conversation stage.
 *
 * Keeps the canvas focused on the opening message while placing participants, work group,
 * project, visibility, and owner controls in lightweight popovers inside the composer bar,
 * and speaking mode directly beneath as a segmented pill.
 */
export function NewTopicStage({
  config,
  currentUserId,
  currentUserName,
  agents,
  members,
  machines = [],
  directModels = null,
  directModelsLoading = false,
  modelService = null,
  groups,
  projects,
  onCreated,
}: NewTopicStageProps) {
  const { t } = useI18n();
  const [visibility, setVisibility] = useState<NewTopicDefaults["visibility"]>("public");
  const [mode, setMode] = useState<NewTopicDefaults["mode"]>("free");
  const [groupId, setGroupId] = useState("");
  const [projectId, setProjectId] = useState("");
  const [selectedKeys, setSelectedKeys] = useState<string[]>([]);
  const [directModel, setDirectModel] = useState<DirectModelDraft | null>(null);
  const [directModelTouched, setDirectModelTouched] = useState(false);
  const [owner, setOwner] = useState("self");
  const [peopleOpen, setPeopleOpen] = useState(false);
  const [peopleQuery, setPeopleQuery] = useState("");
  const [projectOpen, setProjectOpen] = useState(false);
  const [ownerOpen, setOwnerOpen] = useState(false);
  const [slashOpen, setSlashOpen] = useState(false);
  const [slashQuery, setSlashQuery] = useState("");
  const [slashTab, setSlashTab] = useState<SlashTab>("all");
  const [slashActiveIndex, setSlashActiveIndex] = useState(0);
  const [submitting, setSubmitting] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const draftScope = useMemo(() => ({ userId: currentUserId, workspaceId: config.workspaceId }), [currentUserId, config.workspaceId]);
  const draftKey = scopedDraftKey(NEW_TOPIC_DRAFT, draftScope);
  const activeDraftKeyRef = useRef(draftKey);
  activeDraftKeyRef.current = draftKey;
  const mountedRef = useRef(true);
  const submitGenRef = useRef(0);
  const attachmentDraft = useAttachmentDraft(config, draftKey);
  const [syncedDraftKey, setSyncedDraftKey] = useState(draftKey);
  const [first, setFirst] = useState(() => readDraft(NEW_TOPIC_DRAFT, draftScope));
  const editorRef = useRef<ComposerEditorHandle | null>(null);
  const fileRef = useRef<HTMLInputElement | null>(null);
  const blurTimerRef = useRef<number | null>(null);

  const popoverInteractingRef = useRef(false);

  const clearBlurTimer = () => {
    if (blurTimerRef.current !== null) {
      window.clearTimeout(blurTimerRef.current);
      blurTimerRef.current = null;
    }
  };

  const beginPopoverInteraction = () => {
    popoverInteractingRef.current = true;
    clearBlurTimer();
  };

  const endPopoverInteraction = () => {
    popoverInteractingRef.current = false;
  };

  useEffect(() => {
    if (!slashOpen) popoverInteractingRef.current = false;
  }, [slashOpen]);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      submitGenRef.current += 1;
      clearBlurTimer();
    };
  }, []);

  // Restore saved new-topic defaults and scoped draft attachments on workspace or user change.
  useEffect(() => {
    submitGenRef.current += 1;
    setSubmitting(false);
    setFailure(null);
    const draft = readNewTopicDefaults(config.workspaceId);
    setVisibility(draft?.visibility ?? "public");
    setMode(draft?.mode ?? "free");
    setSelectedKeys((draft?.participants ?? []).map(personKey));
    setDirectModel(draft?.direct_model_preset_id ? { preset_id: draft.direct_model_preset_id } : null);
    setDirectModelTouched(false);
    const savedBody = readDraft(NEW_TOPIC_DRAFT, draftScope);
    setFirst(savedBody);
    setSyncedDraftKey(draftKey);
    attachmentDraft.restore(draftAttachmentsOf(savedBody));
  }, [draftKey]);

  const switchingDraft = draftKey !== syncedDraftKey;
  const activeFirst = switchingDraft ? readDraft(NEW_TOPIC_DRAFT, draftScope) : first;
  const effectiveAttachments = useMemo(
    () => reconcileComposerAttachments(activeFirst, switchingDraft ? draftAttachmentsOf(activeFirst) : attachmentDraft.items),
    [activeFirst, switchingDraft, attachmentDraft.items],
  );

  const change = (next: string) => {
    setFirst(next);
    writeDraft(NEW_TOPIC_DRAFT, next, draftScope);
  };

  const handleRemoveAttachment = (id: string) => {
    attachmentDraft.remove(id);
    const current = editorRef.current?.getMarkdown() ?? activeFirst;
    const cleaned = stripAttachmentRef(current, id);
    if (cleaned !== current) {
      editorRef.current?.setMarkdown(cleaned);
      change(cleaned);
    }
  };

  const people = useMemo(() => {
    const list: Participant[] = agents
      .filter(agentUsable)
      .map((agent) => ({ kind: "agent", id: agent.id, name: agent.name, avatar: agent.avatar, isBot: Boolean(agent.bot?.enabled) }));
    for (const member of members) {
      list.push({
        kind: "user",
        id: member.user_id,
        name: member.display_name || member.email || member.user_id.slice(0, 8),
        avatar: member.avatar,
      });
    }
    return list.filter((person) => !(person.kind === "user" && person.id === currentUserId));
  }, [agents, members, currentUserId]);

  const peopleByKey = useMemo(() => new Map(people.map((person) => [personKey(person), person])), [people]);
  const selectedPeople = selectedKeys
    .map((key) => peopleByKey.get(key))
    .filter((person): person is Participant => Boolean(person));

  const usableGroups = useMemo(
    () => groups.filter((item) => item.members.every((member) => member.available)),
    [groups],
  );
  const group = usableGroups.find((item) => item.id === groupId);
  const project = projects.find((item) => item.id === projectId);

  const selectedAgents = useMemo(() => {
    const byId = new Map(agents.map((item) => [item.id, item]));
    if (group) {
      return group.members
        .map((member) => byId.get(member.id))
        .filter((item): item is Agent => Boolean(item));
    }
    return selectedPeople
      .filter((person) => person.kind === "agent")
      .map((person) => byId.get(person.id))
      .filter((item): item is Agent => Boolean(item));
  }, [agents, group, selectedPeople]);

  const slashData = useSlashMenuData({
    config,
    enabled: slashOpen,
    agents: selectedAgents,
    canUpload: true,
    canOpenSubtopic: false,
  });

  const slashLayout = useMemo(
    () => buildVisibleSlashLayout(slashData.items, slashQuery, slashTab),
    [slashData.items, slashQuery, slashTab],
  );

  useEffect(() => {
    setSlashActiveIndex(0);
  }, [slashQuery, slashTab, slashOpen]);

  useEffect(() => {
    if (!slashOpen) setSlashTab("all");
  }, [slashOpen]);

  const selectSlashItem = (item: SlashItem) => {
    const editor = editorRef.current;
    const before = editor?.textBeforeCaret() ?? "";
    const tail = (editor?.getMarkdown() ?? "").slice(before.length);

    setSlashOpen(false);
    setSlashQuery("");
    setSlashTab("all");

    if (item.action?.kind === "upload") {
      const next = replaceSlashToken(before, tail, "");
      editor?.setMarkdown(next.value, next.caret);
      fileRef.current?.click();
      return;
    }

    if (item.action?.kind === "attach") {
      const replacement = item.insertText ?? attachmentMarkdownRef(item.action.attachment);
      const next = replaceSlashToken(before, tail, replacement);
      editor?.setMarkdown(next.value, next.caret);
      attachmentDraft.attach({ ...item.action.attachment, status: "ready" });
      editor?.focus();
      return;
    }

    if (item.insertText !== undefined) {
      const next = replaceSlashToken(before, tail, item.insertText);
      editor?.setMarkdown(next.value, next.caret);
      editor?.focus();
    }
  };

  const openSlashFromToolbar = () => {
    const editor = editorRef.current;
    if (!editor) return;
    clearBlurTimer();
    const before = editor.textBeforeCaret();
    const active = extractSlashQuery(before);
    if (active === null) {
      const needsSpace = before.length > 0 && /[A-Za-z0-9_./:\\~-]/.test(before[before.length - 1]!);
      editor.insertText(needsSpace ? " /" : "/");
      setSlashQuery("");
    } else {
      editor.focus();
      setSlashQuery(active);
    }
    setSlashTab("all");
    setSlashOpen(true);
  };

  const filteredPeople = useMemo(() => {
    const term = peopleQuery.trim().toLowerCase();
    if (!term) return people;
    return people.filter((person) => person.name.toLowerCase().includes(term));
  }, [people, peopleQuery]);

  const filteredGroups = useMemo(() => {
    const term = peopleQuery.trim().toLowerCase();
    if (!term) return usableGroups;
    return usableGroups.filter((item) => item.name.toLowerCase().includes(term));
  }, [usableGroups, peopleQuery]);

  const ownerCandidates: Participant[] = useMemo(
    () => [
      ...(currentUserId
        ? [
            {
              kind: "user" as const,
              id: currentUserId,
              name:
                members.find((item) => item.user_id === currentUserId)?.display_name ??
                currentUserName ??
                t("common.you"),
              avatar: members.find((item) => item.user_id === currentUserId)?.avatar,
            },
          ]
        : []),
      ...selectedPeople,
    ],
    [currentUserId, members, currentUserName, selectedPeople, t],
  );

  // Reset owner back to self if the chosen owner was removed from selected participants.
  useEffect(() => {
    if (owner === "self") return;
    if (!selectedPeople.some((person) => personKey(person) === owner)) {
      setOwner("self");
    }
  }, [owner, selectedPeople]);

  const ownerName =
    owner === "self"
      ? t("common.you")
      : (selectedPeople.find((item) => personKey(item) === owner)?.name ?? t("common.you"));

  const resolvedDirectModel = useMemo(
    () => resolveDirectModelDraft(directModels, directModel, machines, modelService),
    [directModels, directModel, machines, modelService],
  );
  const unresolvedDirectModel = Boolean(
    !group && directModel && (!resolvedDirectModel || !resolvedDirectModel.model),
  );
  const localDirectModel = resolvedDirectModel?.runtime_kind === "local";

  const readyAttachments = effectiveAttachments.filter((item) => item.status === "ready");
  const uploadingAttachment = effectiveAttachments.some((item) => item.status === "uploading");
  const hasFailedAttachment = effectiveAttachments.some((item) => item.status === "failed");
  const canSubmit =
    (activeFirst.trim().length > 0 || readyAttachments.length > 0) &&
    !uploadingAttachment &&
    !hasFailedAttachment &&
    !unresolvedDirectModel &&
    !submitting;

  const togglePerson = (person: Participant) => {
    const key = personKey(person);
    if (groupId) setGroupId("");
    setSelectedKeys((current) => (current.includes(key) ? current.filter((item) => item !== key) : [...current, key]));
  };

  // Clear stale restored presets whenever workspace config is loaded (including empty model lists),
  // and apply the workspace default preset on first visit when no explicit choice exists.
  useEffect(() => {
    if (!directModels) return;
    if (directModel?.preset_id && !directModels.models.some((item) => item.id === directModel.preset_id)) {
      setDirectModel(null);
      return;
    }
    if (directModelTouched || groupId || directModel || directModels.models.length === 0) return;
    const saved = readNewTopicDefaults(config.workspaceId);
    if (!saved && directModels.default_model_id && selectedKeys.length === 0) {
      if (directModels.models.some((item) => item.id === directModels.default_model_id)) {
        setDirectModel({ preset_id: directModels.default_model_id });
      }
    }
  }, [config.workspaceId, directModels, directModel, directModelTouched, groupId, selectedKeys.length]);

  useEffect(() => {
    if (localDirectModel && visibility !== "private") setVisibility("private");
  }, [localDirectModel, visibility]);

  const selectGroup = (nextGroupId: string) => {
    setGroupId((current) => {
      const next = current === nextGroupId ? "" : nextGroupId;
      if (next) {
        setDirectModel(null);
        setDirectModelTouched(true);
      }
      return next;
    });
    setPeopleOpen(false);
  };

  const handleDirectModelChange = (next: DirectModelDraft | null) => {
    setDirectModelTouched(true);
    setDirectModel(next);
    if (next && groupId) setGroupId("");
  };

  const submit = async () => {
    if (!canSubmit) return;
    const rawBody = editorRef.current?.getMarkdown() ?? activeFirst;
    const body = resolveUploadedAttachmentRefs(rawBody, effectiveAttachments);
    if (hasLocalDraftAttachment(body)) return;
    const targetKey = draftKey;
    const targetScope = draftScope;
    const targetWorkspaceId = config.workspaceId;
    const gen = ++submitGenRef.current;
    setSubmitting(true);
    setFailure(null);
    try {
      const participants = group ? [] : selectedPeople.map((item) => ({ kind: item.kind, id: item.id }));
      const ownerEntry =
        owner === "self" ? ownerCandidates[0] : ownerCandidates.find((item) => personKey(item) === owner);
      const directModelInput = group || !resolvedDirectModel ? undefined : toDirectModelInput(directModel);
      const effectiveVisibility = localDirectModel ? "private" : visibility;
      const topic = await createTopic(config, {
        visibility: effectiveVisibility,
        mode,
        owner: ownerEntry ? { kind: ownerEntry.kind, id: ownerEntry.id } : undefined,
        participants,
        project_id: projectId || undefined,
        group_id: group?.id || undefined,
        direct_model: directModelInput,
        first_message: {
          body_format: "markdown",
          body,
        },
      });
      writeNewTopicDefaults(targetWorkspaceId, {
        visibility: effectiveVisibility,
        mode,
        participants,
        ...(directModelInput?.preset_id ? { direct_model_preset_id: directModelInput.preset_id } : {}),
      });
      // Clear persisted draft only when it still matches the submitted snapshot so newer drafts survive late responses.
      const savedDraft = readDraft(NEW_TOPIC_DRAFT, targetScope);
      if (savedDraft === rawBody || savedDraft === body) {
        writeDraft(NEW_TOPIC_DRAFT, "", targetScope);
      }
      if (!mountedRef.current || activeDraftKeyRef.current !== targetKey || submitGenRef.current !== gen) return;
      const currentBody = editorRef.current?.getMarkdown() ?? "";
      if (currentBody === rawBody || currentBody === body) {
        attachmentDraft.reset();
        editorRef.current?.clear();
        setFirst("");
      }
      onCreated(topic);
    } catch (error) {
      if (mountedRef.current && activeDraftKeyRef.current === targetKey && submitGenRef.current === gen) {
        setFailure(error instanceof ApiFailure ? error : null);
      }
    } finally {
      if (mountedRef.current && activeDraftKeyRef.current === targetKey && submitGenRef.current === gen) {
        setSubmitting(false);
      }
    }
  };

  const displayName =
    currentUserName?.trim() ||
    members.find((item) => item.user_id === currentUserId)?.display_name?.trim() ||
    "";
  const greeting = displayName
    ? t("topic.new.greetingNamed", { name: displayName })
    : t("topic.new.greeting");

  const hasChips = Boolean(group) || selectedPeople.length > 0;

  return (
    <div
      data-slot="new-topic-stage"
      className="flex flex-1 flex-col items-center overflow-y-auto bg-surface px-4 pb-[calc(2rem+var(--safe-bottom))] pt-6 desk:px-8 desk:py-10"
    >
      <div className="my-auto flex w-full max-w-[680px] flex-col items-center gap-5 animate-stage-in desk:-translate-y-[4dvh] desk:gap-6">
        <h1 className="m-0 text-center text-[26px] font-semibold leading-tight tracking-[-0.025em] text-ink desk:text-[31px]">
          {greeting}
        </h1>

        <div className="w-full">
          <Popover
            open={slashOpen}
            onOpenChange={(open) => {
              if (!open) setSlashOpen(false);
            }}
          >
            <PopoverAnchor asChild>
              <div
                className={cn(
                  "group/new-composer flex w-full flex-col rounded-[22px] border border-line-2 bg-bg/75",
                  "transition-[border-color,background-color] duration-200 ease-ease",
                  "hover:border-ink-4/55 focus-within:border-ink-4/80 focus-within:bg-surface",
                )}
              >
            {hasChips ? (
              <div className="flex flex-wrap items-center gap-1.5 px-3.5 pt-3">
                {group ? (
                  <span className="inline-flex h-7 animate-pop items-center gap-1.5 rounded-full border border-line bg-surface pl-2.5 pr-1 text-mini text-ink">
                    <Users className="size-3.5 text-brand-500" aria-hidden="true" />
                    <span className="max-w-[180px] truncate font-medium">{group.name}</span>
                    <span className="font-mono text-micro text-ink-4">{group.members.length}</span>
                    <button
                      type="button"
                      aria-label={`${t("common.remove")} ${group.name}`}
                      onClick={() => setGroupId("")}
                      className="grid size-5 place-items-center rounded-full text-ink-4 transition-colors duration-150 hover:bg-surface-3 hover:text-ink"
                    >
                      <X className="size-3" aria-hidden="true" />
                    </button>
                  </span>
                ) : (
                  selectedPeople.map((person) => (
                    <span
                      key={personKey(person)}
                      className="inline-flex h-7 animate-pop items-center gap-1.5 rounded-full border border-line bg-surface pl-1 pr-1 text-mini text-ink-2"
                    >
                      {person.kind === "agent" ? (
                        <AgentAvatar who={agentWho(person.id)} avatar={person.avatar} size={20} name={person.name} />
                      ) : (
                        <UserAvatar name={person.name} avatar={person.avatar} size={20} />
                      )}
                      <span className="max-w-[150px] truncate">{person.name}</span>
                      {person.isBot ? <Bot className="h-3 w-3 flex-none text-brand-500" aria-hidden="true" /> : null}
                      <button
                        type="button"
                        aria-label={`${t("common.remove")} ${person.name}`}
                        onClick={() => togglePerson(person)}
                        className="grid size-5 place-items-center rounded-full text-ink-4 transition-colors duration-150 hover:bg-surface-3 hover:text-ink"
                      >
                        <X className="size-3" aria-hidden="true" />
                      </button>
                    </span>
                  ))
                )}
              </div>
            ) : null}

            <ComposerEditor
              key={draftKey}
              ref={editorRef}
              onChange={change}
              onMention={() => undefined}
              onSlash={(query) => {
                if (query !== null) clearBlurTimer();
                setSlashQuery(query ?? "");
                setSlashOpen(query !== null);
              }}
              onSubmit={() => void submit()}
              onPasteFiles={(files) => void attachmentDraft.upload(files)}
              attachments={effectiveAttachments}
              onRemoveAttachment={handleRemoveAttachment}
              onOpenAttachment={() => undefined}
              ariaLabel={t("topic.new.field.first")}
              placeholder={t("topic.new.placeholder.first")}
              defaultValue={activeFirst}
              autoFocus
              maxHeight="36dvh"
              className="min-h-[88px] px-4 pb-2 pt-3.5 text-[16px] leading-relaxed desk:text-[15px]"
              onKeyDownCapture={(event) => {
                handleSlashKeyDown(event, {
                  open: slashOpen,
                  items: slashLayout.flatItems,
                  activeIndex: slashActiveIndex,
                  setActiveIndex: setSlashActiveIndex,
                  onSelect: selectSlashItem,
                  onClose: () => setSlashOpen(false),
                });
              }}
              onBlur={() => {
                if (popoverInteractingRef.current) return;
                clearBlurTimer();
                blurTimerRef.current = window.setTimeout(() => {
                  blurTimerRef.current = null;
                  if (popoverInteractingRef.current) return;
                  if (document.activeElement?.closest("[data-radix-popper-content-wrapper], [role='listbox']")) return;
                  setSlashOpen(false);
                }, 120);
              }}
            />

            <FailedAttachmentStrip
              attachments={effectiveAttachments}
              onRetry={attachmentDraft.retry}
              onReselect={(id) => {
                handleRemoveAttachment(id);
                fileRef.current?.click();
              }}
              onRemove={handleRemoveAttachment}
            />

            <div className="flex items-center gap-1 px-2.5 pb-2.5 pt-1">
              <div className="strip-scroll flex min-w-0 flex-1 items-center gap-1 overflow-x-auto">
              <input
                ref={fileRef}
                type="file"
                multiple
                className="sr-only"
                onChange={(event) => {
                  if (event.target.files && event.target.files.length > 0) void attachmentDraft.upload(event.target.files);
                  event.target.value = "";
                }}
              />
              <Button
                type="button"
                size="icon-sm"
                variant="ghost"
                title={t("chat.attach")}
                aria-label={t("chat.attach")}
                onClick={() => fileRef.current?.click()}
                className="size-8 flex-none rounded-full text-ink-3 hover:bg-surface-3 hover:text-ink"
              >
                <Paperclip className="ic" aria-hidden="true" />
              </Button>
              <Button
                type="button"
                size="icon-sm"
                variant="ghost"
                title={t("chat.slash")}
                aria-label={t("chat.slash")}
                onClick={openSlashFromToolbar}
                className="size-8 flex-none rounded-full text-ink-3 hover:bg-surface-3 hover:text-ink"
              >
                <SquareSlash className="ic" aria-hidden="true" />
              </Button>

              <Popover
                open={peopleOpen}
                onOpenChange={(next) => {
                  setPeopleOpen(next);
                  if (!next) setPeopleQuery("");
                }}
              >
                <PopoverTrigger asChild>
                  <button
                    type="button"
                    aria-label={t("topic.new.addParticipants")}
                    className={cn(
                      "inline-flex h-8 flex-none items-center gap-1.5 rounded-full px-2.5 text-mini font-medium transition-colors duration-150",
                      peopleOpen || hasChips
                        ? "bg-surface-3 text-ink"
                        : "text-ink-3 hover:bg-surface-3 hover:text-ink",
                    )}
                  >
                    <Users className="size-3.5" aria-hidden="true" />
                    <span>{t("topic.new.field.participants")}</span>
                    {!group && selectedPeople.length > 0 ? (
                      <span className="font-mono text-micro text-ink-3">{selectedPeople.length}</span>
                    ) : null}
                  </button>
                </PopoverTrigger>
                <PopoverContent align="start" sideOffset={8} className="w-[min(280px,calc(100vw-24px))] p-1.5">
                  <div className="mb-1.5 flex items-center gap-2 rounded-lg bg-surface-2 px-2.5 py-1.5 text-mini text-ink-3">
                    <Search className="size-3.5 flex-none text-ink-4" aria-hidden="true" />
                    <input
                      value={peopleQuery}
                      onChange={(event) => setPeopleQuery(event.target.value)}
                      placeholder={t("topic.new.addParticipant")}
                      aria-label={t("topic.new.addParticipants")}
                      className="min-w-0 flex-1 border-0 bg-transparent text-[16px] text-ink outline-none placeholder:text-ink-4 focus-visible:shadow-none desk:text-mini"
                    />
                  </div>
                  <div className="flex max-h-[260px] flex-col gap-0.5 overflow-auto">
                    {filteredGroups.length > 0 ? (
                      <>
                        <div className="px-2 pb-1 pt-1 text-micro font-medium text-ink-4">{t("detail.group")}</div>
                        {filteredGroups.map((item) => {
                          const active = item.id === groupId;
                          return (
                            <button
                              key={item.id}
                              type="button"
                              aria-pressed={active}
                              onClick={() => selectGroup(item.id)}
                              className={cn(
                                "flex items-center gap-2 rounded-lg px-2 py-1.5 text-left text-body transition-colors duration-150",
                                active ? "bg-surface-3 text-ink" : "text-ink-2 hover:bg-surface-3/70 hover:text-ink",
                              )}
                            >
                              <span className="grid size-[22px] flex-none place-items-center rounded-md bg-sage-100 text-brand-600">
                                <Users className="size-3.5" aria-hidden="true" />
                              </span>
                              <span className="min-w-0 flex-1 truncate">{item.name}</span>
                              <span className="font-mono text-micro text-ink-4">{item.members.length}</span>
                              {active ? <Check className="size-3.5 flex-none text-brand-500" aria-hidden="true" /> : null}
                            </button>
                          );
                        })}
                        {filteredPeople.length > 0 ? <div className="my-1 h-px bg-line-soft" /> : null}
                      </>
                    ) : null}

                    {filteredPeople.length === 0 && filteredGroups.length === 0 ? (
                      <EmptyHint className="px-2 py-4" title={t("common.notAvailable")} />
                    ) : null}
                    {filteredPeople.map((person) => {
                      const key = personKey(person);
                      const active = !group && selectedKeys.includes(key);
                      return (
                        <button
                          key={key}
                          type="button"
                          aria-pressed={active}
                          onClick={() => togglePerson(person)}
                          className={cn(
                            "flex items-center gap-2 rounded-lg px-2 py-1.5 text-left text-body transition-colors duration-150",
                            active ? "bg-surface-3 text-ink" : "text-ink-2 hover:bg-surface-3/70 hover:text-ink",
                          )}
                        >
                          {person.kind === "agent" ? (
                            <AgentAvatar who={agentWho(person.id)} avatar={person.avatar} size={22} name={person.name} />
                          ) : (
                            <UserAvatar name={person.name} avatar={person.avatar} size={22} />
                          )}
                          <span className="min-w-0 flex-1 truncate">{person.name}</span>
                          {person.isBot ? (
                            <span className="inline-flex flex-none items-center gap-0.5 rounded-pill bg-sage-100 px-1.5 py-0.5 text-[10px] font-medium leading-none text-brand-500">
                              <Bot className="h-2.5 w-2.5" aria-hidden="true" />
                              {t("bot.badge")}
                            </span>
                          ) : null}
                          {active ? <Check className="size-3.5 flex-none text-brand-500" aria-hidden="true" /> : null}
                        </button>
                      );
                    })}
                  </div>
                </PopoverContent>
              </Popover>

              <DirectModelToolbarControl
                config={directModels}
                loading={directModelsLoading}
                machines={machines}
                modelService={modelService}
                currentUserId={currentUserId}
                value={directModel}
                onChange={handleDirectModelChange}
              />

              <button
                type="button"
                disabled={localDirectModel}
                aria-label={`${t("topic.new.field.visibility")} ${t(`topic.visibility.${visibility}`)}`}
                title={localDirectModel ? t("topic.directModel.localPrivate") : t(`topic.visibility.${visibility}`)}
                onClick={() => setVisibility((current) => (current === "public" ? "private" : "public"))}
                className={cn(
                  "inline-flex h-8 flex-none items-center gap-1.5 rounded-full px-2.5 text-mini font-medium transition-colors duration-150",
                  visibility === "private"
                    ? "bg-surface-3 text-ink"
                    : "text-ink-3 hover:bg-surface-3 hover:text-ink",
                  localDirectModel && "cursor-not-allowed opacity-70",
                )}
              >
                {visibility === "public" ? (
                  <Globe className="size-3.5" aria-hidden="true" />
                ) : (
                  <Lock className="size-3.5" aria-hidden="true" />
                )}
                <span>{t(`topic.visibility.${visibility}`)}</span>
              </button>

              {projects.length > 0 ? (
                <Popover open={projectOpen} onOpenChange={setProjectOpen}>
                  <PopoverTrigger asChild>
                    <button
                      type="button"
                      aria-label={`${t("topic.new.field.project")} ${project?.name ?? ""}`.trim()}
                      title={project ? `${t("topic.new.field.project")}: ${project.name}` : t("topic.new.field.project")}
                      className={cn(
                        "inline-flex h-8 flex-none items-center justify-center gap-1.5 rounded-full text-mini font-medium transition-colors duration-150",
                        project ? "max-w-[160px] bg-surface-3 px-2.5 text-ink" : "size-8 text-ink-3 hover:bg-surface-3 hover:text-ink",
                        projectOpen && "bg-surface-3 text-ink",
                      )}
                    >
                      <Folder className="size-3.5 flex-none" aria-hidden="true" />
                      {project ? <span className="truncate">{project.name}</span> : null}
                    </button>
                  </PopoverTrigger>
                  <PopoverContent align="start" sideOffset={8} className="w-[220px] p-1">
                    <div className="px-2.5 py-1 text-micro font-medium text-ink-4">{t("topic.new.field.project")}</div>
                    <div className="flex max-h-[240px] flex-col gap-0.5 overflow-auto">
                      <button
                        type="button"
                        onClick={() => {
                          setProjectId("");
                          setProjectOpen(false);
                        }}
                        className={cn(
                          "flex items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-body transition-colors",
                          !projectId ? "bg-surface-3 text-ink" : "text-ink-2 hover:bg-surface-3/70 hover:text-ink",
                        )}
                      >
                        <span className="min-w-0 flex-1 truncate">{t("detail.projectNone")}</span>
                        {!projectId ? <Check className="size-3.5 flex-none text-brand-500" aria-hidden="true" /> : null}
                      </button>
                      {projects.map((item) => {
                        const active = item.id === projectId;
                        return (
                          <button
                            key={item.id}
                            type="button"
                            onClick={() => {
                              setProjectId(item.id);
                              setProjectOpen(false);
                            }}
                            className={cn(
                              "flex items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-body transition-colors",
                              active ? "bg-surface-3 text-ink" : "text-ink-2 hover:bg-surface-3/70 hover:text-ink",
                            )}
                          >
                            <span className="min-w-0 flex-1 truncate">{item.name}</span>
                            {active ? <Check className="size-3.5 flex-none text-brand-500" aria-hidden="true" /> : null}
                          </button>
                        );
                      })}
                    </div>
                  </PopoverContent>
                </Popover>
              ) : null}

              {selectedPeople.length > 0 && !group ? (
                <Popover open={ownerOpen} onOpenChange={setOwnerOpen}>
                  <PopoverTrigger asChild>
                    <button
                      type="button"
                      aria-label={`${t("topic.new.field.owner")} ${ownerName}`}
                      title={`${t("topic.new.field.owner")}: ${ownerName}`}
                      className={cn(
                        "inline-flex h-8 flex-none items-center justify-center gap-1.5 rounded-full text-mini font-medium transition-colors duration-150",
                        owner !== "self"
                          ? "max-w-[140px] bg-surface-3 px-2.5 text-ink"
                          : "size-8 text-ink-3 hover:bg-surface-3 hover:text-ink",
                        ownerOpen && "bg-surface-3 text-ink",
                      )}
                    >
                      <UserCheck className="size-3.5 flex-none" aria-hidden="true" />
                      {owner !== "self" ? <span className="truncate">{ownerName}</span> : null}
                    </button>
                  </PopoverTrigger>
                  <PopoverContent align="start" sideOffset={8} className="w-[220px] p-1">
                    <div className="px-2.5 py-1 text-micro font-medium text-ink-4">{t("topic.new.field.owner")}</div>
                    <div className="flex max-h-[220px] flex-col gap-0.5 overflow-auto">
                      <button
                        type="button"
                        onClick={() => {
                          setOwner("self");
                          setOwnerOpen(false);
                        }}
                        className={cn(
                          "flex items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-body transition-colors",
                          owner === "self" ? "bg-surface-3 text-ink" : "text-ink-2 hover:bg-surface-3/70 hover:text-ink",
                        )}
                      >
                        <span className="min-w-0 flex-1 truncate">{t("common.you")}</span>
                        {owner === "self" ? <Check className="size-3.5 flex-none text-brand-500" aria-hidden="true" /> : null}
                      </button>
                      {selectedPeople.map((person) => {
                        const key = personKey(person);
                        const active = owner === key;
                        return (
                          <button
                            key={key}
                            type="button"
                            onClick={() => {
                              setOwner(key);
                              setOwnerOpen(false);
                            }}
                            className={cn(
                              "flex items-center gap-2 rounded-lg px-2.5 py-1.5 text-left text-body transition-colors",
                              active ? "bg-surface-3 text-ink" : "text-ink-2 hover:bg-surface-3/70 hover:text-ink",
                            )}
                          >
                            <span className="min-w-0 flex-1 truncate">{person.name}</span>
                            {active ? <Check className="size-3.5 flex-none text-brand-500" aria-hidden="true" /> : null}
                          </button>
                        );
                      })}
                    </div>
                  </PopoverContent>
                </Popover>
              ) : null}
              </div>

              <div className="flex flex-none items-center gap-1.5">
                <button
                  type="button"
                  disabled={!canSubmit}
                  aria-label={t("topic.new.create")}
                  title={t("topic.new.create")}
                  onClick={() => void submit()}
                  className={cn(
                    "grid size-8 place-items-center rounded-full border-0 transition-all duration-150 ease-ease",
                    canSubmit
                      ? "bg-brand-solid text-on-brand hover:bg-brand-solid-hover active:scale-95"
                      : "cursor-default bg-surface-3 text-ink-4",
                  )}
                >
                  {submitting ? (
                    <MosaicSpinner size={13} />
                  ) : (
                    <ArrowUp className="size-4 stroke-[2.2]" aria-hidden="true" />
                  )}
                </button>
              </div>
            </div>
              </div>
            </PopoverAnchor>
            {slashOpen ? (
              <SlashMenuContent
                side="bottom"
                layout={slashLayout}
                tab={slashTab}
                onTabChange={setSlashTab}
                activeIndex={slashActiveIndex}
                onActiveIndexChange={setSlashActiveIndex}
                onSelect={selectSlashItem}
                loading={slashData.loading}
                onInteractStart={beginPopoverInteraction}
                onInteractEnd={endPopoverInteraction}
                onKeepOpen={clearBlurTimer}
              />
            ) : null}
          </Popover>

          {failure ? (
            <p role="alert" className="mt-2.5 text-center text-tiny text-err animate-rise">
              {t(failure.messageKey)}
            </p>
          ) : null}
        </div>

        <div
          role="radiogroup"
          aria-label={t("topic.new.field.mode")}
          className="mode-switch relative inline-grid grid-cols-2 rounded-full p-1"
        >
          <span
            aria-hidden="true"
            className={cn(
              "mode-switch-thumb pointer-events-none absolute bottom-1 left-1 top-1 w-[calc(50%-4px)] rounded-full",
              "transition-transform duration-200 ease-ease",
              mode === "directed" && "translate-x-full",
            )}
          />
          {(["free", "directed"] as const).map((item) => {
            const active = mode === item;
            return (
              <button
                key={item}
                type="button"
                role="radio"
                aria-checked={active}
                onClick={() => setMode(item)}
                className={cn(
                  "relative z-[1] rounded-full px-4 py-1.5 text-mini font-medium transition-colors duration-200 ease-ease",
                  active ? "text-ink" : "text-ink-3 hover:text-ink-2",
                )}
              >
                {t(`topic.mode.${item}`)}
              </button>
            );
          })}
        </div>
      </div>
    </div>
  );
}
