import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { RefreshCw } from "lucide-react";

import { buildDirectory } from "@/components/topics/directory";
import { TopicRunHistory } from "@/components/topics/TopicRunHistory";
import { Button } from "@/components/ui/button";
import type { ProjectEventStreamLike } from "@/hooks/useProjectTasks";
import type { ClientConfig } from "@/lib/api";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { listTopicRuns, type Run } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import type { Member } from "@/lib/identity";

const PAGE = 20;

const TASK_RUN_EVENTS = new Set([
  "run.queued",
  "run.leased",
  "run.started",
  "run.succeeded",
  "run.failed",
  "run.cancelled",
  "run.no_reply",
  "run.result_unknown",
]);

const tsPad = (run: Run) =>
  run.created_at.replace(/(?:\.(\d+))?Z$/, (_, frac: string | undefined) => `.${(frac ?? "").padEnd(9, "0")}Z`);

const mergeRuns = (existing: Run[], incoming: Run[]) =>
  [...new Map([...existing, ...incoming].map((run) => [run.id, run])).values()].sort(
    (a, b) => tsPad(b).localeCompare(tsPad(a)) || b.id.localeCompare(a.id),
  );

export interface ProjectTaskRunsProps {
  config: ClientConfig;
  topicId: string;
  stream?: ProjectEventStreamLike;
  agents: Agent[];
  members: Member[];
  onOpenRun: (topicId: string, runId: string) => void;
}

/**
 * Loads and displays the execution run history for a dispatched project task inside ProjectTaskSheet,
 * refreshing automatically when the execution topic receives run lifecycle events.
 */
export function ProjectTaskRuns({ config, topicId, stream, agents, members, onOpenRun }: ProjectTaskRunsProps) {
  const { t } = useI18n();
  const [runs, setRuns] = useState<Run[]>([]);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);
  const [hasMore, setHasMore] = useState(false);
  const cursorRef = useRef<string | undefined>(undefined);
  const paginatedRef = useRef(false);
  const loadingMoreRef = useRef(false);
  const refreshAbortRef = useRef<AbortController | null>(null);
  const refreshTimerRef = useRef<number | null>(null);
  const seenCursorRef = useRef(stream?.cursor ?? 0);

  const directory = useMemo(() => buildDirectory(null, members, agents), [members, agents]);

  const clearRefreshTimer = useCallback(() => {
    if (refreshTimerRef.current !== null) {
      window.clearTimeout(refreshTimerRef.current);
      refreshTimerRef.current = null;
    }
  }, []);

  const fetchFirstPage = useCallback(
    (replace: boolean) => {
      clearRefreshTimer();
      if (!config.workspaceId || !config.token || !topicId) {
        setRuns([]);
        setHasMore(false);
        setFailed(false);
        return;
      }
      refreshAbortRef.current?.abort();
      const controller = new AbortController();
      refreshAbortRef.current = controller;
      if (replace) {
        cursorRef.current = undefined;
        paginatedRef.current = false;
      }
      setLoading(true);
      setFailed(false);
      void listTopicRuns(config, topicId, PAGE, controller.signal)
        .then((page) => {
          if (controller.signal.aborted) return;
          setRuns((cur) => (replace ? page : mergeRuns(cur, page)));
          if (replace || !paginatedRef.current) {
            cursorRef.current = page.at(-1)?.id;
            setHasMore(page.length >= PAGE);
          }
        })
        .catch(() => {
          if (!controller.signal.aborted) setFailed(true);
        })
        .finally(() => {
          if (refreshAbortRef.current === controller) {
            refreshAbortRef.current = null;
          }
          if (!controller.signal.aborted) {
            setLoading(false);
          }
        });
    },
    [clearRefreshTimer, config.baseUrl, config.workspaceId, config.token, topicId],
  );

  useEffect(() => {
    seenCursorRef.current = stream?.cursor ?? 0;
    fetchFirstPage(true);
    return () => {
      clearRefreshTimer();
      refreshAbortRef.current?.abort();
      refreshAbortRef.current = null;
      loadingMoreRef.current = false;
    };
  }, [clearRefreshTimer, fetchFirstPage]);

  useEffect(() => {
    if (!topicId || !stream?.events || stream.cursor <= seenCursorRef.current) return;
    const prev = seenCursorRef.current;
    seenCursorRef.current = stream.cursor;
    const relevant = stream.events.some(
      (ev) => ev.sequence > prev && TASK_RUN_EVENTS.has(ev.type) && ev.subject?.topic_id === topicId,
    );
    if (!relevant) return;
    clearRefreshTimer();
    refreshTimerRef.current = window.setTimeout(() => {
      refreshTimerRef.current = null;
      fetchFirstPage(false);
    }, 200);
  }, [clearRefreshTimer, fetchFirstPage, stream?.cursor, stream?.events, topicId]);

  const loadMore = useCallback(async () => {
    if (loadingMoreRef.current || !config.workspaceId || !config.token || !topicId) return;
    loadingMoreRef.current = true;
    setLoading(true);
    setFailed(false);
    try {
      const page = await listTopicRuns(config, topicId, PAGE, undefined, cursorRef.current);
      setRuns((cur) => mergeRuns(cur, page));
      if (page.length > 0) {
        cursorRef.current = page.at(-1)?.id;
        paginatedRef.current = true;
      }
      setHasMore(page.length >= PAGE);
    } catch {
      setFailed(true);
    } finally {
      loadingMoreRef.current = false;
      setLoading(false);
    }
  }, [config, topicId]);

  return (
    <div className="rounded-xl border border-line-soft bg-surface-2/40">
      <TopicRunHistory
        history={{ runs, hasMore, loading, failed, loadMore }}
        directory={directory}
        onOpenRun={(runId) => onOpenRun(topicId, runId)}
        headerAction={
          <Button
            type="button"
            size="icon"
            variant="ghost"
            className="size-6 text-ink-3 hover:text-ink"
            aria-label={t("common.refresh")}
            title={t("common.refresh")}
            disabled={loading}
            onClick={() => fetchFirstPage(false)}
          >
            <RefreshCw className={cn("size-3.5", loading && "animate-spin")} aria-hidden="true" />
          </Button>
        }
      />
    </div>
  );
}
