import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { EventEnvelope } from "@contracts/event-envelope";

import type { ClientConfig } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";

export interface LiveResourceState<T> {
  data: T | null;
  loading: boolean;
  failure: ApiFailure | null;
  reload: () => void;
  setData: React.Dispatch<React.SetStateAction<T | null>>;
}

export interface BotStreamSource {
  events: EventEnvelope[];
  cursor?: number;
  resetReason?: string | null;
  resetCount?: number;
}

function normalizeFailure(error: unknown): ApiFailure {
  if (error instanceof ApiFailure) return error;
  return new ApiFailure({
    code: "unavailable",
    message_key: "error.unavailable",
    retryable: true,
    schema_version: "v1",
    details: {},
  });
}

export function isBotClientReady(
  config: ClientConfig,
  agentId: string,
): config is ClientConfig & { workspaceId: string; token: string } {
  return Boolean(config.workspaceId && config.token && agentId);
}

export function botResourceScope(config: ClientConfig, agentId: string, resource: string): string {
  return `${config.baseUrl}|${config.workspaceId ?? ""}|${config.token ? "t" : ""}|${agentId}|${resource}`;
}

/** Fetches and caches a scoped resource with abort handling and stale-response protection. */
export function useLiveFetch<T>(
  scopeKey: string,
  enabled: boolean,
  loader: (signal: AbortSignal) => Promise<T>,
): LiveResourceState<T> {
  const [data, setData] = useState<T | null>(null);
  const [loading, setLoading] = useState(enabled);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [tick, setTick] = useState(0);
  const loaderRef = useRef(loader);
  loaderRef.current = loader;
  const loadedScopeRef = useRef<string | null>(null);
  const requestGenRef = useRef(0);

  const setDataGuarded = useCallback<React.Dispatch<React.SetStateAction<T | null>>>((value) => {
    // Discard any older in-flight read so a fresh mutation response is never reverted.
    requestGenRef.current += 1;
    setData(value);
  }, []);

  useEffect(() => {
    if (!enabled) {
      setLoading(false);
      if (loadedScopeRef.current !== scopeKey) {
        setData(null);
        setFailure(null);
      }
      return;
    }

    const scopeChanged = loadedScopeRef.current !== scopeKey;
    if (scopeChanged) {
      setData(null);
      setFailure(null);
      setLoading(true);
    }

    const controller = new AbortController();
    const gen = ++requestGenRef.current;
    let active = true;

    void loaderRef
      .current(controller.signal)
      .then((value) => {
        if (!active || controller.signal.aborted || gen !== requestGenRef.current) return;
        loadedScopeRef.current = scopeKey;
        setData(value);
        setFailure(null);
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (!active || controller.signal.aborted || gen !== requestGenRef.current) return;
        setFailure(normalizeFailure(error));
        setLoading(false);
      });

    return () => {
      active = false;
      controller.abort();
    };
  }, [scopeKey, enabled, tick]);

  const reload = useCallback(() => {
    setTick((value) => value + 1);
  }, []);

  return useMemo(
    () => ({ data, loading, failure, reload, setData: setDataGuarded }),
    [data, loading, failure, reload, setDataGuarded],
  );
}

/**
 * Triggers `onMatch` when unseen workspace SSE events satisfy `predicate`, or on stream resets.
 * Coalesces burst triggers within the same microtask turn to avoid redundant back-to-back reloads.
 */
export function useEventRefresh(
  stream: BotStreamSource | undefined,
  enabled: boolean,
  predicate: (envelope: EventEnvelope) => boolean,
  onMatch: () => void,
) {
  const events = stream?.events;
  const cursor = stream?.cursor;
  const resetReason = stream?.resetReason;
  const resetCount = stream?.resetCount;

  const lastSeqRef = useRef(events && events.length > 0 ? events[events.length - 1]!.sequence : 0);
  const lastResetCountRef = useRef(resetCount ?? 0);
  const lastResetReasonRef = useRef<string | null>(resetReason ?? null);
  const predicateRef = useRef(predicate);
  predicateRef.current = predicate;
  const onMatchRef = useRef(onMatch);
  onMatchRef.current = onMatch;
  const enabledRef = useRef(enabled);
  enabledRef.current = enabled;
  const pendingMatchRef = useRef(false);

  const scheduleMatch = useCallback(() => {
    if (pendingMatchRef.current) return;
    pendingMatchRef.current = true;
    queueMicrotask(() => {
      if (!pendingMatchRef.current) return;
      pendingMatchRef.current = false;
      if (!enabledRef.current) return;
      onMatchRef.current();
    });
  }, []);

  useEffect(() => {
    if (!enabled) {
      pendingMatchRef.current = false;
    }
    return () => {
      pendingMatchRef.current = false;
    };
  }, [enabled]);

  useEffect(() => {
    if (!enabled) return;
    if (resetCount !== undefined) {
      if (resetCount > lastResetCountRef.current) {
        lastResetCountRef.current = resetCount;
        lastResetReasonRef.current = resetReason ?? null;
        lastSeqRef.current = cursor ?? 0;
        scheduleMatch();
      }
      return;
    }
    if (resetReason && resetReason !== lastResetReasonRef.current) {
      lastResetReasonRef.current = resetReason;
      lastSeqRef.current = cursor ?? 0;
      scheduleMatch();
    }
  }, [resetCount, resetReason, cursor, enabled, scheduleMatch]);

  useEffect(() => {
    if (!enabled || !events || events.length === 0) return;
    let maxSeq = lastSeqRef.current;
    let matched = false;
    for (const envelope of events) {
      if (envelope.sequence <= lastSeqRef.current) continue;
      if (envelope.sequence > maxSeq) maxSeq = envelope.sequence;
      if (predicateRef.current(envelope)) matched = true;
    }
    if (maxSeq > lastSeqRef.current) {
      lastSeqRef.current = maxSeq;
    }
    if (matched) scheduleMatch();
  }, [events, enabled, scheduleMatch]);
}
