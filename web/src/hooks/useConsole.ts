import { useCallback, useEffect, useState } from "react";

import type { ClientConfig } from "@/lib/api";
import { listMessages, listTopics, type Message, type Topic } from "@/lib/conversation";
import { listWorkflows, type Workflow } from "@/lib/workflows";
import { catalogKey, isCatalogReady, useResource, type ResourceState } from "./useCatalog";

/**
 * Console reads.
 *
 * Each module gets its own resource state so a failure is never rendered as an
 * empty module, and the console can keep the rest of the board usable while one
 * source is unavailable.
 */

export function useConsoleTopics(config: ClientConfig): ResourceState<Topic[]> {
  return useResource<Topic[]>(
    catalogKey(config, "console:topics"),
    async (signal) => {
      const page = await listTopics(config, { limit: 100 }, signal);
      return page.items;
    },
    isCatalogReady(config),
  );
}

export function useConsoleWorkflows(config: ClientConfig): ResourceState<Workflow[]> {
  const workspaceId = config.workspaceId ?? "";
  return useResource<Workflow[]>(
    catalogKey(config, "console:workflows"),
    (signal) => listWorkflows(config, workspaceId, undefined, signal),
    isCatalogReady(config),
  );
}

const THREAD_LIMIT = 4;

export interface ConsoleThread {
  messages: Message[];
  loading: boolean;
}

/**
 * Tail of each topic's conversation.
 *
 * Topic cards on the console show a miniature conversation, so the board reads the
 * last messages of the topics it displays (`watermark` marks where the tail starts).
 * A topic that cannot be read keeps its previous messages; the card falls back to
 * the last-message excerpt from the topic list.
 */
export function useConsoleThreads(
  config: ClientConfig,
  topics: Topic[],
): { threads: Record<string, ConsoleThread>; refresh: () => void } {
  const [threads, setThreads] = useState<Record<string, ConsoleThread>>({});
  const [tick, setTick] = useState(0);
  const enabled = isCatalogReady(config) && topics.length > 0;
  const key = [
    ...topics.map((topic) => `${topic.id}:${topic.watermark}`),
    config.baseUrl,
    config.workspaceId ?? "",
  ].join("|");

  useEffect(() => {
    if (!enabled) return;
    const controller = new AbortController();

    setThreads((current) => {
      const next = { ...current };
      for (const topic of topics) {
        next[topic.id] = { messages: current[topic.id]?.messages ?? [], loading: true };
      }
      return next;
    });

    void Promise.all(
      topics.map(async (topic): Promise<[string, ConsoleThread]> => {
        try {
          const after = Math.max(0, topic.watermark - THREAD_LIMIT);
          const page = await listMessages(
            config,
            topic.id,
            { afterSequence: after, limit: THREAD_LIMIT },
            controller.signal,
          );
          return [topic.id, { messages: page.items.slice(-THREAD_LIMIT), loading: false }];
        } catch {
          return [topic.id, { messages: [], loading: false }];
        }
      }),
    ).then((entries) => {
      if (controller.signal.aborted) return;
      setThreads((current) => {
        const next = { ...current };
        for (const [id, thread] of entries) {
          const previous = current[id];
          next[id] = {
            messages: thread.messages.length > 0 || !previous ? thread.messages : previous.messages,
            loading: false,
          };
        }
        return next;
      });
    });

    return () => controller.abort();
    // `key` captures the topic ids, watermarks and workspace the effect depends on.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled, key, tick]);

  const refresh = useCallback(() => setTick((value) => value + 1), []);

  return { threads, refresh };
}
