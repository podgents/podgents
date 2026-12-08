import { capabilityOf } from "@/components/agents/runtime";
import type { Agent, Machine } from "@/lib/catalog";
import type { Message, Run, RunInput, Topic, WorkItem } from "@/lib/conversation";

export type MessageDeliveryStatus = "appended" | "appending" | "queued" | "pending";

export interface MessageDelivery {
  status: MessageDeliveryStatus;
  /** True while the message is unread and can be withdrawn by its author. */
  canWithdraw: boolean;
  /** Active non-appendable runs blocking this queued message; cancelling them starts it immediately. */
  blockingRunIds: string[];
}

const EXECUTING_RUN_STATES = new Set<Run["state"]>(["leased", "running", "waiting"]);

/**
 * Reports whether an executing run's tool runtime supports mid-run append_input.
 * Checks authoritative run_inputs first, then the machine's reported tool capabilities.
 */
export function runSupportsAppend(
  run: Run,
  agents: readonly Agent[],
  machines: readonly Machine[],
): boolean {
  const latestAttempt = run.attempts?.[run.attempts.length - 1];
  const agent = agents.find((item) => item.id === run.agent_id);
  const machineId = latestAttempt?.machine_id || run.machine_id || agent?.machine_id;
  const toolName = latestAttempt?.tool || agent?.tool;
  if (machineId && toolName) {
    const machine = machines.find((item) => item.id === machineId);
    const toolEntry = machine?.tools?.find((item) => item.tool === toolName);
    const cap = toolEntry?.capabilities ? capabilityOf(toolEntry.capabilities, "append_input") : undefined;
    if (cap) return cap.status === "supported";
  }
  if (run.inputs?.some((input) => input.mode === "appended")) return true;
  if (run.inputs?.some((input) => input.mode === "queued")) return false;
  return true;
}

/**
 * Returns active runs targeted by a draft message whose runtime does not support mid-run append.
 * When non-empty, the composer offers both queuing for the next turn and interrupting immediately.
 */
export function interruptibleActiveRuns(
  topic: Topic | null | undefined,
  runs: readonly Run[],
  agents: readonly Agent[],
  machines: readonly Machine[],
  mentionsInDraft: readonly string[],
  options: { botHome?: boolean } = {},
): Run[] {
  const executing = runs.filter((run) => EXECUTING_RUN_STATES.has(run.state) && !run.cancel_requested_at);
  if (executing.length === 0) return [];

  let targeted: Run[];
  if (mentionsInDraft.length > 0) {
    const mentionSet = new Set(mentionsInDraft);
    targeted = executing.filter((run) => mentionSet.has(run.agent_id));
  } else if (options.botHome || topic?.mode === "free") {
    targeted = executing;
  } else if (topic?.group?.first_handler_agent_id) {
    const firstId = topic.group.first_handler_agent_id;
    targeted = executing.filter((run) => run.agent_id === firstId);
  } else {
    targeted = [];
  }

  return targeted.filter((run) => !runSupportsAppend(run, agents, machines));
}

/**
 * Derives per-message delivery status and available actions (interrupt / withdraw) from
 * server-side work items, active runs, and run_inputs.
 */
export function deriveMessageDeliveries(
  messages: readonly Message[],
  workItems: readonly WorkItem[],
  runs: readonly Run[],
  agents: readonly Agent[],
  machines: readonly Machine[],
  currentUserId: string | null,
): Map<string, MessageDelivery> {
  const out = new Map<string, MessageDelivery>();
  if (messages.length === 0) return out;

  const workByMessage = new Map<string, WorkItem[]>();
  for (const item of workItems) {
    if (!item.trigger_message_id) continue;
    const list = workByMessage.get(item.trigger_message_id) ?? [];
    list.push(item);
    workByMessage.set(item.trigger_message_id, list);
  }

  const inputsByMessage = new Map<string, Array<{ run: Run; input: RunInput }>>();
  const executingByAgent = new Map<string, Run[]>();
  for (const run of runs) {
    if (EXECUTING_RUN_STATES.has(run.state) && !run.cancel_requested_at) {
      const list = executingByAgent.get(run.agent_id) ?? [];
      list.push(run);
      executingByAgent.set(run.agent_id, list);
    }
    for (const input of run.inputs ?? []) {
      if (!input.message_id) continue;
      const list = inputsByMessage.get(input.message_id) ?? [];
      list.push({ run, input });
      inputsByMessage.set(input.message_id, list);
    }
  }

  for (const message of messages) {
    if (message.author_kind !== "user") continue;
    const msgWork = workByMessage.get(message.id) ?? [];
    const msgInputs = inputsByMessage.get(message.id) ?? [];
    if (msgWork.length === 0 && msgInputs.length === 0) continue;

    const pendingWork = msgWork.filter((item) => item.state === "pending");
    const hasPending = pendingWork.length > 0;
    const hasReadWork = msgWork.some((item) => item.state === "claimed" || item.state === "completed");
    const hasConsumedInput = msgInputs.some(({ input }) => input.state === "consumed");
    const hasConsumedAppend = msgInputs.some(({ input }) => input.mode === "appended" && input.state === "consumed");
    const readByLaterRun = runs.some(
      (run) =>
        run.state !== "cancelled" &&
        typeof run.input_watermark === "number" &&
        run.input_watermark >= message.sequence,
    );

    const isMine = Boolean(currentUserId && message.author_id === currentUserId);
    const canWithdraw = isMine && hasPending && !hasReadWork && !hasConsumedInput && !readByLaterRun;

    if (hasPending) {
      const blockingRuns: Run[] = [];
      const seenRuns = new Set<string>();
      for (const work of pendingWork) {
        for (const run of executingByAgent.get(work.agent_id) ?? []) {
          if (seenRuns.has(run.id)) continue;
          seenRuns.add(run.id);
          blockingRuns.push(run);
        }
      }
      const nonAppendableBlocking = blockingRuns.filter(
        (run) =>
          !runSupportsAppend(run, agents, machines) ||
          msgInputs.some((entry) => entry.run.id === run.id && entry.input.mode === "queued"),
      );
      if (nonAppendableBlocking.length > 0) {
        out.set(message.id, {
          status: "queued",
          canWithdraw,
          blockingRunIds: isMine ? nonAppendableBlocking.map((run) => run.id) : [],
        });
      } else if (
        blockingRuns.length > 0 ||
        msgInputs.some(({ input }) => input.mode === "appended" && input.state === "delivered")
      ) {
        out.set(message.id, {
          status: "appending",
          canWithdraw,
          blockingRunIds: [],
        });
      } else {
        out.set(message.id, {
          status: "pending",
          canWithdraw,
          blockingRunIds: [],
        });
      }
      continue;
    }

    if (hasConsumedAppend) {
      out.set(message.id, {
        status: "appended",
        canWithdraw: false,
        blockingRunIds: [],
      });
    }
  }

  return out;
}
