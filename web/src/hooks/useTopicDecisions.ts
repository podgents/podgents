import { useCallback, useEffect, useRef, useState } from "react";

import type { ClientConfig } from "@/lib/api";
import { listTopicDecisions, type TopicDecision } from "@/lib/conversation";
import { useMinimumVisible } from "./useMinimumVisible";

export interface TopicDecisionsState {
  items: TopicDecision[];
  loading: boolean;
  failed: boolean;
  settled: boolean;
  reload: () => void;
  upsert: (decision: TopicDecision, expectedScope?: string) => void;
  remove: (decisionId: string, expectedScope?: string) => void;
  scope: string;
}

function sortDecisions(items: TopicDecision[]): TopicDecision[] {
  return [...items].sort((a, b) => {
    const byDecided = new Date(b.decided_at).getTime() - new Date(a.decided_at).getTime();
    if (byDecided !== 0) return byDecided;
    const byCreated = new Date(b.created_at).getTime() - new Date(a.created_at).getTime();
    if (byCreated !== 0) return byCreated;
    return b.id.localeCompare(a.id);
  });
}

/**
 * Decision ledger entries for a single topic.
 *
 * Refetches on topic switch and supports in-place upsert/remove after mutations so the sidebar
 * and ledger dialog stay in sync immediately without full page reloads.
 */
export function useTopicDecisions(config: ClientConfig, topicId: string | null): TopicDecisionsState {
  const scope = `${config.baseUrl}|${config.workspaceId}|${config.token}|${topicId}`;
  const [state, setState] = useState<{ scope: string; items: TopicDecision[] }>({ scope, items: [] });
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
    listTopicDecisions(config, topicId, {}, controller.signal)
      .then((items) => {
        if (!controller.signal.aborted && scopeRef.current === scope) {
          setState({ scope, items: sortDecisions(items) });
        }
      })
      .catch(() => {
        if (!controller.signal.aborted && scopeRef.current === scope) setFailureScope(scope);
      })
      .finally(() => {
        if (requestRef.current === controller) requestRef.current = null;
        if (controller.signal.aborted || scopeRef.current !== scope) return;
        setLoadingScope(null);
        setSettledScope(scope);
      });
    return () => {
      controller.abort();
      if (requestRef.current === controller) requestRef.current = null;
    };
  }, [config.baseUrl, config.workspaceId, config.token, topicId, nonce, scope]);

  const reload = useCallback(() => setNonce((current) => current + 1), []);

  const upsert = useCallback((decision: TopicDecision, expectedScope?: string) => {
    const activeScope = scopeRef.current;
    if (expectedScope && expectedScope !== activeScope) return;
    const expected = `${config.baseUrl}|${decision.workspace_id}|${config.token}|${decision.topic_id}`;
    if (expected !== activeScope) return;
    setState((current) => {
      const base = current.scope === activeScope ? current.items : [];
      const next = base.filter((item) => item.id !== decision.id);
      next.push(decision);
      return { scope: activeScope, items: sortDecisions(next) };
    });
  }, [config.baseUrl, config.token]);

  const remove = useCallback((decisionId: string, expectedScope?: string) => {
    const activeScope = scopeRef.current;
    if (expectedScope && expectedScope !== activeScope) return;
    setState((current) => {
      if (current.scope !== activeScope) return current;
      return { scope: activeScope, items: current.items.filter((item) => item.id !== decisionId) };
    });
  }, []);

  const loading = useMinimumVisible(loadingScope === scope);
  return {
    items: state.scope === scope ? state.items : [],
    loading,
    failed: failureScope === scope,
    settled: settledScope === scope,
    reload,
    upsert,
    remove,
    scope,
  };
}
