export const STALL_HEARTBEAT_PERIODS = 3;

export function eventStreamHeartbeatSeconds(meta: { limits?: unknown } | null | undefined): number | null {
  const limits = meta?.limits;
  if (!limits || typeof limits !== "object") return null;
  const v = (limits as Record<string, unknown>).event_stream_heartbeat_seconds;
  return typeof v === "number" && Number.isFinite(v) && v > 0 ? v : null;
}

export function eventStreamStallTimeoutMs(meta: { limits?: unknown } | null | undefined, periods: number = STALL_HEARTBEAT_PERIODS): number | null {
  const seconds = eventStreamHeartbeatSeconds(meta);
  if (seconds === null) return null;
  const safe = Number.isFinite(periods) && periods > 0 ? periods : STALL_HEARTBEAT_PERIODS;
  return Math.round(seconds * 1000 * safe);
}
