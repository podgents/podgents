import type { StreamStatus } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import type { StreamFrame } from "@/lib/sse";
import type { EventEnvelope } from "@contracts/event-envelope";

export const MAX_STREAM_EVENTS = 500;

export interface StreamState {
  status: StreamStatus | "idle";
  events: EventEnvelope[];
  cursor: number;
  heartbeatAt: number | null;
  resetReason: string | null;
  resetCount: number;
  failure: ApiFailure | null;
  attempts: number;
}

export type StreamAction =
  | { type: "connect" }
  | { type: "status"; status: StreamStatus; failure?: ApiFailure }
  | { type: "frame"; frame: StreamFrame; trackHeartbeat?: boolean }
  | { type: "frames"; frames: readonly StreamFrame[]; trackHeartbeat?: boolean }
  | { type: "reset"; reason: string; latestSequence: number }
  | { type: "offline"; failure: ApiFailure }
  | { type: "stalled" };

export const initialStreamState: StreamState = {
  status: "idle",
  events: [],
  cursor: 0,
  heartbeatAt: null,
  resetReason: null,
  resetCount: 0,
  failure: null,
  attempts: 0,
};

/**
 * Applies a batch of SSE stream frames in order with at most one event-array allocation.
 * Returns the original state reference when no observable field changes.
 */
export function applyStreamFrames(
  state: StreamState,
  frames: readonly StreamFrame[],
  trackHeartbeat = false,
): StreamState {
  if (frames.length === 0) return state;

  let cursor = state.cursor;
  let heartbeatAt = state.heartbeatAt;
  let resetReason = state.resetReason;
  let resetCount = state.resetCount;
  let cleared = false;
  let appended: EventEnvelope[] | null = null;
  let changed = false;

  for (let i = 0; i < frames.length; i += 1) {
    const frame = frames[i]!;
    if (frame.kind === "heartbeat") {
      // Heartbeats do not advance the business cursor; avoid re-rendering subscribers unless heartbeat timestamps are requested.
      const nextCursor = Math.max(cursor, frame.latestSequence);
      if (nextCursor !== cursor) {
        cursor = nextCursor;
        changed = true;
      }
      if (trackHeartbeat) {
        heartbeatAt = Date.now();
        changed = true;
      }
      continue;
    }

    if (frame.kind === "reset") {
      // Cursor invalid: rebuild the whole page instead of mixing old state with new events.
      cleared = true;
      appended = null;
      cursor = frame.latestSequence;
      resetReason = frame.reason;
      resetCount += 1;
      heartbeatAt = Date.now();
      changed = true;
      continue;
    }

    const envelope = frame.envelope;
    if (envelope.sequence <= cursor) {
      // Dedupe by sequence between replay and live to avoid duplicate animations and list entries.
      continue;
    }
    if (!appended) appended = [];
    appended.push(envelope);
    cursor = envelope.sequence;
    changed = true;
  }

  if (!changed) return state;

  let events = state.events;
  if (cleared) {
    events = appended
      ? appended.length > MAX_STREAM_EVENTS
        ? appended.slice(appended.length - MAX_STREAM_EVENTS)
        : appended
      : [];
  } else if (appended) {
    const total = state.events.length + appended.length;
    if (total > MAX_STREAM_EVENTS) {
      const drop = total - MAX_STREAM_EVENTS;
      events =
        drop >= state.events.length
          ? appended.slice(drop - state.events.length)
          : [...state.events.slice(drop), ...appended];
    } else {
      events = [...state.events, ...appended];
    }
  }

  return {
    ...state,
    events,
    cursor,
    heartbeatAt,
    resetReason,
    resetCount,
  };
}

export function streamReducer(state: StreamState, action: StreamAction): StreamState {
  switch (action.type) {
    case "connect":
      return {
        ...state,
        status: state.attempts === 0 ? "connecting" : "reconnecting",
        attempts: state.attempts + 1,
        failure: null,
      };
    case "status":
      return {
        ...state,
        status: action.status,
        failure: action.failure ?? (action.status === "open" ? null : state.failure),
      };
    case "frame":
      return applyStreamFrames(state, [action.frame], action.trackHeartbeat === true);
    case "frames":
      return applyStreamFrames(state, action.frames, action.trackHeartbeat === true);
    case "reset":
      return {
        ...state,
        events: [],
        cursor: action.latestSequence,
        resetReason: action.reason,
        resetCount: state.resetCount + 1,
      };
    case "offline":
      return { ...state, status: "error", failure: action.failure };
    case "stalled":
      // Half-open connection: no frames arrived within the stall timeout; hand off to reconnect.
      return {
        ...state,
        status: "error",
        failure: new ApiFailure({
          code: "unavailable",
          message_key: "error.unavailable",
          retryable: true,
          schema_version: "v1",
          details: { reason: "stream_stalled" },
        }),
      };
    default:
      return state;
  }
}
