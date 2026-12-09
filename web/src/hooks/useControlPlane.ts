import { useCallback, useEffect, useMemo, useReducer, useRef, useState } from "react";

import { fetchMeta, streamWorkspaceEvents, type ClientConfig, type Meta, type StreamStatus } from "@/lib/api";
import { ApiFailure, isNetworkFailure } from "@/lib/errors";
import { invalidateShared, peekShared, readShared } from "@/lib/resourceCache";
import { clearStoredSession } from "@/lib/session";
import type { StreamFrame } from "@/lib/sse";
import type { EventEnvelope } from "@contracts/event-envelope";

const RECONNECT_DELAY_MS = 2000;
const MAX_EVENTS = 500;

/**
 * Development diagnostics keep the instance they connect to in this browser; product builds always use the address they were built with.
 * Tokens and workspace selection belong to a single instance, so switching instances must clear them together (see `connect`).
 */
const PLANE_KEY = "podgents.controlPlane";

/** Debug session used by the baseline page (dev only); the product path never reads the token here. */
const OVERRIDE_KEY = "podgents.devSession";

interface RuntimeConfig extends ClientConfig {
  source: "env" | "override" | "default";
}

interface ConnectionOverride {
  baseUrl?: string;
  workspaceId?: string;
  token?: string;
}

function readOverride(): ConnectionOverride {
  try {
    const raw = window.localStorage.getItem(OVERRIDE_KEY);
    return raw ? (JSON.parse(raw) as ConnectionOverride) : {};
  } catch {
    return {};
  }
}

/** Normalize a user-supplied control-plane address: strip trailing slashes; empty means same origin as the page. */
export function normalizeBaseUrl(value: string): string {
  return value.trim().replace(/\/+$/, "");
}

function readControlPlaneUrl(): string {
  const env = import.meta.env.VITE_PODGENTS_API_BASE ?? "";
  // Only development builds honor a separately stored instance; the product uses the address it was built with.
  if (!import.meta.env.DEV) return normalizeBaseUrl(env);
  try {
    return normalizeBaseUrl(window.localStorage.getItem(PLANE_KEY) ?? env);
  } catch {
    return normalizeBaseUrl(env);
  }
}

function readRuntimeConfig(): RuntimeConfig {
  const env = import.meta.env;
  const override = readOverride();
  const baseUrl = readControlPlaneUrl();
  const workspaceId = override.workspaceId ?? env.VITE_PODGENTS_WORKSPACE_ID ?? "";
  const token = override.token ?? env.VITE_PODGENTS_TOKEN ?? "";
  const source: RuntimeConfig["source"] = override.workspaceId || override.token ? "override" : baseUrl ? "env" : "default";
  return { baseUrl, workspaceId: workspaceId || undefined, token: token || undefined, source };
}

export function saveRuntimeConfig(override: ConnectionOverride) {
  try {
    window.localStorage.setItem(OVERRIDE_KEY, JSON.stringify(override));
  } catch {
    /* Ignored: applies to this session only */
  }
}

export function clearRuntimeConfig() {
  try {
    window.localStorage.removeItem(OVERRIDE_KEY);
  } catch {
    /* Ignore */
  }
}

interface MetaState {
  meta: Meta | null;
  loading: boolean;
  failure: ApiFailure | null;
}

/** `GET /api/v1/meta`: readable before login; on failure keep the error so it can be shown by stable error code. */
export function useMeta(config: ClientConfig) {
  const [state, setState] = useState<MetaState>({ meta: null, loading: false, failure: null });
  const [reloadKey, setReloadKey] = useState(0);

  useEffect(() => {
    // Several surfaces read the contract on one page (the plane itself and the pages that show
    // instance limits), so share one read per address instead of one per component.
    const key = `meta|${config.baseUrl}`;
    const cached = peekShared<Meta>(key);
    if (cached) {
      setState({ meta: cached.value, loading: false, failure: null });
      return;
    }

    let cancelled = false;
    setState((current) => ({ ...current, loading: true, failure: null }));

    const handle = readShared(key, (signal) => fetchMeta(config, signal));
    handle.promise
      .then((meta) => {
        if (cancelled) return;
        setState({ meta, loading: false, failure: null });
      })
      .catch((error: unknown) => {
        if (cancelled) return;
        setState({ meta: null, loading: false, failure: toFailure(error) });
      });

    return () => {
      cancelled = true;
      handle.release();
    };
  }, [config.baseUrl, reloadKey]);

  const reload = useCallback(() => {
    invalidateShared(`meta|${config.baseUrl}`);
    setReloadKey((value) => value + 1);
  }, [config.baseUrl]);
  return { ...state, reload };
}

interface StreamState {
  status: StreamStatus | "idle";
  events: EventEnvelope[];
  cursor: number;
  heartbeatAt: number | null;
  resetReason: string | null;
  resetCount: number;
  failure: ApiFailure | null;
  attempts: number;
}

type Action =
  | { type: "connect" }
  | { type: "status"; status: StreamStatus; failure?: ApiFailure }
  | { type: "frame"; frame: StreamFrame; trackHeartbeat?: boolean }
  | { type: "reset"; reason: string; latestSequence: number }
  | { type: "offline"; failure: ApiFailure }
  | { type: "stalled" };

const initialState: StreamState = {
  status: "idle",
  events: [],
  cursor: 0,
  heartbeatAt: null,
  resetReason: null,
  resetCount: 0,
  failure: null,
  attempts: 0,
};

function reducer(state: StreamState, action: Action): StreamState {
  switch (action.type) {
    case "connect":
      return {
        ...state,
        status: state.attempts === 0 ? "connecting" : "reconnecting",
        attempts: state.attempts + 1,
        failure: null,
      };
    case "status":
      return { ...state, status: action.status, failure: action.failure ?? (action.status === "open" ? null : state.failure) };
    case "frame": {
      const frame = action.frame;
      if (frame.kind === "heartbeat") {
        // Heartbeats do not advance the business cursor; avoid re-rendering subscribers unless heartbeat timestamps are requested.
        const nextCursor = Math.max(state.cursor, frame.latestSequence);
        if (!action.trackHeartbeat && nextCursor === state.cursor) {
          return state;
        }
        return {
          ...state,
          ...(action.trackHeartbeat ? { heartbeatAt: Date.now() } : {}),
          cursor: nextCursor,
        };
      }
      if (frame.kind === "reset") {
        // Cursor invalid: rebuild the whole page instead of mixing old state with new events.
        return {
          ...state,
          events: [],
          cursor: frame.latestSequence,
          resetReason: frame.reason,
          resetCount: state.resetCount + 1,
          heartbeatAt: Date.now(),
        };
      }
      const envelope = frame.envelope;
      if (envelope.sequence <= state.cursor) {
        // Dedupe by sequence between replay and live to avoid duplicate animations and list entries.
        return state;
      }
      const events = [...state.events, envelope];
      return {
        ...state,
        events: events.length > MAX_EVENTS ? events.slice(events.length - MAX_EVENTS) : events,
        cursor: envelope.sequence,
      };
    }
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
      // Half-open connection: the connection still looks open but no frames arrive for longer than the agreed period.
      // Hand off to the existing reconnect path (status=error → resume with after_sequence after 2s).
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

interface EventStreamOptions {
  /**
   * Stall watchdog timeout (ms). Comes from the instance contract's heartbeat period × count;
   * when the contract does not provide it, pass null (or omit) to disable — do not guess a default heartbeat.
   */
  stallTimeoutMs?: number | null;
  /** Record `heartbeatAt` in React state (only needed by diagnostics views). */
  trackHeartbeat?: boolean;
}

/**
 * SSE read-only link: resumes by `id`, reconnects with the last cursor after a drop.
 * `stream.reset` clears derived state because the server has declared the old cursor unusable.
 *
 * Besides error/closed, when `stallTimeoutMs` is given it also detects "half-open connections":
 * no frames of any kind (event / heartbeat / reset) for several heartbeat periods aborts actively
 * and takes the same reconnect path, so the UI does not keep showing "live" while state silently goes stale.
 */
export function useEventStream(config: ClientConfig, enabled = true, options: EventStreamOptions = {}) {
  const [state, dispatch] = useReducer(reducer, initialState);
  const cursorRef = useRef(0);
  const [retryToken, setRetryToken] = useState(0);
  const lastFrameAtRef = useRef(Date.now());
  const abortRef = useRef<(() => void) | null>(null);
  const stallTimeoutMs = options.stallTimeoutMs ?? null;
  const trackHeartbeat = options.trackHeartbeat === true;
  const trackHeartbeatRef = useRef(trackHeartbeat);
  trackHeartbeatRef.current = trackHeartbeat;

  cursorRef.current = state.cursor;

  useEffect(() => {
    if (!enabled || !config.workspaceId || !config.token) return;

    const controller = new AbortController();
    abortRef.current = () => controller.abort();
    lastFrameAtRef.current = Date.now();

    dispatch({ type: "connect" });

    const run = () => {
      void streamWorkspaceEvents(config, {
        afterSequence: cursorRef.current,
        signal: controller.signal,
        onStatus: (status, failure) => {
          if (controller.signal.aborted) return;
          if (status === "open") lastFrameAtRef.current = Date.now();
          dispatch({ type: "status", status, failure });
        },
        onFrame: (frame) => {
          if (controller.signal.aborted) return;
          lastFrameAtRef.current = Date.now();
          dispatch({ type: "frame", frame, trackHeartbeat: trackHeartbeatRef.current });
        },
        onFailure: (failure) => {
          if (controller.signal.aborted) return;
          dispatch({ type: "offline", failure });
        },
      }).catch((error: unknown) => {
        if (controller.signal.aborted) return;
        dispatch({ type: "offline", failure: toFailure(error) });
      });
    };

    run();

    return () => {
      controller.abort();
      abortRef.current = null;
    };
  }, [config.baseUrl, config.workspaceId, config.token, enabled, retryToken]);

  // Schedule a reconnect when the connection ends abnormally (the run inside the effect above handles status changes).
  useEffect(() => {
    if (state.status !== "error" && state.status !== "closed") return;
    if (!enabled) return;
    const timer = window.setTimeout(() => setRetryToken((value) => value + 1), RECONNECT_DELAY_MS);
    return () => window.clearTimeout(timer);
  }, [state.status, enabled]);

  // Half-open connection watchdog: runs only when open and the contract heartbeat period is known.
  // Any frame refreshes lastFrameAt; on timeout abort the current request and hand off to the reconnect path above.
  useEffect(() => {
    if (!enabled || !stallTimeoutMs || stallTimeoutMs <= 0) return;
    if (state.status !== "open") return;
    const tick = Math.max(500, Math.min(5000, Math.floor(stallTimeoutMs / 3)));
    const timer = window.setInterval(() => {
      if (Date.now() - lastFrameAtRef.current < stallTimeoutMs) return;
      abortRef.current?.();
      dispatch({ type: "stalled" });
    }, tick);
    return () => window.clearInterval(timer);
  }, [enabled, stallTimeoutMs, state.status]);

  const retry = useCallback(() => setRetryToken((value) => value + 1), []);
  return useMemo(() => ({ ...state, retry }), [state, retry]);
}

function toFailure(error: unknown): ApiFailure {
  if (error instanceof ApiFailure) return error;
  if (isNetworkFailure(error)) {
    return new ApiFailure({
      code: "unavailable",
      message_key: "error.unavailable",
      retryable: true,
      schema_version: "v1",
      details: {},
    });
  }
  return new ApiFailure({
    code: "internal_error",
    message_key: "error.internal_error",
    retryable: true,
    schema_version: "v1",
    details: {},
  });
}

interface ControlPlane {
  config: ClientConfig;
  meta: ReturnType<typeof useMeta>;
  stream: ReturnType<typeof useEventStream>;
  /** Current instance address (empty string means same origin as the page). */
  baseUrl: string;
  /**
   * Connect to another control plane. Same origin (including same-origin path prefix) switches in-page and probes meta first;
   * cross-origin opens the target instance's web directly, letting the browser isolate storage and tokens by origin.
   * Both paths clear the current instance's session and workspace selection first.
   */
  connect: (url: string) => Promise<void>;
  /** Restore same origin with the page. */
  reset: () => void;
}

/** Whether the target shares the page's origin (cross-origin storage must be isolated by the browser per origin). */
export function isSameOriginTarget(url: string, origin = window.location.origin): boolean {
  try {
    return new URL(url || origin, origin).origin === origin;
  } catch {
    return false;
  }
}

export function useControlPlane(enabled = true): ControlPlane {
  const [baseUrl, setBaseUrl] = useState(() => readControlPlaneUrl());
  const dev = useMemo(() => readRuntimeConfig(), []);
  const config = useMemo(
    () => ({ baseUrl, workspaceId: dev.workspaceId, token: dev.token }),
    [baseUrl, dev.workspaceId, dev.token],
  );
  const meta = useMeta({ baseUrl });
  const stream = useEventStream(config, enabled, { trackHeartbeat: true });

  const connect = useCallback(
    async (url: string) => {
      const next = normalizeBaseUrl(url);
      if (isSameOriginTarget(next)) {
        // Same origin: probe instance availability first; on failure keep the input and do not switch.
        await fetchMeta({ baseUrl: next });
        // The new instance doesn't know the old instance's token or workspace; clear first, then switch, to avoid requests with the wrong identity.
        clearStoredSession();
        clearRuntimeConfig();
        try {
          if (next) window.localStorage.setItem(PLANE_KEY, next);
          else window.localStorage.removeItem(PLANE_KEY);
        } catch {
          /* Private mode: applies to this session only */
        }
        setBaseUrl(next);
        return;
      }
      // Cross-origin: the browser isolates localStorage/sessionStorage and cookies by origin,
      // so opening the target instance's own web is enough; cross-origin reads of its API are neither needed nor appropriate.
      clearStoredSession();
      clearRuntimeConfig();
      try {
        window.localStorage.removeItem(PLANE_KEY);
      } catch {
        /* Ignore */
      }
      window.location.assign(next);
    },
    [],
  );

  const reset = useCallback(() => {
    clearStoredSession();
    clearRuntimeConfig();
    try {
      window.localStorage.removeItem(PLANE_KEY);
    } catch {
      /* Ignore */
    }
    setBaseUrl(normalizeBaseUrl(import.meta.env.VITE_PODGENTS_API_BASE ?? ""));
  }, []);

  return { config, meta, stream, baseUrl, connect, reset };
}

export type Plane = ReturnType<typeof useControlPlane>;
