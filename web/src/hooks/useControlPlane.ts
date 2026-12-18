import { useCallback, useEffect, useMemo, useReducer, useRef, useState } from "react";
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
interface ConnectionOverride { baseUrl?: string; workspaceId?: string; token?: string; }
interface StreamState { status: StreamStatus | "idle"; events: EventEnvelope[]; cursor: number; heartbeatAt: number | null; resetReason: string | null; resetCount: number; failure: ApiFailure | null; attempts: number; }
type StreamAction = { type: "connect" } | { type: "status"; status: StreamStatus; failure?: ApiFailure } | { type: "frames"; frames: readonly StreamFrame[]; trackHb?: boolean } | { type: "offline"; failure: ApiFailure } | { type: "stalled" };
const INIT: StreamState = { status: "idle", events: [], cursor: 0, heartbeatAt: null, resetReason: null, resetCount: 0, failure: null, attempts: 0 };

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

function reducer(st: StreamState, a: StreamAction): StreamState {
  if (a.type === "connect") return { ...st, status: st.attempts === 0 ? "connecting" : "reconnecting", attempts: st.attempts + 1, failure: null };
  if (a.type === "status") return { ...st, status: a.status, failure: a.failure ?? (a.status === "open" ? null : st.failure) };
  if (a.type === "frames") return applyFrames(st, a.frames, a.trackHb === true);
  if (a.type === "offline") return { ...st, status: "error", failure: a.failure };
  return { ...st, status: "error", failure: new ApiFailure({ code: "unavailable", message_key: "error.unavailable", retryable: true, schema_version: "v1", details: { reason: "stream_stalled" } }) };
}

export const normalizeBaseUrl = (v: string) => v.trim().replace(/\/+$/, "");
export const saveRuntimeConfig = (o: ConnectionOverride) => lsSet(OVERRIDE_KEY, JSON.stringify(o));
export const clearRuntimeConfig = () => lsSet(OVERRIDE_KEY, null);
export const isSameOriginTarget = (url: string, origin = window.location.origin) => { try { return new URL(url || origin, origin).origin === origin; } catch { return false; } };
export function useMeta(config: ClientConfig) { const s = useResource<Meta>(`meta|${config.baseUrl}`, (sig) => fetchMeta(config, sig), true, { minVisible: false, networkAware: true }); return { meta: s.failure ? null : s.data, loading: s.loading, failure: s.failure, reload: s.reload }; }

export function useEventStream(config: ClientConfig, enabled = true, options: { stallTimeoutMs?: number | null; trackHeartbeat?: boolean } = {}) {
  const [state, dispatch] = useReducer(reducer, INIT), [retryToken, setRetryToken] = useState(0);
  const rt = useRef({ cursor: 0, lastAt: Date.now(), abort: null as (() => void) | null, trackHb: options.trackHeartbeat === true });
  rt.current.cursor = state.cursor; rt.current.trackHb = options.trackHeartbeat === true; const stallMs = options.stallTimeoutMs ?? null;
  useEffect(() => {
    if (!enabled || !config.workspaceId || !config.token) return;
    const ctrl = new AbortController(), batcher = createSseBatcher<StreamFrame>((frames) => { if (!ctrl.signal.aborted) dispatch({ type: "frames", frames, trackHb: rt.current.trackHb }); });
    rt.current.abort = () => { batcher.cancel(); ctrl.abort(); }; rt.current.lastAt = Date.now(); dispatch({ type: "connect" });
    void streamWorkspaceEvents(config, {
      afterSequence: rt.current.cursor, signal: ctrl.signal,
      onStatus: (status, failure) => { if (!ctrl.signal.aborted) { if (status === "open") rt.current.lastAt = Date.now(); else batcher.flush(); dispatch({ type: "status", status, failure }); } },
      onFrame: (frame) => { if (!ctrl.signal.aborted) { rt.current.lastAt = Date.now(); batcher.push(frame); } },
      onFailure: (failure) => { if (!ctrl.signal.aborted) { batcher.flush(); dispatch({ type: "offline", failure }); } },
    }).catch((err) => { if (!ctrl.signal.aborted) { batcher.flush(); dispatch({ type: "offline", failure: toApiFailure(err, true) }); } });
    return () => { batcher.cancel(); ctrl.abort(); rt.current.abort = null; };
  }, [config.baseUrl, config.workspaceId, config.token, enabled, retryToken]);
  useEffect(() => { if (enabled && (state.status === "error" || state.status === "closed")) { const t = window.setTimeout(() => setRetryToken((v) => v + 1), 2000); return () => window.clearTimeout(t); } }, [state.status, enabled]);
  useEffect(() => { if (enabled && stallMs && stallMs > 0 && state.status === "open") { const t = window.setInterval(() => { if (Date.now() - rt.current.lastAt >= stallMs) { rt.current.abort?.(); dispatch({ type: "stalled" }); } }, Math.max(500, Math.min(5000, Math.floor(stallMs / 3)))); return () => window.clearInterval(t); } }, [enabled, stallMs, state.status]);
  const retry = useCallback(() => setRetryToken((v) => v + 1), []);
  return useMemo(() => ({ ...state, retry }), [state, retry]);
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
