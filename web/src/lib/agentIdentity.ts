import { AGENT_TINT, type GentWho } from "@/components/gent/geometry";

const ORDER: GentWho[] = ["atlas", "pixel", "forge", "beacon", "quill"];

export function agentWho(id: string): GentWho {
  if (!id) return "gent";
  let h = 0;
  for (let i = 0; i < id.length; i++) h = (h * 31 + id.charCodeAt(i)) % 100000;
  return ORDER[h % ORDER.length] ?? "gent";
}

export const agentTint = (id: string): string => AGENT_TINT[agentWho(id)];
