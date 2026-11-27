import { useState, type FormEvent } from "react";
import { ChevronDown, Crown, GitBranch, SendHorizontal } from "lucide-react";

import { AgentAvatarStack, AgentMark } from "@/components/agents/AgentMark";
import { UserAvatar } from "@/components/avatars/UserAvatar";
import { useConsoleData } from "@/components/console/ConsoleDataContext";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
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
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { useUnread } from "@/providers/unread";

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
}

export function runningAgentsOf(topic: Topic, fallback: string): RunningAgent[] {
  const names = new Map<string, string>();
  for (const participant of topic.participants) {
    if (participant.kind === "agent" && participant.name) names.set(participant.id, participant.name);
  }
  if (topic.owner.kind === "agent" && topic.owner.name) names.set(topic.owner.id, topic.owner.name);
  return Array.from(new Set(topic.running_agents ?? [])).map((id) => ({
    id,
    name: names.get(id) ?? fallback,
  }));
}

function joinNames(names: string[], locale: string): string {
  if (names.length <= 1) return names[0] ?? "";
  return names.join(locale === "zh-CN" ? "、" : ", ");
}

/**
 * Single-topic desktop widget across 1x1, 2x1, 2x2, 4x2 and 4x4 proportions.
 * Features clickable status pills, chat-bubble message tails and an inline pill composer.
 */
export function TopicWidget({ topic, size }: { topic: Topic; size: WidgetSize }) {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { toast } = useToast();
  const unread = useUnread();
  const { threads, topicsState, refreshThreads } = useConsoleData();
  const [optimisticStatus, setOptimisticStatus] = useState<TopicStatus | null>(null);
  const [busy, setBusy] = useState(false);

  const status = optimisticStatus ?? topic.status;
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

  const onSent = () => {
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

  const tailLimit = size === "4x4" ? 6 : size === "4x2" ? 3 : 2;
  const spacious = size === "4x2" || size === "4x4";

  return (
    <TooltipProvider delayDuration={200}>
      <div className="relative flex h-full min-h-0 flex-col p-3.5">
        <a
          href={`#/topics/${topic.id}`}
          aria-label={t("console.topics.open", { title: topic.title })}
          className="absolute inset-0 z-0 rounded-[20px] focus-visible:outline-none focus-visible:shadow-ring"
        />

        {/* Header: title + interactive status pill */}
        <div className="pointer-events-none relative z-10 flex min-w-0 flex-col gap-1.5 pr-8">
          <div className="flex min-w-0 items-center gap-1.5">
            {isUnread ? <UnreadDot /> : null}
            <h3 className="m-0 min-w-0 flex-1 truncate text-body-lg font-semibold leading-snug text-ink">
              {topic.title}
            </h3>
          </div>
          <div className="flex items-center gap-2">
            <div className="pointer-events-auto relative z-20">
              <TopicStatusTrigger
                topic={topic}
                status={status}
                disabled={busy}
                pill
                onChangeStatus={(s) => void changeStatus(s)}
              />
            </div>
            {topic.subtopic_progress && topic.subtopic_progress.total > 0 ? (
              <span
                className="console-inset-tile inline-flex items-center gap-1 rounded-pill px-2 py-0.5 font-mono text-[10px] tabular-nums text-ink-3"
                title={t("detail.subtopicsProgress", {
                  done: topic.subtopic_progress.done,
                  total: topic.subtopic_progress.total,
                })}
              >
                <GitBranch className="h-2.5 w-2.5 text-ink-4" aria-hidden="true" />
                {topic.subtopic_progress.done}/{topic.subtopic_progress.total}
              </span>
            ) : null}
            <time
              className="ml-auto flex-none text-[11px] text-ink-4"
              dateTime={topic.updated_at}
              title={format.dateTime(topic.updated_at)}
            >
              {format.relative(topic.updated_at)}
            </time>
          </div>
        </div>

        {/* Message bubbles */}
        <div className="pointer-events-none relative z-10 mt-2.5 flex min-h-0 flex-1 flex-col justify-start overflow-hidden">
          <TopicMessageTail topic={topic} thread={thread} limit={tailLimit} spacious={spacious} />
        </div>

        {/* Bottom bar: owner/running avatars + integrated pill reply */}
        <div className="pointer-events-none relative z-20 mt-2.5 flex items-center gap-2">
          <div className="flex flex-none items-center gap-1.5">
            <OwnerMark owner={topic.owner} compact />
            {runningAgents.length > 0 ? <RunningMarks agents={runningAgents} compact /> : null}
          </div>
          <div className="console-inset-tile pointer-events-auto flex min-w-0 flex-1 items-center rounded-pill pl-2.5 pr-1 py-0.5 transition-shadow duration-150 focus-within:bg-surface focus-within:shadow-ring">
            <InlineTopicReply topic={topic} onSent={onSent} />
          </div>
        </div>
      </div>
    </TooltipProvider>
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

  return (
    <span role="img" aria-label={label} title={label} className="relative inline-flex flex-none">
      {owner.kind === "agent" ? (
        <AgentMark agentId={owner.id} name={name} size={size} />
      ) : (
        <UserAvatar
          name={name}
          avatar={current ? session.user?.avatar : undefined}
          color={current ? session.user?.avatar_color : undefined}
          size={size}
        />
      )}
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
    <span role="img" aria-label={title} title={title} className="inline-flex flex-none items-center">
      <AgentAvatarStack agents={agents.map((agent) => ({ ...agent, running: true }))} size={compact ? 20 : 22} />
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
