import type { ApiFailure } from "../errors";
import { SseDecoder, streamUrl, toStreamFrame, type StreamFrame } from "../sse";
import { readFailure, type ClientConfig } from "./client";

/** Client-side stream status; `reconnecting` appears only during local backoff retries. */
export type StreamStatus = "connecting" | "open" | "closed" | "error" | "reconnecting";

interface StreamHandlers {
  onFrame: (frame: StreamFrame) => void;
  onStatus?: (status: StreamStatus, failure?: ApiFailure) => void;
  onFailure?: (failure: ApiFailure) => void;
}

interface StreamOptions extends StreamHandlers {
  afterSequence?: number;
  signal: AbortSignal;
  fetchImpl?: typeof fetch;
}

/**
 * Opens the workspace event SSE stream and reads frames until closed or aborted.
 * On `stream.reset`, callers should rebuild state rather than merging with older events.
 */
export async function streamWorkspaceEvents(config: ClientConfig, options: StreamOptions): Promise<void> {
  const { workspaceId, token } = config;
  if (!workspaceId || !token) throw new Error("workspaceId and token are required to stream events");

  const doFetch = options.fetchImpl ?? fetch;
  options.onStatus?.("connecting");

  const response = await doFetch(streamUrl(config.baseUrl, workspaceId, options.afterSequence ?? 0), {
    method: "GET",
    headers: {
      Accept: "text/event-stream",
      Authorization: `Bearer ${token}`,
    },
    signal: options.signal,
  });

  if (!response.ok) {
    const failure = await readFailure(response);
    options.onStatus?.("error", failure);
    options.onFailure?.(failure);
    return;
  }
  if (!response.body) {
    options.onStatus?.("closed");
    return;
  }

  options.onStatus?.("open");

  const decoder = new SseDecoder();
  const reader = response.body.getReader();
  const textDecoder = new TextDecoder();

  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      const chunk = textDecoder.decode(value, { stream: true });
      for (const raw of decoder.push(chunk)) {
        const frame = toStreamFrame(raw);
        if (frame) options.onFrame(frame);
      }
    }
    for (const raw of decoder.flush()) {
      const frame = toStreamFrame(raw);
      if (frame) options.onFrame(frame);
    }
    options.onStatus?.("closed");
  } catch (error) {
    if (options.signal.aborted) {
      options.onStatus?.("closed");
      return;
    }
    options.onStatus?.("error");
    throw error;
  } finally {
    reader.releaseLock();
  }
}
