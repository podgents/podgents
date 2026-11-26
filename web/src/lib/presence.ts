import type { AnyEventEnvelope } from "@contracts/event-payload-map";
import type { EventEnvelope } from "@contracts/event-envelope";

import presenceMap from "@contracts-json/animation/v1/presence-map.json";
import type { GentAnimation, GentExpression } from "@/components/gent/geometry";

/**
 * Derives UI state from events.
 *
 * Source of truth: `contracts/animation/v1/presence-map.json` (entry conditions and priority)
 * and `docs/ARCHITECTURE.md` for messages and rounds. The UI mirrors no server state machine.
 *
 * There is no second rule set: the structured `enter_on` conditions (`event` with `phase`, `reply` or `outcome`)
 * and `priority` come straight from the contract. `run.*` events carry `subject.agent_id`;
 * a run_id fallback remains for catch-up windows that start mid-stream.
 */

export type PresenceState = "idle" | "waiting" | "thinking" | "working" | "silent" | "done" | "error";

export const PRESENCE_STATES = presenceMap.presence_states as PresenceState[];

/** Contract priority: the higher one wins so presence never flaps. */
export const PRESENCE_PRIORITY = Object.fromEntries(
  (presenceMap.priority as PresenceState[]).map((state, index) => [state, index]),
) as Record<PresenceState, number>;

interface EnterCondition {
  event: string;
  phase?: string;
  reply?: boolean;
  outcome?: string;
}

interface PresenceRule {
  state: PresenceState;
  labelKey: string;
  iconKey: string;
  /** `animation_id` from the presence map, e.g. `gent.thinking`. */
  animationId: string;
  /** Animation class suffix for the Gent component. */
  animations: GentAnimation;
  expression: GentExpression;
  /** Contract entry conditions, matched on event type and payload fields. */
  enterOn: EnterCondition[];
}

const EXPRESSION_BY_STATE: Record<PresenceState, GentExpression> = {
  idle: "idle",
  waiting: "sleepy",
  thinking: "thinking",
  working: "working",
  done: "happy",
  silent: "calm",
  error: "error",
};

const ANIMATION_BY_STATE: Record<PresenceState, GentAnimation> = {
  idle: "",
  waiting: "waiting",
  thinking: "thinking",
  working: "working",
  done: "done",
  silent: "",
  error: "error",
};

/**
 * Presence state to label key, badge, face, animation and entry conditions (all from the presence map).
 * `animation_id` looks like `gent.thinking`; the text after the prefix is the animation suffix.
 */
export const PRESENCE_RULES: Record<PresenceState, PresenceRule> = Object.fromEntries(
  presenceMap.rules.map((rule) => {
    const state = rule.state as PresenceState;
    return [
      state,
      {
        state,
        labelKey: rule.label_key,
        iconKey: rule.icon_key,
        animationId: rule.animation_id,
        animations: ANIMATION_BY_STATE[state],
        expression: EXPRESSION_BY_STATE[state],
        enterOn: (rule.enter_on ?? []) as EnterCondition[],
      } satisfies PresenceRule,
    ];
  }),
) as Record<PresenceState, PresenceRule>;

export interface PresenceEntry {
  agentId: string;
  state: PresenceState;
  /** Sequence of the event that produced the state, for newer-wins and reconnect de-duplication. */
  sequence: number;
  runId?: string;
  /** Event type that produced the state, for checking against the contract. */
  eventType: string;
}

interface PresenceSnapshot {
  /** agent id to presence state */
  agents: Map<string, PresenceEntry>;
  /** run id to agent id, from run events that carry one */
  runs: Map<string, string>;
  /** Sequence of the last event that affected presence */
  sequence: number;
}

/**
 * Incoming SSE events narrow on `type` to `EventPayloadByType`.
 * This is the only entry point that decodes contract events.
 */
function narrow(envelope: EventEnvelope): AnyEventEnvelope {
  return envelope as unknown as AnyEventEnvelope;
}

interface Transition {
  state: PresenceState;
  agentId?: string;
  runId?: string;
}

/**
 * In the contract `run.succeeded` always means `outcome=replied`; no visible reply uses `run.no_reply`.
 * When the payload omits it, fill in the contract meaning instead of reinterpreting.
 */
function payloadValue(envelope: EventEnvelope, key: string): unknown {
  const payload = (envelope.payload ?? {}) as Record<string, unknown>;
  const value = payload[key];
  if (value !== undefined) return value;
  if (key === "outcome" && envelope.type === "run.succeeded") return "replied";
  return undefined;
}

function matchesCondition(envelope: EventEnvelope, condition: EnterCondition): boolean {
  if (condition.event !== envelope.type) return false;
  for (const key of ["phase", "reply", "outcome"] as const) {
    const expected = condition[key];
    if (expected === undefined) continue;
    if (payloadValue(envelope, key) !== expected) return false;
  }
  return true;
}

/**
 * One event to one transition; null means the event does not affect presence.
 * When several states match, the higher contract `priority` wins.
 */
export function transitionFor(envelope: EventEnvelope): Transition | null {
  const event = narrow(envelope);
  const subject = event.subject ?? {};
  const agentId = subject.agent_id;
  const runId = subject.run_id;

  let best: PresenceState | null = null;
  for (const state of PRESENCE_STATES) {
    const rule = PRESENCE_RULES[state];
    if (!rule.enterOn.some((condition) => matchesCondition(envelope, condition))) continue;
    if (best === null || PRESENCE_PRIORITY[state] > PRESENCE_PRIORITY[best]) best = state;
  }

  return best ? { state: best, agentId, runId } : null;
}

/**
 * Derives presence in event order: newer events win, equal sequences fall back to priority.
 * Callers pass the full sequence (catch-up plus live), not just increments.
 */
export function derivePresence(events: readonly EventEnvelope[]): PresenceSnapshot {
  const agents = new Map<string, PresenceEntry>();
  const runs = new Map<string, string>();
  let sequence = 0;

  for (const envelope of events) {
    if (envelope.sequence > sequence) sequence = envelope.sequence;
    const subject = envelope.subject ?? {};

    // Build run to agent links from run events that carry agent_id; later events inherit them.
    if (subject.run_id && subject.agent_id) {
      runs.set(subject.run_id, subject.agent_id);
    }

    const transition = transitionFor(envelope);
    if (!transition) continue;

    const runId = transition.runId ?? subject.run_id;
    const agentId = transition.agentId ?? (runId ? runs.get(runId) : undefined);
    if (!agentId) continue;

    const current = agents.get(agentId);
    if (current && current.sequence > envelope.sequence) continue;
    if (
      current &&
      current.sequence === envelope.sequence &&
      PRESENCE_PRIORITY[current.state] >= PRESENCE_PRIORITY[transition.state]
    ) {
      continue;
    }

    agents.set(agentId, {
      agentId,
      state: transition.state,
      sequence: envelope.sequence,
      runId,
      eventType: envelope.type,
    });
  }

  return { agents, runs, sequence };
}

type RoundStatus = "open" | "ended";

interface RoundView {
  roundId: string;
  mode: "directed" | "free";
  status: RoundStatus;
  /** Round silence comes from `round.silent`, never from a timer. */
  silent: boolean;
  sequence: number;
}

/** Round view: opened to open, ended to terminal ended; `round.silent` only sets silence. */
export function deriveRound(events: readonly EventEnvelope[]): RoundView | null {
  let round: RoundView | null = null;

  for (const envelope of events) {
    const event = narrow(envelope);
    const subject = event.subject ?? {};
    if (!subject.round_id) continue;

    if (event.type === "round.opened") {
      round = {
        roundId: subject.round_id,
        mode: event.payload.mode,
        status: "open",
        silent: false,
        sequence: event.sequence,
      };
      continue;
    }
    if (event.type === "round.ended") {
      if (!round || round.roundId !== subject.round_id) {
        round = { roundId: subject.round_id, mode: "free", status: "ended", silent: false, sequence: envelope.sequence };
      } else {
        round = { ...round, status: "ended", sequence: envelope.sequence };
      }
      continue;
    }
    if (event.type === "round.silent") {
      if (round && round.roundId === subject.round_id) {
        round = { ...round, silent: true, sequence: envelope.sequence };
      }
    }
  }

  return round;
}

type MessageStatus = "pending" | "delivered" | "processed" | "failed";

interface MessageView {
  messageId: string;
  status: MessageStatus;
  /** Whether an agent actually processed the message and replied. */
  replied?: boolean;
  agentId?: string;
  sequence: number;
}

/**
 * Message state: pending to delivered to processed; a failure returns to pending.
 * Delivery is not completion and processed is not the end of the round.
 */
export function deriveMessages(events: readonly EventEnvelope[]): Map<string, MessageView> {
  const messages = new Map<string, MessageView>();

  for (const envelope of events) {
    const event = narrow(envelope);
    const subject = event.subject ?? {};
    const messageId = subject.message_id;
    if (!messageId) continue;

    switch (event.type) {
      case "message.created":
        messages.set(messageId, { messageId, status: "pending", sequence: event.sequence });
        break;
      case "message.delivered":
        messages.set(messageId, { messageId, status: "delivered", agentId: subject.agent_id, sequence: event.sequence });
        break;
      case "message.processed":
        messages.set(messageId, {
          messageId,
          status: "processed",
          replied: event.payload.reply,
          agentId: subject.agent_id,
          sequence: event.sequence,
        });
        break;
      case "message.failed":
        messages.set(messageId, { messageId, status: "pending", agentId: subject.agent_id, sequence: event.sequence });
        break;
      default:
        break;
    }
  }

  return messages;
}
