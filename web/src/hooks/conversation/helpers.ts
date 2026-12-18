import type { ClientConfig } from "@/lib/api";
import type { Message, Operation, Run } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import type { PresenceEntry } from "@/lib/presence";

export const PAGE_SIZE = 100;
export const MAX_PAGES = 10;
/** Topic page size; the server returns next_cursor/has_more with explicit pagination. */
export const TOPIC_PAGE_SIZE = 50;

export function toFailure(error: unknown): ApiFailure | null {
  return error instanceof ApiFailure ? error : null;
}

export function isReady(config: ClientConfig): config is ClientConfig & { workspaceId: string; token: string } {
  return Boolean(config.workspaceId && config.token);
}

export function mergeMessages(current: Message[], incoming: Message[]): Message[] {
  if (incoming.length === 0) return current;
  const byId = new Map(current.map((item) => [item.id, item]));
  for (const item of incoming) byId.set(item.id, item);
  return [...byId.values()].sort((a, b) => a.sequence - b.sequence);
}

export function maxSequence(messages: Message[]): number {
  let value = 0;
  for (const item of messages) if (item.sequence > value) value = item.sequence;
  return value;
}

/**
 * Fill presence gaps outside the event catch-up window using run snapshots.
 *
 * - The control plane's "waiting/queued" wins: stale thinking/working events can't override a real wait.
 * - Running/leased runs don't override more precise event states (thinking, working).
 * - Finished runs are ignored so a refresh doesn't show "busy".
 */
export function applyRunState(
  entries: Map<string, PresenceEntry>,
  runs: Run[],
): Map<string, PresenceEntry> {
  const out = new Map(entries);
  for (const run of runs) {
    if (!["queued", "leased", "running", "waiting"].includes(run.state)) continue;
    const current = out.get(run.agent_id);
    const waiting = run.state === "waiting" || run.state === "queued";
    if (!waiting && current && (current.state === "thinking" || current.state === "working")) continue;
    out.set(run.agent_id, {
      agentId: run.agent_id,
      state: waiting ? "waiting" : "working",
      sequence: current?.sequence ?? 0,
      runId: run.id,
      eventType: `run.${run.state}`,
    });
  }
  return out;
}

/**
 * With a pending escalation request, the requester shows as "waiting for authorization":
 * this is server fact (operation.state=requested), not inferred from clicks or timers.
 * Handled/expired requests no longer affect presence.
 */
export function applyPendingOperations(
  entries: Map<string, PresenceEntry>,
  operations: Operation[],
  topicId: string | null,
): Map<string, PresenceEntry> {
  const out = new Map(entries);
  for (const operation of operations) {
    if (operation.state !== "requested" || !operation.agent_id) continue;
    if (operation.topic_id && operation.topic_id !== topicId) continue;
    const current = out.get(operation.agent_id);
    out.set(operation.agent_id, {
      agentId: operation.agent_id,
      state: "waiting",
      sequence: current?.sequence ?? 0,
      runId: operation.run_id,
      eventType: "operation.requested",
    });
  }
  return out;
}
