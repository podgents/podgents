import type { Agent, Machine } from "@/lib/catalog";
import type { Run, WorkItem } from "@/lib/conversation";
import type { MessageKey } from "@/lib/messages";
import type { PresenceEntry } from "@/lib/presence";

/**
 * Work item progress: delivery is not execution.
 *
 * `topic_work_items.state` is the authoritative state of a message's work for one agent:
 * `pending` means unclaimed (no run), `claimed` means the executor claimed it and created a run,
 * and `completed` / `cancelled` are terminal. "Working" only while a run is leased or running;
 * everything else reports a real wait reason from runs, machines and agents, never a UI timer.
 *
 * Waiting depends on server facts only (work items, runs, machine registration, agent config).
 */
export type WorkPhase = "waiting" | "working" | "processed" | "failed" | "cancelled";

export interface WorkProgress {
  item: WorkItem;
  phase: WorkPhase;
  /** Wait reason (short label); meaningful only when `phase === "waiting"`. */
  reasonKey: MessageKey;
  /** Machine the reason points at, given when offline, unbound or unregistered. */
  machineId?: string;
}

const RUNNING_STATES: Run["state"][] = ["leased", "running"];

function waitingReasonKey(reason: string | undefined): MessageKey {
  switch (reason) {
    case "machine_offline":
      return "chat.wait.machine_offline";
    case "tool_not_installed":
      return "chat.wait.tool_not_installed";
    case "tool_not_authenticated":
      return "chat.wait.tool_not_authenticated";
    case "tool_version_unsupported":
      return "chat.wait.tool_version_unsupported";
    case "reconciling":
      return "chat.wait.reconciling";
    case "capacity":
      return "chat.wait.capacity";
    default:
      return "chat.wait.unknown";
  }
}

/**
 * A local-runtime Agent has no machine row in the workspace list: its wait reason comes from the
 * runtime summary on the Agent itself.
 */
function localReasonKey(agent: Agent): MessageKey {
  const reason = agent.runtime?.blockers?.[0]?.reason;
  switch (reason) {
    case "local_runtime_unavailable":
      return "chat.wait.local_unavailable";
    case "local_runtime_offline":
      return "chat.wait.local_offline";
    case "tool_not_installed":
      return "chat.wait.tool_not_installed";
    case "tool_version_unsupported":
      return "chat.wait.tool_version_unsupported";
    case "model_service_unconfigured":
    case "model_unavailable":
      // Without a model the run cannot start even on an online device; the Agent page explains why.
      return "chat.wait.unknown";
    default:
      return "chat.wait.capacity";
  }
}

function blockerKey(agent: Agent): MessageKey {
  const reason = agent.runtime?.blockers?.[0]?.reason;
  switch (reason) {
    case "machine_not_registered":
      return "chat.wait.machine_missing";
    case "machine_revoked":
      return "chat.wait.machine_revoked";
    case "tool_not_installed":
      return "chat.wait.tool_not_installed";
    case "tool_version_unsupported":
      return "chat.wait.tool_version_unsupported";
    default:
      return "chat.wait.unknown";
  }
}

/** Machine registration (online state from heartbeats) outranks a stale agent snapshot. */
function machineReason(machine: Machine | undefined): MessageKey {
  if (!machine) return "chat.wait.machine_missing";
  if (machine.registrations?.some((item) => item.state === "revoked")) return "chat.wait.machine_revoked";
  switch (machine.daemon_state) {
    case "offline":
      return "chat.wait.machine_offline";
    case "unknown":
      return "chat.wait.machine_missing";
    default:
      return "chat.wait.capacity";
  }
}

export function describeWork(
  item: WorkItem,
  run: Run | undefined,
  agent: Agent | undefined,
  machine: Machine | undefined,
): WorkProgress {
  if (item.state === "cancelled") return { item, phase: "cancelled", reasonKey: "chat.wait.unknown" };
  if (item.state === "completed") {
    return {
      item,
      phase: item.outcome === "failed" ? "failed" : "processed",
      reasonKey: "chat.wait.unknown",
    };
  }
  if (run && RUNNING_STATES.includes(run.state)) {
    return { item, phase: "working", reasonKey: "chat.wait.unknown" };
  }
  if (run) {
    // queued / waiting: a run exists and waits on an external condition or capacity.
    return {
      item,
      phase: "waiting",
      reasonKey: run.state === "waiting" ? waitingReasonKey(run.waiting_reason) : "chat.wait.capacity",
      machineId: run.machine_id,
    };
  }
  if (agent && !agent.enabled) return { item, phase: "waiting", reasonKey: "chat.wait.agent_disabled" };
  if (agent?.runtime_kind === "local") {
    return { item, phase: "waiting", reasonKey: localReasonKey(agent) };
  }
  if (agent && !machine) return { item, phase: "waiting", reasonKey: "chat.wait.machine_missing" };
  const reasonKey = machineReason(machine);
  const hasBlocker = (agent?.runtime?.blockers?.length ?? 0) > 0;
  // An online machine with an unavailable tool still cannot claim work.
  return {
    item,
    phase: "waiting",
    reasonKey: reasonKey === "chat.wait.capacity" && agent && hasBlocker ? blockerKey(agent) : reasonKey,
    machineId: machine?.id,
  };
}

/** Links runs to their work item; the server guarantees at most one run per item. */
export function describeWorkItems(
  items: WorkItem[],
  runs: Run[],
  agents: Agent[],
  machines: Machine[],
): WorkProgress[] {
  const runByWorkItem = new Map<string, Run>();
  for (const run of runs) {
    if (run.work_item_id) runByWorkItem.set(run.work_item_id, run);
  }
  const agentById = new Map(agents.map((agent) => [agent.id, agent]));
  const machineById = new Map(machines.map((machine) => [machine.id, machine]));
  return items.map((item) => {
    const agent = agentById.get(item.agent_id);
    return describeWork(item, runByWorkItem.get(item.id), agent, agent?.machine_id ? machineById.get(agent.machine_id) : undefined);
  });
}

/**
 * With pending work not yet started, presence shows "waiting" rather than the previous "done".
 * An agent already thinking or working is not overridden by queued items.
 */
export function applyWorkStates(entries: Map<string, PresenceEntry>, states: WorkProgress[]): Map<string, PresenceEntry> {
  const out = new Map(entries);
  for (const state of states) {
    const agentId = state.item.agent_id;
    const current = out.get(agentId);
    if (current && (current.state === "thinking" || current.state === "working")) continue;
    if (state.phase === "working") {
      out.set(agentId, {
        agentId,
        state: "working",
        sequence: current?.sequence ?? 0,
        runId: current?.runId,
        eventType: "work.claimed",
      });
      continue;
    }
    if (state.phase !== "waiting") continue;
    out.set(agentId, {
      agentId,
      state: "waiting",
      sequence: current?.sequence ?? 0,
      runId: current?.runId,
      eventType: "work.waiting",
    });
  }
  return out;
}
