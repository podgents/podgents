import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";

import type { TopicStageSurface } from "@/components/topics/TopicStagePanel";

export interface TopicDrawerStageRequest {
  nonce: number;
  agentId?: string;
  surface?: TopicStageSurface;
}

export interface OpenTopicOptions {
  detailOpen?: boolean;
  openStage?: boolean;
  agentId?: string;
  surface?: TopicStageSurface;
}

export interface TopicDrawerValue {
  open: boolean;
  topicId: string | null;
  defaultDetailOpen: boolean;
  stageRequest: TopicDrawerStageRequest | null;
  openTopic: (topicId: string, options?: OpenTopicOptions) => void;
  selectTopic: (topicId: string) => void;
  closeTopic: () => void;
  notifyTopicMutated: (topicId: string) => void;
  subscribeTopicMutated: (listener: (topicId: string) => void) => () => void;
}

const TopicDrawerContext = createContext<TopicDrawerValue | null>(null);

/**
 * Owns the workspace's global topic side-drawer state so any page can inspect an active
 * topic and its embedded live stage without changing routes.
 */
export function TopicDrawerProvider({
  scope,
  children,
}: {
  scope: string;
  children: ReactNode;
}) {
  const [open, setOpen] = useState(false);
  const [topicId, setTopicId] = useState<string | null>(null);
  const [defaultDetailOpen, setDefaultDetailOpen] = useState(false);
  const [stageRequest, setStageRequest] = useState<TopicDrawerStageRequest | null>(null);
  const scopeRef = useRef(scope);
  const nonceRef = useRef(0);
  const mutationListenersRef = useRef(new Set<(topicId: string) => void>());

  // Reset drawer state when switching workspace or signed-in user.
  useEffect(() => {
    if (scopeRef.current === scope) return;
    scopeRef.current = scope;
    setOpen(false);
    setTopicId(null);
    setDefaultDetailOpen(false);
    setStageRequest(null);
  }, [scope]);

  const openTopic = useCallback((nextTopicId: string, options?: OpenTopicOptions) => {
    const trimmed = nextTopicId.trim();
    if (!trimmed) return;
    setTopicId(trimmed);
    if (options?.openStage || options?.agentId || options?.surface) {
      nonceRef.current += 1;
      setStageRequest({
        nonce: nonceRef.current,
        ...(options.agentId ? { agentId: options.agentId } : {}),
        ...(options.surface ? { surface: options.surface } : {}),
      });
      setDefaultDetailOpen(false);
    } else {
      setStageRequest(null);
      setDefaultDetailOpen(Boolean(options?.detailOpen));
    }
    setOpen(true);
  }, []);

  const selectTopic = useCallback((nextTopicId: string) => {
    const trimmed = nextTopicId.trim();
    if (!trimmed) return;
    setTopicId(trimmed);
    setStageRequest(null);
    setOpen(true);
  }, []);

  const closeTopic = useCallback(() => {
    setOpen(false);
    setDefaultDetailOpen(false);
    setStageRequest(null);
  }, []);

  const notifyTopicMutated = useCallback((mutatedTopicId: string) => {
    for (const listener of mutationListenersRef.current) {
      listener(mutatedTopicId);
    }
  }, []);

  const subscribeTopicMutated = useCallback((listener: (mutatedTopicId: string) => void) => {
    mutationListenersRef.current.add(listener);
    return () => {
      mutationListenersRef.current.delete(listener);
    };
  }, []);

  const value = useMemo<TopicDrawerValue>(
    () => ({
      open,
      topicId,
      defaultDetailOpen,
      stageRequest,
      openTopic,
      selectTopic,
      closeTopic,
      notifyTopicMutated,
      subscribeTopicMutated,
    }),
    [open, topicId, defaultDetailOpen, stageRequest, openTopic, selectTopic, closeTopic, notifyTopicMutated, subscribeTopicMutated],
  );

  return <TopicDrawerContext.Provider value={value}>{children}</TopicDrawerContext.Provider>;
}

/** Optional accessor: standalone shells and tests without a provider simply omit the drawer. */
export function useOptionalTopicDrawer(): TopicDrawerValue | null {
  return useContext(TopicDrawerContext);
}
