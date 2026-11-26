/**
 * The topic a person had open, per workspace, kept on this machine.
 *
 * Entering the topics section through its plain entry (`#/topics`) reopens that
 * conversation instead of the newest one, so leaving the section and coming back
 * never loses the reader's place. Read marks and manual ordering are stored the
 * same way: a per-person choice, not workspace data.
 */
const PREFIX = "podgents.lastTopic";

function keyOf(scope: string): string {
  return `${PREFIX}:${scope}`;
}

/** Remembered topic id for a `workspace:user` scope; null on a first visit or unreadable storage. */
export function readLastTopic(scope: string): string | null {
  try {
    return window.localStorage.getItem(keyOf(scope)) ?? null;
  } catch {
    return null;
  }
}

/** Remembers the open topic; writing the same id again is a no-op. */
export function rememberLastTopic(scope: string, topicId: string): void {
  try {
    if (window.localStorage.getItem(keyOf(scope)) === topicId) return;
    window.localStorage.setItem(keyOf(scope), topicId);
  } catch {
    /* Private mode or quota exceeded: the choice lasts for this session only */
  }
}

/** Drops the remembered topic, e.g. once it no longer exists or was archived. */
export function forgetLastTopic(scope: string): void {
  try {
    window.localStorage.removeItem(keyOf(scope));
  } catch {
    /* Nothing to clear when storage is unavailable */
  }
}
