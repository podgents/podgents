import {
  baseUrl,
  encodeSegment,
  getJson,
  parseResponseFailure,
  postJson,
  requireWorkspace,
  withQuery,
  workspacePath,
  type ClientConfig,
  type QueryParamValue,
} from "../api";
import { SseDecoder } from "../sse";
import type { Operation, Run, RunLogChunk, RunLogPage } from "./runTypes";

/** Run inspection, cancellation, retries, live log streaming, and approval operations APIs. */

function runPath(
  config: ClientConfig,
  runId: string,
  suffix = "",
  query?: Record<string, QueryParamValue>,
): string {
  return workspacePath(requireWorkspace(config), withQuery(`/runs/${encodeSegment(runId)}${suffix}`, query));
}

export function getRun(config: ClientConfig, runId: string, signal?: AbortSignal) {
  return getJson<Run>(config, runPath(config, runId), signal);
}

/** Aborts a queued, leased, or running execution. */
export function cancelRun(config: ClientConfig, runId: string) {
  return postJson<{ run: Run; settled: boolean }>(config, runPath(config, runId, "/cancel"));
}

/** Queues a failed or unverified run again. */
export function retryRun(config: ClientConfig, runId: string) {
  return postJson<{ run: Run }>(config, runPath(config, runId, "/retry"));
}

export function listTopicRuns(config: ClientConfig, topicId: string, limit = 30, signal?: AbortSignal, beforeId?: string) {
  return getJson<Run[]>(
    config,
    workspacePath(
      requireWorkspace(config),
      withQuery(`/topics/${encodeSegment(topicId)}/runs`, { limit, before_id: beforeId }),
    ),
    signal,
  );
}

/** Fetches a page of runtime logs either from tail or incrementally after a chunk id. */
export function listRunLogs(
  config: ClientConfig,
  runId: string,
  options: { after?: number; tail?: boolean; limit?: number } = {},
  signal?: AbortSignal,
) {
  return getJson<RunLogPage>(
    config,
    runPath(config, runId, "/logs", {
      tail: options.tail ? "1" : undefined,
      after: options.after && options.after > 0 ? options.after : undefined,
      limit: options.limit || undefined,
    }),
    signal,
  );
}

function runLogStreamUrl(config: ClientConfig, runId: string, after: number): string {
  return `${baseUrl(config)}${runPath(config, runId, "/logs/stream", { after: Math.max(0, after) })}`;
}

/** Follows the live SSE runtime log stream, backfilling from `after` and emitting chunks or reset notices. */
export async function streamRunLogs(
  config: ClientConfig,
  runId: string,
  options: {
    after: number;
    signal: AbortSignal;
    onChunk: (chunk: RunLogChunk) => void;
    onReset?: (reason: string) => void;
    fetchImpl?: typeof fetch;
  },
): Promise<void> {
  const doFetch = options.fetchImpl ?? fetch;
  const response = await doFetch(runLogStreamUrl(config, runId, options.after), {
    method: "GET",
    headers: {
      Accept: "text/event-stream",
      ...(config.token ? { Authorization: `Bearer ${config.token}` } : {}),
    },
    signal: options.signal,
  });
  if (!response.ok) {
    throw (await parseResponseFailure(response)) ?? new Error(`run log stream failed: ${response.status}`);
  }
  if (!response.body) return;

  const decoder = new SseDecoder();
  const reader = response.body.getReader();
  const textDecoder = new TextDecoder();
  const consume = (frames: ReturnType<SseDecoder["push"]>) => {
    for (const frame of frames) {
      if (frame.event === "chunk") {
        try {
          options.onChunk(JSON.parse(frame.data) as RunLogChunk);
        } catch {
          // Ignore malformed log chunk frames.
        }
        continue;
      }
      if (frame.event === "stream.reset") {
        let reason = "unknown";
        try {
          const payload = JSON.parse(frame.data) as { reason?: unknown };
          if (typeof payload.reason === "string") reason = payload.reason;
        } catch {
          // Keep default reason.
        }
        options.onReset?.(reason);
      }
    }
  };
  try {
    for (;;) {
      const { value, done } = await reader.read();
      if (done) break;
      consume(decoder.push(textDecoder.decode(value, { stream: true })));
    }
    consume(decoder.flush());
  } finally {
    reader.releaseLock();
  }
}

export function listOperations(config: ClientConfig, runId: string, signal?: AbortSignal) {
  return getJson<Operation[]>(config, runPath(config, runId, "/operations"), signal);
}

/** Approves or rejects a pending operation request, echoing `params_digest` for confirmation. */
export function decideOperation(
  config: ClientConfig,
  operationId: string,
  decision: "approved" | "rejected",
  paramsDigest?: string,
  note?: string,
) {
  return postJson<Operation>(
    config,
    workspacePath(requireWorkspace(config), `/operations/${encodeSegment(operationId)}/decision`),
    { decision, params_digest: paramsDigest, note },
  );
}
