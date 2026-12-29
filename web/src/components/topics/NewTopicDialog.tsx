import { useEffect, useId, useMemo, useRef, useState } from "react";
import { ArrowUp, Check, ChevronDown, Folder, Globe, Lock, Paperclip, Search, SquareSlash, Users, X } from "lucide-react";

import { UserAvatar } from "@/components/avatars/UserAvatar";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { EmptyHint } from "@/components/ui/empty";
import { FormField } from "@/components/ui/form-field";
import { Modal } from "@/components/ui/modal";
import { Popover, PopoverAnchor, PopoverContent, PopoverTrigger } from "@/components/ui/popover";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Segmented } from "@/components/ui/segmented";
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

export interface NewTopicDialogProps {
  open: boolean;
  config: ClientConfig;
  currentUserId: string | null;
  agents: Agent[];
  members: Member[];
  machines?: Machine[];
  directModels?: DirectModelConfig | null;
  directModelsLoading?: boolean;
  modelService?: ModelService | null;
  groups: WorkGroup[];
  projects: Project[];
  /** Project to preselect when the dialog is opened from that project's page. */
  initialProjectId?: string;
  /** Agent to preselect when opened from an agent widget or card. */
  initialAgentId?: string;
  /** Work group to preselect when opened from a work group widget or card. */
  initialGroupId?: string;
  onClose: () => void;
  onCreated: (topic: Topic) => void;
}

type Participant = { kind: "user" | "agent"; id: string; name: string; avatar?: string };

/** Stable participant identifier: local storage keeps only this; names resolve against the current roster at render time. */
const personKey = (person: { kind: "user" | "agent"; id: string }) => `${person.kind}:${person.id}`;

/**
 * Quick-compose modal for creating a topic from non-topic pages.
 *
 * Mirrors the flat, single-surface composer language of `NewTopicStage`: opening message
 * first, participants and quick controls inline in a single action bar, and secondary fields
 * (work group, project, owner, visibility, mode) tucked behind a quiet bottom tray.
 */
export function NewTopicDialog({
  open,
  config,
  currentUserId,
  agents,
  members,
  machines = [],
  directModels = null,
  directModelsLoading = false,
  modelService = null,
  groups,
  projects,
  initialProjectId,
  initialAgentId,
  initialGroupId,
  onClose,
  onCreated,
}: NewTopicDialogProps) {
  const { t } = useI18n();
  const settingsRegionId = useId();
  const [visibility, setVisibility] = useState<NewTopicDefaults["visibility"]>("public");
  const [mode, setMode] = useState<NewTopicDefaults["mode"]>("free");
  const [groupId, setGroupId] = useState(initialGroupId ?? "");
  const [projectId, setProjectId] = useState(initialProjectId ?? "");
  const [selectedKeys, setSelectedKeys] = useState<string[]>([]);
  const [directModel, setDirectModel] = useState<DirectModelDraft | null>(null);
  const [directModelTouched, setDirectModelTouched] = useState(false);
  const [owner, setOwner] = useState("self");
  const [picking, setPicking] = useState(false);
  const [peopleQuery, setPeopleQuery] = useState("");
  const [moreOpen, setMoreOpen] = useState(false);
  const [slashOpen, setSlashOpen] = useState(false);
  const [slashQuery, setSlashQuery] = useState("");
  const [slashTab, setSlashTab] = useState<SlashTab>("all");
  const [slashActiveIndex, setSlashActiveIndex] = useState(0);
  const [submitting, setSubmitting] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const draftScope = useMemo(() => ({ userId: currentUserId, workspaceId: config.workspaceId }), [currentUserId, config.workspaceId]);
  const draftKey = scopedDraftKey(NEW_TOPIC_DRAFT, draftScope);
  const activeScopeRef = useRef({ open, key: draftKey });
  activeScopeRef.current = { open, key: draftKey };
  const mountedRef = useRef(true);
  const submitGenRef = useRef(0);
  const attachmentDraft = useAttachmentDraft(config, open ? draftKey : "__closed__");
  const [syncedDraft, setSyncedDraft] = useState({ open, key: draftKey });
  const [first, setFirst] = useState(() => (open ? readDraft(NEW_TOPIC_DRAFT, draftScope) : ""));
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

  // Persist the first message as it is typed so closing the dialog or reloading resumes it.
  const change = (next: string) => {
    setFirst(next);
    writeDraft(NEW_TOPIC_DRAFT, next, draftScope);
  };

  // Restore the scoped local draft whenever the dialog opens or the active user/workspace changes.
  useEffect(() => {
    submitGenRef.current += 1;
    setSubmitting(false);
    setFailure(null);
    if (!open) {
      setSyncedDraft((cur) => (cur.open ? { open: false, key: draftKey } : cur));
      return;
    }
    const savedBody = readDraft(NEW_TOPIC_DRAFT, draftScope);
    setFirst(savedBody);
    setSyncedDraft({ open: true, key: draftKey });
    attachmentDraft.restore(draftAttachmentsOf(savedBody));
  }, [open, draftKey]);

  const switchingDraft = open && (!syncedDraft.open || syncedDraft.key !== draftKey);
  const activeFirst = switchingDraft ? readDraft(NEW_TOPIC_DRAFT, draftScope) : first;
  const effectiveAttachments = useMemo(
    () => reconcileComposerAttachments(activeFirst, switchingDraft ? draftAttachmentsOf(activeFirst) : attachmentDraft.items),
    [activeFirst, switchingDraft, attachmentDraft.items],
  );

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
      .map((agent) => ({ kind: "agent", id: agent.id, name: agent.name, avatar: agent.avatar }));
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

  const filteredPeople = useMemo(() => {
    const term = peopleQuery.trim().toLowerCase();
    if (!term) return people;
    return people.filter((person) => person.name.toLowerCase().includes(term));
  }, [people, peopleQuery]);

  // Participants, mode and visibility from the last create: restored on open, updated after a successful create.
  useEffect(() => {
    if (!open) return;
    const draft = readNewTopicDefaults(config.workspaceId);
    setVisibility(draft?.visibility ?? "public");
    setMode(draft?.mode ?? "free");
    setProjectId(initialProjectId ?? "");
    setGroupId(initialGroupId ?? "");
    setMoreOpen(false);
    setPeopleQuery("");
    setDirectModelTouched(false);
    if (initialAgentId) {
      setSelectedKeys([`agent:${initialAgentId}`]);
      setDirectModel(null);
    } else if (initialGroupId) {
      setSelectedKeys([]);
      setDirectModel(null);
    } else {
      setSelectedKeys((draft?.participants ?? []).map(personKey));
      setDirectModel(draft?.direct_model_preset_id ? { preset_id: draft.direct_model_preset_id } : null);
    }
  }, [open, config.workspaceId, initialProjectId, initialAgentId, initialGroupId]);

  useEffect(() => {
    if (!open || !directModels) return;
    if (directModel?.preset_id && !directModels.models.some((item) => item.id === directModel.preset_id)) {
      setDirectModel(null);
      return;
    }
    if (directModelTouched || groupId || initialAgentId || initialGroupId || directModel || directModels.models.length === 0) {
      return;
    }
    const saved = readNewTopicDefaults(config.workspaceId);
    if (!saved && directModels.default_model_id && selectedKeys.length === 0) {
      if (directModels.models.some((item) => item.id === directModels.default_model_id)) {
        setDirectModel({ preset_id: directModels.default_model_id });
      }
    }
  }, [open, config.workspaceId, directModels, directModel, directModelTouched, groupId, initialAgentId, initialGroupId, selectedKeys.length]);

  const resolvedDirectModel = useMemo(
    () => resolveDirectModelDraft(directModels, directModel, machines, modelService),
    [directModels, directModel, machines, modelService],
  );
  const unresolvedDirectModel = Boolean(
    !groupId && directModel && (!resolvedDirectModel || !resolvedDirectModel.model),
  );
  const localDirectModel = resolvedDirectModel?.runtime_kind === "local";

  useEffect(() => {
    if (localDirectModel && visibility !== "private") setVisibility("private");
  }, [localDirectModel, visibility]);

  const handleDirectModelChange = (next: DirectModelDraft | null) => {
    setDirectModelTouched(true);
    setDirectModel(next);
    if (next && groupId) setGroupId("");
  };

  // A roster with an unusable member cannot start a topic, so it is not offered as a group.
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
    enabled: open && slashOpen,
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
  const ownerCandidates: Participant[] = [
    ...(currentUserId
      ? [
          {
            kind: "user" as const,
            id: currentUserId,
            name: members.find((item) => item.user_id === currentUserId)?.display_name ?? t("common.you"),
            avatar: members.find((item) => item.user_id === currentUserId)?.avatar,
          },
        ]
      : []),
    ...selectedPeople,
  ];

  useEffect(() => {
    if (owner === "self") return;
    if (!selectedPeople.some((person) => personKey(person) === owner)) {
      setOwner("self");
    }
  }, [owner, selectedPeople]);

  const ownerName =
    owner === "self"
      ? t("common.you")
      : (selectedPeople.find((item) => `${item.kind}:${item.id}` === owner)?.name ?? t("common.you"));

  const reset = () => {
    setFirst("");
    editorRef.current?.clear();
    setGroupId("");
    setProjectId(initialProjectId ?? "");
    setOwner("self");
    setPicking(false);
    setPeopleQuery("");
    setMoreOpen(false);
    setSlashOpen(false);
    setSlashQuery("");
    setSlashTab("all");
    setFailure(null);
    setSubmitting(false);
  };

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
        owner === "self"
          ? ownerCandidates[0]
          : ownerCandidates.find((item) => personKey(item) === owner);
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
      if (
        !mountedRef.current ||
        !activeScopeRef.current.open ||
        activeScopeRef.current.key !== targetKey ||
        submitGenRef.current !== gen
      ) {
        return;
      }
      const currentBody = editorRef.current?.getMarkdown() ?? "";
      if (currentBody === rawBody || currentBody === body) {
        attachmentDraft.reset();
        reset();
        editorRef.current?.clear();
        setFirst("");
      }
      onCreated(topic);
    } catch (error) {
      if (
        mountedRef.current &&
        activeScopeRef.current.open &&
        activeScopeRef.current.key === targetKey &&
        submitGenRef.current === gen
      ) {
        setFailure(error instanceof ApiFailure ? error : null);
      }
    } finally {
      if (
        mountedRef.current &&
        activeScopeRef.current.open &&
        activeScopeRef.current.key === targetKey &&
        submitGenRef.current === gen
      ) {
        setSubmitting(false);
      }
    }
  };

  const handleClose = () => {
    reset();
    onClose();
  };

  const summary = [
    t(`topic.visibility.${visibility}`),
    t(`topic.mode.${mode}`),
    ownerName,
    project?.name,
    group?.name,
  ]
    .filter(Boolean)
    .join(" · ");

  const hasChips = Boolean(group) || selectedPeople.length > 0;

  return (
    <Modal
      open={open}
      onClose={handleClose}
      hideHeader
      title={t("topic.new.title")}
      className="w-[min(640px,calc(100vw-24px))] rounded-[22px] border-line-2 bg-surface shadow-none"
    >
      <div className="flex flex-col">
        <div className="flex items-center justify-between gap-2 px-5 pb-1 pt-4">
          <div className="flex min-w-0 items-center gap-2">
            <span className="truncate text-body font-medium text-ink-3">{t("topic.new.title")}</span>
            {project ? (
              <span className="inline-flex h-6 max-w-[180px] items-center gap-1 rounded-full bg-surface-3 px-2 text-micro font-medium text-ink-2">
                <Folder className="size-3 flex-none text-ink-4" aria-hidden="true" />
                <span className="truncate">{project.name}</span>
              </span>
            ) : null}
          </div>
          <button
            type="button"
            onClick={handleClose}
            aria-label={t("common.close")}
            className="grid size-7 flex-none place-items-center rounded-full text-ink-4 transition-colors duration-150 hover:bg-surface-3 hover:text-ink"
          >
            <X className="size-4" aria-hidden="true" />
          </button>
        </div>

        <div className="flex flex-col px-5 pb-3.5 pt-1.5">
          {hasChips ? (
            <div className="mb-2 flex flex-wrap items-center gap-1.5">
              {group ? (
                <span className="inline-flex h-7 animate-pop items-center gap-1.5 rounded-full border border-line bg-surface-2 pl-2.5 pr-1 text-mini text-ink">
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
                    className="inline-flex h-7 animate-pop items-center gap-1.5 rounded-full border border-line bg-surface-2 pl-1 pr-1 text-mini text-ink-2"
                  >
                    {person.kind === "agent" ? (
                      <AgentAvatar who={agentWho(person.id)} avatar={person.avatar} size={20} name={person.name} />
                    ) : (
                      <UserAvatar name={person.name} avatar={person.avatar} size={20} />
                    )}
                    <span className="max-w-[150px] truncate">{person.name}</span>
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

          <Popover
            open={slashOpen}
            onOpenChange={(next) => {
              if (!next) setSlashOpen(false);
            }}
          >
            <PopoverAnchor asChild>
              <div>
                <FormField
                  label={t("topic.new.field.first")}
                  labelHidden
                  required
                  error={failure ? t(failure.messageKey) : undefined}
                >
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
                    maxHeight="40dvh"
                    className="min-h-[126px] px-0.5 pt-1 text-[16px] leading-relaxed desk:text-[15px]"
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
                </FormField>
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

          <FailedAttachmentStrip
            attachments={effectiveAttachments}
            onRetry={attachmentDraft.retry}
            onReselect={(id) => {
              handleRemoveAttachment(id);
              fileRef.current?.click();
            }}
            onRemove={handleRemoveAttachment}
            className="px-0 pt-2"
          />

          <div className="mt-2 flex items-center gap-1 pt-1">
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
                className="size-8 flex-none rounded-full text-ink-3 hover:bg-surface-3 hover:text-ink"
                title={t("chat.attach")}
                aria-label={t("chat.attach")}
                onClick={() => fileRef.current?.click()}
              >
                <Paperclip className="ic" aria-hidden="true" />
              </Button>
              <Button
                type="button"
                size="icon-sm"
                variant="ghost"
                className="size-8 flex-none rounded-full text-ink-3 hover:bg-surface-3 hover:text-ink"
                title={t("chat.slash")}
                aria-label={t("chat.slash")}
                onClick={openSlashFromToolbar}
              >
                <SquareSlash className="ic" aria-hidden="true" />
              </Button>

              {group ? null : (
                <Popover
                  open={picking}
                  onOpenChange={(next) => {
                    setPicking(next);
                    if (!next) setPeopleQuery("");
                  }}
                >
                  <PopoverTrigger asChild>
                    <button
                      type="button"
                      aria-label={t("topic.new.addParticipants")}
                      className={cn(
                        "inline-flex h-8 flex-none items-center gap-1.5 rounded-full px-2.5 text-mini font-medium transition-colors duration-150",
                        picking || selectedPeople.length > 0
                          ? "bg-surface-3 text-ink"
                          : "text-ink-3 hover:bg-surface-3 hover:text-ink",
                      )}
                    >
                      <Users className="size-3.5" aria-hidden="true" />
                      <span>{t("topic.new.field.participants")}</span>
                      {selectedPeople.length > 0 ? (
                        <span className="font-mono text-micro text-ink-3">{selectedPeople.length}</span>
                      ) : null}
                    </button>
                  </PopoverTrigger>
                  <PopoverContent align="start" sideOffset={8} className="w-[min(272px,calc(100vw-24px))] p-1.5">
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
                    <div className="flex max-h-[248px] flex-col gap-0.5 overflow-auto">
                      {filteredPeople.length === 0 ? (
                        <EmptyHint className="px-2 py-4" title={t("common.notAvailable")} />
                      ) : null}
                      {filteredPeople.map((person) => {
                        const key = personKey(person);
                        const active = selectedKeys.includes(key);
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
                            {active ? <Check className="size-3.5 flex-none text-brand-500" aria-hidden="true" /> : null}
                          </button>
                        );
                      })}
                    </div>
                  </PopoverContent>
                </Popover>
              )}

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

              <button
                type="button"
                aria-label={`${t("topic.new.field.mode")} ${t(`topic.mode.${mode}`)}`}
                title={t("topic.new.field.mode")}
                onClick={() => setMode((current) => (current === "free" ? "directed" : "free"))}
                className="inline-flex h-8 flex-none items-center rounded-full px-2.5 text-mini font-medium text-ink-3 transition-colors duration-150 hover:bg-surface-3 hover:text-ink"
              >
                <span>{t(`topic.mode.${mode}`)}</span>
              </button>
            </div>

            <button
              type="button"
              disabled={!canSubmit}
              aria-label={t("topic.new.create")}
              title={t("topic.new.create")}
              onClick={() => void submit()}
              className={cn(
                "grid size-8 flex-none place-items-center rounded-full border-0 transition-all duration-150 ease-ease",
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

        <div className="border-t border-line-soft bg-surface-2/65">
          <button
            type="button"
            aria-expanded={moreOpen}
            aria-controls={settingsRegionId}
            onClick={() => setMoreOpen((current) => !current)}
            className="flex w-full items-center gap-2 px-5 py-2.5 text-left text-mini text-ink-3 transition-colors duration-150 hover:text-ink"
          >
            <span className="font-medium text-ink-2">{t("form.moreSettings")}</span>
            <span className="min-w-0 flex-1 truncate text-tiny text-ink-4">{summary}</span>
            <ChevronDown
              className={cn("size-3.5 flex-none text-ink-4 transition-transform duration-200 ease-ease", moreOpen && "rotate-180")}
              aria-hidden="true"
            />
          </button>

          <div
            id={settingsRegionId}
            inert={!moreOpen ? true : undefined}
            className={cn(
              "grid transition-[grid-template-rows,opacity] duration-200 ease-ease",
              moreOpen ? "grid-rows-[1fr] opacity-100" : "grid-rows-[0fr] opacity-0",
            )}
          >
            <div className="overflow-hidden">
              <div className="grid gap-3.5 border-t border-line-soft px-5 pb-4 pt-3.5 desk:grid-cols-2">
                <FormField label={t("topic.new.field.visibility")}>
                  <Segmented
                    disabled={localDirectModel}
                    value={visibility}
                    onValueChange={setVisibility}
                    options={[
                      { value: "public", label: (<><Globe className="ic" aria-hidden="true" />{t("topic.visibility.public")}</>) },
                      { value: "private", label: (<><Lock className="ic" aria-hidden="true" />{t("topic.visibility.private")}</>) },
                    ]}
                  />
                </FormField>
                <FormField label={t("topic.new.field.mode")}>
                  <Segmented
                    value={mode}
                    onValueChange={setMode}
                    options={[
                      { value: "directed", label: t("topic.mode.directed") },
                      { value: "free", label: t("topic.mode.free") },
                    ]}
                  />
                </FormField>
                <FormField label={t("topic.new.field.owner")}>
                  <Select value={owner} onValueChange={setOwner}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="self">{t("common.you")}</SelectItem>
                        {selectedPeople.map((person) => (
                          <SelectItem key={personKey(person)} value={personKey(person)}>
                            {person.name}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </FormField>
                <FormField label={t("topic.new.field.project")}>
                  <Select value={projectId || "none"} onValueChange={(next) => setProjectId(next === "none" ? "" : next)}>
                    <SelectTrigger>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="none">—</SelectItem>
                        {projects.map((item) => (
                          <SelectItem key={item.id} value={item.id}>
                            {item.name}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </FormField>
                <div className="desk:col-span-2">
                  <FormField label={t("detail.group")}>
                    <Select
                      value={group?.id || "none"}
                      onValueChange={(next) => {
                        const nextId = next === "none" ? "" : next;
                        setGroupId(nextId);
                        if (nextId) {
                          setDirectModel(null);
                          setDirectModelTouched(true);
                        }
                      }}
                    >
                      <SelectTrigger aria-label={t("detail.group")}>
                        <SelectValue placeholder={t("topic.new.noGroup")} />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          <SelectItem value="none">{t("topic.new.noGroup")}</SelectItem>
                          {usableGroups.map((item) => (
                            <SelectItem key={item.id} value={item.id}>
                              {t("topic.new.group", { name: item.name })}
                            </SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </FormField>
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
    </Modal>
  );
}
