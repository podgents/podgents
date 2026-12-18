import { useCallback, useEffect, useRef, useState } from "react";

import type { ClientConfig } from "@/lib/api";
import { logStreamUrl, type AppLogLine, type LogQuery } from "@/lib/delivery";
import { SseDecoder } from "@/lib/sse";
import { createSseBatcher } from "./sseBatcher";

type LogStreamStatus = "idle" | "connecting" | "live" | "ended" | "error";

interface LogStreamResult {
  lines: AppLogLine[];
  status: LogStreamStatus;
  /** Server-provided stream termination reason code (shown as-is when unregistered). */
  reason: string | null;
  /**
   * Server retry semantics; `null` means the field was not received locally (old version or browser-side cause),
   * so the UI falls back to the reason code. An explicit `false` must be preserved.
   */
  retryable: boolean | null;
  /** Raw diagnostic (shown on hover), not used directly as UI copy. */
  detail: string | null;
  retention: string | null;
  reconnect: () => void;
}

/** UI buffer limit, not the server retention limit; once reached, show a hint and allow manual reconnect to re-read. */
export const LOG_BUFFER_LIMIT = 400;
const MAX_ATTEMPTS = 5;

function appendBoundedLines(current: AppLogLine[], incoming: readonly AppLogLine[], limit: number): AppLogLine[] {
  if (incoming.length === 0) return current;
  const total = current.length + incoming.length;
  if (total <= limit) {
    return [...current, ...incoming];
  }
  const drop = total - limit;
  if (drop >= current.length) {
    return incoming.slice(drop - current.length);
  }
  return [...current.slice(drop), ...incoming];
}

function parseLine(raw: string): AppLogLine | null {
  try {
    const value = JSON.parse(raw) as { timestamp?: unknown; text?: unknown };
    if (typeof value.text !== "string") return null;
    return { text: value.text, timestamp: typeof value.timestamp === "string" ? value.timestamp : undefined };
  } catch {
    return null;
  }
}

function readJson<T>(raw: string): T | null {
  try {
    return JSON.parse(raw) as T;
  } catch {
    return null;
  }
}

/** Accept only booleans: missing/unknown types mean "unknown locally"; no truthy fallback. */
function readRetryable(value: unknown): boolean | null {
  return typeof value === "boolean" ? value : null;
}

/** Reason code from error frames/responses: prefer `details.reason`, fall back to the error code. */
function readReason(envelope: { reason?: unknown; details?: unknown } | null): string | null {
  if (!envelope) return null;
  const details = envelope.details;
  if (typeof details === "object" && details !== null) {
    const reason = (details as Record<string, unknown>).reason;
    if (typeof reason === "string" && reason !== "") return reason;
  }
  return typeof envelope.reason === "string" && envelope.reason !== "" ? envelope.reason : null;
}

/**
 * Instance log follow.
 *
 * `follow=true` is SSE: a `line`'s id is the log timestamp; after a disconnect, resume from the
 * last timestamp as `since`, replaying nothing and dropping no lines. The server ends with `eof` or
 * `error{reason}`; the UI shows "ended/stream lost" and never renders a lost stream as "connected".
 */
export function useLogStream(
  config: ClientConfig,
  params: { appId: string; environmentId: string; pod: string; query: LogQuery } | null,
  enabled: boolean,
): LogStreamResult {
  const [lines, setLines] = useState<AppLogLine[]>([]);
  const [status, setStatus] = useState<LogStreamStatus>("idle");
  const [reason, setReason] = useState<string | null>(null);
  const [retryable, setRetryable] = useState<boolean | null>(null);
  const [detail, setDetail] = useState<string | null>(null);
  const [retention, setRetention] = useState<string | null>(null);
  const [restartToken, setRestartToken] = useState(0);
  const lastTimestamp = useRef<string | undefined>(undefined);
  const key = params
    ? `${params.appId}|${params.environmentId}|${params.pod}|${params.query.cluster_id ?? ""}|${params.query.keyword ?? ""}|${params.query.tail ?? ""}`
    : "";

  useEffect(() => {
    setLines([]);
    lastTimestamp.current = undefined;
    setReason(null);
    setRetryable(null);
    setDetail(null);
    setRetention(null);
    setStatus(enabled && params ? "connecting" : "idle");
    // Reset the buffer when switching instance/filters or reconnecting manually.
  }, [key, enabled, restartToken]);

  useEffect(() => {
    if (!enabled || !params) {
      setStatus("idle");
      return;
    }
    const controller = new AbortController();
    let stopped = false;
    let timer: number | undefined;
    let attempts = 0;

    // Coalesce burst log line frames per microtask into a single bounded state update.
    const lineBatcher = createSseBatcher<AppLogLine>((batch) => {
      if (stopped || controller.signal.aborted) return;
      setLines((current) => appendBoundedLines(current, batch, LOG_BUFFER_LIMIT));
    });

    const run = async () => {
      const query: LogQuery = { ...params.query, since: lastTimestamp.current ?? params.query.since };
      const url = logStreamUrl(config, config.workspaceId ?? "", params.appId, params.environmentId, params.pod, query);
      try {
        const response = await fetch(url, {
          headers: {
            Accept: "text/event-stream",
            Authorization: `Bearer ${config.token ?? ""}`,
          },
          signal: controller.signal,
        });
        if (!response.ok || !response.body) {
          // Streaming unsupported or permission denied: keep a stable reason code and retry semantics; UI shows "cannot follow".
          const payload = (await response.json().catch(() => null)) as {
            error?: { code?: unknown; retryable?: unknown; details?: unknown };
          } | null;
          const failure = payload?.error ?? null;
          setReason(readReason(failure ? { reason: failure.code, details: failure.details } : null) ?? `http_${response.status}`);
          setRetryable(readRetryable(failure?.retryable));
          setStatus("error");
          return;
        }
        setStatus("live");
        attempts = 0;
        const reader = response.body.getReader();
        const decoder = new TextDecoder();
        const sse = new SseDecoder();
        for (;;) {
          const { value, done } = await reader.read();
          if (done || stopped) break;
          for (const event of sse.push(decoder.decode(value, { stream: true }))) {
            if (event.event === "line") {
              const line = parseLine(event.data);
              if (!line) continue;
              lastTimestamp.current = line.timestamp ?? event.id ?? lastTimestamp.current;
              lineBatcher.push(line);
              continue;
            }
            if (event.event === "eof") {
              lineBatcher.flush();
              const payload = readJson<{ retention_note?: string }>(event.data);
              setRetention(payload?.retention_note ?? null);
              setStatus("ended");
              stopped = true;
              return;
            }
            if (event.event === "error") {
              lineBatcher.flush();
              const payload = readJson<{
                reason?: string;
                code?: string;
                retryable?: unknown;
                detail?: string;
                retention_note?: string;
              }>(event.data);
              setReason(payload?.reason ?? payload?.code ?? "stream_error");
              setRetryable(readRetryable(payload?.retryable));
              setDetail(typeof payload?.detail === "string" ? payload.detail : null);
              setRetention(payload?.retention_note ?? null);
              setStatus("error");
              stopped = true;
              return;
            }
          }
        }
        if (stopped) return;
        lineBatcher.flush();
        // Server closed early: resume from the last timestamp, auto-reconnecting up to 5 times.
        attempts += 1;
        if (attempts > MAX_ATTEMPTS) {
          setStatus("error");
          setReason("stream_reconnect_exhausted");
          return;
        }
        setStatus("connecting");
        timer = window.setTimeout(() => void run(), 800);
      } catch (error) {
        if (controller.signal.aborted || stopped) return;
        lineBatcher.flush();
        attempts += 1;
        if (attempts > MAX_ATTEMPTS) {
          setStatus("error");
          setReason(error instanceof Error ? error.name : "stream_error");
          return;
        }
        setStatus("connecting");
        timer = window.setTimeout(() => void run(), 800);
      }
    };

    void run();
    return () => {
      stopped = true;
      lineBatcher.cancel();
      controller.abort();
      if (timer) window.clearTimeout(timer);
    };
    // key covers all connection inputs (instance, cluster, keyword, tail); config is stable by the caller's contract.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, enabled, restartToken]);

  const reconnect = useCallback(() => {
    setReason(null);
    setRetryable(null);
    setDetail(null);
    setStatus("connecting");
    setRestartToken((value) => value + 1);
  }, []);

  return { lines, status, reason, retryable, detail, retention, reconnect };
}
