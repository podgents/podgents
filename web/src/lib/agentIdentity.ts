import { AGENT_TINT, type GentWho } from "@/components/gent/geometry";

/**
 * Production agents have no fixed family identity like the prototypes: names
 * and counts are user-created. Assign a tint and accessory deterministically
 * from the agent id so agents are distinguishable in lists; the same agent
 * keeps the same appearance across refreshes and pagination, without randomness.
 */

const ORDER: GentWho[] = ["atlas", "pixel", "forge", "beacon", "quill"];

function hash(value: string): number {
  let result = 0;
  for (let index = 0; index < value.length; index += 1) {
    result = (result * 31 + value.charCodeAt(index)) % 100000;
  }
  return result;
}

export function agentWho(id: string): GentWho {
  if (!id) return "gent";
  return ORDER[hash(id) % ORDER.length] ?? "gent";
}

export function agentTint(id: string): string {
  return AGENT_TINT[agentWho(id)];
}