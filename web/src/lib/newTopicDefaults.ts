import type { ParticipantKind, TopicMode, TopicVisibility } from "./conversation";

/** Remembered new-topic values: participants, speaking mode and visibility from the last create. */
export interface NewTopicDefaults {
  visibility: TopicVisibility;
  mode: TopicMode;
  participants: Array<{ kind: ParticipantKind; id: string }>;
}

const KEY_PREFIX = "podgents.newTopicDefaults.";

/** localStorage throws in private mode or at quota, so the form still works without remembering. */
function storage(): Storage | null {
  try {
    return typeof window === "undefined" ? null : window.localStorage;
  } catch {
    return null;
  }
}

function isParticipant(value: unknown): value is { kind: ParticipantKind; id: string } {
  if (typeof value !== "object" || value === null) return false;
  const item = value as { kind?: unknown; id?: unknown };
  return (item.kind === "user" || item.kind === "agent") && typeof item.id === "string" && item.id !== "";
}

/** Reads the remembered values; an unknown shape counts as nothing remembered. */
export function readNewTopicDefaults(workspaceId: string | null | undefined): NewTopicDefaults | null {
  const store = storage();
  if (!store || !workspaceId) return null;
  let parsed: unknown;
  try {
    const raw = store.getItem(KEY_PREFIX + workspaceId);
    if (!raw) return null;
    parsed = JSON.parse(raw);
  } catch {
    return null;
  }
  if (typeof parsed !== "object" || parsed === null) return null;
  const draft = parsed as { visibility?: unknown; mode?: unknown; participants?: unknown };
  if (draft.visibility !== "public" && draft.visibility !== "private") return null;
  if (draft.mode !== "directed" && draft.mode !== "free") return null;
  if (!Array.isArray(draft.participants)) return null;
  return {
    visibility: draft.visibility,
    mode: draft.mode,
    participants: draft.participants.filter(isParticipant),
  };
}

export function writeNewTopicDefaults(workspaceId: string | null | undefined, draft: NewTopicDefaults): void {
  const store = storage();
  if (!store || !workspaceId) return;
  try {
    store.setItem(KEY_PREFIX + workspaceId, JSON.stringify(draft));
  } catch {
    // Quota or private mode: failing to remember does not affect creation.
  }
}
