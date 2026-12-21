import { useCallback, useEffect, useRef, useState } from "react";
import { useEventStream, useMeta } from "@/hooks/useControlPlane";
import type { ClientConfig } from "@/lib/api";
import { getRun, type Run } from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { eventStreamStallTimeoutMs } from "@/lib/streamHealth";
import { isCatalogReady, useEventRefresh } from "./useAsyncResource";

export function useTopicRun(config: ClientConfig, topicId: string, runId: string) {
  const ready = isCatalogReady(config), stream = useEventStream(config, ready, { stallTimeoutMs: eventStreamStallTimeoutMs(useMeta(config).meta) });
  const [st, setSt] = useState<{ run: Run | null; loading: boolean; failure: ApiFailure | null; missing: boolean }>({ run: null, loading: true, failure: null, missing: false });
  const reqRef = useRef<AbortController | null>(null);
  const reload = useCallback(async () => {
    if (!isCatalogReady(config)) return;
    reqRef.current?.abort(); const ctrl = new AbortController(); reqRef.current = ctrl; setSt((p) => ({ ...p, loading: true }));
    try { const d = await getRun(config, runId, ctrl.signal); if (!ctrl.signal.aborted) setSt({ run: d.topic_id === topicId ? d : null, loading: false, failure: null, missing: d.topic_id !== topicId }); }
    catch (err) { if (!ctrl.signal.aborted) { const nf = err instanceof ApiFailure && err.code === "not_found"; setSt((p) => ({ run: nf ? null : p.run, loading: false, failure: err as ApiFailure, missing: nf })); } }
  }, [config, topicId, runId]);
  useEffect(() => { setSt({ run: null, loading: true, failure: null, missing: false }); void reload(); return () => reqRef.current?.abort(); }, [reload]);
  useEventRefresh(stream, ready, (e) => e.subject?.topic_id === topicId, () => void reload(), { debounceMs: 300 });
  return { ...st, reload };
}
