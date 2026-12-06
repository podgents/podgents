import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Download } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { AutoLoadMore } from "@/components/ui/auto-load-more";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Modal } from "@/components/ui/modal";
import { StatePanel } from "@/components/ui/state-panel";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useToast } from "@/components/ui/toast";
import { MIN_ACTION_MS, useMinimumVisible } from "@/hooks/useMinimumVisible";
import type { ClientConfig } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  fetchStatsCsv,
  getStatsReleases,
  getStatsRuns,
  saveBlob,
  statsCsvFilename,
  statsSearchParams,
  type ResolvedStatsRange,
  type StatsFilters,
  type StatsReleaseRow,
  type StatsRunRow,
} from "@/lib/stats";
import { useFormat } from "@/lib/useFormat";
import { navigate } from "@/lib/router";
import { cn } from "@/lib/cn";

export type DrilldownKind = "runs" | "releases";

const PAGE_SIZE = 50;

/**
 * Raw stats drilldown (PAGE-05).
 *
 * Reuses the current range and filters; rows page via the server `next_cursor`, no fabricated totals.
 * Runs are scoped to visible topics and releases to app grants — no access means empty, not zero.
 */
export function StatsDrilldownDialog({
  open,
  kind,
  onKindChange,
  onClose,
  config,
  range,
  filters,
  timeZone,
  noAppAccess,
}: {
  open: boolean;
  kind: DrilldownKind;
  onKindChange: (kind: DrilldownKind) => void;
  onClose: () => void;
  config: ClientConfig;
  range: ResolvedStatsRange;
  filters: StatsFilters;
  timeZone: string;
  noAppAccess: boolean;
}) {
  const { t, locale } = useI18n();
  const { toast } = useToast();
  const format = useFormat();
  const [runs, setRuns] = useState<StatsRunRow[]>([]);
  const [releases, setReleases] = useState<StatsReleaseRow[]>([]);
  const [cursor, setCursor] = useState<string | null>(null);
  const [loading, setLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  /** Guard against a second intersection callback before `loadingMore` commits. */
  const loadingMoreRef = useRef(false);
  // Minimum display time for the skeleton and inline spinner.
  const loadingVisible = useMinimumVisible(loading);
  const loadingMoreVisible = useMinimumVisible(loadingMore, MIN_ACTION_MS);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [exporting, setExporting] = useState(false);
  const workspaceId = config.workspaceId ?? "";

  const params = useMemo(
    () => statsSearchParams({ range, filters, timeZone }),
    [range, filters, timeZone],
  );

  const load = useCallback(
    async (signal?: AbortSignal, next?: string) => {
      if (!workspaceId) return;
      const options = { limit: PAGE_SIZE, cursor: next };
      if (kind === "runs") {
        const page = await getStatsRuns(config, workspaceId, params, options, signal);
        setRuns((current) => {
          if (!next) return page.items;
          const seen = new Set(current.map((row) => row.id));
          return [...current, ...page.items.filter((row) => !seen.has(row.id))];
        });
        setCursor(page.next_cursor ?? null);
      } else {
        const page = await getStatsReleases(config, workspaceId, params, options, signal);
        setReleases((current) => {
          if (!next) return page.items;
          const seen = new Set(current.map((row) => row.id));
          return [...current, ...page.items.filter((row) => !seen.has(row.id))];
        });
        setCursor(page.next_cursor ?? null);
      }
    },
    [config, kind, params, workspaceId],
  );

  // Refetch the first page on open or dataset switch; drop rows from old filters after close.
  useEffect(() => {
    if (!open) {
      setRuns([]);
      setReleases([]);
      setCursor(null);
      setFailure(null);
      return;
    }
    if (kind === "releases" && noAppAccess) {
      setRuns([]);
      setReleases([]);
      setCursor(null);
      setFailure(null);
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    setFailure(null);
    load(controller.signal)
      .catch((error: unknown) => {
        if (controller.signal.aborted) return;
        setFailure(error instanceof ApiFailure ? error : null);
      })
      .finally(() => {
        if (!controller.signal.aborted) setLoading(false);
      });
    return () => controller.abort();
  }, [open, kind, load, noAppAccess]);

  const loadMore = async () => {
    if (!cursor || loadingMoreRef.current) return;
    loadingMoreRef.current = true;
    setLoadingMore(true);
    try {
      await load(undefined, cursor);
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      loadingMoreRef.current = false;
      setLoadingMore(false);
    }
  };

  const exportCurrent = async () => {
    if (!workspaceId || exporting) return;
    setExporting(true);
    try {
      const query = statsSearchParams({ range, filters, timeZone });
      query.set("dataset", kind);
      query.set("lang", locale);
      const result = await fetchStatsCsv(config, workspaceId, query);
      saveBlob(result.blob, statsCsvFilename(kind, range));
      if (result.truncated) {
        toast({ message: t("stats.export.truncated", { rows: result.rows ?? 5000 }), tone: "error" });
      } else {
        toast({ message: result.rows === null ? t("stats.export.doneUnknown") : t("stats.export.done", { rows: result.rows }) });
      }
    } catch {
      toast({ message: t("stats.export.failed"), tone: "error" });
    } finally {
      setExporting(false);
    }
  };

  const rows = kind === "runs" ? runs : releases;
  const unavailable = kind === "releases" && noAppAccess;

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("nav.stats")}
      title={kind === "runs" ? t("stats.drilldown.runs") : t("stats.drilldown.releases")}
      description={t("stats.drilldown.hint")}
      size="wide"
      footer={
        <>
          <Button size="sm" variant="ghost" onClick={() => void exportCurrent()} disabled={exporting || unavailable}>
            <Download className="ic" aria-hidden="true" />
            {t("stats.drilldown.export")}
          </Button>
          <Button size="sm" onClick={onClose}>
            {t("common.close")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3 px-5 py-3">
        <Tabs value={kind} onValueChange={(value) => onKindChange(value as DrilldownKind)}>
          <TabsList aria-label={t("stats.drilldown.hint")}>
            <TabsTrigger value="runs">{t("stats.drilldown.runs")}</TabsTrigger>
            <TabsTrigger value="releases">{t("stats.drilldown.releases")}</TabsTrigger>
          </TabsList>
        </Tabs>

        {failure ? <ErrorNotice failure={failure} onRetry={() => void load()} /> : null}

        {unavailable ? (
          <StatePanel kind="permission" title={t("stats.drilldown.noAccess")} />
        ) : loadingVisible && rows.length === 0 ? (
          <StatePanel kind="loading" title={t("common.loading")} />
        ) : rows.length === 0 ? (
          <StatePanel kind="empty" title={t("stats.drilldown.empty")} />
        ) : kind === "runs" ? (
          <RunRows rows={runs} dateTime={format.dateTime} onOpen={(topicId) => { onClose(); navigate(`topics/${topicId}`); }} />
        ) : (
          <ReleaseRows rows={releases} dateTime={format.dateTime} onOpen={(appId) => { onClose(); navigate(`apps/${appId}/deploy`); }} />
        )}

        {cursor && !unavailable ? (
          <AutoLoadMore hasMore loading={loadingMoreVisible} onLoadMore={() => void loadMore()} />
        ) : null}
      </div>
    </Modal>
  );
}

function RunRows({
  rows,
  dateTime,
  onOpen,
}: {
  rows: StatsRunRow[];
  dateTime: (value: string) => string;
  onOpen: (topicId: string) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="max-h-[52vh] overflow-y-auto rounded-lg border border-line">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t("stats.drilldown.topic")}</TableHead>
            <TableHead>{t("stats.drilldown.agent")}</TableHead>
            <TableHead>{t("stats.drilldown.state")}</TableHead>
            <TableHead className="text-right">{t("stats.drilldown.duration")}</TableHead>
            <TableHead>{t("stats.drilldown.created")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((row) => (
            <TableRow key={row.id} className="cursor-pointer" tabIndex={0} onClick={() => onOpen(row.topic_id)}
              onKeyDown={(event) => { if (event.key === "Enter") onOpen(row.topic_id); }}>
              <TableCell className="max-w-[280px]">
                <span className="block truncate text-body text-ink">{row.topic_title}</span>
              </TableCell>
              <TableCell className="text-small text-ink-2">
                <EntityLink kind="agent" id={row.agent_id} name={row.agent_name} />
              </TableCell>
              <TableCell className={cn("text-small", row.state === "failed" ? "text-err" : "text-ink-2")}>
                {t(`run.state.${row.state in STATE_KEYS ? row.state : "unknown"}`)}
                {row.result_outcome === "no_reply" ? <span className="ml-1 text-ink-4">· {t("run.step.noReply")}</span> : null}
              </TableCell>
              <TableCell className="text-right font-mono text-small text-ink-2">
                {row.duration_ms === null ? "—" : formatDurationText(row.duration_ms)}
              </TableCell>
              <TableCell className="text-small text-ink-3">{dateTime(row.created_at)}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  );
}

function ReleaseRows({
  rows,
  dateTime,
  onOpen,
}: {
  rows: StatsReleaseRow[];
  dateTime: (value: string) => string;
  onOpen: (appId: string) => void;
}) {
  const { t } = useI18n();
  return (
    <div className="max-h-[52vh] overflow-y-auto rounded-lg border border-line">
      <Table>
        <TableHeader>
          <TableRow>
            <TableHead>{t("stats.drilldown.app")}</TableHead>
            <TableHead>{t("stats.drilldown.environment")}</TableHead>
            <TableHead>{t("stats.drilldown.intent")}</TableHead>
            <TableHead>{t("stats.drilldown.state")}</TableHead>
            <TableHead>{t("stats.drilldown.created")}</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {rows.map((row) => (
            <TableRow key={row.id} className="cursor-pointer" tabIndex={0} onClick={() => onOpen(row.app_id)}
              onKeyDown={(event) => { if (event.key === "Enter") onOpen(row.app_id); }}>
              <TableCell className="text-body text-ink">{row.app_name}</TableCell>
              <TableCell className="text-small text-ink-2">
                <EntityLink kind="environment" id={row.environment_id} name={row.environment_name} />
              </TableCell>
              <TableCell className="text-small text-ink-2">{t(`apps.release.intent.${row.intent}`)}</TableCell>
              <TableCell className={cn("text-small", row.state === "failed" ? "text-err" : row.state === "partial" ? "text-warn" : "text-ink-2")}>
                {t(`apps.release.state.${row.state}`)}
              </TableCell>
              <TableCell className="text-small text-ink-3">{dateTime(row.created_at)}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </div>
  );
}

const STATE_KEYS = { queued: true, leased: true, running: true, waiting: true, succeeded: true, failed: true, unknown: true } as const;

function formatDurationText(ms: number): string {
  if (ms < 1000) return `${ms} ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)} s`;
  const minutes = Math.floor(ms / 60_000);
  const seconds = Math.round((ms % 60_000) / 1000);
  return `${minutes}m ${seconds}s`;
}
