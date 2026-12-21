import type { Directory } from "@/components/topics/directory";
import type { MessageFailure } from "@/components/topics/MessageItem";
import { isActiveRun, type Message, type Operation, type Run, type Topic } from "@/lib/conversation";
import type { DesktopForegroundState } from "@/lib/desktop";
import { failureReasonKey } from "@/lib/messages";

type TranslateFn = (key: string, params?: Record<string, string | number>) => string;

/** Maps settled runs that produced a visible reply to their result message ID. */
export function buildRunsByMessage(runs: Run[], conversationOnly: boolean): Map<string, Run[]> {
  const map = new Map<string, Run[]>();
  if (conversationOnly) return map;
  for (const run of runs) {
    if (isActiveRun(run.state) || !run.result_message_id) continue;
    const list = map.get(run.result_message_id) ?? [];
    list.push(run);
    map.set(run.result_message_id, list);
  }
  return map;
}

/** Tracks the latest run_failed system/agent message per run so only one retry control appears. */
export function buildLatestRunNote(messages: Message[]): Map<string, string> {
  const map = new Map<string, string>();
  for (const message of messages) {
    const meta = (message.meta ?? {}) as Record<string, unknown>;
    if (meta["type"] !== "run_failed") continue;
    const runId = typeof meta["run_id"] === "string" ? meta["run_id"] : "";
    if (runId) map.set(runId, message.id);
  }
  return map;
}

/** Precomputes localized MessageFailure descriptors per message ID to keep MessageItem props referentially stable. */
export function buildFailuresByMessage(
  messages: Message[],
  runs: Run[],
  directory: Directory,
  latestRunNote: Map<string, string>,
  t: TranslateFn,
): Map<string, MessageFailure> {
  const map = new Map<string, MessageFailure>();
  const runsById = new Map<string, Run>();
  for (const run of runs) runsById.set(run.id, run);

  for (const message of messages) {
    const meta = (message.meta ?? {}) as Record<string, unknown>;
    if (meta["type"] !== "run_failed") continue;
    const runId = typeof meta["run_id"] === "string" ? meta["run_id"] : "";
    if (!runId) continue;
    const agentId = typeof meta["agent_id"] === "string" ? meta["agent_id"] : "";
    const agent = agentId ? directory.get("agent", agentId) : null;
    const liveRun = runsById.get(runId);
    const unknown = meta["outcome"] === "unknown";
    const detail = typeof meta["failure_detail"] === "string" ? meta["failure_detail"].trim() : "";
    const idleTimeMatch = /最后输出于\s*(.+)$/.exec(detail);
    const reason =
      typeof meta["failure_reason"] === "string" && meta["failure_reason"]
        ? meta["failure_reason"] === "tool_idle_timeout" && detail
          ? idleTimeMatch?.[1]
            ? t("chat.runNote.idleHang", { time: idleTimeMatch[1].trim() })
            : detail
          : t(failureReasonKey(meta["failure_reason"]))
        : "";
    const canRetry =
      latestRunNote.get(runId) === message.id &&
      agent?.agent?.enabled !== false &&
      (liveRun ? liveRun.state === "failed" || liveRun.state === "unknown" : meta["can_retry"] === true);
    map.set(message.id, {
      runId,
      summary: [t(unknown ? "chat.runNote.unknown" : "chat.runNote.failed"), reason].filter(Boolean).join(" · "),
      hint: unknown && canRetry ? t("chat.runNote.unknownHint") : undefined,
      canRetry,
    });
  }
  return map;
}

/** Filters elevation operations that are still requested or freshly decided within 30 seconds. */
export function filterPendingOperations(operations: Operation[], topicId: string): Operation[] {
  const now = Date.now();
  return operations.filter((operation) => {
    if (operation.topic_id && operation.topic_id !== topicId) return false;
    if (operation.state === "requested") return true;
    if (operation.state !== "approved" && operation.state !== "rejected") return false;
    if (!operation.decided_at) return false;
    return now - new Date(operation.decided_at).getTime() < 30 * 1000;
  });
}

/** Matches a desktop foreground control request to the current topic. */
export function matchTopicForeground(
  fg: DesktopForegroundState | null | undefined,
  topic: Topic,
  runs: Run[],
  directory: Directory,
): DesktopForegroundState | null {
  if (!fg) return null;
  if (fg.topicId) return fg.topicId === topic.id ? fg : null;
  if (fg.agentId) {
    const inTopic =
      topic.participants.some((p) => p.kind === "agent" && p.id === fg.agentId) ||
      runs.some((r) => r.agent_id === fg.agentId);
    return inTopic ? fg : null;
  }
  if (fg.agentName) {
    const matched = topic.participants.some(
      (p) => p.kind === "agent" && directory.get("agent", p.id).name === fg.agentName,
    );
    return matched ? fg : null;
  }
  return null;
}
