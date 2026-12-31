import { memo } from "react";
import { BookmarkPlus, MessageSquare } from "lucide-react";

import { TopicHealthReceipt } from "@/components/apps/ReleaseHealthCard";
import { EntityLink } from "@/components/ui/entity-link";
import { Marker, MarkerContent, MarkerIcon } from "@/components/ui/marker";
import { cn } from "@/lib/cn";
import type { Message, Topic } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";
import type { Directory } from "../directory";
import { Markdown } from "../Markdown";

export interface SystemNoteProps {
  message: Message;
  directory: Directory;
  topic: Topic;
  onOpenSubtopic: (id: string) => void;
  onRecordDecision?: (message: Message) => void;
  highlighted?: boolean;
}

/** System messages: handoffs, conclusions, release receipts, and server notices. */
export const SystemNote = memo(function SystemNote({
  message,
  directory,
  topic,
  onOpenSubtopic,
  onRecordDecision,
  highlighted = false,
}: SystemNoteProps) {
  const { t } = useI18n();
  const format = useFormat();
  const meta = (message.meta ?? {}) as Record<string, unknown>;
  const type = typeof meta["type"] === "string" ? meta["type"] : "";

  if (
    type === "release_health" &&
    typeof meta.app_id === "string" &&
    typeof meta.release_id === "string" &&
    typeof meta.receipt_id === "string"
  ) {
    return (
      <TopicHealthReceipt
        appId={meta.app_id}
        releaseId={meta.release_id}
        receiptId={meta.receipt_id}
        fallback={message.body ?? t("apps.health.title")}
      />
    );
  }

  const childId = typeof meta["child_topic_id"] === "string" ? meta["child_topic_id"] : "";
  const child = topic.subtopics.find((item) => item.id === childId);
  const fromName = typeof meta["from_agent_id"] === "string" ? directory.get("agent", meta["from_agent_id"]).name : "";
  const toName = typeof meta["to_agent_id"] === "string" ? directory.get("agent", meta["to_agent_id"]).name : "";
  const outcome = typeof meta["outcome"] === "string" ? meta["outcome"] : "";
  const reason = typeof meta["reason"] === "string" ? meta["reason"] : "";
  const noticeKey =
    reason === "done" || reason === "cancelled" || reason === "idle" || reason === "failed" || reason === "unknown"
      ? `chat.subtopic.${reason}${child?.title ? "" : "Generic"}`
      : "";
  const mentionEntries =
    type === "subtopic_event"
      ? (message.mentions ?? []).map((id) => {
          const participant = topic.participants.find((item) => item.id === id);
          return participant ? directory.get(participant.kind, id) : directory.get("user", id);
        })
      : [];

  const heading =
    type === "handoff"
      ? outcome
        ? t("chat.handoffNoteOutcome", { from: fromName, to: toName, outcome })
        : t("chat.handoffNote", { from: fromName, to: toName })
      : type === "conclusion"
        ? t("chat.conclusionNote", {
            title: child?.title ?? t("detail.subtopics"),
            status: t(`topic.status.${String(meta["child_status"] ?? "in_progress")}`),
          })
        : noticeKey
          ? t(noticeKey, { title: child?.title ?? "" })
          : "";

  return (
    <div className="mx-4 my-2 desk:mx-6">
      <Marker
        className={cn(
          "items-start gap-2.5 rounded-xl border border-line-soft bg-surface-2/70 px-3.5 py-2 text-mini text-ink-2",
          highlighted && "decision-source-highlight",
        )}
        data-message={message.id}
        data-sequence={message.sequence}
        data-highlighted={highlighted ? "true" : undefined}
      >
        <MarkerIcon className={cn("mt-0.5", reason === "failed" ? "text-err" : reason === "done" ? "text-ok" : "text-brand-500")}>
          <MessageSquare aria-hidden="true" />
        </MarkerIcon>
        <MarkerContent className="min-w-0 flex-1">
          {heading || mentionEntries.length > 0 ? (
            <div className="flex flex-wrap items-center gap-x-1.5 gap-y-0.5">
              {heading ? <b>{heading}</b> : null}
              {mentionEntries.map((entry) =>
                entry.kind === "agent" && !entry.isDirectModel ? (
                  <EntityLink
                    key={entry.id}
                    kind="agent"
                    id={entry.id}
                    name={entry.name}
                    variant="plain"
                    className="mention hover:underline"
                  >
                    @{entry.name}
                  </EntityLink>
                ) : (
                  <span key={entry.id} className="mention">
                    @{entry.name}
                  </span>
                ),
              )}
              {type === "subtopic_event" && child ? (
                <button
                  type="button"
                  className="inline-flex items-center gap-1 text-tiny font-semibold text-brand-500 hover:underline"
                  onClick={() => onOpenSubtopic(child.id)}
                >
                  {t("chat.subtopicOpen")}
                </button>
              ) : null}
            </div>
          ) : null}
          {type !== "subtopic_event" ? (
            type === "project_task_dispatch" || type === "project_task_event" ? (
              <div className="min-w-0 text-small text-ink">
                <Markdown source={message.body ?? ""} />
              </div>
            ) : (
              <div className={heading ? "text-tiny text-ink-2" : undefined}>{message.body}</div>
            )
          ) : null}
          {type === "conclusion" && child ? (
            <button
              type="button"
              className="mt-1 inline-flex items-center gap-1 text-tiny font-semibold text-brand-500 hover:underline"
              onClick={() => onOpenSubtopic(child.id)}
            >
              {child.title}
            </button>
          ) : null}
        </MarkerContent>
        <div className="ms-auto flex flex-none items-center gap-1.5 pe-0.5">
          {type === "conclusion" && onRecordDecision ? (
            <button
              type="button"
              data-slot="conclusion-record-decision"
              onClick={() => onRecordDecision(message)}
              aria-label={t("decision.record")}
              title={t("decision.record")}
              className="inline-grid size-6 place-items-center rounded-md border-0 bg-transparent text-ink-4 transition-colors hover:bg-surface-3 hover:text-ink"
            >
              <BookmarkPlus className="size-3.5" aria-hidden="true" />
            </button>
          ) : null}
          <time className="flex-none font-mono text-micro text-ink-4" dateTime={message.created_at}>
            {format.time(message.created_at)}
          </time>
        </div>
      </Marker>
    </div>
  );
});
