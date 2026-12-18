import { useCallback, useMemo, useState } from "react";
import type { EventEnvelope } from "@contracts/event-envelope";
import type { ClientConfig } from "@/lib/api";
import * as bot from "@/lib/bot";
import type { DesktopLiveStagePresentation, DesktopLiveStageStatus } from "@/lib/desktop";
import { useDesktopStageBridge, useEventRefresh, useScopedFetch, type BotStreamSource, type LiveResourceState } from "./useAsyncResource";
import { useStageSocket, type RemoteStageController, type UseRemoteStageOptions } from "./useStageSocket";

export type { BotStreamSource, LiveResourceState, RemoteStageController, UseRemoteStageOptions };
export interface LiveStageController { supported: boolean; status: DesktopLiveStageStatus | null; busy: boolean; open: (m?: "mini" | "expanded") => Promise<void>; hide: () => Promise<void>; setEnabled: (v: boolean) => Promise<void>; setPresentation?: (p: DesktopLiveStagePresentation) => Promise<void>; setCursorOverlay: (v: boolean) => Promise<void>; setForegroundApprovalRequired?: (r: boolean) => Promise<void>; }

const STATUS_EVENTS = new Set(["bot.updated", "bot.wakeup.updated", "bot.watcher.updated", "bot.webhook.updated", "bot.takeover.updated", "bot.todo.updated", "bot.memory.updated", "bot.memory_entry.updated", "run.queued", "run.started", "run.succeeded", "run.failed", "run.cancelled", "run.no_reply", "run.waiting", "operation.requested", "operation.decided", "operation.expired", "operation.voided"]);
type BotOpts = { enabled?: boolean; stream?: BotStreamSource };
const wSrc = (e: EventEnvelope) => (e.payload as { source?: string } | null)?.source;

function useBotRes<T>(c: ClientConfig, id: string, key: string, o: BotOpts | undefined, load: (ws: string, s: AbortSignal) => Promise<T>, pred: (e: EventEnvelope) => boolean): LiveResourceState<T> {
  const ws = c.workspaceId ?? "", ready = Boolean(ws && c.token && id) && (o?.enabled ?? true);
  const st = useScopedFetch<T>(`${c.baseUrl}|${ws}|${c.token ? "t" : ""}|${id}|${key}`, ready, (s) => load(ws, s), { silentReload: true });
  useEventRefresh(o?.stream, ready, pred, st.reload);
  return st;
}
const botHook = <T,>(key: string, fn: (c: ClientConfig, ws: string, id: string, s: AbortSignal) => Promise<T>, ev: string, src?: string) =>
  (c: ClientConfig, id: string, o?: BotOpts) => useBotRes(c, id, key, o, (ws, s) => fn(c, ws, id, s), (e) => e.subject?.agent_id === id && (e.type === ev || Boolean(src && e.type === "bot.wakeup.updated" && wSrc(e) === src)));

export function useBot(c: ClientConfig, id: string, o?: BotOpts) {
  const ws = c.workspaceId ?? "", ready = Boolean(ws && c.token && id) && (o?.enabled ?? true);
  const st = useScopedFetch<bot.BotView>(`${c.baseUrl}|${ws}|${c.token ? "t" : ""}|${id}|bot`, ready, (s) => bot.getBot(c, ws, id, s), { silentReload: true });
  const homeId = st.data?.home_topic_id;
  useEventRefresh(o?.stream, ready, (e) => STATUS_EVENTS.has(e.type) && (e.subject?.agent_id === id || Boolean(homeId && e.subject?.topic_id === homeId)), st.reload);
  return st;
}
export const useBotMemory = botHook("memory", bot.getBotMemory, "bot.memory.updated");
export const useBotTodos = botHook("todos", (c, ws, id, s) => bot.listBotTodos(c, ws, id, undefined, s), "bot.todo.updated");
export const useBotRoutines = botHook("routines", bot.listBotRoutines, "bot.updated", "routine");
export const useBotWatchers = botHook("watchers", bot.listBotWatchers, "bot.watcher.updated", "watcher");
export const useBotWebhooks = botHook("webhooks", bot.listBotWebhooks, "bot.webhook.updated", "webhook");
export const useBotMemoryEntries = (c: ClientConfig, id: string, o?: BotOpts & { status?: "active" | "archived" | "superseded" | "all" }) => useBotRes(c, id, `memory-entries:${o?.status ?? "all"}`, o, (ws, s) => bot.listBotMemoryEntries(c, ws, id, { status: o?.status ?? "all", limit: 200 }, s), (e) => e.type === "bot.memory_entry.updated" && e.subject?.agent_id === id);
export const useBotFollowups = (c: ClientConfig, id: string, o?: BotOpts & { limit?: number }) => useBotRes(c, id, `followups:${o?.limit ?? 50}`, o, (ws, s) => bot.listBotFollowups(c, ws, id, { status: "scheduled", limit: o?.limit ?? 50 }, s), (e) => (e.type === "bot.wakeup.updated" || e.type === "bot.todo.updated") && e.subject?.agent_id === id);
export const useBotWakeups = (c: ClientConfig, id: string, o?: BotOpts & { limit?: number }) => useBotRes(c, id, `wakeups:${o?.limit ?? 40}`, o, (ws, s) => bot.listBotWakeups(c, ws, id, { limit: o?.limit ?? 40 }, s), (e) => e.type === "bot.wakeup.updated" && e.subject?.agent_id === id);
export const useBotTakeovers = (c: ClientConfig, id: string, o?: BotOpts & { limit?: number }) => useBotRes(c, id, `takeovers:${o?.limit ?? 50}`, o, (ws, s) => bot.listBotTakeovers(c, ws, id, { limit: o?.limit ?? 50 }, s), (e) => e.type === "bot.takeover.updated" && e.subject?.agent_id === id);
export function useTopicTakeovers(c: ClientConfig, topicId: string, o?: BotOpts & { limit?: number }) {
  const ws = c.workspaceId ?? "", limit = o?.limit ?? 50, ready = Boolean(c.token && ws && topicId) && (o?.enabled ?? true);
  const st = useScopedFetch<bot.BotTakeover[]>(`${c.baseUrl}|${ws}|topic:${topicId}|takeovers:${limit}`, ready, (s) => bot.listTopicTakeovers(c, ws, topicId, { limit }, s), { silentReload: true });
  useEventRefresh(o?.stream, ready, (e) => e.type === "bot.takeover.updated" && (!e.subject?.topic_id || e.subject.topic_id === topicId), st.reload);
  return st;
}

export function useRemoteStage(o: UseRemoteStageOptions): RemoteStageController {
  const ws = o.config.workspaceId ?? "";
  return useStageSocket({
    ...o, canConnect: Boolean(ws && o.config.token && o.agentId && o.sessionName), connectKey: `${o.config.baseUrl}|${o.config.token}|${ws}|${o.agentId}|${o.sessionName}`, trackBlur: true, activeAsConnected: true,
    createTicket: (cfg, tid, signal) => bot.createBotStageTicket(o.config, ws, o.agentId, { session_name: o.sessionName, ...(tid ? { takeover_id: tid } : {}), ...cfg }, signal),
    downloadScreenshot: async (tid) => { if (!ws) throw new Error("workspace is required"); return bot.downloadBotStageScreenshot(o.config, ws, o.agentId, { session_name: o.sessionName, ...(tid ? { takeover_id: tid } : {}) }); },
  });
}

export function useLiveStage(): LiveStageController {
  const { bridge, status, setStatus } = useDesktopStageBridge();
  const [busy, setBusy] = useState(false);
  const run = useCallback(async (task: () => Promise<DesktopLiveStageStatus | null>) => { if (!bridge) return; setBusy(true); try { const n = await task(); if (n) setStatus(n); } finally { setBusy(false); } }, [bridge, setStatus]);
  return useMemo(() => ({
    supported: Boolean(bridge), status, busy, open: (m = "mini") => run(() => bridge!.open(m)), hide: () => run(() => bridge!.hide()), setEnabled: (v) => run(() => bridge!.setEnabled(v)), setCursorOverlay: (v) => run(() => bridge!.setDesktopCursorOverlay(v)),
    ...(typeof bridge?.setPresentation === "function" ? { setPresentation: (p: DesktopLiveStagePresentation) => run(() => bridge.setPresentation!(p)) } : {}),
    ...(typeof bridge?.setForegroundApprovalRequired === "function" ? { setForegroundApprovalRequired: (r: boolean) => run(() => bridge.setForegroundApprovalRequired!(r)) } : {}),
  }), [bridge, status, busy, run]);
}
