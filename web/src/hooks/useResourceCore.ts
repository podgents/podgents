import { useCallback, useEffect, useRef, useState } from "react";
import { ApiFailure, isNetworkFailure } from "@/lib/errors";
import { invalidateShared, peekShared, readShared } from "@/lib/resourceCache";
import { useMinimumVisible } from "./useMinimumVisible";

export interface ResourceState<T> {
  data: T | null;
  loading: boolean;
  failure: ApiFailure | null;
  reload: () => void;
}

/** Normalizes any caught error into an ApiFailure. */
export function toApiFailure(err: unknown, netAware = false): ApiFailure {
  if (err instanceof ApiFailure) return err;
  const code = !netAware || isNetworkFailure(err) ? "unavailable" : "internal_error";
  return new ApiFailure({ code, message_key: `error.${code}`, retryable: true, schema_version: "v1", details: {} });
}

/** Shared-cache async resource hook with abort cleanup and minimum loading visibility. */
export function useResource<T>(
  key: string,
  load: (signal: AbortSignal) => Promise<T>,
  enabled = true,
  opts?: { minVisible?: boolean; networkAware?: boolean },
): ResourceState<T> {
  const [st, setSt] = useState<{ data: T | null; loading: boolean; failure: ApiFailure | null }>({
    data: null,
    loading: enabled,
    failure: null,
  });
  const [tick, setTick] = useState(0);
  const loadRef = useRef(load);
  loadRef.current = load;
  const net = opts?.networkAware ?? false;

  useEffect(() => {
    if (!enabled) {
      setSt((p) => (p.loading ? { ...p, loading: false } : p));
      return;
    }
    const cached = peekShared<T>(key);
    if (cached) {
      setSt({ data: cached.value, loading: false, failure: null });
      return;
    }
    let off = false;
    setSt((p) => ({ ...p, loading: true, failure: null }));
    const handle = readShared(key, (sig) => loadRef.current(sig));
    handle.promise.then(
      (data) => !off && setSt({ data, loading: false, failure: null }),
      (err) => !off && setSt((p) => ({ ...p, loading: false, failure: toApiFailure(err, net) })),
    );
    return () => {
      off = true;
      handle.release();
    };
  }, [key, enabled, tick, net]);

  const reload = useCallback(() => {
    invalidateShared(key);
    setTick((v) => v + 1);
  }, [key]);
  const visible = useMinimumVisible(st.loading);
  return { data: st.data, loading: opts?.minVisible === false ? st.loading : visible, failure: st.failure, reload };
}
