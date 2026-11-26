/**
 * Event stream health: reads the heartbeat period from instance metadata and derives the stall watchdog.
 *
 * The server sends `heartbeat` frames every `EventStreamHeartbeat` (20s by default), but the period
 * is never hard-coded on the client:
 * - with `limits.event_stream_heartbeat_seconds` present, a stall means several periods without a frame,
 *   counting events, heartbeats and resets alike;
 * - without it the watchdog returns `null` instead of guessing 20s,
 *   so a half-open connection is neither misjudged nor missed.
 */

interface MetaLimitsLike {
  limits?: unknown;
}

/** Contract field name; the unit is in the key, like `run_heartbeat_timeout_seconds`. */
const STREAM_HEARTBEAT_LIMIT_KEY = "event_stream_heartbeat_seconds";

/** Periods without a frame before a stall is declared (3 absorbs jitter). */
export const STALL_HEARTBEAT_PERIODS = 3;

function readPositiveNumber(source: unknown, key: string): number | null {
  if (!source || typeof source !== "object") return null;
  const value = (source as Record<string, unknown>)[key];
  if (typeof value !== "number" || !Number.isFinite(value) || value <= 0) return null;
  return value;
}

/** Event stream heartbeat period in seconds, or null when absent or invalid. */
export function eventStreamHeartbeatSeconds(meta: MetaLimitsLike | null | undefined): number | null {
  return readPositiveNumber(meta?.limits, STREAM_HEARTBEAT_LIMIT_KEY);
}

/** Stall watchdog timeout in milliseconds, or null when no heartbeat period is known. */
export function eventStreamStallTimeoutMs(
  meta: MetaLimitsLike | null | undefined,
  periods: number = STALL_HEARTBEAT_PERIODS,
): number | null {
  const seconds = eventStreamHeartbeatSeconds(meta);
  if (seconds === null) return null;
  const safePeriods = Number.isFinite(periods) && periods > 0 ? periods : STALL_HEARTBEAT_PERIODS;
  return Math.round(seconds * 1000 * safePeriods);
}
