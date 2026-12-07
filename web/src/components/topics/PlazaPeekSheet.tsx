import { useEffect, useMemo, useState } from "react";
import { ArrowUpRight, ChevronDown, Lock, Send } from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { Markdown } from "@/components/topics/Markdown";
import { TopicStatusMenu } from "@/components/topics/TopicStatusMenu";
import { badgeVariants } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import { cn } from "@/lib/cn";
import {
  getTopic,
  listMessages,
  postMessage,
  type Message,
  type Topic,
  type TopicStatus,
} from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { projectColor } from "@/lib/projectColor";
import { isUserParticipant } from "@/lib/topicPlaza";
import { useFormat } from "@/lib/useFormat";
import type { PlazaMemberMeta } from "./PlazaCard";

export interface PlazaPeekSheetProps {
  topic: Topic | null;
  config: ClientConfig;
  currentUserId: string | null;
  canManage: boolean;
  canReply: boolean;
  projectLabel?: string;
  memberLookup: (userId: string) => PlazaMemberMeta | undefined;
  agentLookup: (agentId: string) => string | undefined;
  agentAvatarLookup?: (agentId: string) => string | undefined;
  onClose: () => void;
  onOpenFull: (topicId: string) => void;
  onStatusChange: (topic: Topic, next: TopicStatus) => void;
  onReplied: () => void;
}

const PEEK_MESSAGE_LIMIT = 15;

/**
 * Right-side quick-peek drawer for inspecting a topic directly from the Topic Plaza board.
 * Loads full topic details and recent messages on demand and allows quick replies to join public discussions.
 */
export function PlazaPeekSheet({
  topic,
  config,
  currentUserId,
  canManage,
  canReply,
  projectLabel,
  memberLookup,
  agentLookup,
  agentAvatarLookup,
  onClose,
  onOpenFull,
  onStatusChange,
  onReplied,
}: PlazaPeekSheetProps) {
  const { t } = useI18n();
  const format = useFormat();
  const { toast } = useToast();
  const [detail, setDetail] = useState<Topic | null>(null);
  const [messages, setMessages] = useState<Message[]>([]);
  const [loading, setLoading] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [draft, setDraft] = useState("");
  const [sending, setSending] = useState(false);

  const topicId = topic?.id ?? null;

  useEffect(() => {
    if (!topicId || !config.workspaceId || !config.token) {
      setDetail(null);
      setMessages([]);
      setFailure(null);
      setDraft("");
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setFailure(null);
    setDetail(null);
    setMessages([]);
    setDraft("");

    void (async () => {
      try {
        const fetched = await getTopic(config, topicId, controller.signal);
        const after = Math.max(0, fetched.watermark - PEEK_MESSAGE_LIMIT);
        const page = await listMessages(
          config,
          topicId,
          { afterSequence: after, limit: PEEK_MESSAGE_LIMIT },
          controller.signal,
        );
        if (controller.signal.aborted) return;
        setDetail(fetched);
        setMessages(page.items);
      } catch (error) {
        if (controller.signal.aborted) return;
        setFailure(error instanceof ApiFailure ? error : null);
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    })();

    return () => controller.abort();
  }, [topicId, config.baseUrl, config.workspaceId, config.token]);

  // Live board fields (status, version, participants, running agents) win over the cached detail snapshot.
  const activeTopic =
    detail && topic && detail.id === topic.id
      ? { ...detail, ...topic, subtopics: detail.subtopics }
      : topic;
  const joined = activeTopic ? isUserParticipant(activeTopic, currentUserId) : false;
  const runningSet = new Set(topic?.running_agents ?? []);
  const mentionNames = useMemo(
    () =>
      (activeTopic?.participants ?? [])
        .map((item) => item.name)
        .filter((name): name is string => Boolean(name)),
    [activeTopic?.participants],
  );

  const submitQuickReply = async () => {
    const body = draft.trim();
    if (!body || !activeTopic || sending) return;
    setSending(true);
    try {
      const created = await postMessage(config, activeTopic.id, {
        body_format: "markdown",
        body,
        client_message_id: `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`,
      });
      setMessages((current) => [...current, created]);
      setDraft("");
      toast({ message: t("topics.plaza.quickReplySent") });
      onReplied();
    } catch (error) {
      const apiFailure = error instanceof ApiFailure ? error : null;
      const reason = apiFailure ? errorReasonKey(apiFailure.code, apiFailure.details?.reason) : null;
      toast({ message: t(reason ?? apiFailure?.messageKey ?? "chat.sendFailed"), tone: "error" });
    } finally {
      setSending(false);
    }
  };

  return (
    <Sheet open={Boolean(topic)} onOpenChange={(open) => { if (!open) onClose(); }}>
      <SheetContent
        side="right"
        className="flex w-full flex-col gap-0 border-l border-line bg-surface p-0 desk:w-[min(94vw,480px)]"
      >
        <SheetHeader className="sr-only">
          <SheetTitle>{activeTopic?.title ?? t("topics.plaza.title")}</SheetTitle>
          <SheetDescription>{t("topics.plaza.peek")}</SheetDescription>
        </SheetHeader>

        {activeTopic ? (
          <>
            <div className="flex flex-none flex-col gap-3 border-b border-line-soft px-4 pb-4 pt-[calc(1rem+var(--safe-top))] pr-12 desk:px-5 desk:pt-5">
              <div className="flex flex-wrap items-center gap-2">
                {canManage ? (
                  <TopicStatusMenu
                    status={activeTopic.status}
                    onSelect={(next) => onStatusChange(activeTopic, next)}
                    trigger={({ open }) => (
                      <button
                        type="button"
                        className={cn(
                          badgeVariants({ variant: "outline" }),
                          "group/status h-7 cursor-pointer gap-1.5 rounded-full border-line bg-surface-2 px-2.5 text-mini font-medium text-ink-2 transition-colors hover:border-line-2 hover:text-ink",
                          open && "border-line-2 bg-surface-3 text-ink",
                        )}
                      >
                        <TopicStatusIcon status={activeTopic.status} />
                        {t(`topic.status.${activeTopic.status}`)}
                        <ChevronDown className="h-3 w-3 text-ink-4 transition-transform group-data-[state=open]/status:rotate-180" />
                      </button>
                    )}
                  />
                ) : (
                  <span
                    className={cn(
                      badgeVariants({ variant: "outline" }),
                      "h-7 gap-1.5 rounded-full border-line bg-surface-2 px-2.5 text-mini font-medium text-ink-2",
                    )}
                  >
                    <TopicStatusIcon status={activeTopic.status} />
                    {t(`topic.status.${activeTopic.status}`)}
                  </span>
                )}

                {projectLabel && activeTopic.project_id ? (
                  <EntityLink
                    kind="project"
                    id={activeTopic.project_id}
                    name={projectLabel}
                    variant="plain"
                    onClick={onClose}
                    className="plaza-project-tag h-6 hover:border-brand-400/50 hover:text-ink"
                  >
                    <span
                      className="plaza-project-dot"
                      style={{ background: projectColor(activeTopic.project_id) }}
                      aria-hidden="true"
                    />
                    <span className="truncate">{projectLabel}</span>
                  </EntityLink>
                ) : null}

                {activeTopic.visibility === "private" ? (
                  <span className="inline-flex h-6 items-center gap-1 rounded-md bg-surface-3 px-2 text-micro text-ink-3">
                    <Lock className="h-3 w-3" aria-hidden="true" />
                    {t("topic.visibility.private")}
                  </span>
                ) : null}
              </div>

              <h2 className="m-0 text-title font-semibold leading-snug tracking-tight text-ink">
                {activeTopic.title}
              </h2>

              <div className="flex flex-wrap items-center gap-1.5">
                {activeTopic.participants.map((participant) => {
                  if (participant.kind === "agent") {
                    const name = participant.name || agentLookup(participant.id) || participant.id.slice(0, 6);
                    const active = runningSet.has(participant.id);
                    return (
                      <EntityLink
                        key={`agent:${participant.id}`}
                        kind="agent"
                        id={participant.id}
                        name={name}
                        variant="plain"
                        onClick={onClose}
                        className="inline-flex items-center gap-1.5 rounded-full border border-line-soft bg-surface-2 py-0.5 pl-1 pr-2 text-tiny text-ink-2 hover:border-brand-400/50 hover:text-ink"
                      >
                        <AgentMark
                          agentId={participant.id}
                          name={name}
                          avatar={participant.avatar || agentAvatarLookup?.(participant.id)}
                          size={18}
                          expression={active ? "working" : "idle"}
                          className={active ? "is-running" : undefined}
                          showTitle={false}
                        />
                        <span className="max-w-[110px] truncate">{name}</span>
                      </EntityLink>
                    );
                  }
                  const meta = memberLookup(participant.id);
                  const name = meta?.name || participant.name || participant.id.slice(0, 6);
                  return (
                    <span
                      key={`user:${participant.id}`}
                      className="inline-flex items-center gap-1.5 rounded-full border border-line-soft bg-surface-2 py-0.5 pl-1 pr-2 text-tiny text-ink-2"
                    >
                      <UserAvatar name={name} avatar={meta?.avatar} color={meta?.color} size={18} />
                      <span className="max-w-[110px] truncate">{name}</span>
                    </span>
                  );
                })}
              </div>
            </div>

            <div className="flex min-h-0 flex-1 flex-col overflow-y-auto px-5 py-4">
              {detail && detail.subtopics.length > 0 ? (
                <div className="mb-4 flex flex-col gap-1.5">
                  <div className="text-micro font-medium text-ink-4">{t("detail.subtopics")}</div>
                  <div className="flex flex-col gap-1">
                    {detail.subtopics.map((sub) => (
                      <button
                        key={sub.id}
                        type="button"
                        onClick={() => onOpenFull(sub.id)}
                        className="flex items-center gap-2 rounded-lg border border-line-soft bg-surface-2 px-2.5 py-2 text-left text-mini text-ink transition-colors hover:border-line-2 hover:bg-surface-3/60"
                      >
                        <TopicStatusIcon status={sub.status} />
                        <span className="min-w-0 flex-1 truncate font-medium">{sub.title}</span>
                        <ArrowUpRight className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
                      </button>
                    ))}
                  </div>
                </div>
              ) : null}

              <div className="mb-2 text-micro font-medium text-ink-4">{t("topics.plaza.recentMessages")}</div>

              {failure ? (
                <ErrorNotice failure={failure} className="my-2" />
              ) : loading && messages.length === 0 ? (
                <div className="flex items-center justify-center gap-2 py-12 text-mini text-ink-3">
                  <MosaicSpinner size={14} />
                  {t("common.loading")}
                </div>
              ) : messages.length === 0 ? (
                <div className="py-10 text-center text-mini text-ink-4">{t("topics.plaza.noMessages")}</div>
              ) : (
                <div className="flex flex-col gap-3 pb-2">
                  {messages.map((message) => {
                    const isAgent = message.author_kind === "agent";
                    const isSystem = message.author_kind === "system";
                    const member = !isAgent && !isSystem ? memberLookup(message.author_id) : undefined;
                    const participant = activeTopic.participants.find(
                      (item) => item.kind === message.author_kind && item.id === message.author_id,
                    );
                    const authorName = isSystem
                      ? t("app.name")
                      : isAgent
                        ? participant?.name || agentLookup(message.author_id) || message.author_id.slice(0, 6)
                        : message.author_id === currentUserId
                          ? t("common.you")
                          : member?.name || participant?.name || message.author_id.slice(0, 6);

                    return (
                      <div
                        key={message.id}
                        className="rounded-xl border border-line-soft bg-surface-2/80 px-3.5 py-2.5 animate-rise"
                      >
                        <div className="mb-1.5 flex items-center gap-2">
                          {isAgent ? (
                            <EntityLink
                              kind="agent"
                              id={message.author_id}
                              name={authorName}
                              variant="inline"
                              onClick={onClose}
                              className="gap-2 text-mini font-medium text-ink"
                            >
                              <AgentMark
                                agentId={message.author_id}
                                name={authorName}
                                avatar={participant?.avatar || agentAvatarLookup?.(message.author_id)}
                                size={20}
                                showTitle={false}
                              />
                              <span className="truncate">{authorName}</span>
                            </EntityLink>
                          ) : (
                            <>
                              {!isSystem ? (
                                <UserAvatar
                                  name={authorName}
                                  avatar={member?.avatar}
                                  color={member?.color}
                                  size={20}
                                />
                              ) : null}
                              <span className="truncate text-mini font-medium text-ink">{authorName}</span>
                            </>
                          )}
                          <span className="ml-auto font-mono text-micro text-ink-4">
                            {format.relative(message.created_at)}
                          </span>
                        </div>
                        <div className="min-w-0 [overflow-wrap:anywhere] text-body text-ink-2">
                          {message.body ? (
                            <Markdown source={message.body} mentionNames={mentionNames} />
                          ) : (
                            <span className="text-mini text-ink-4">{t("topics.preview.attachment")}</span>
                          )}
                        </div>
                      </div>
                    );
                  })}
                </div>
              )}
            </div>

            <div className="flex flex-none flex-col gap-2.5 border-t border-line-soft bg-surface-2/70 px-5 py-3.5 pb-[max(14px,var(--safe-bottom))]">
              {canReply ? (
                <form
                  className="flex items-center gap-2"
                  onSubmit={(event) => {
                    event.preventDefault();
                    void submitQuickReply();
                  }}
                >
                  <input
                    value={draft}
                    onChange={(event) => setDraft(event.target.value)}
                    placeholder={t("topics.plaza.quickReplyPlaceholder")}
                    aria-label={t("topics.plaza.quickReplyPlaceholder")}
                    disabled={sending}
                    className="h-9 min-w-0 flex-1 rounded-lg border border-line bg-surface px-3 text-[16px] text-ink placeholder:text-ink-4 focus:border-brand-400 focus:outline-none focus:shadow-ring desk:text-body"
                  />
                  <Button
                    type="submit"
                    size="sm"
                    variant="secondary"
                    disabled={sending || !draft.trim()}
                    aria-label={t("topics.plaza.quickReplySend")}
                    className="h-9 px-3"
                  >
                    {sending ? <MosaicSpinner size={12} /> : <Send className="h-3.5 w-3.5" aria-hidden="true" />}
                  </Button>
                </form>
              ) : null}

              <Button
                variant="primary"
                className="w-full gap-1.5"
                onClick={() => onOpenFull(activeTopic.id)}
              >
                {joined ? t("topics.plaza.openTopic") : t("topics.plaza.joinTopic")}
                <ArrowUpRight className="h-4 w-4" aria-hidden="true" />
              </Button>
            </div>
          </>
        ) : null}
      </SheetContent>
    </Sheet>
  );
}
