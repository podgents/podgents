import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { EventEnvelope } from "@contracts/event-envelope";
import { fetchMeta, streamWorkspaceEvents, type ClientConfig, type Meta, type StreamStatus } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { clearStoredSession } from "@/lib/session";
import type { StreamFrame } from "@/lib/sse";
import { readStorage, removeStorage, writeStorage } from "@/lib/storage";
import { createSseBatcher } from "./sseBatcher";
import { toApiFailure, useResource } from "./useResourceCore";

const lsGet = (k: string) => readStorage(k);
const lsSet = (k: string, v: string | null) => (v === null ? removeStorage(k) : writeStorage(k, v));

const MAX_EVENTS = 500, PLANE_KEY = "podgents.controlPlane", OVERRIDE_KEY = "podgents.devSession";
export const SSE_BACKOFF_BASE_MS = 1000;
export const SSE_BACKOFF_MAX_MS = 30_000;
export const SSE_STABLE_OPEN_MS = 10_000;

interface ConnectionOverride { baseUrl?: string; workspaceId?: string; token?: string; }
interface StreamState { status: StreamStatus | "idle"; events: EventEnvelope[]; cursor: number; heartbeatAt: number | null; resetReason: string | null; resetCount: number; failure: ApiFailure | null; attempts: number; }
const INIT: StreamState = { status: "idle", events: [], cursor: 0, heartbeatAt: null, resetReason: null, resetCount: 0, failure: null, attempts: 0 };

/** Returns true when a stream failure indicates invalid or revoked credentials (HTTP 401/403). */
export function isAuthFailure(failure: ApiFailure | null | undefined): boolean {
  if (!failure) return false;
  if (failure.code === "unauthorized" || failure.code === "session_expired" || failure.code === "forbidden") {
    return true;
  }
  const status = failure.details?.status;
  return status === 401 || status === 403;
}

/** Computes a jittered exponential reconnect delay capped at SSE_BACKOFF_MAX_MS. */
export function computeReconnectDelayMs(failureCount: number, random: () => number = Math.random): number {
  const exp = Math.min(SSE_BACKOFF_MAX_MS, SSE_BACKOFF_BASE_MS * 2 ** Math.max(0, failureCount - 1));
  const jitter = 0.75 + Math.min(1, Math.max(0, random())) * 0.5;
  return Math.min(SSE_BACKOFF_MAX_MS, Math.round(exp * jitter));
}

function applyFrames(st: StreamState, frames: readonly StreamFrame[], trackHb: boolean): StreamState {
  let { cursor, heartbeatAt, resetReason, resetCount } = st, cleared = false, changed = false, app: EventEnvelope[] | null = null;
  for (const f of frames) {
    if (f.kind === "heartbeat") { if (f.latestSequence > cursor) { cursor = f.latestSequence; changed = true; } if (trackHb) { heartbeatAt = Date.now(); changed = true; } }
    else if (f.kind === "reset") { cleared = true; app = null; cursor = f.latestSequence; resetReason = f.reason; resetCount += 1; heartbeatAt = Date.now(); changed = true; }
    else if (f.envelope.sequence > cursor) { (app ??= []).push(f.envelope); cursor = f.envelope.sequence; changed = true; }
  }
  if (!changed) return st;
  return { ...st, events: cleared ? (app ? app.slice(-MAX_EVENTS) : []) : app ? [...st.events, ...app].slice(-MAX_EVENTS) : st.events, cursor, heartbeatAt, resetReason, resetCount };
}

interface StreamSubscriber {
  listener: (state: StreamState) => void;
  stallTimeoutMs: number | null;
  trackHeartbeat: boolean;
}

/** Shared workspace SSE channel multiplexed across all subscribers sharing (baseUrl, token, workspaceId). */
class SharedStreamChannel {
  state: StreamState = INIT;
  private readonly subscribers = new Set<StreamSubscriber>();
  private abortCurrent: (() => void) | null = null;
  private reconnectTimer: number | null = null;
  private stallTimer: number | null = null;
  private lastActivityAt = Date.now();
  private openedAt: number | null = null;
  private consecutiveFailures = 0;
  private disposed = false;

  constructor(readonly key: string, readonly config: ClientConfig) {}

  subscribe(sub: StreamSubscriber): () => void {
    const first = this.subscribers.size === 0;
    this.subscribers.add(sub);
    this.syncStallWatchdog();
    if (first) this.connect();
    else sub.listener(this.state);
    return () => {
      this.subscribers.delete(sub);
      if (this.subscribers.size === 0) {
        this.dispose();
        sharedStreams.delete(this.key);
      } else {
        this.syncStallWatchdog();
      }
    };
  }

  updateSubscriber(sub: StreamSubscriber, options: { stallTimeoutMs: number | null; trackHeartbeat: boolean }): void {
    sub.stallTimeoutMs = options.stallTimeoutMs;
    sub.trackHeartbeat = options.trackHeartbeat;
    this.syncStallWatchdog();
  }

  retry(): void {
    if (this.disposed || this.subscribers.size === 0) return;
    this.consecutiveFailures = 0;
    this.connect();
  }

  dispose(): void {
    this.disposed = true;
    this.clearReconnectTimer();
    this.clearStallTimer();
    this.abortActive();
  }

  private anyTrackHeartbeat(): boolean {
    for (const sub of this.subscribers) if (sub.trackHeartbeat) return true;
    return false;
  }

  private effectiveStallTimeoutMs(): number | null {
    let min: number | null = null;
    for (const sub of this.subscribers) {
      if (sub.stallTimeoutMs && sub.stallTimeoutMs > 0) {
        min = min === null ? sub.stallTimeoutMs : Math.min(min, sub.stallTimeoutMs);
      }
    }
    return min;
  }

  private emit(next: StreamState): void {
    if (next === this.state) return;
    this.state = next;
    for (const sub of this.subscribers) sub.listener(next);
  }

  private clearReconnectTimer(): void {
    if (this.reconnectTimer !== null) {
      window.clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }
  }

  private clearStallTimer(): void {
    if (this.stallTimer !== null) {
      window.clearInterval(this.stallTimer);
      this.stallTimer = null;
    }
  }

  private abortActive(): void {
    const abort = this.abortCurrent;
    this.abortCurrent = null;
    abort?.();
  }

  private syncStallWatchdog(): void {
    this.clearStallTimer();
    const stallMs = this.effectiveStallTimeoutMs();
    if (this.disposed || !stallMs || stallMs <= 0 || this.state.status !== "open") return;
    const pollMs = Math.max(500, Math.min(5000, Math.floor(stallMs / 3)));
    this.stallTimer = window.setInterval(() => {
      if (Date.now() - this.lastActivityAt < stallMs) return;
      this.abortActive();
      this.clearStallTimer();
      const failure = new ApiFailure({
        code: "unavailable",
        message_key: "error.unavailable",
        retryable: true,
        schema_version: "v1",
        details: { reason: "stream_stalled" },
      });
      this.emit({ ...this.state, status: "error", failure });
      this.scheduleReconnect(failure);
    }, pollMs);
  }

  private scheduleReconnect(failure?: ApiFailure | null): void {
    if (this.disposed || this.subscribers.size === 0) return;
    if (isAuthFailure(failure)) {
      this.openedAt = null;
      this.clearReconnectTimer();
      return;
    }
    this.clearReconnectTimer();
    // Reset backoff only after a connection remained open long enough to be considered stable.
    if (this.openedAt !== null && Date.now() - this.openedAt >= SSE_STABLE_OPEN_MS) {
      this.consecutiveFailures = 0;
    }
    this.openedAt = null;
    this.consecutiveFailures += 1;
    const delay = computeReconnectDelayMs(this.consecutiveFailures);
    this.reconnectTimer = window.setTimeout(() => {
      this.reconnectTimer = null;
      if (!this.disposed && this.subscribers.size > 0) this.connect();
    }, delay);
  }

  private connect(): void {
    if (this.disposed || this.subscribers.size === 0) return;
    this.clearReconnectTimer();
    this.abortActive();
    this.clearStallTimer();

    const ctrl = new AbortController();
    const batcher = createSseBatcher<StreamFrame>((frames) => {
      if (ctrl.signal.aborted || this.disposed) return;
      this.emit(applyFrames(this.state, frames, this.anyTrackHeartbeat()));
    });
    this.abortCurrent = () => { batcher.cancel(); ctrl.abort(); };
    this.lastActivityAt = Date.now();
    this.openedAt = null;
    this.emit({
      ...this.state,
      status: this.state.attempts === 0 ? "connecting" : "reconnecting",
      attempts: this.state.attempts + 1,
      failure: null,
    });

    let scheduled = false;
    const scheduleOnce = (failure?: ApiFailure | null) => {
      if (ctrl.signal.aborted || this.disposed) return;
      if (isAuthFailure(failure)) {
        this.clearReconnectTimer();
        scheduled = true;
        return;
      }
      if (scheduled) return;
      scheduled = true;
      this.scheduleReconnect(failure);
    };

    void streamWorkspaceEvents(this.config, {
      afterSequence: this.state.cursor,
      signal: ctrl.signal,
      onStatus: (status, failure) => {
        if (ctrl.signal.aborted || this.disposed) return;
        if (status === "open") {
          const now = Date.now();
          this.lastActivityAt = now;
          this.openedAt = now;
          this.emit({ ...this.state, status: "open", failure: null });
          this.syncStallWatchdog();
          return;
        }
        if (status === "closed") {
          batcher.flush();
          this.clearStallTimer();
          this.emit({ ...this.state, status: "closed", failure: null });
          scheduleOnce(null);
          return;
        }
        if (status === "error") {
          batcher.flush();
          this.clearStallTimer();
          const nextFailure = failure ?? this.state.failure;
          this.emit({ ...this.state, status: "error", failure: nextFailure });
          scheduleOnce(nextFailure);
          return;
        }
        if (status === "connecting" && this.state.status === "reconnecting") return;
        this.emit({ ...this.state, status, failure: failure ?? this.state.failure });
      },
      onFrame: (frame) => {
        if (ctrl.signal.aborted || this.disposed) return;
        this.lastActivityAt = Date.now();
        this.consecutiveFailures = 0;
        batcher.push(frame);
      },
      onFailure: (failure) => {
        if (ctrl.signal.aborted || this.disposed) return;
        batcher.flush();
        this.clearStallTimer();
        this.emit({ ...this.state, status: "error", failure });
        scheduleOnce(failure);
      },
    }).catch((err) => {
      if (ctrl.signal.aborted || this.disposed) return;
      batcher.flush();
      this.clearStallTimer();
      const failure = toApiFailure(err, true);
      this.emit({ ...this.state, status: "error", failure });
      scheduleOnce(failure);
    });
  }
}

const sharedStreams = new Map<string, SharedStreamChannel>();

function streamChannelKey(config: ClientConfig): string | null {
  if (!config.workspaceId || !config.token) return null;
  return `${normalizeBaseUrl(config.baseUrl ?? "")}\0${config.token}\0${config.workspaceId}`;
}

function getOrCreateChannel(key: string, config: ClientConfig): SharedStreamChannel {
  const existing = sharedStreams.get(key);
  if (existing) return existing;
  const normalized: ClientConfig = {
    baseUrl: normalizeBaseUrl(config.baseUrl ?? ""),
    workspaceId: config.workspaceId,
    token: config.token,
  };
  const created = new SharedStreamChannel(key, normalized);
  sharedStreams.set(key, created);
  return created;
}

/** Disposes all active shared workspace event stream channels (used in tests). */
export function resetSharedEventStreams(): void {
  for (const ch of sharedStreams.values()) ch.dispose();
  sharedStreams.clear();
}

export const normalizeBaseUrl = (v: string) => v.trim().replace(/\/+$/, "");
export const saveRuntimeConfig = (o: ConnectionOverride) => lsSet(OVERRIDE_KEY, JSON.stringify(o));
export const clearRuntimeConfig = () => lsSet(OVERRIDE_KEY, null);
export const isSameOriginTarget = (url: string, origin = window.location.origin) => { try { return new URL(url || origin, origin).origin === origin; } catch { return false; } };
export function useMeta(config: ClientConfig, enabled = true) { const s = useResource<Meta>(`meta|${config.baseUrl}`, (sig) => fetchMeta(config, sig), enabled, { minVisible: false, networkAware: true }); return { meta: s.failure ? null : s.data, loading: s.loading, failure: s.failure, reload: s.reload }; }

export function useEventStream(config: ClientConfig, enabled = true, options: { stallTimeoutMs?: number | null; trackHeartbeat?: boolean } = {}) {
  const channelKey = enabled ? streamChannelKey(config) : null;
  const stallMs = options.stallTimeoutMs ?? null;
  const trackHb = options.trackHeartbeat === true;

  const [snapshot, setSnapshot] = useState<{ key: string | null; state: StreamState }>(() => ({
    key: channelKey,
    state: channelKey ? (sharedStreams.get(channelKey)?.state ?? INIT) : INIT,
  }));
  const channelRef = useRef<SharedStreamChannel | null>(null);
  const subRef = useRef<StreamSubscriber | null>(null);

  useEffect(() => {
    if (!channelKey) {
      channelRef.current = null;
      subRef.current = null;
      setSnapshot((cur) => (cur.key === null && cur.state === INIT ? cur : { key: null, state: INIT }));
      return;
    }
    const channel = getOrCreateChannel(channelKey, config);
    const sub: StreamSubscriber = {
      listener: (next) => setSnapshot({ key: channelKey, state: next }),
      stallTimeoutMs: stallMs,
      trackHeartbeat: trackHb,
    };
    channelRef.current = channel;
    subRef.current = sub;
    const unsubscribe = channel.subscribe(sub);
    return () => {
      unsubscribe();
      if (channelRef.current === channel) channelRef.current = null;
      if (subRef.current === sub) subRef.current = null;
    };
  }, [channelKey]);

  useEffect(() => {
    if (channelRef.current && subRef.current) {
      channelRef.current.updateSubscriber(subRef.current, { stallTimeoutMs: stallMs, trackHeartbeat: trackHb });
    }
  }, [stallMs, trackHb]);

  const retry = useCallback(() => {
    channelRef.current?.retry();
  }, []);

  // Avoid exposing a prior workspace's cursor or events during the render frame of a workspace/account switch.
  const activeState = snapshot.key === channelKey ? snapshot.state : (channelKey ? (sharedStreams.get(channelKey)?.state ?? INIT) : INIT);
  return useMemo(() => ({ ...activeState, retry }), [activeState, retry]);
}

export function useControlPlane(enabled = true) {
  const [baseUrl, setBaseUrl] = useState(() => normalizeBaseUrl(import.meta.env.DEV ? lsGet(PLANE_KEY) ?? import.meta.env.VITE_PODGENTS_API_BASE ?? "" : import.meta.env.VITE_PODGENTS_API_BASE ?? ""));
  const dev = useMemo<ConnectionOverride>(() => { let o: ConnectionOverride = {}; try { const r = lsGet(OVERRIDE_KEY); if (r) o = JSON.parse(r) as ConnectionOverride; } catch { /* Ignore */ } return { workspaceId: (o.workspaceId ?? import.meta.env.VITE_PODGENTS_WORKSPACE_ID) || undefined, token: (o.token ?? import.meta.env.VITE_PODGENTS_TOKEN) || undefined }; }, []);
  const config = useMemo<ClientConfig>(() => ({ baseUrl, workspaceId: dev.workspaceId, token: dev.token }), [baseUrl, dev.workspaceId, dev.token]);
  const meta = useMeta({ baseUrl }), stream = useEventStream(config, enabled, { trackHeartbeat: true });
  const clear = () => { clearStoredSession(); clearRuntimeConfig(); lsSet(PLANE_KEY, null); };
  const connect = useCallback(async (url: string) => { const next = normalizeBaseUrl(url); if (isSameOriginTarget(next)) { await fetchMeta({ baseUrl: next }); clear(); if (next) lsSet(PLANE_KEY, next); setBaseUrl(next); return; } clear(); window.location.assign(next); }, []);
  const reset = useCallback(() => { clear(); setBaseUrl(normalizeBaseUrl(import.meta.env.VITE_PODGENTS_API_BASE ?? "")); }, []);
  return { config, meta, stream, baseUrl, connect, reset };
}
export type Plane = ReturnType<typeof useControlPlane>;
