import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import type { BotStageSurface } from "@/components/bot/BotDesktopTab";
import type { BotPanelTab } from "@/components/bot/BotPanel";
import { lsGet, lsSet, useEventRefresh } from "@/hooks/useAsyncResource";
import { catalogKey, useAgents } from "@/hooks/useCatalog";
import { useEventStream } from "@/hooks/useControlPlane";
import { useOnVisible } from "@/hooks/usePolling";
import type { ClientConfig } from "@/lib/api";
import type { BotState } from "@/lib/bot";
import { agentUsable, type Agent } from "@/lib/catalog";
import { subscribeSharedInvalidation } from "@/lib/resourceCache";

const DOCK_EVENTS = new Set(["bot.updated", "bot.wakeup.updated", "bot.takeover.updated", "agent.updated", "agent.deleted", "run.started", "run.succeeded", "run.failed", "run.cancelled", "run.no_reply", "run.waiting", "operation.requested", "operation.decided", "operation.expired", "operation.voided"]);
export type WorkspaceEventStream = ReturnType<typeof useEventStream>;
export interface OpenBotOptions { panelTab?: BotPanelTab; stageSurface?: BotStageSurface; openInspector?: boolean; }
export interface BotOpenIntent extends OpenBotOptions { nonce: number; agentId: string | null; }
export interface BotDockValue {
  bots: Agent[]; loading: boolean; open: boolean; activeBotId: string | null; activeBot: Agent | null; openIntent: BotOpenIntent | null; stream: WorkspaceEventStream;
  openBot: (agentId?: string, options?: OpenBotOptions) => void; toggleBot: (agentId?: string) => void; selectBot: (agentId: string) => void; closeBot: () => void; refresh: () => void;
}
const Ctx = createContext<BotDockValue | null>(null);
const storeKey = (scope: string) => `podgents.botDock.${scope}`;

export const botStatePriority = (s?: BotState) => (s === "needs_you" || s === "budget_reached" ? 4 : s === "working" || s === "queued" ? 3 : s === "sleeping" ? 2 : s === "paused" ? 1 : 0);

/** Owns the workspace Bot roster, side drawer state, and shared workspace SSE stream. */
export function BotDockProvider({ config, scope, stallTimeoutMs = null, enabled = true, children }: { config: ClientConfig; scope: string; stallTimeoutMs?: number | null; enabled?: boolean; children: ReactNode }) {
  const agents = useAgents(config, enabled);
  const [open, setOpen] = useState(false);
  const [selectedId, setSelectedId] = useState<string | null>(() => lsGet(storeKey(scope))?.trim() || null);
  const [openIntent, setOpenIntent] = useState<BotOpenIntent | null>(null);
  const bots = useMemo(() => (agents.data ?? []).filter((a) => !a.archived_at && Boolean(a.bot?.enabled) && agentUsable(a)), [agents.data]);
  const rt = useRef({ nonce: 0, scope, selfInv: false, reload: agents.reload, bots });
  rt.current.reload = agents.reload; rt.current.bots = bots;

  useEffect(() => { if (rt.current.scope !== scope) { rt.current.scope = scope; setOpen(false); setOpenIntent(null); setSelectedId(lsGet(storeKey(scope))?.trim() || null); } }, [scope]);
  const activeBot = useMemo(() => (!bots.length ? null : (selectedId && bots.find((b) => b.id === selectedId)) || bots.reduce((a, b) => (botStatePriority(b.bot?.state) > botStatePriority(a.bot?.state) ? b : a))), [bots, selectedId]);
  const activeBotId = activeBot?.id ?? null;
  useEffect(() => { if (open && !agents.loading && !bots.length) setOpen(false); }, [open, agents.loading, bots.length]);

  const refresh = useCallback(() => { rt.current.selfInv = true; try { rt.current.reload(); } finally { rt.current.selfInv = false; } }, []);
  const agentsKey = catalogKey(config, "agents");
  useEffect(() => {
    if (!enabled || !config.workspaceId || !config.token) return;
    let t: number | null = null;
    const unsub = subscribeSharedInvalidation(agentsKey, () => {
      if (rt.current.selfInv) return;
      if (t !== null) window.clearTimeout(t);
      t = window.setTimeout(() => { t = null; refresh(); }, 0);
    });
    return () => { unsub(); if (t !== null) window.clearTimeout(t); };
  }, [agentsKey, config.token, config.workspaceId, enabled, refresh]);

  const stream = useEventStream(config, enabled && bots.length > 0 && Boolean(config.workspaceId && config.token), { stallTimeoutMs });
  useEventRefresh(
    stream, enabled && bots.length > 0,
    (env) => DOCK_EVENTS.has(env.type) && (env.type === "bot.updated" || env.type === "agent.updated" || env.type === "agent.deleted" || Boolean(env.subject?.agent_id && rt.current.bots.some((b) => b.id === env.subject?.agent_id)) || Boolean(env.subject?.topic_id && rt.current.bots.some((b) => b.bot?.home_topic_id === env.subject?.topic_id))),
    refresh, { debounceMs: 400, onReset: refresh, scopeKey: scope },
  );
  useOnVisible(refresh, enabled);

  const selectBot = useCallback((id: string) => { setSelectedId(id); setOpenIntent(null); lsSet(storeKey(scope), id); }, [scope]);
  const openBot = useCallback((id?: string, o?: OpenBotOptions) => {
    const target = id ?? (selectedId || activeBotId);
    if (id) { setSelectedId(id); lsSet(storeKey(scope), id); }
    else if (!selectedId && activeBotId) { setSelectedId(activeBotId); lsSet(storeKey(scope), activeBotId); }
    setOpenIntent(o && (o.panelTab || o.stageSurface || o.openInspector) ? { ...o, nonce: ++rt.current.nonce, agentId: target ?? null } : null);
    setOpen(true);
  }, [activeBotId, scope, selectedId]);
  const closeBot = useCallback(() => { setOpen(false); setOpenIntent(null); }, []);
  const toggleBot = useCallback((id?: string) => { if (open) { if (!id || id === activeBotId) setOpen(false); else selectBot(id); } else openBot(id); }, [activeBotId, open, openBot, selectBot]);

  useEffect(() => {
    if (!enabled || !bots.length) return;
    const onKey = (e: KeyboardEvent) => { if (!e.defaultPrevented && !e.altKey && !e.shiftKey && (e.metaKey || e.ctrlKey) && e.key === ".") { e.preventDefault(); toggleBot(); } };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [enabled, bots.length, toggleBot]);

  const value = useMemo<BotDockValue>(() => ({ bots, loading: agents.loading, open, activeBotId, activeBot, openIntent, stream, openBot, toggleBot, selectBot, closeBot, refresh }), [activeBot, activeBotId, agents.loading, bots, closeBot, open, openBot, openIntent, refresh, selectBot, stream, toggleBot]);
  return <Ctx.Provider value={value}>{children}</Ctx.Provider>;
}

export const useOptionalBotDock = (): BotDockValue | null => useContext(Ctx);
