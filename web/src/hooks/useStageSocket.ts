import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { ClientConfig } from "@/lib/api";
import { botStageWebSocketUrl, isVirtualDesktopStageSession, type BotStageController, type BotStageFrame, type BotStageInput, type BotStageStreamState } from "@/lib/bot";
import { ApiFailure } from "@/lib/errors";
import { createSseBatcher } from "./sseBatcher";

interface StageState { connectionState: "idle" | "connecting" | "open" | "error"; streamState: BotStageStreamState; machineName: string; viewerCount: number; controller: BotStageController | null; youAreController: boolean; hasFrame: boolean; frameUrl: string; frameTitle: string; frameWidth: number; frameHeight: number; errorReason: string | null; controlBusy: boolean; screenshotBusy: boolean; }
export interface RemoteStageController extends Omit<StageState, "hasFrame"> { supported: boolean; unsupportedReason: string | null; active: boolean; sessionName: string; frame: BotStageFrame | null; hasFrame?: boolean; getLatestFrame?: () => BotStageFrame | null; subscribeFrame?: (l: (f: BotStageFrame | null) => void) => () => void; acquireControl: (takeoverId?: string, sessionName?: string) => void; releaseControl: () => void; sendInput: (input: BotStageInput) => void; requestScreenshot: () => void; saveScreenshot: (takeoverId?: string) => Promise<string>; reconnect: () => void; }
export interface UseRemoteStageOptions { config: ClientConfig; agentId: string; sessionName: string; takeoverId?: string; supported: boolean; unsupportedReason?: string | null; active: boolean; expanded: boolean; onControlError?: (r: string, name?: string) => void; onControlChanged?: () => void; onStageError?: (r: string) => void; onReconnect?: () => void; }
export interface StageSocketParams extends Omit<UseRemoteStageOptions, "agentId"> { agentId?: string | null; canConnect: boolean; connectKey: string; resetFrameKey?: string; resetPendingKey?: string | null; trackBlur?: boolean; batchMessages?: boolean; activeAsConnected?: boolean; rejectAcquireWhenUnsupported?: boolean; createTicket: (cfg: { max_fps: number; max_width: number; quality: number }, takeoverId: string | undefined, signal: AbortSignal) => Promise<{ websocket_path: string; ticket: string; machine_name?: string; session_name?: string }>; downloadScreenshot: (takeoverId?: string) => Promise<string>; }

const IDLE: StageState = { connectionState: "idle", streamState: "stopped", machineName: "", viewerCount: 0, controller: null, youAreController: false, hasFrame: false, frameUrl: "", frameTitle: "", frameWidth: 0, frameHeight: 0, errorReason: null, controlBusy: false, screenshotBusy: false };
const selectCfg = (e: boolean, c: boolean, b: boolean) => (e || c ? { max_fps: 10, max_width: 1280, quality: 82 } : b ? { max_fps: 1, max_width: 640, quality: 64 } : { max_fps: 4, max_width: 800, quality: 72 });
const sameCtrl = (a: BotStageController | null, b: BotStageController | null) => a === b || (Boolean(a && b) && a!.user_id === b!.user_id && a!.user_name === b!.user_name && a!.takeover_id === b!.takeover_id && a!.acquired_at === b!.acquired_at);
const sessionsMatch = (req: string | undefined, conn: string | null, fb?: string) => !req || req === conn || Boolean(fb && req === fb) || Boolean(conn && isVirtualDesktopStageSession(req) && isVirtualDesktopStageSession(conn));
const sendJson = (ws: WebSocket | null, payload: unknown) => {
  if (!ws || ws.readyState !== WebSocket.OPEN) return false;
  try { ws.send(JSON.stringify(payload)); return true; } catch { return false; }
};
const mediaPatch = (m: { url?: unknown; title?: unknown; width?: unknown; height?: unknown }): Partial<StageState> => ({ ...(typeof m.url === "string" && m.url ? { frameUrl: m.url } : {}), ...(typeof m.title === "string" && m.title ? { frameTitle: m.title } : {}), ...(typeof m.width === "number" && m.width > 0 ? { frameWidth: m.width } : {}), ...(typeof m.height === "number" && m.height > 0 ? { frameHeight: m.height } : {}) });
const parseFrame = (m: Record<string, unknown>): BotStageFrame | null => (typeof m.data !== "string" ? null : { seq: typeof m.seq === "number" ? m.seq : 0, data: m.data, content_type: typeof m.content_type === "string" ? m.content_type : "image/jpeg", width: typeof m.width === "number" ? m.width : 1280, height: typeof m.height === "number" ? m.height : 720, url: typeof m.url === "string" ? m.url : undefined, title: typeof m.title === "string" ? m.title : undefined, source: m.source === "screenshot" ? "screenshot" : "stream", captured_at: typeof m.captured_at === "string" ? m.captured_at : new Date().toISOString() });
const diffPatch = (cur: StageState, patch: Partial<StageState>): StageState | null => ((Object.keys(patch) as (keyof StageState)[]).some((k) => (k === "controller" ? !sameCtrl(cur.controller, patch.controller ?? null) : cur[k] !== patch[k])) ? { ...cur, ...patch } : null);

export function useStageSocket(p: StageSocketParams) {
  const [hidden, setHidden] = useState(() => typeof document !== "undefined" && document.visibilityState === "hidden"), [blurred, setBlurred] = useState(() => Boolean(p.trackBlur && typeof document !== "undefined" && typeof document.hasFocus === "function" && !document.hasFocus()));
  const [st, setSt] = useState<StageState>(IDLE), [reconnectTick, setReconnectTick] = useState(0);
  const rt = useRef({ ws: null as WebSocket | null, connSession: null as string | null, latestFrame: null as BotStageFrame | null, listeners: new Set<(f: BotStageFrame | null) => void>(), pending: { requested: false } as { requested: boolean; takeoverId?: string; sessionName?: string; agentId?: string }, st: IDLE, p, blurred });
  rt.current.p = p; rt.current.blurred = p.trackBlur ? blurred : false;
  const commit = useCallback((patch: Partial<StageState>) => {
    const next = diffPatch(rt.current.st, patch);
    if (next) setSt((rt.current.st = next));
  }, []);
  const publishFrame = useCallback((f: BotStageFrame | null) => { rt.current.latestFrame = f; for (const l of rt.current.listeners) l(f); }, []);
  const getLatestFrame = useCallback(() => rt.current.latestFrame, []);
  const subscribeFrame = useCallback((l: (f: BotStageFrame | null) => void) => { rt.current.listeners.add(l); return () => { rt.current.listeners.delete(l); }; }, []);
  const sendAcquire = useCallback((ws: WebSocket, tid: string | undefined) => { commit({ controlBusy: true }); if (!sendJson(ws, { type: "control_acquire", ...(tid ? { takeover_id: tid } : {}) })) commit({ controlBusy: false }); }, [commit]);

  useEffect(() => {
    if (typeof document === "undefined") return;
    const onVis = () => setHidden(document.visibilityState === "hidden"), onB = () => setBlurred(true), onF = () => setBlurred(false);
    document.addEventListener("visibilitychange", onVis);
    if (p.trackBlur && typeof window !== "undefined") { window.addEventListener("blur", onB); window.addEventListener("focus", onF); }
    return () => {
      document.removeEventListener("visibilitychange", onVis);
      if (p.trackBlur && typeof window !== "undefined") { window.removeEventListener("blur", onB); window.removeEventListener("focus", onF); }
    };
  }, [p.trackBlur]);
  useEffect(() => { if (p.resetFrameKey !== undefined) { publishFrame(null); commit({ hasFrame: false, frameUrl: "", frameTitle: "", frameWidth: 0, frameHeight: 0 }); } }, [p.resetFrameKey, publishFrame, commit]);
  useEffect(() => { if (p.resetPendingKey !== undefined) rt.current.pending = { requested: false }; }, [p.resetPendingKey]);
  useEffect(() => { if (rt.current.pending.requested && rt.current.pending.agentId && rt.current.pending.agentId !== p.agentId) rt.current.pending = { requested: false }; }, [p.agentId]);

  const shouldConnect = Boolean(p.active && p.supported && !hidden && p.canConnect);
  useEffect(() => {
    const closeWs = () => {
      if (!rt.current.ws) return;
      try { rt.current.ws.close(); } catch { /* Closed */ }
      rt.current.ws = rt.current.connSession = null;
    };
    if (!shouldConnect) {
      closeWs(); rt.current.pending = { requested: false };
      publishFrame(null); commit({ connectionState: "idle", streamState: "stopped", hasFrame: false, viewerCount: 0, controller: null, youAreController: false, controlBusy: false, errorReason: null });
      return;
    }
    let off = false; const abort = new AbortController();
    publishFrame(null); commit({ hasFrame: false, connectionState: "connecting", streamState: "waiting_daemon", errorReason: null });
    const applyBatch = (batch: readonly Record<string, unknown>[]) => {
      if (off) return;
      let latest: BotStageFrame | null = null;
      const flush = () => {
        if (!latest) return;
        const f = latest; latest = null;
        publishFrame(f); commit({ hasFrame: true, streamState: "live", errorReason: null, ...mediaPatch(f) });
      };
      for (const m of batch) {
        if (m.type === "frame") { const f = parseFrame(m); if (f) latest = f; } else if (m.type === "state") {
          flush(); const ns = typeof m.stream_state === "string" ? (m.stream_state as BotStageStreamState) : "stopped", err = typeof m.error_code === "string" && m.error_code ? m.error_code : undefined;
          commit({ streamState: ns, controller: (m.controller as BotStageController | null) ?? null, youAreController: Boolean(m.you_are_controller), ...(typeof m.machine_name === "string" && m.machine_name ? { machineName: m.machine_name } : {}), ...(typeof m.viewer_count === "number" ? { viewerCount: m.viewer_count } : {}), ...mediaPatch(m), ...(err ? { errorReason: err } : ns === "live" || ns === "waiting_session" ? { errorReason: null } : {}) });
          if (err) rt.current.p.onStageError?.(err);
        } else if (m.type === "control_result") {
          commit({ controlBusy: false });
          if (m.ok === false) rt.current.p.onControlError?.(typeof m.reason === "string" ? m.reason : "stage_control_occupied", (m.controller as { user_name?: string } | undefined)?.user_name); else rt.current.p.onControlChanged?.();
        } else if (m.type === "error") {
          flush(); const code = typeof m.code === "string" ? m.code : "unavailable";
          if (code !== "stage_control_required" && code !== "stage_input_invalid") commit({ errorReason: code });
        }
      }
      flush();
    };
    const batcher = p.batchMessages ? createSseBatcher<Record<string, unknown>>(applyBatch) : null;
    void rt.current.p.createTicket(selectCfg(rt.current.p.expanded, false, rt.current.blurred), rt.current.p.takeoverId, abort.signal).then((ticket) => {
      if (off) return;
      if (ticket.machine_name) commit({ machineName: ticket.machine_name });
      const ws = new WebSocket(botStageWebSocketUrl(rt.current.p.config, ticket.websocket_path, ticket.ticket));
      rt.current.ws = ws; rt.current.connSession = ticket.session_name || rt.current.p.sessionName;
      ws.addEventListener("open", () => {
        if (off || rt.current.ws !== ws) return;
        commit({ connectionState: "open", errorReason: null }); const pend = rt.current.pending;
        if (pend.requested && (!pend.agentId || pend.agentId === rt.current.p.agentId) && sessionsMatch(pend.sessionName, rt.current.connSession, rt.current.p.sessionName)) { rt.current.pending = { requested: false }; sendAcquire(ws, pend.takeoverId ?? rt.current.p.takeoverId); }
      });
      ws.addEventListener("message", (ev) => {
        if (off || rt.current.ws !== ws || typeof ev.data !== "string") return;
        try { const parsed = JSON.parse(ev.data) as Record<string, unknown>; if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) (batcher ? batcher.push(parsed) : applyBatch([parsed])); } catch { /* Malformed */ }
      });
      ws.addEventListener("close", () => {
        batcher?.flush();
        if (rt.current.ws === ws) rt.current.ws = rt.current.connSession = null;
        if (!off) commit({ youAreController: false, controlBusy: false, connectionState: "error", streamState: rt.current.st.streamState === "error" ? "error" : "stopped" });
      });
      ws.addEventListener("error", () => { if (!off && rt.current.ws === ws) commit({ connectionState: "error" }); });
    }, (err: unknown) => {
      if (off || abort.signal.aborted) return;
      const f = err instanceof ApiFailure ? err : null, reason = typeof f?.details?.reason === "string" ? f.details.reason : f?.code ?? "unavailable";
      rt.current.pending = { requested: false }; commit({ connectionState: "error", streamState: "error", errorReason: reason, controlBusy: false });
      rt.current.p.onStageError?.(reason);
    });
    return () => {
      off = true; batcher?.cancel();
      abort.abort(); closeWs();
      publishFrame(null);
    };
  }, [shouldConnect, p.connectKey, reconnectTick, publishFrame, commit, sendAcquire, p.batchMessages]);
  useEffect(() => { sendJson(rt.current.ws, { type: "config", ...selectCfg(p.expanded, st.youAreController, p.trackBlur ? blurred : false) }); }, [p.expanded, st.youAreController, blurred, p.trackBlur]);

  const acquireControl = useCallback((tid?: string, sess?: string, aid?: string) => {
    const cur = rt.current.p; if (cur.rejectAcquireWhenUnsupported && (!aid || aid === cur.agentId) && !cur.supported) return;
    const targetAgent = aid ?? cur.agentId ?? undefined, targetTid = tid ?? cur.takeoverId, ws = rt.current.ws;
    if (ws?.readyState === WebSocket.OPEN && (!targetAgent || targetAgent === cur.agentId) && sessionsMatch(sess, rt.current.connSession)) { sendAcquire(ws, targetTid); return; }
    rt.current.pending = { requested: true, takeoverId: targetTid, sessionName: sess, agentId: targetAgent };
  }, [sendAcquire]);
  const releaseControl = useCallback(() => {
    rt.current.pending = { requested: false };
    if (rt.current.ws?.readyState !== WebSocket.OPEN) { commit({ youAreController: false, controlBusy: false }); return; }
    commit({ controlBusy: true });
    if (!sendJson(rt.current.ws, { type: "control_release" })) commit({ controlBusy: false });
  }, [commit]);
  const sendInput = useCallback((input: BotStageInput) => { if (rt.current.st.youAreController) sendJson(rt.current.ws, input); }, []);
  const requestScreenshot = useCallback(() => { sendJson(rt.current.ws, { type: "screenshot_request" }); }, []);
  const saveScreenshot = useCallback(async (tid?: string) => {
    commit({ screenshotBusy: true });
    try { return await rt.current.p.downloadScreenshot(tid ?? rt.current.p.takeoverId); } finally { commit({ screenshotBusy: false }); }
  }, [commit]);
  const reconnect = useCallback(() => { rt.current.p.onReconnect?.(); setReconnectTick((v) => v + 1); }, []);
  return useMemo(() => ({ supported: p.supported, unsupportedReason: p.unsupportedReason ?? null, active: p.activeAsConnected ? shouldConnect : p.active, sessionName: p.sessionName, frame: null as BotStageFrame | null, ...st, getLatestFrame, subscribeFrame, acquireControl, releaseControl, sendInput, requestScreenshot, saveScreenshot, reconnect }), [p.supported, p.unsupportedReason, p.activeAsConnected, shouldConnect, p.active, p.sessionName, st, getLatestFrame, subscribeFrame, acquireControl, releaseControl, sendInput, requestScreenshot, saveScreenshot, reconnect]);
}
