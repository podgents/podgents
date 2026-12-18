import type { Agent, Machine } from "@/lib/catalog";
import type { Run, WorkItem } from "@/lib/conversation";
import type { MessageKey } from "@/lib/messages";
import type { PresenceEntry } from "@/lib/presence";

export type WorkPhase = "waiting" | "working" | "processed" | "failed" | "cancelled";
export interface WorkProgress { item: WorkItem; phase: WorkPhase; reasonKey: MessageKey; machineId?: string }

const WAIT_KEY: Record<string, MessageKey> = { machine_offline: "chat.wait.machine_offline", tool_not_installed: "chat.wait.tool_not_installed", tool_not_authenticated: "chat.wait.tool_not_authenticated", tool_version_unsupported: "chat.wait.tool_version_unsupported", reconciling: "chat.wait.reconciling", capacity: "chat.wait.capacity" };
const LOCAL_KEY: Record<string, MessageKey> = { local_runtime_unavailable: "chat.wait.local_unavailable", local_runtime_offline: "chat.wait.local_offline", tool_not_installed: "chat.wait.tool_not_installed", tool_version_unsupported: "chat.wait.tool_version_unsupported", model_service_unconfigured: "chat.wait.unknown", model_unavailable: "chat.wait.unknown" };
const BLOCKER_KEY: Record<string, MessageKey> = { machine_not_registered: "chat.wait.machine_missing", machine_revoked: "chat.wait.machine_revoked", tool_not_installed: "chat.wait.tool_not_installed", tool_version_unsupported: "chat.wait.tool_version_unsupported" };
const machineReason = (m?: Machine): MessageKey => !m ? "chat.wait.machine_missing" : m.registrations?.some((r) => r.state === "revoked") ? "chat.wait.machine_revoked" : m.daemon_state === "offline" ? "chat.wait.machine_offline" : m.daemon_state === "unknown" ? "chat.wait.machine_missing" : "chat.wait.capacity";

export function describeWork(item: WorkItem, run?: Run, agent?: Agent, machine?: Machine): WorkProgress {
  if (item.state === "cancelled") return { item, phase: "cancelled", reasonKey: "chat.wait.unknown" };
  if (item.state === "completed") return { item, phase: item.outcome === "failed" ? "failed" : "processed", reasonKey: "chat.wait.unknown" };
  if (run && (run.state === "leased" || run.state === "running")) return { item, phase: "working", reasonKey: "chat.wait.unknown" };
  if (run) return { item, phase: "waiting", reasonKey: run.state === "waiting" ? (WAIT_KEY[run.waiting_reason ?? ""] ?? "chat.wait.unknown") : "chat.wait.capacity", machineId: run.machine_id };
  if (agent && !agent.enabled) return { item, phase: "waiting", reasonKey: "chat.wait.agent_disabled" };
  const blocker = agent?.runtime?.blockers?.[0]?.reason ?? "";
  if (agent?.runtime_kind === "local") return { item, phase: "waiting", reasonKey: LOCAL_KEY[blocker] ?? "chat.wait.capacity" };
  if (agent && !machine) return { item, phase: "waiting", reasonKey: "chat.wait.machine_missing" };
  const rk = machineReason(machine);
  return { item, phase: "waiting", machineId: machine?.id, reasonKey: rk === "chat.wait.capacity" && agent?.runtime?.blockers?.length ? (BLOCKER_KEY[blocker] ?? "chat.wait.unknown") : rk };
}
export function describeWorkItems(items: WorkItem[], runs: Run[], agents: Agent[], machines: Machine[]): WorkProgress[] {
  const runByItem = new Map(runs.filter((r) => r.work_item_id).map((r) => [r.work_item_id!, r])), agentById = new Map(agents.map((a) => [a.id, a])), machineById = new Map(machines.map((m) => [m.id, m]));
  return items.map((item) => { const a = agentById.get(item.agent_id); return describeWork(item, runByItem.get(item.id), a, a?.machine_id ? machineById.get(a.machine_id) : undefined); });
}
export function applyWorkStates(entries: Map<string, PresenceEntry>, states: WorkProgress[]): Map<string, PresenceEntry> {
  const out = new Map(entries);
  for (const s of states) {
    const id = s.item.agent_id, cur = out.get(id);
    if ((cur && (cur.state === "thinking" || cur.state === "working")) || (s.phase !== "working" && s.phase !== "waiting")) continue;
    out.set(id, { agentId: id, state: s.phase, sequence: cur?.sequence ?? 0, runId: cur?.runId, eventType: s.phase === "working" ? "work.claimed" : "work.waiting" });
  }
  return out;
}
