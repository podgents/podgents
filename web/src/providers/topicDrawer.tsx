import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { TopicStageSurface } from "@/components/topics/TopicStagePanel";

export interface TopicDrawerStageRequest { nonce: number; agentId?: string; surface?: TopicStageSurface; }
export interface OpenTopicOptions { detailOpen?: boolean; openStage?: boolean; agentId?: string; surface?: TopicStageSurface; }
export interface TopicDrawerValue {
  open: boolean; topicId: string | null; defaultDetailOpen: boolean; stageRequest: TopicDrawerStageRequest | null;
  openTopic: (id: string, options?: OpenTopicOptions) => void; selectTopic: (id: string) => void; closeTopic: () => void;
  notifyTopicMutated: (id: string) => void; subscribeTopicMutated: (listener: (id: string) => void) => () => void;
}
const Ctx = createContext<TopicDrawerValue | null>(null);
const CLOSED = { open: false, topicId: null as string | null, defaultDetailOpen: false, stageRequest: null as TopicDrawerStageRequest | null };

/** Owns the global topic side-drawer state and topic mutation subscriptions. */
export function TopicDrawerProvider({ scope, children }: { scope: string; children: ReactNode }) {
  const [st, setSt] = useState(CLOSED);
  const rt = useRef({ scope, nonce: 0, listeners: new Set<(id: string) => void>() });
  useEffect(() => { if (rt.current.scope !== scope) { rt.current.scope = scope; setSt(CLOSED); } }, [scope]);

  const openTopic = useCallback((id: string, o?: OpenTopicOptions) => {
    const t = id.trim();
    if (!t) return;
    const hasStage = Boolean(o?.openStage || o?.agentId || o?.surface);
    const stageRequest = hasStage ? { nonce: ++rt.current.nonce, ...(o?.agentId ? { agentId: o.agentId } : {}), ...(o?.surface ? { surface: o.surface } : {}) } : null;
    setSt({ open: true, topicId: t, defaultDetailOpen: hasStage ? false : Boolean(o?.detailOpen), stageRequest });
  }, []);
  const selectTopic = useCallback((id: string) => { const t = id.trim(); if (t) setSt((p) => ({ ...p, open: true, topicId: t, stageRequest: null })); }, []);
  const closeTopic = useCallback(() => setSt((p) => ({ ...p, open: false, defaultDetailOpen: false, stageRequest: null })), []);
  const notifyTopicMutated = useCallback((id: string) => { for (const l of rt.current.listeners) l(id); }, []);
  const subscribeTopicMutated = useCallback((l: (id: string) => void) => { rt.current.listeners.add(l); return () => { rt.current.listeners.delete(l); }; }, []);

  const value = useMemo<TopicDrawerValue>(() => ({ ...st, openTopic, selectTopic, closeTopic, notifyTopicMutated, subscribeTopicMutated }), [st, openTopic, selectTopic, closeTopic, notifyTopicMutated, subscribeTopicMutated]);
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export const useOptionalTopicDrawer = (): TopicDrawerValue | null => useContext(Ctx);
