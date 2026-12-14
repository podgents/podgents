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

import type { BotStageSurface } from "@/components/bot/BotDesktopTab";
import type { BotPanelTab } from "@/components/bot/BotPanel";
import { catalogKey, useAgents } from "@/hooks/useCatalog";
import { useEventStream } from "@/hooks/useControlPlane";
import type { ClientConfig } from "@/lib/api";
import type { BotState } from "@/lib/bot";
import { agentUsable, type Agent } from "@/lib/catalog";
import { subscribeSharedInvalidation } from "@/lib/resourceCache";

const STORAGE_PREFIX = "podgents.botDock";

const BOT_DOCK_EVENT_TYPES = new Set([
  "bot.updated",
  "bot.wakeup.updated",
  "bot.takeover.updated",
  "agent.updated",
  "agent.deleted",
  "run.started",
  "run.succeeded",
  "run.failed",
  "run.cancelled",
  "run.no_reply",
  "run.waiting",
  "operation.requested",
  "operation.decided",
  "operation.expired",
  "operation.voided",
]);

export type WorkspaceEventStream = ReturnType<typeof useEventStream>;

export interface OpenBotOptions {
  panelTab?: BotPanelTab;
  stageSurface?: BotStageSurface;
  openInspector?: boolean;
}

export interface BotOpenIntent extends OpenBotOptions {
  nonce: number;
  agentId: string | null;
}

export interface BotDockValue {
  bots: Agent[];
  loading: boolean;
  open: boolean;
  activeBotId: string | null;
  activeBot: Agent | null;
  openIntent: BotOpenIntent | null;
  /** Live workspace SSE stream shared with the Bot side drawer to avoid opening a duplicate stream. */
  stream: WorkspaceEventStream;
  openBot: (agentId?: string, options?: OpenBotOptions) => void;
  toggleBot: (agentId?: string) => void;
  selectBot: (agentId: string) => void;
  closeBot: () => void;
  refresh: () => void;
}

const BotDockContext = createContext<BotDockValue | null>(null);

function storageKey(scope: string): string {
  return `${STORAGE_PREFIX}.${scope}`;
}

function readStoredBotId(scope: string): string | null {
  try {
    const raw = window.localStorage.getItem(storageKey(scope));
    return raw && raw.trim() ? raw.trim() : null;
  } catch {
    return null;
  }
}

function writeStoredBotId(scope: string, agentId: string | null) {
  try {
    if (agentId) window.localStorage.setItem(storageKey(scope), agentId);
    else window.localStorage.removeItem(storageKey(scope));
  } catch {
    /* Private mode: selection stays in memory for this session. */
  }
}

/** Priority weight used when picking a default Bot or choosing which Bots surface in a crowded dock. */
export function botStatePriority(state?: BotState): number {
  switch (state) {
    case "needs_you":
    case "budget_reached":
      return 4;
    case "working":
    case "queued":
      return 3;
    case "sleeping":
      return 2;
    case "paused":
      return 1;
    default:
      return 0;
  }
}

function pickDefaultBot(bots: readonly Agent[]): Agent | null {
  if (bots.length === 0) return null;
  let best = bots[0]!;
  let bestScore = botStatePriority(best.bot?.state);
  for (let index = 1; index < bots.length; index++) {
    const candidate = bots[index]!;
    const score = botStatePriority(candidate.bot?.state);
    if (score > bestScore) {
      best = candidate;
      bestScore = score;
    }
  }
  return best;
}

/**
 * Owns the workspace's always-reachable topbar Bot roster and side drawer state.
 *
 * Reads the shared `agents` catalog cache so mounting alongside other pages adds no duplicate
 * initial fetch, reacts to explicit cache invalidations and live SSE Bot/run events, and persists
 * the last opened Bot per workspace and user.
 */
export function BotDockProvider({
  config,
  scope,
  stallTimeoutMs = null,
  enabled = true,
  children,
}: {
  config: ClientConfig;
  scope: string;
  stallTimeoutMs?: number | null;
  enabled?: boolean;
  children: ReactNode;
}) {
  const agentsState = useAgents(config, enabled);
  const [open, setOpen] = useState(false);
  const [selectedId, setSelectedId] = useState<string | null>(() => readStoredBotId(scope));
  const [openIntent, setOpenIntent] = useState<BotOpenIntent | null>(null);
  const intentNonceRef = useRef(0);
  const scopeRef = useRef(scope);
  const selfInvalidatingRef = useRef(false);
  const reloadRef = useRef(agentsState.reload);
  reloadRef.current = agentsState.reload;

  const bots = useMemo(
    () =>
      (agentsState.data ?? []).filter(
        (agent) => !agent.archived_at && Boolean(agent.bot?.enabled) && agentUsable(agent),
      ),
    [agentsState.data],
  );

  // Reset drawer state when switching workspace or signed-in user.
  useEffect(() => {
    if (scopeRef.current === scope) return;
    scopeRef.current = scope;
    setOpen(false);
    setOpenIntent(null);
    setSelectedId(readStoredBotId(scope));
  }, [scope]);

  const activeBot = useMemo(() => {
    if (bots.length === 0) return null;
    if (selectedId) {
      const match = bots.find((item) => item.id === selectedId);
      if (match) return match;
    }
    return pickDefaultBot(bots);
  }, [bots, selectedId]);

  const activeBotId = activeBot?.id ?? null;

  // Close the drawer if all Bots were disabled or the user lost access.
  useEffect(() => {
    if (open && !agentsState.loading && bots.length === 0) {
      setOpen(false);
    }
  }, [open, agentsState.loading, bots.length]);

  const refresh = useCallback(() => {
    selfInvalidatingRef.current = true;
    try {
      reloadRef.current();
    } finally {
      selfInvalidatingRef.current = false;
    }
  }, []);

  // Stay in sync immediately whenever another surface enables, disables, or updates a Bot.
  const agentsCacheKey = catalogKey(config, "agents");
  useEffect(() => {
    if (!enabled || !config.workspaceId || !config.token) return;
    let timer: number | null = null;
    const unsubscribe = subscribeSharedInvalidation(agentsCacheKey, () => {
      if (selfInvalidatingRef.current) return;
      if (timer !== null) window.clearTimeout(timer);
      timer = window.setTimeout(() => {
        timer = null;
        refresh();
      }, 0);
    });
    return () => {
      unsubscribe();
      if (timer !== null) window.clearTimeout(timer);
    };
  }, [agentsCacheKey, config.token, config.workspaceId, enabled, refresh]);

  // Subscribe to workspace SSE events once at least one Bot exists so live working/attention cues stay current.
  const stream = useEventStream(
    config,
    enabled && bots.length > 0 && Boolean(config.workspaceId && config.token),
    { stallTimeoutMs },
  );
  const lastSeqRef = useRef(0);
  const lastResetRef = useRef(0);
  const refreshTimerRef = useRef<number | null>(null);
  const botsRef = useRef<Agent[]>(bots);
  botsRef.current = bots;

  const clearScheduledRefresh = useCallback(() => {
    if (refreshTimerRef.current !== null) {
      window.clearTimeout(refreshTimerRef.current);
      refreshTimerRef.current = null;
    }
  }, []);

  const scheduleRefresh = useCallback(() => {
    if (refreshTimerRef.current !== null) return;
    refreshTimerRef.current = window.setTimeout(() => {
      refreshTimerRef.current = null;
      refresh();
    }, 400);
  }, [refresh]);

  useEffect(() => {
    lastSeqRef.current = 0;
    lastResetRef.current = 0;
    clearScheduledRefresh();
  }, [scope, clearScheduledRefresh]);

  useEffect(() => {
    if (!enabled || bots.length === 0) clearScheduledRefresh();
    return clearScheduledRefresh;
  }, [enabled, bots.length, clearScheduledRefresh]);

  useEffect(() => {
    if (!enabled || bots.length === 0) return;
    if (stream.resetCount > lastResetRef.current) {
      lastResetRef.current = stream.resetCount;
      lastSeqRef.current = stream.cursor;
      clearScheduledRefresh();
      refresh();
    }
  }, [enabled, bots.length, stream.resetCount, stream.cursor, clearScheduledRefresh, refresh]);

  useEffect(() => {
    if (!enabled || bots.length === 0 || stream.events.length === 0) return;
    let maxSeq = lastSeqRef.current;
    let matched = false;
    const botIds = new Set(botsRef.current.map((item) => item.id));
    const homeTopics = new Set(
      botsRef.current.map((item) => item.bot?.home_topic_id).filter((id): id is string => Boolean(id)),
    );
    for (const envelope of stream.events) {
      if (envelope.sequence <= lastSeqRef.current) continue;
      if (envelope.sequence > maxSeq) maxSeq = envelope.sequence;
      if (!BOT_DOCK_EVENT_TYPES.has(envelope.type)) continue;
      if (envelope.type === "bot.updated" || envelope.type === "agent.updated" || envelope.type === "agent.deleted") {
        matched = true;
        continue;
      }
      if (envelope.subject?.agent_id && botIds.has(envelope.subject.agent_id)) {
        matched = true;
        continue;
      }
      if (envelope.subject?.topic_id && homeTopics.has(envelope.subject.topic_id)) {
        matched = true;
      }
    }
    if (maxSeq > lastSeqRef.current) lastSeqRef.current = maxSeq;
    if (matched) scheduleRefresh();
  }, [enabled, bots.length, stream.events, scheduleRefresh]);

  // Refresh Bot states when returning to a backgrounded tab.
  useEffect(() => {
    if (!enabled) return;
    const onVisible = () => {
      if (document.visibilityState === "visible") refresh();
    };
    document.addEventListener("visibilitychange", onVisible);
    return () => document.removeEventListener("visibilitychange", onVisible);
  }, [enabled, refresh]);

  const selectBot = useCallback(
    (agentId: string) => {
      setSelectedId(agentId);
      setOpenIntent(null);
      writeStoredBotId(scope, agentId);
    },
    [scope],
  );

  const openBot = useCallback(
    (agentId?: string, options?: OpenBotOptions) => {
      const targetId = agentId ?? (selectedId || activeBotId);
      if (agentId) {
        setSelectedId(agentId);
        writeStoredBotId(scope, agentId);
      } else if (!selectedId && activeBotId) {
        setSelectedId(activeBotId);
        writeStoredBotId(scope, activeBotId);
      }
      if (options && (options.panelTab || options.stageSurface || options.openInspector)) {
        intentNonceRef.current += 1;
        setOpenIntent({
          ...options,
          nonce: intentNonceRef.current,
          agentId: targetId ?? null,
        });
      } else {
        setOpenIntent(null);
      }
      setOpen(true);
    },
    [activeBotId, scope, selectedId],
  );

  const closeBot = useCallback(() => {
    setOpen(false);
    setOpenIntent(null);
  }, []);

  const toggleBot = useCallback(
    (agentId?: string) => {
      if (open) {
        if (!agentId || agentId === activeBotId) {
          setOpen(false);
          return;
        }
        selectBot(agentId);
        return;
      }
      openBot(agentId);
    },
    [activeBotId, open, openBot, selectBot],
  );

  // Global Cmd+. / Ctrl+. toggles the Bot side drawer from any page.
  useEffect(() => {
    if (!enabled || bots.length === 0) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.altKey || event.shiftKey) return;
      if (!(event.metaKey || event.ctrlKey)) return;
      if (event.key !== ".") return;
      event.preventDefault();
      toggleBot();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [enabled, bots.length, toggleBot]);

  const value = useMemo<BotDockValue>(
    () => ({
      bots,
      loading: agentsState.loading,
      open,
      activeBotId,
      activeBot,
      openIntent,
      stream,
      openBot,
      toggleBot,
      selectBot,
      closeBot,
      refresh,
    }),
    [activeBot, activeBotId, agentsState.loading, bots, closeBot, open, openBot, openIntent, refresh, selectBot, stream, toggleBot],
  );

  return <BotDockContext.Provider value={value}>{children}</BotDockContext.Provider>;
}

/** Optional accessor: standalone shells and tests without a provider simply omit the dock. */
export function useOptionalBotDock(): BotDockValue | null {
  return useContext(BotDockContext);
}
