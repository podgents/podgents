import { isActiveRun, type Message, type Run } from "@/lib/conversation";
import type { MessageKey } from "@/lib/messages";
import type { WorkProgress } from "@/lib/workQueue";

export interface PendingReply {
  /** Stable React key: work item id; falls back to the run id when there is no work item. */
  key: string;
  agentId: string;
  /** `working` is a running execution, `waiting` is not yet scheduled, `settled` is a finished run with no reply. */
  phase: "working" | "waiting" | "settled";
  /** Wait reason; only meaningful when `waiting`. */
  reasonKey: MessageKey;
  runs: Run[];
  /**
   * Settled runs return after the message that triggered them to keep chronological order;
   * in-flight/queued ones stay at the end of the conversation.
   */
  afterMessageId?: string;
  /**
   * Message sequence watermark at enqueue time for settled runs without a triggering message
   * (e.g. silent bot wakeups or routines), so they stay anchored in history instead of sticking at the bottom.
   */
  afterSequence?: number;
}

export interface PlacedPendingReplies {
  /** Settled runs that occurred before the first message in the stream (e.g. watermark 0). */
  before: PendingReply[];
  /** Settled runs anchored immediately after a specific message id. */
  after: Map<string, PendingReply[]>;
  /** In-flight and queued replies rendered at the end of the conversation. */
  tail: PendingReply[];
}

function parseTimestamp(value: string | undefined): number {
  if (!value) return Number.NaN;
  return Date.parse(value);
}

/**
 * Agents that still owe a reply.
 *
 * Work items are server-side facts: before `claimed` the agent is queued/waiting,
 * after `claimed` it has runs. This turns "who still has to speak" into renderable
 * entries — in-flight runs get progress matched by `work_item_id`, and in-flight
 * runs without a work item (scheduled) do not disappear.
 *
 * Runs that were aborted or decided not to speak and produced no reply are carried by the
 * agent's own card: results belong to the agent, so they are not attached to the triggering
 * user message. Runs that already reported a failure as their own message are skipped.
 */
export function pendingReplies(
  runs: Run[],
  workStates: WorkProgress[],
  reportedRunIds?: ReadonlySet<string>,
): PendingReply[] {
  const activeRuns = runs.filter((run) => isActiveRun(run.state));
  const triggerByWorkItem = new Map<string, string>();
  const watermarkByWorkItem = new Map<string, number>();
  for (const state of workStates) {
    if (state.item.trigger_message_id) triggerByWorkItem.set(state.item.id, state.item.trigger_message_id);
    if (typeof state.item.input_watermark === "number" && Number.isFinite(state.item.input_watermark)) {
      watermarkByWorkItem.set(state.item.id, state.item.input_watermark);
    }
  }
  const settledRuns = runs
    .filter(
      (run) =>
        !isActiveRun(run.state) &&
        !run.result_message_id &&
        !reportedRunIds?.has(run.id) &&
        (run.state !== "succeeded" || run.result_outcome === "no_reply"),
    )
    .sort((a, b) => {
      const timeA = parseTimestamp(a.created_at);
      const timeB = parseTimestamp(b.created_at);
      if (Number.isFinite(timeA) && Number.isFinite(timeB) && timeA !== timeB) {
        return timeA - timeB;
      }
      return 0;
    });
  const runsByWorkItem = new Map<string, Run[]>();
  for (const run of activeRuns) {
    if (!run.work_item_id) continue;
    const list = runsByWorkItem.get(run.work_item_id) ?? [];
    list.push(run);
    runsByWorkItem.set(run.work_item_id, list);
  }
  const settledWorkItems = new Set<string>();
  for (const run of settledRuns) {
    if (run.work_item_id) settledWorkItems.add(run.work_item_id);
  }

  const list: PendingReply[] = [];
  const covered = new Set<string>();
  for (const state of workStates) {
    if (state.phase !== "working" && state.phase !== "waiting") continue;
    // The run already settled but the work item snapshot lags: let the run's own card handle it, no waiting entry.
    if (settledWorkItems.has(state.item.id)) continue;
    covered.add(state.item.id);
    list.push({
      key: state.item.id,
      agentId: state.item.agent_id,
      phase: state.phase,
      reasonKey: state.reasonKey,
      runs: runsByWorkItem.get(state.item.id) ?? [],
    });
  }

  for (const run of activeRuns) {
    if (run.work_item_id && covered.has(run.work_item_id)) continue;
    list.push({
      key: `run:${run.id}`,
      agentId: run.agent_id,
      phase: run.state === "queued" || run.state === "waiting" ? "waiting" : "working",
      reasonKey: "chat.wait.capacity",
      runs: [run],
    });
  }

  for (const run of settledRuns) {
    const workWatermark = run.work_item_id ? watermarkByWorkItem.get(run.work_item_id) : undefined;
    const afterSequence =
      workWatermark ??
      (typeof run.input_watermark === "number" && Number.isFinite(run.input_watermark)
        ? run.input_watermark
        : undefined);
    list.push({
      key: `run:${run.id}`,
      agentId: run.agent_id,
      phase: "settled",
      reasonKey: "chat.wait.unknown",
      runs: [run],
      afterMessageId: run.work_item_id ? triggerByWorkItem.get(run.work_item_id) : undefined,
      afterSequence,
    });
  }
  return list;
}

/**
 * Places pending and settled reply cards into the message timeline.
 *
 * Active and waiting entries stay at the tail of the stream. Settled entries anchor to their
 * triggering message, or fall back to their enqueue watermark (and creation timestamp when no
 * watermark is present) so cancelled or silent runs remain at their chronological position.
 */
export function placePendingReplies(
  pending: readonly PendingReply[],
  messages: readonly Pick<Message, "id" | "sequence" | "created_at">[],
  options: { hasEarlier?: boolean; searching?: boolean } = {},
): PlacedPendingReplies {
  const { hasEarlier = false, searching = false } = options;
  const before: PendingReply[] = [];
  const after = new Map<string, PendingReply[]>();
  const tail: PendingReply[] = [];
  const messageIds = new Set(messages.map((message) => message.id));

  const pushAfter = (messageId: string, entry: PendingReply) => {
    const list = after.get(messageId) ?? [];
    list.push(entry);
    after.set(messageId, list);
  };

  for (const entry of pending) {
    if (entry.phase !== "settled") {
      tail.push(entry);
      continue;
    }

    if (entry.afterMessageId) {
      if (messageIds.has(entry.afterMessageId)) {
        pushAfter(entry.afterMessageId, entry);
      }
      continue;
    }

    if (searching) continue;

    if (messages.length === 0) {
      if (!hasEarlier) before.push(entry);
      continue;
    }

    if (typeof entry.afterSequence === "number" && Number.isFinite(entry.afterSequence)) {
      let anchorId: string | undefined;
      for (let i = messages.length - 1; i >= 0; i -= 1) {
        if (messages[i]!.sequence <= entry.afterSequence) {
          anchorId = messages[i]!.id;
          break;
        }
      }
      if (anchorId) {
        pushAfter(anchorId, entry);
      } else if (!hasEarlier) {
        before.push(entry);
      }
      continue;
    }

    const runTime = parseTimestamp(entry.runs[0]?.created_at);
    if (Number.isFinite(runTime)) {
      let anchorId: string | undefined;
      for (let i = messages.length - 1; i >= 0; i -= 1) {
        const msgTime = parseTimestamp(messages[i]!.created_at);
        if (Number.isFinite(msgTime) && msgTime <= runTime) {
          anchorId = messages[i]!.id;
          break;
        }
      }
      if (anchorId) {
        pushAfter(anchorId, entry);
      } else if (!hasEarlier) {
        before.push(entry);
      }
      continue;
    }

    if (!hasEarlier) before.push(entry);
  }

  return { before, after, tail };
}
