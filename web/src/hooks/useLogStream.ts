import { useCallback, useEffect, useRef, useState } from "react";
import type { ClientConfig } from "@/lib/api";
import { logStreamUrl, type AppLogLine, type LogQuery } from "@/lib/delivery";
import { SseDecoder } from "@/lib/sse";
import { createSseBatcher } from "./sseBatcher";

type Status = "idle" | "connecting" | "live" | "ended" | "error";
const INIT = { status: "idle" as Status, reason: null as string | null, retryable: null as boolean | null, detail: null as string | null, retention: null as string | null };
export const LOG_BUFFER_LIMIT = 400;
const parseJson = <T,>(raw: string): T | null => { try { return JSON.parse(raw) as T; } catch { return null; } };
const asBool = (v: unknown): boolean | null => (typeof v === "boolean" ? v : null);
const readReason = (e: { reason?: unknown; details?: unknown } | null) => { const d = e && typeof e.details === "object" && e.details ? (e.details as Record<string, unknown>).reason : null; return typeof d === "string" && d ? d : e && typeof e.reason === "string" && e.reason ? e.reason : null; };

export function useLogStream(config: ClientConfig, params: { appId: string; environmentId: string; pod: string; query: LogQuery } | null, enabled: boolean) {
  const [lines, setLines] = useState<AppLogLine[]>([]), [meta, setMeta] = useState(INIT), [restartToken, setRestartToken] = useState(0);
  const lastTs = useRef<string | undefined>(undefined), key = params ? `${params.appId}|${params.environmentId}|${params.pod}|${params.query.cluster_id ?? ""}|${params.query.keyword ?? ""}|${params.query.tail ?? ""}` : "";

  useEffect(() => {
    setLines([]); lastTs.current = undefined; if (!enabled || !params) { setMeta(INIT); return; }
    setMeta({ ...INIT, status: "connecting" });
    const ctrl = new AbortController(); let stopped = false, timer: number | undefined, attempts = 0;
    const batcher = createSseBatcher<AppLogLine>((batch) => { if (!stopped && !ctrl.signal.aborted) setLines((c) => [...c, ...batch].slice(-LOG_BUFFER_LIMIT)); });
    const retryOrFail = (reason: string) => { batcher.flush(); if (++attempts > 5) { setMeta((m) => ({ ...m, status: "error", reason })); return; } setMeta((m) => ({ ...m, status: "connecting" })); timer = window.setTimeout(() => void run(), 800); };
    const run = async () => {
      try {
        const res = await fetch(logStreamUrl(config, config.workspaceId ?? "", params.appId, params.environmentId, params.pod, { ...params.query, since: lastTs.current ?? params.query.since }), { headers: { Accept: "text/event-stream", Authorization: `Bearer ${config.token ?? ""}` }, signal: ctrl.signal });
        if (!res.ok || !res.body) { const f = ((await res.json().catch(() => null)) as { error?: { code?: unknown; retryable?: unknown; details?: unknown } } | null)?.error ?? null; setMeta((m) => ({ ...m, status: "error", reason: readReason(f ? { reason: f.code, details: f.details } : null) ?? `http_${res.status}`, retryable: asBool(f?.retryable) })); return; }
        setMeta((m) => ({ ...m, status: "live" })); attempts = 0;
        const reader = res.body.getReader(), dec = new TextDecoder(), sse = new SseDecoder();
        for (;;) {
          const { value, done } = await reader.read(); if (done || stopped) break;
          for (const ev of sse.push(dec.decode(value, { stream: true }))) {
            if (ev.event === "line") { const v = parseJson<{ timestamp?: unknown; text?: unknown }>(ev.data); if (typeof v?.text === "string") { const ts = typeof v.timestamp === "string" ? v.timestamp : undefined; lastTs.current = ts ?? ev.id ?? lastTs.current; batcher.push({ text: v.text, timestamp: ts }); } }
            else if (ev.event === "eof" || ev.event === "error") {
              batcher.flush(); stopped = true; const p = parseJson<{ reason?: string; code?: string; retryable?: unknown; detail?: string; retention_note?: string }>(ev.data);
              setMeta(ev.event === "eof" ? (m) => ({ ...m, status: "ended", retention: p?.retention_note ?? null }) : { status: "error", reason: p?.reason ?? p?.code ?? "stream_error", retryable: asBool(p?.retryable), detail: typeof p?.detail === "string" ? p.detail : null, retention: p?.retention_note ?? null });
              return;
            }
          }
        }
        if (!stopped) retryOrFail("stream_reconnect_exhausted");
      } catch (err) { if (!ctrl.signal.aborted && !stopped) retryOrFail(err instanceof Error ? err.name : "stream_error"); }
    };
    void run(); return () => { stopped = true; batcher.cancel(); ctrl.abort(); if (timer) window.clearTimeout(timer); };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, enabled, restartToken]);

  return { lines, ...meta, reconnect: useCallback(() => { setMeta((m) => ({ ...m, reason: null, retryable: null, detail: null, status: "connecting" })); setRestartToken((v) => v + 1); }, []) };
}
