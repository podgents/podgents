import { useCallback, useEffect, useRef, useState } from "react";

import { useEventStream, useMeta } from "@/hooks/useControlPlane";
import type { ClientConfig } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { getRun, type Run } from "@/lib/conversation";
import { eventStreamStallTimeoutMs } from "@/lib/streamHealth";

/** Skip the request without a workspace or token, matching the topic page guard. */
function isReady(config: ClientConfig): boolean {
  return Boolean(config.workspaceId && config.token);
}

interface TopicRunView {
  run: Run | null;
  loading: boolean;
  failure: ApiFailure | null;
  /** Kept separate from network failures so the page can distinguish a missing run (pruned or not in this topic). */
  missing: boolean;
  reload: () => Promise<void>;
}

/**
 * Load a run by ID (not limited to the recent list window) and refresh on topic events.
 */
export function useTopicRun(config: ClientConfig, topicId: string, runId: string): TopicRunView {
  const metaState = useMeta(config);
  const stream = useEventStream(config, Boolean(config.workspaceId && config.token), {
    stallTimeoutMs: eventStreamStallTimeoutMs(metaState.meta),
  });
  const [run, setRun] = useState<Run | null>(null);
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [missing, setMissing] = useState(false);
  const seenCursorRef = useRef(0);
  const requestRef = useRef<AbortController | null>(null);

  const reload = useCallback(async () => {
    if (!isReady(config)) return;
    requestRef.current?.abort();
    const controller = new AbortController();
    requestRef.current = controller;
    setLoading(true);
    try {
      const detail = await getRun(config, runId, controller.signal);
      if (controller.signal.aborted) return;
      const found = detail.topic_id === topicId ? detail : null;
      setRun(found);
      setMissing(found === null);
      setFailure(null);
    } catch (error) {
      if (controller.signal.aborted) return;
      const notFound = error instanceof ApiFailure && error.code === "not_found";
      if (notFound) setRun(null);
      setMissing(notFound);
      setFailure(error as ApiFailure);
    } finally {
      if (!controller.signal.aborted) setLoading(false);
    }
  }, [config, topicId, runId]);

  useEffect(() => {
    setRun(null);
    setMissing(false);
    void reload();
    return () => requestRef.current?.abort();
  }, [reload]);

  // Event-driven refresh: only topic events count; coalesce bursts within 300ms into one fetch.
  useEffect(() => {
    if (stream.cursor <= seenCursorRef.current) return;
    const fresh = stream.events.filter((event) => event.sequence > seenCursorRef.current);
    seenCursorRef.current = stream.cursor;
    if (!fresh.some((event) => event.subject?.topic_id === topicId)) return;
    const timer = window.setTimeout(() => void reload(), 300);
    return () => window.clearTimeout(timer);
  }, [stream.cursor, stream.events, topicId, reload]);

  return { run, loading, failure, missing, reload };
}

