import { useState, type FormEvent } from "react";
import { ChevronDown, Crown, SendHorizontal } from "lucide-react";

import { AgentAvatarStack, AgentMark } from "@/components/agents/AgentMark";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { useConsoleData } from "@/components/console/ConsoleDataContext";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { TopicCard } from "@/components/topics/TopicCard";
import { EntityLink } from "@/components/ui/entity-link";
import { Input } from "@/components/ui/input";
import { Menu, MenuItem } from "@/components/ui/menu";
import { useToast } from "@/components/ui/toast";
import { Tooltip, TooltipContent, TooltipProvider, TooltipTrigger } from "@/components/ui/tooltip";
import type { ConsoleThread } from "@/hooks/useConsole";
import { cn } from "@/lib/cn";
import type { WidgetSize } from "@/lib/console";
import { postMessage, updateTopic, type Message, type Topic, type TopicOwner, type TopicStatus } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { useUnread } from "@/providers/unread";

const EMPTY_STREAM = {
  events: [],
  cursor: 0,
  status: "idle",
  attempts: 0,
  resetReason: null,
};

export const TOPIC_STATUSES: { status: TopicStatus; color: string }[] = [
  { status: "todo", color: "var(--ink-4)" },
  { status: "in_progress", color: "var(--terra)" },
  { status: "awaiting_feedback", color: "var(--amber)" },
  { status: "done", color: "var(--ok)" },
  { status: "cancelled", color: "var(--ink-4)" },
];

export interface RunningAgent {
  id: string;
  name: string;
  avatar?: string;
}

export function runningAgentsOf(topic: Topic, fallback: string): RunningAgent[] {
  const names = new Map<string, string>();
  const avatars = new Map<string, string>();
  for (const participant of topic.participants) {
    if (participant.kind !== "agent") continue;
    if (participant.name) names.set(participant.id, participant.name);
    if (participant.avatar) avatars.set(participant.id, participant.avatar);
  }
  if (topic.owner.kind === "agent") {
    if (topic.owner.name) names.set(topic.owner.id, topic.owner.name);
    if (topic.owner.avatar) avatars.set(topic.owner.id, topic.owner.avatar);
  }
  return Array.from(new Set(topic.running_agents ?? [])).map((id) => ({
    id,
    name: names.get(id) ?? fallback,
    avatar: avatars.get(id),
  }));
}

function joinNames(names: string[], locale: string): string {
  if (names.length <= 1) return names[0] ?? "";
  return names.join(locale === "zh-CN" ? "、" : ", ");
}

/**
 * Single-topic desktop widget across compact mini-tiles (1x1, 2x1) and the full
 * interactive tiled TopicCard (2x2, 3x2, 3x4, 4x2, 4x4) with live conversation
 * streaming, presence indicators, inline replies, and direct detail access.
 */
export function TopicWidget({
  topic,
  size,
  locked = false,
}: {
  topic: Topic;
  size: WidgetSize;
  locked?: boolean;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const unread = useUnread();
  const {
    agents,
    members,
    machines,
    projectsById,
    stream,
    threads,
    topicsState,
    refreshThreads,
    activeTopicSheetId,
    canManageTopic,
    openTopicSheet,
    openRunDialog,
    openSubtopicDialog,
    previewAttachment,
    downloadAttachment,
    setTopicPinned,
    setTopicArchived,
  } = useConsoleData();
  const [optimisticStatus, setOptimisticStatus] = useState<TopicStatus | null>(null);
  const [busy, setBusy] = useState(false);

  const status = optimisticStatus ?? topic.status;
  const effectiveTopic = optimisticStatus ? { ...topic, status: optimisticStatus } : topic;
  const isUnread = unread.isUnread(topic.id, topic.watermark);
  const runningAgents = runningAgentsOf(topic, t("nav.agents"));
  const thread = threads[topic.id];

  const changeStatus = async (nextStatus: TopicStatus) => {
    if (busy || status === nextStatus) return;
    setBusy(true);
    setOptimisticStatus(nextStatus);
    try {
      await updateTopic(session.config, topic.id, { status: nextStatus });
      topicsState.reload();
    } catch (error) {
      setOptimisticStatus(null);
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) || failure.code : t("console.topics.statusFailed"), tone: "error" });
    } finally {
      setBusy(false);
    }
  };

  const onTopicUpdated = () => {
    topicsState.reload();
    refreshThreads();
  };

  if (size === "1x1") {
    return (
      <div className="relative flex h-full flex-col justify-between p-3">
        <a
          href={`#/topics/${topic.id}`}
          aria-label={t("console.topics.open", { title: topic.title })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />
        <div className="pointer-events-none relative z-10 flex items-center justify-between gap-1">
          <div className="pointer-events-auto relative z-20 flex items-center gap-1">
            <TopicStatusTrigger topic={topic} status={status} disabled={busy} onChangeStatus={(s) => void changeStatus(s)} />
            {isUnread ? <UnreadDot /> : null}
          </div>
          {runningAgents.length > 0 ? <RunningMarks agents={runningAgents} compact /> : <OwnerMark owner={topic.owner} compact />}
        </div>
        <div className="pointer-events-none relative z-10 min-w-0">
          <h3 className="m-0 line-clamp-2 text-tiny font-semibold leading-snug text-ink">{topic.title}</h3>
        </div>
      </div>
    );
  }

  if (size === "2x1") {
    return (
      <TooltipProvider delayDuration={200}>
        <div className="relative flex h-full flex-col justify-between px-3.5 py-3">
          <a
            href={`#/topics/${topic.id}`}
            aria-label={t("console.topics.open", { title: topic.title })}
            className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
          />
          <div className="pointer-events-none relative z-10 flex min-w-0 items-center gap-2 pr-8">
            <div className="pointer-events-auto relative z-20 flex-none">
              <TopicStatusTrigger topic={topic} status={status} disabled={busy} onChangeStatus={(s) => void changeStatus(s)} />
            </div>
            {isUnread ? <UnreadDot /> : null}
            <h3 className="m-0 min-w-0 flex-1 truncate text-body font-semibold text-ink">{topic.title}</h3>
          </div>
          <div className="pointer-events-none relative z-10 flex min-w-0 items-center gap-2">
            <p className="m-0 min-w-0 flex-1 truncate text-tiny text-ink-3">
              {latestExcerpt(topic, thread, t)}
            </p>
            <div className="flex flex-none items-center gap-1.5">
              {runningAgents.length > 0 ? <RunningMarks agents={runningAgents} compact /> : <OwnerMark owner={topic.owner} compact />}
            </div>
          </div>
        </div>
      </TooltipProvider>
    );
  }

  const compact = size === "2x2" || size === "3x2";

  return (
    <TopicCard
      embedded
      compact={compact}
      reserveWidgetChrome={locked ? "compact" : "full"}
      topic={effectiveTopic}
      index={0}
      config={session.config}
      stream={stream ?? EMPTY_STREAM}
      currentUserId={session.user?.id ?? null}
      agents={agents ?? []}
      members={members ?? []}
      machines={machines ?? []}
      projectName={(id) => projectsById?.get(id)?.name}
      canManage={canManageTopic ? canManageTopic(topic) : true}
      detailOpen={activeTopicSheetId === topic.id}
      fallbackMessages={thread?.messages}
      statusAriaLabel={t("console.topics.changeStatusFor", { title: topic.title })}
      quickReplyAriaLabel={t("console.topics.reply")}
      sendAriaLabel={t("console.topics.send")}
      onStatusChange={changeStatus}
      onSetPinned={setTopicPinned ?? (async () => {})}
      onSetArchived={setTopicArchived ?? (async () => {})}
      onOpenDetail={(item) => openTopicSheet?.(item.id, true)}
      onOpenFocus={(topicId) => navigate(`topics/${topicId}`)}
      onOpenSubtopic={(subId) => openTopicSheet?.(subId, false)}
      onOpenRun={(tId, rId) => openRunDialog?.(tId, rId)}
      onOpenSubtopicDialog={(item) => openSubtopicDialog?.(item)}
      onPreviewAttachment={(att, gallery) => previewAttachment?.(att, gallery)}
      onDownloadAttachment={(att) => downloadAttachment?.(att)}
      onTopicUpdated={onTopicUpdated}
    />
  );
}

export function TopicStatusTrigger({
  topic,
  status,
  disabled,
  pill = false,
  onChangeStatus,
}: {
  topic: Topic;
  status: TopicStatus;
  disabled: boolean;
  pill?: boolean;
  onChangeStatus: (status: TopicStatus) => void;
}) {
  const { t } = useI18n();
  return (
    <Menu
      align="start"
      trigger={() =>
        pill ? (
          <button
            type="button"
            disabled={disabled}
            aria-label={t("console.topics.changeStatusFor", { title: topic.title })}
            className="console-inset-tile console-inset-tile-interactive inline-flex h-5 items-center gap-1 rounded-pill px-2 text-[11px] font-medium text-ink-2 transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring disabled:opacity-50"
          >
            <TopicStatusIcon status={status} />
            <span>{t(`topic.status.${status}`)}</span>
            <ChevronDown className="h-2.5 w-2.5 opacity-60" aria-hidden="true" />
          </button>
        ) : (
          <button
            type="button"
            disabled={disabled}
            aria-label={t("console.topics.changeStatusFor", { title: topic.title })}
            title={t(`topic.status.${status}`)}
            className="console-inset-tile console-inset-tile-interactive grid size-6 place-items-center rounded-full transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring disabled:opacity-50"
          >
            <TopicStatusIcon status={status} />
          </button>
        )
      }
    >
      {({ close }) => (
        <>
          {TOPIC_STATUSES.map((entry) => (
            <MenuItem
              key={entry.status}
              icon={<span className="size-2 rounded-full" style={{ background: entry.color }} />}
              disabled={entry.status === status}
              onSelect={() => {
                close();
                onChangeStatus(entry.status);
              }}
            >
              {t(`topic.status.${entry.status}`)}
            </MenuItem>
          ))}
        </>
      )}
    </Menu>
  );
}

export function TopicMessageTail({
  topic,
  thread,
  limit,
  spacious = false,
}: {
  topic: Topic;
  thread?: ConsoleThread;
  limit: number;
  spacious?: boolean;
}) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const messages = (thread?.messages ?? []).slice(-limit);
  const names = new Map<string, string>();
  for (const participant of topic.participants) {
    if (participant.name) names.set(`${participant.kind}:${participant.id}`, participant.name);
  }
  if (topic.owner.name) names.set(`${topic.owner.kind}:${topic.owner.id}`, topic.owner.name);
  if (session.user) names.set(`user:${session.user.id}`, session.user.display_name);

  const authorOf = (message: Message) =>
    names.get(`${message.author_kind}:${message.author_id}`) ??
    (message.author_kind === "agent" ? t("nav.agents") : "—");

  if (messages.length === 0) {
    return (
      <div className="console-inset-tile rounded-xl px-2.5 py-2">
        <p className="m-0 line-clamp-2 text-tiny leading-relaxed text-ink-3">
          {topic.last_message?.excerpt?.trim() || t("console.topics.noMessage")}
        </p>
      </div>
    );
  }

  return (
    <div className={cn("flex min-w-0 flex-col", spacious ? "gap-1.5" : "gap-1")}>
      {messages.map((message, index) => (
        <Tooltip key={message.id}>
          <TooltipTrigger asChild>
            <a
              href={`#/topics/${topic.id}`}
              className={cn(
                "console-inset-tile console-inset-tile-interactive pointer-events-auto block min-w-0 truncate rounded-xl px-2.5 py-1.5 text-tiny leading-snug focus-visible:outline-none focus-visible:shadow-ring",
                index === messages.length - 1 ? "text-ink" : "text-ink-2",
              )}
            >
              <span className="mr-1.5 font-medium text-brand-soft">{authorOf(message)}</span>
              {messageText(message, t)}
            </a>
          </TooltipTrigger>
          <TooltipContent
            side="top"
            align="start"
            sideOffset={8}
            className="max-h-[240px] max-w-[340px] overflow-y-auto whitespace-pre-wrap break-words rounded-xl border border-line bg-surface px-3 py-2 text-tiny font-normal leading-relaxed text-ink shadow-lg"
          >
            <span className="mb-1 block text-micro text-ink-4">
              {authorOf(message)} · {format.dateTime(message.created_at)}
            </span>
            {messageBody(message) || t("console.topics.attachmentOnly")}
          </TooltipContent>
        </Tooltip>
      ))}
    </div>
  );
}

export function InlineTopicReply({ topic, onSent }: { topic: Topic; onSent: () => void }) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const [body, setBody] = useState("");
  const [sending, setSending] = useState(false);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    const text = body.trim();
    if (!text || sending) return;
    setSending(true);
    try {
      await postMessage(session.config, topic.id, { body_format: "markdown", body: text });
      setBody("");
      toast({ message: t("console.topics.sent") });
      onSent();
    } catch (error) {
      const failure = error instanceof ApiFailure ? error : null;
      toast({ message: failure ? t(failure.messageKey) || failure.code : t("console.topics.sendFailed"), tone: "error" });
    } finally {
      setSending(false);
    }
  };

  return (
    <form onSubmit={submit} className="flex min-w-0 flex-1 items-center gap-1">
      <Input
        value={body}
        onChange={(event) => setBody(event.target.value)}
        placeholder={t("console.topics.replyHint")}
        aria-label={t("console.topics.reply")}
        className="h-6 min-w-0 flex-1 rounded-none border-0 bg-transparent px-0 text-tiny focus-visible:border-0 focus-visible:shadow-none"
      />
      <button
        type="submit"
        aria-label={t("console.topics.send")}
        title={t("console.topics.send")}
        disabled={!body.trim() || sending}
        className={cn(
          "grid size-6 flex-none place-items-center rounded-full transition-colors duration-150 focus-visible:outline-none focus-visible:shadow-ring",
          body.trim()
            ? "bg-brand-solid text-on-brand hover:bg-brand-solid-hover"
            : "text-ink-4 disabled:opacity-45",
        )}
      >
        <SendHorizontal className="h-3 w-3" aria-hidden="true" />
      </button>
    </form>
  );
}

export function UnreadDot() {
  const { t } = useI18n();
  return <span className="size-1.5 flex-none rounded-full bg-brand-500" aria-label={t("console.topics.unread")} />;
}

export function OwnerMark({ owner, compact = false }: { owner: TopicOwner; compact?: boolean }) {
  const { t } = useI18n();
  const session = useSession();
  const name =
    owner.kind === "user" && owner.id === session.user?.id
      ? session.user?.display_name ?? owner.name ?? "—"
      : owner.name ?? (owner.kind === "agent" ? t("nav.agents") : "—");
  const size = compact ? 20 : 22;
  const current = owner.kind === "user" && owner.id === session.user?.id;
  const label = t("console.topics.owner", { name });

  if (owner.kind === "agent") {
    return (
      <EntityLink
        kind="agent"
        id={owner.id}
        name={name}
        title={label}
        variant="avatar"
        className="relative inline-flex flex-none"
      >
        <AgentMark agentId={owner.id} name={name} avatar={owner.avatar} size={size} />
        <span className="absolute -bottom-0.5 -right-0.5 grid size-3 place-items-center rounded-full bg-surface">
          <Crown className="h-2 w-2 text-amber" aria-hidden="true" />
        </span>
      </EntityLink>
    );
  }

  return (
    <span role="img" aria-label={label} title={label} className="relative inline-flex flex-none">
      <UserAvatar
        name={name}
        avatar={current ? session.user?.avatar : undefined}
        color={current ? session.user?.avatar_color : undefined}
        size={size}
      />
      <span className="absolute -bottom-0.5 -right-0.5 grid size-3 place-items-center rounded-full bg-surface">
        <Crown className="h-2 w-2 text-amber" aria-hidden="true" />
      </span>
    </span>
  );
}

export function RunningMarks({ agents, compact = false }: { agents: RunningAgent[]; compact?: boolean }) {
  const { t, locale } = useI18n();
  const names = agents.map((agent) => agent.name).filter(Boolean);
  const label = joinNames(names, locale);
  const title = t("console.topics.runningAgents", { names: label || t("console.topics.running") });

  return (
    <span title={title} className="pointer-events-auto relative z-20 inline-flex flex-none items-center">
      <AgentAvatarStack interactive agents={agents.map((agent) => ({ ...agent, running: true }))} size={compact ? 20 : 22} />
    </span>
  );
}

function latestExcerpt(topic: Topic, thread: ConsoleThread | undefined, t: (key: "console.topics.attachmentOnly" | "console.topics.noMessage") => string): string {
  const latest = thread?.messages?.[thread.messages.length - 1];
  if (latest) return messageText(latest, t) || t("console.topics.noMessage");
  return topic.last_message?.excerpt?.trim() || t("console.topics.noMessage");
}

function messageBody(message: Message): string {
  const body = (message.body ?? "").trim();
  if (!body) return "";
  return body
    .replace(/^```.*$/gm, "")
    .replace(/!\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/^#{1,6}\s+/gm, "")
    .replace(/(\*\*|__|`)/g, "")
    .replace(/\n{3,}/g, "\n\n")
    .trim();
}

function messageText(message: Message, t: (key: "console.topics.attachmentOnly") => string): string {
  const body = (message.body ?? "").trim();
  if (!body) return message.attachments?.length ? t("console.topics.attachmentOnly") : "";
  return body
    .replace(/```[\s\S]*?```/g, " ")
    .replace(/!\[[^\]]*\]\([^)]*\)/g, " ")
    .replace(/\[([^\]]*)\]\([^)]*\)/g, "$1")
    .replace(/^[>=#\s]+/gm, "")
    .replace(/[*_`~]+/g, "")
    .replace(/\s+/g, " ")
    .trim();
}
