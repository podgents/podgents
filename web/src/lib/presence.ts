import type { AnyEventEnvelope } from "@contracts/event-payload-map";
import type { EventEnvelope } from "@contracts/event-envelope";
import presenceMap from "@contracts-json/animation/v1/presence-map.json";
import type { GentAnimation, GentExpression } from "@/components/gent/geometry";

export type PresenceState = "idle" | "waiting" | "thinking" | "working" | "silent" | "done" | "error";
export const PRESENCE_STATES = presenceMap.presence_states as PresenceState[];
export const PRESENCE_PRIORITY = Object.fromEntries((presenceMap.priority as PresenceState[]).map((s, i) => [s, i])) as Record<PresenceState, number>;
interface EnterCondition { event: string; phase?: string; reply?: boolean; outcome?: string }
interface PresenceRule { state: PresenceState; labelKey: string; iconKey: string; animationId: string; animations: GentAnimation; expression: GentExpression; enterOn: EnterCondition[] }
export interface PresenceEntry { agentId: string; state: PresenceState; sequence: number; runId?: string; eventType: string }

const VISUALS: Record<PresenceState, readonly [GentExpression, GentAnimation]> = {
  idle: ["idle", ""], waiting: ["sleepy", "waiting"], thinking: ["thinking", "thinking"],
  working: ["working", "working"], done: ["happy", "done"], silent: ["calm", ""], error: ["error", "error"],
};
export const PRESENCE_RULES = Object.fromEntries(presenceMap.rules.map((r) => {
  const s = r.state as PresenceState, [expression, animations] = VISUALS[s];
  return [s, { state: s, labelKey: r.label_key, iconKey: r.icon_key, animationId: r.animation_id, animations, expression, enterOn: (r.enter_on ?? []) as EnterCondition[] }];
})) as Record<PresenceState, PresenceRule>;

const RULES_BY_EVENT = new Map<string, { state: PresenceState; cond: EnterCondition }[]>();
for (const state of [...PRESENCE_STATES].sort((a, b) => PRESENCE_PRIORITY[b] - PRESENCE_PRIORITY[a])) {
  for (const cond of PRESENCE_RULES[state].enterOn) (RULES_BY_EVENT.get(cond.event) ?? RULES_BY_EVENT.set(cond.event, []).get(cond.event)!).push({ state, cond });
}

const narrow = (e: EventEnvelope) => e as unknown as AnyEventEnvelope;
const matches = (e: EventEnvelope, cond: EnterCondition) => {
  const p = (e.payload ?? {}) as Record<string, unknown>;
  return (["phase", "reply", "outcome"] as const).every((k) =>
    cond[k] === undefined || (p[k] !== undefined ? p[k] : k === "outcome" && e.type === "run.succeeded" ? "replied" : undefined) === cond[k],
  );
};

export function transitionFor(envelope: EventEnvelope): { state: PresenceState; agentId?: string; runId?: string } | null {
  const hit = RULES_BY_EVENT.get(envelope.type)?.find(({ cond }) => matches(envelope, cond));
  if (!hit) return null;
  const s = narrow(envelope).subject ?? {};
  return { state: hit.state, agentId: s.agent_id, runId: s.run_id };
}

export function derivePresence(events: readonly EventEnvelope[]) {
  const agents = new Map<string, PresenceEntry>(), runs = new Map<string, string>();
  let sequence = 0;
  for (const e of events) {
    if (e.sequence > sequence) sequence = e.sequence;
    const s = e.subject ?? {};
    if (s.run_id && s.agent_id) runs.set(s.run_id, s.agent_id);
    const t = transitionFor(e);
    const runId = t?.runId ?? s.run_id, agentId = t ? (t.agentId ?? (runId ? runs.get(runId) : undefined)) : undefined;
    if (!t || !agentId) continue;
    const cur = agents.get(agentId);
    if (cur && (cur.sequence > e.sequence || (cur.sequence === e.sequence && PRESENCE_PRIORITY[cur.state] >= PRESENCE_PRIORITY[t.state]))) continue;
    agents.set(agentId, { agentId, state: t.state, sequence: e.sequence, runId, eventType: e.type });
  }
  return { agents, runs, sequence };
}

interface RoundView { roundId: string; mode: "directed" | "free"; status: "open" | "ended"; silent: boolean; sequence: number }
export function deriveRound(events: readonly EventEnvelope[]): RoundView | null {
  let round = null as RoundView | null;
  for (const envelope of events) {
    const e = narrow(envelope), roundId = e.subject?.round_id;
    if (!roundId) continue;
    if (e.type === "round.opened") { round = { roundId, mode: e.payload.mode, status: "open", silent: false, sequence: e.sequence }; continue; }
    if (e.type === "round.ended") { round = round?.roundId === roundId ? { ...round, status: "ended", sequence: envelope.sequence } : { roundId, mode: "free", status: "ended", silent: false, sequence: envelope.sequence }; continue; }
    if (e.type === "round.silent" && round?.roundId === roundId) round = { ...round, silent: true, sequence: envelope.sequence };
  }
  return round;
}

interface MessageView { messageId: string; status: "pending" | "delivered" | "processed" | "failed"; replied?: boolean; agentId?: string; sequence: number }
const MSG_STATUS: Record<string, MessageView["status"]> = { "message.created": "pending", "message.delivered": "delivered", "message.failed": "pending" };
export function deriveMessages(events: readonly EventEnvelope[]): Map<string, MessageView> {
  const messages = new Map<string, MessageView>();
  for (const envelope of events) {
    const e = narrow(envelope), messageId = e.subject?.message_id;
    if (!messageId) continue;
    if (e.type === "message.processed") messages.set(messageId, { messageId, status: "processed", replied: e.payload.reply, agentId: e.subject?.agent_id, sequence: e.sequence });
    else if (MSG_STATUS[e.type]) messages.set(messageId, { messageId, status: MSG_STATUS[e.type]!, ...(e.type === "message.created" ? {} : { agentId: e.subject?.agent_id }), sequence: e.sequence });
  }
  return messages;
}
