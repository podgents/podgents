import { useCallback, useEffect, useRef, useState } from "react";

import type { ClientConfig } from "@/lib/api";
import { listTopicResources, type TopicResource } from "@/lib/conversation";
import { useMinimumVisible } from "./useMinimumVisible";

export interface TopicResourcesState {
  items: TopicResource[];
  loading: boolean;
  failed: boolean;
  /** True once this topic's first read finished, so the panel can keep one loading state instead of shifting section by section. */
  settled: boolean;
  reload: () => void;
}

/**
 * Files and links the topic produced.
 *
 * The detail pane shows the newest few and opens the rest in a dialog, so the server aggregates
 * the whole topic: refetch when the topic changes or a new message arrives, not per loaded page.
 */
export function useTopicResources(
  config: ClientConfig,
  topicId: string | null,
  refreshKey?: string,
): TopicResourcesState {
  const scope = `${config.baseUrl}|${config.workspaceId}|${config.token}|${topicId}`;
  const [state, setState] = useState<{ scope: string; items: TopicResource[] }>({ scope, items: [] });
  const [loadingScope, setLoadingScope] = useState<string | null>(null);
  const [failureScope, setFailureScope] = useState<string | null>(null);
  const [settledScope, setSettledScope] = useState<string | null>(null);
  const [nonce, setNonce] = useState(0);
  const requestRef = useRef<AbortController | null>(null);
  const scopeRef = useRef(scope);
  scopeRef.current = scope;

  useEffect(() => {
    requestRef.current?.abort();
    requestRef.current = null;
    if (!topicId || !config.workspaceId || !config.token) {
      setState({ scope, items: [] });
      setLoadingScope(null);
      setFailureScope(null);
      setSettledScope(null);
      return;
    }
    const controller = new AbortController();
    requestRef.current = controller;
    setLoadingScope(scope);
    setFailureScope(null);
    listTopicResources(config, topicId, controller.signal)
      .then((items) => {
        if (!controller.signal.aborted && scopeRef.current === scope) setState({ scope, items });
      })
      .catch(() => {
        if (!controller.signal.aborted && scopeRef.current === scope) setFailureScope(scope);
      })
      .finally(() => {
        if (requestRef.current === controller) requestRef.current = null;
        // An aborted read is not an answer: a newer request owns the loading state and the settle flag.
        if (controller.signal.aborted || scopeRef.current !== scope) return;
        setLoadingScope(null);
        setSettledScope(scope);
      });
    return () => {
      controller.abort();
      if (requestRef.current === controller) requestRef.current = null;
    };
  }, [config.baseUrl, config.workspaceId, config.token, topicId, refreshKey, nonce, scope]);

  const reload = useCallback(() => setNonce((current) => current + 1), []);

  // Keep the skeleton visible long enough to register; a fast local response must not flash.
  const loading = useMinimumVisible(loadingScope === scope);
  return {
    items: state.scope === scope ? state.items : [],
    loading,
    failed: failureScope === scope,
    settled: settledScope === scope,
    reload,
  };
}
