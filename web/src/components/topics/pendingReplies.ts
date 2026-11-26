import { isActiveRun, type Run } from "@/lib/conversation";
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
  for (const state of workStates) {
    if (state.item.trigger_message_id) triggerByWorkItem.set(state.item.id, state.item.trigger_message_id);
  }
  const settledRuns = runs.filter(
    (run) =>
      !isActiveRun(run.state) &&
      !run.result_message_id &&
      !reportedRunIds?.has(run.id) &&
      (run.state !== "succeeded" || run.result_outcome === "no_reply"),
  );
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
    list.push({
      key: `run:${run.id}`,
      agentId: run.agent_id,
      phase: "settled",
      reasonKey: "chat.wait.unknown",
      runs: [run],
      afterMessageId: run.work_item_id ? triggerByWorkItem.get(run.work_item_id) : undefined,
    });
  }
  return list;
}
