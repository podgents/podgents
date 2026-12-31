import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import { buildDirectory } from "@/components/topics/directory";
import { TopicRunHistory } from "@/components/topics/TopicRunHistory";
import type { ClientConfig } from "@/lib/api";
import type { Agent } from "@/lib/catalog";
import { listTopicRuns, type Run } from "@/lib/conversation";
import type { Member } from "@/lib/identity";

const PAGE = 20;

export interface ProjectTaskRunsProps {
  config: ClientConfig;
  topicId: string;
  agents: Agent[];
  members: Member[];
  onOpenRun: (topicId: string, runId: string) => void;
}

/**
 * Loads and displays the execution run history for a dispatched project task inside ProjectTaskSheet.
 */
export function ProjectTaskRuns({ config, topicId, agents, members, onOpenRun }: ProjectTaskRunsProps) {
  const [runs, setRuns] = useState<Run[]>([]);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);
  const [hasMore, setHasMore] = useState(false);
  const cursorRef = useRef<string | undefined>(undefined);
  const loadingRef = useRef(false);

  const directory = useMemo(() => buildDirectory(null, members, agents), [members, agents]);

  useEffect(() => {
    if (!config.workspaceId || !config.token || !topicId) {
      setRuns([]);
      setHasMore(false);
      setFailed(false);
      return;
    }
    const controller = new AbortController();
    cursorRef.current = undefined;
    loadingRef.current = true;
    setLoading(true);
    setFailed(false);
    void listTopicRuns(config, topicId, PAGE, controller.signal)
      .then((page) => {
        if (controller.signal.aborted) return;
        setRuns(page);
        cursorRef.current = page.at(-1)?.id;
        setHasMore(page.length >= PAGE);
      })
      .catch(() => {
        if (!controller.signal.aborted) setFailed(true);
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          loadingRef.current = false;
          setLoading(false);
        }
      });
    return () => {
      controller.abort();
      loadingRef.current = false;
    };
  }, [config.baseUrl, config.workspaceId, config.token, topicId]);

  const loadMore = useCallback(async () => {
    if (loadingRef.current || !config.workspaceId || !config.token || !topicId) return;
    loadingRef.current = true;
    setLoading(true);
    setFailed(false);
    try {
      const page = await listTopicRuns(config, topicId, PAGE, undefined, cursorRef.current);
      setRuns((cur) => {
        const merged = new Map<string, Run>();
        for (const item of cur) merged.set(item.id, item);
        for (const item of page) merged.set(item.id, item);
        return [...merged.values()];
      });
      if (page.length > 0) cursorRef.current = page.at(-1)?.id;
      setHasMore(page.length >= PAGE);
    } catch {
      setFailed(true);
    } finally {
      loadingRef.current = false;
      setLoading(false);
    }
  }, [config, topicId]);

  return (
    <div className="rounded-xl border border-line-soft bg-surface-2/40">
      <TopicRunHistory
        history={{ runs, hasMore, loading, failed, loadMore }}
        directory={directory}
        onOpenRun={(runId) => onOpenRun(topicId, runId)}
      />
    </div>
  );
}
