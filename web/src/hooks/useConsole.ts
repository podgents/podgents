import { useCallback, useEffect, useState } from "react";
import type { ClientConfig } from "@/lib/api";
import { listMessages, listTopics, type Message, type Topic } from "@/lib/conversation";
import { listWorkflows } from "@/lib/workflows";
import { isCatalogReady, useWsResource } from "./useAsyncResource";

export const useConsoleTopics = (c: ClientConfig) => useWsResource(c, "console:topics", async (_ws, s) => (await listTopics(c, { limit: 100 }, s)).items);
export const useConsoleWorkflows = (c: ClientConfig) => useWsResource(c, "console:workflows", (ws, s) => listWorkflows(c, ws, undefined, s));
export interface ConsoleThread { messages: Message[]; loading: boolean; }

export function useConsoleThreads(config: ClientConfig, topics: Topic[]) {
  const [threads, setThreads] = useState<Record<string, ConsoleThread>>({}), [tick, setTick] = useState(0);
  const enabled = isCatalogReady(config) && topics.length > 0;
  const key = [...topics.map((t) => `${t.id}:${t.watermark}`), config.baseUrl, config.workspaceId ?? ""].join("|");
  useEffect(() => {
    if (!enabled) return;
    const ctrl = new AbortController();
    setThreads((cur) => Object.assign({ ...cur }, Object.fromEntries(topics.map((t) => [t.id, { messages: cur[t.id]?.messages ?? [], loading: true }]))));
    void Promise.all(topics.map(async (t): Promise<[string, Message[]]> => {
      try { return [t.id, (await listMessages(config, t.id, { afterSequence: Math.max(0, t.watermark - 4), limit: 4 }, ctrl.signal)).items.slice(-4)]; } catch { return [t.id, []]; }
    })).then((entries) => {
      if (!ctrl.signal.aborted) setThreads((cur) => Object.assign({ ...cur }, Object.fromEntries(entries.map(([id, m]) => [id, { messages: m.length || !cur[id] ? m : cur[id]!.messages, loading: false }]))));
    });
    return () => ctrl.abort();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled, key, tick]);
  return { threads, refresh: useCallback(() => setTick((v) => v + 1), []) };
}
