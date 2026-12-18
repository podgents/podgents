import type { ParticipantKind, TopicMode, TopicVisibility } from "./conversation";
import { readJson, writeJson } from "./storage";

export interface NewTopicDefaults { visibility: TopicVisibility; mode: TopicMode; participants: { kind: ParticipantKind; id: string }[] }
const KEY_PREFIX = "podgents.newTopicDefaults.";

export function readNewTopicDefaults(ws?: string | null): NewTopicDefaults | null {
  const d = ws ? readJson<{ visibility?: unknown; mode?: unknown; participants?: unknown }>(KEY_PREFIX + ws) : null;
  if (!d || typeof d !== "object" || (d.visibility !== "public" && d.visibility !== "private") || (d.mode !== "directed" && d.mode !== "free") || !Array.isArray(d.participants)) return null;
  return {
    visibility: d.visibility, mode: d.mode,
    participants: d.participants.filter((v): v is { kind: ParticipantKind; id: string } => Boolean(v && typeof v === "object" && ((v as { kind?: unknown }).kind === "user" || (v as { kind?: unknown }).kind === "agent") && typeof (v as { id?: unknown }).id === "string" && (v as { id: string }).id)),
  };
}
export const writeNewTopicDefaults = (ws: string | null | undefined, draft: NewTopicDefaults) => { if (ws) writeJson(KEY_PREFIX + ws, draft); };
