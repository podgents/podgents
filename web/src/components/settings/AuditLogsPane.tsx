import { Fragment, useCallback, useEffect, useRef, useState } from "react";
import { ChevronDown, ChevronRight, RefreshCw, Search } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Pill } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { StatePanel } from "@/components/ui/state-panel";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useMinimumVisible } from "@/hooks/useMinimumVisible";
import { listAuditLogs, type AuditLogQuery, type AuditLogRecord } from "@/lib/api";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

type TimeRange = "24h" | "7d" | "30d" | "all";

const ALL_FILTER = "__all__";
const ACTOR_KINDS = ["user", "agent", "machine", "system"] as const;
const TARGET_KINDS = [
  "workspace",
  "member",
  "role",
  "project",
  "app",
  "topic",
  "agent",
  "machine",
  "cluster",
  "environment",
  "release",
  "connection",
  "field",
] as const;

function fromTimestampFor(range: TimeRange): string | undefined {
  if (range === "all") return undefined;
  const hours = range === "24h" ? 24 : range === "7d" ? 24 * 7 : 24 * 30;
  return new Date(Date.now() - hours * 3600 * 1000).toISOString();
}

function shortId(value: string): string {
  if (!value) return "";
  return value.length > 12 ? `${value.slice(0, 8)}…` : value;
}

function hasDetails(details: Record<string, unknown> | undefined): boolean {
  return Boolean(details && Object.keys(details).length > 0);
}

function toAuditFailure(error: unknown): ApiFailure {
  return error instanceof ApiFailure
    ? error
    : new ApiFailure({
        code: "unavailable",
        message_key: "error.unavailable",
        retryable: true,
        schema_version: "v1",
        details: {},
      });
}

const KNOWN_ACTOR_KINDS = new Set<string>(ACTOR_KINDS);
const KNOWN_TARGET_KINDS = new Set<string>([
  ...TARGET_KINDS,
  "work_group",
  "automation",
]);

/**
 * Read-only workspace audit log viewer with time, actor, target, and keyword filters.
 */
export function AuditLogsPane() {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const workspaceId = session.config.workspaceId ?? "";

  const [range, setRange] = useState<TimeRange>("7d");
  const [actorKind, setActorKind] = useState<string>(ALL_FILTER);
  const [targetKind, setTargetKind] = useState<string>(ALL_FILTER);
  const [searchInput, setSearchInput] = useState("");
  const [searchQuery, setSearchQuery] = useState("");
  const [tick, setTick] = useState(0);

  const [items, setItems] = useState<AuditLogRecord[]>([]);
  const [hasMore, setHasMore] = useState(false);
  const [nextBeforeId, setNextBeforeId] = useState<number | undefined>(undefined);
  const [loading, setLoading] = useState(true);
  const [loadingMore, setLoadingMore] = useState(false);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [expandedId, setExpandedId] = useState<number | null>(null);
  const queryGenRef = useRef(0);
  const loadMoreAbortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    const timer = window.setTimeout(() => setSearchQuery(searchInput.trim()), 250);
    return () => window.clearTimeout(timer);
  }, [searchInput]);

  const buildQuery = useCallback(
    (beforeId?: number): AuditLogQuery => ({
      from: fromTimestampFor(range),
      actor_kind: actorKind === ALL_FILTER ? undefined : actorKind,
      target_kind: targetKind === ALL_FILTER ? undefined : targetKind,
      q: searchQuery || undefined,
      before_id: beforeId,
      limit: 50,
    }),
    [range, actorKind, targetKind, searchQuery],
  );

  useEffect(() => {
    queryGenRef.current += 1;
    loadMoreAbortRef.current?.abort();
    loadMoreAbortRef.current = null;
    setLoadingMore(false);
    if (!workspaceId || !session.config.token) {
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    const gen = queryGenRef.current;
    setLoading(true);
    setFailure(null);
    setExpandedId(null);
    listAuditLogs(session.config, workspaceId, buildQuery(), controller.signal)
      .then((page) => {
        if (controller.signal.aborted || queryGenRef.current !== gen) return;
        setItems(page.items ?? []);
        setHasMore(Boolean(page.has_more));
        setNextBeforeId(page.next_before_id);
        setLoading(false);
      })
      .catch((error: unknown) => {
        if (controller.signal.aborted || queryGenRef.current !== gen) return;
        setFailure(toAuditFailure(error));
        setLoading(false);
      });
    return () => {
      controller.abort();
      loadMoreAbortRef.current?.abort();
      loadMoreAbortRef.current = null;
    };
  }, [workspaceId, session.config.token, session.config.baseUrl, buildQuery, tick]);

  const loadMore = async () => {
    if (!workspaceId || !nextBeforeId || loadingMore) return;
    const gen = queryGenRef.current;
    const controller = new AbortController();
    loadMoreAbortRef.current?.abort();
    loadMoreAbortRef.current = controller;
    setLoadingMore(true);
    try {
      const page = await listAuditLogs(session.config, workspaceId, buildQuery(nextBeforeId), controller.signal);
      if (controller.signal.aborted || queryGenRef.current !== gen) return;
      setItems((prev) => [...prev, ...(page.items ?? [])]);
      setHasMore(Boolean(page.has_more));
      setNextBeforeId(page.next_before_id);
    } catch (error) {
      if (controller.signal.aborted || queryGenRef.current !== gen) return;
      setFailure(toAuditFailure(error));
    } finally {
      if (loadMoreAbortRef.current === controller) {
        loadMoreAbortRef.current = null;
      }
      if (queryGenRef.current === gen) {
        setLoadingMore(false);
      }
    }
  };

  const loadingVisible = useMinimumVisible(loading);
  const reload = () => setTick((value) => value + 1);

  const actorKindLabel = (kind: string) =>
    KNOWN_ACTOR_KINDS.has(kind) ? t(`settings.audit.actor.${kind}`) : kind;
  const targetKindLabel = (kind: string) =>
    KNOWN_TARGET_KINDS.has(kind) ? t(`settings.audit.target.${kind}`) : kind;

  return (
    <Card className="overflow-hidden">
      <CardHeader>
        <CardTitle>{t("settings.audit.title")}</CardTitle>
        <div className="ml-auto flex items-center gap-2">
          <Segmented<TimeRange>
            size="sm"
            value={range}
            onValueChange={setRange}
            label={t("settings.audit.range")}
            options={[
              { value: "24h", label: t("settings.audit.range.24h") },
              { value: "7d", label: t("settings.audit.range.7d") },
              { value: "30d", label: t("settings.audit.range.30d") },
              { value: "all", label: t("settings.audit.range.all") },
            ]}
          />
          <Button
            size="icon"
            variant="ghost"
            onClick={reload}
            aria-label={t("common.refresh")}
            title={t("common.refresh")}
          >
            <RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" />
          </Button>
        </div>
      </CardHeader>

      <div className="flex flex-wrap items-center gap-2 border-b border-line-soft bg-surface-2/50 px-4 py-2.5">
        <div className="relative min-w-[200px] flex-1">
          <Search
            className="ic pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-4"
            aria-hidden="true"
          />
          <Input
            value={searchInput}
            onChange={(event) => setSearchInput(event.target.value)}
            placeholder={t("settings.audit.search")}
            aria-label={t("settings.audit.search")}
            className="h-8 pl-8 text-mini"
          />
        </div>

        <Select value={actorKind} onValueChange={setActorKind}>
          <SelectTrigger className="h-8 w-[132px] text-mini" aria-label={t("settings.audit.col.actor")}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value={ALL_FILTER}>{t("settings.audit.actor.all")}</SelectItem>
              {ACTOR_KINDS.map((kind) => (
                <SelectItem key={kind} value={kind}>
                  {t(`settings.audit.actor.${kind}`)}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>

        <Select value={targetKind} onValueChange={setTargetKind}>
          <SelectTrigger className="h-8 w-[144px] text-mini" aria-label={t("settings.audit.col.target")}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value={ALL_FILTER}>{t("settings.audit.target.all")}</SelectItem>
              {TARGET_KINDS.map((kind) => (
                <SelectItem key={kind} value={kind}>
                  {targetKindLabel(kind)}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </div>

      {failure ? (
        <div className="p-4">
          <ErrorNotice failure={failure} onRetry={reload} />
        </div>
      ) : loadingVisible ? (
        <StatePanel kind="loading" title={t("common.loading")} />
      ) : items.length === 0 ? (
        <StatePanel kind="empty" title={t("settings.audit.empty")} prop="box" size="sm" className="py-8" />
      ) : (
        <>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-8" />
                <TableHead>{t("settings.audit.col.time")}</TableHead>
                <TableHead>{t("settings.audit.col.actor")}</TableHead>
                <TableHead>{t("settings.audit.col.action")}</TableHead>
                <TableHead>{t("settings.audit.col.target")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((record) => {
                const expanded = expandedId === record.id;
                const actorDisplay = record.actor_name || shortId(record.actor_id) || record.actor_kind;

                return (
                  <Fragment key={record.id}>
                    <TableRow
                      className="cursor-pointer hover:bg-surface-2/70"
                      onClick={() => setExpandedId(expanded ? null : record.id)}
                    >
                      <TableCell className="w-8 pr-0 text-ink-4">
                        {expanded ? (
                          <ChevronDown className="h-3.5 w-3.5" aria-hidden="true" />
                        ) : (
                          <ChevronRight className="h-3.5 w-3.5" aria-hidden="true" />
                        )}
                      </TableCell>
                      <TableCell className="whitespace-nowrap font-mono text-micro tabular-nums text-ink-3">
                        {format.dateTime(record.created_at)}
                      </TableCell>
                      <TableCell>
                        <div className="flex items-center gap-1.5">
                          <span className="truncate text-small font-medium text-ink">{actorDisplay}</span>
                          {record.actor_kind !== "user" ? (
                            <Pill size="sm" tone="neutral">
                              {actorKindLabel(record.actor_kind)}
                            </Pill>
                          ) : null}
                        </div>
                      </TableCell>
                      <TableCell className="font-mono text-micro text-ink">{record.action}</TableCell>
                      <TableCell className="text-micro text-ink-3">
                        {record.target_kind || record.target_name || record.target_id ? (
                          <span className="inline-flex max-w-[280px] items-center gap-1.5">
                            {record.target_kind ? (
                              <Pill size="sm" tone="outline" className="shrink-0">
                                {targetKindLabel(record.target_kind)}
                              </Pill>
                            ) : null}
                            {record.target_name ? (
                              <span className="truncate text-small text-ink-2" title={record.target_id || record.target_name}>
                                {record.target_name}
                              </span>
                            ) : record.target_id ? (
                              <span className="truncate font-mono text-ink-3" title={record.target_id}>
                                {shortId(record.target_id)}
                              </span>
                            ) : null}
                          </span>
                        ) : (
                          "—"
                        )}
                      </TableCell>
                    </TableRow>
                    {expanded ? (
                      <TableRow className="bg-surface-2/60 hover:bg-surface-2/60">
                        <TableCell colSpan={5} className="py-3 pl-10 pr-5">
                          <div className="flex flex-col gap-2.5 text-micro">
                            <dl className="m-0 grid grid-cols-1 gap-x-6 gap-y-1.5 sm:grid-cols-2">
                              {record.actor_id ? (
                                <div className="flex items-baseline gap-2 min-w-0">
                                  <dt className="shrink-0 text-ink-4">{t("settings.audit.detail.actorId")}</dt>
                                  <dd className="m-0 truncate font-mono text-ink-2" title={record.actor_id}>
                                    {record.actor_id}
                                  </dd>
                                </div>
                              ) : null}
                              {record.target_id ? (
                                <div className="flex items-baseline gap-2 min-w-0">
                                  <dt className="shrink-0 text-ink-4">{t("settings.audit.detail.targetId")}</dt>
                                  <dd className="m-0 truncate font-mono text-ink-2" title={record.target_id}>
                                    {record.target_id}
                                  </dd>
                                </div>
                              ) : null}
                              {record.request_id ? (
                                <div className="flex items-baseline gap-2 min-w-0">
                                  <dt className="shrink-0 text-ink-4">{t("settings.audit.detail.requestId")}</dt>
                                  <dd className="m-0 truncate font-mono text-ink-2" title={record.request_id}>
                                    {record.request_id}
                                  </dd>
                                </div>
                              ) : null}
                              {record.trace_id ? (
                                <div className="flex items-baseline gap-2 min-w-0">
                                  <dt className="shrink-0 text-ink-4">{t("settings.audit.detail.traceId")}</dt>
                                  <dd className="m-0 truncate font-mono text-ink-2" title={record.trace_id}>
                                    {record.trace_id}
                                  </dd>
                                </div>
                              ) : null}
                            </dl>
                            {hasDetails(record.details) ? (
                              <pre className="m-0 max-h-[220px] overflow-auto rounded-md border border-line-soft bg-surface p-2.5 font-mono text-[11px] leading-relaxed text-ink-2">
                                {JSON.stringify(record.details, null, 2)}
                              </pre>
                            ) : null}
                          </div>
                        </TableCell>
                      </TableRow>
                    ) : null}
                  </Fragment>
                );
              })}
            </TableBody>
          </Table>

          {hasMore ? (
            <div className="flex justify-center border-t border-line-soft py-3">
              <Button size="sm" variant="ghost" onClick={() => void loadMore()} disabled={loadingMore}>
                {loadingMore ? <MosaicSpinner size={14} /> : null}
                {t("settings.audit.loadMore")}
              </Button>
            </div>
          ) : null}
        </>
      )}
    </Card>
  );
}
