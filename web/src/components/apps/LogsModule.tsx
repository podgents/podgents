import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { AlertTriangle, ArrowUp, Radio, RefreshCw, Search, Settings2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { StatePanel } from "@/components/ui/state-panel";
import { useAppEnvironmentLogs, useAppInstances } from "@/hooks/useDelivery";
import {
  getAppInstanceLogs,
  logLevel,
  logReasonKey,
  logStreamUrl,
  queryAppEnvironmentLogs,
  unifiedLogStreamUrl,
  type App,
  type AppLogLine,
  type Instance,
  type UnifiedLogEntry,
  type UnifiedLogQuery,
} from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Environment } from "@/lib/infra";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";

type LogMode = "history" | "live";
type TimeWindow = "15m" | "1h" | "6h" | "24h" | "7d";
const WINDOW_MS: Record<TimeWindow, number> = {
  "15m": 15 * 60_000,
  "1h": 60 * 60_000,
  "6h": 6 * 60 * 60_000,
  "24h": 24 * 60 * 60_000,
  "7d": 7 * 24 * 60 * 60_000,
};

const ALL = "__all__";
const MAX_LINES = 2000;

interface LivePodOption {
  key: string;
  pod: Instance;
  clusterId: string;
  clusterName: string;
}

function mergeUnifiedEntries(existing: UnifiedLogEntry[], incoming: UnifiedLogEntry[]): UnifiedLogEntry[] {
  const byKey = new Map<string, UnifiedLogEntry>();
  for (const item of existing) {
    byKey.set(`${item.id}:${item.ts}`, item);
  }
  for (const item of incoming) {
    byKey.set(`${item.id}:${item.ts}`, item);
  }
  const merged = [...byKey.values()];
  merged.sort((a, b) => {
    const cmp = a.ts.localeCompare(b.ts);
    return cmp !== 0 ? cmp : a.id - b.id;
  });
  return merged.length > MAX_LINES ? merged.slice(merged.length - MAX_LINES) : merged;
}

function normalizeFailure(error: unknown): ApiFailure {
  if (error instanceof ApiFailure) return error;
  return new ApiFailure({
    code: "unavailable",
    message_key: "error.unavailable",
    retryable: true,
    schema_version: "v1",
    details: {},
  });
}

/** Application logs explorer supporting unified PG history logs and live kubelet Pod logs. */
export function LogsModule({
  app,
  environment,
  initialTarget,
}: {
  app: App;
  environment: Environment | null;
  initialTarget?: { pod: string; clusterId?: string };
}) {
  const { t } = useI18n();
  const session = useSession();
  const environmentId = environment?.id ?? null;

  const [mode, setMode] = useState<LogMode>(initialTarget?.pod ? "live" : "history");

  // History log state
  const [instance, setInstance] = useState(initialTarget?.pod || ALL);
  const [level, setLevel] = useState(ALL);
  const [windowKey, setWindowKey] = useState<TimeWindow>("1h");
  const [keywordInput, setKeywordInput] = useState("");
  const [keyword, setKeyword] = useState("");
  const [following, setFollowing] = useState(false);
  const [streamError, setStreamError] = useState<string | null>(null);
  const [refreshTick, setRefreshTick] = useState(0);

  const [entries, setEntries] = useState<UnifiedLogEntry[]>([]);
  const [hasMore, setHasMore] = useState(false);
  const [nextCursor, setNextCursor] = useState<{ ts?: string; id?: number }>({});
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [olderFailure, setOlderFailure] = useState<ApiFailure | null>(null);

  // Live kubelet pod log state
  const instancesState = useAppInstances(session.config, app.id, environmentId, {}, Boolean(environmentId));
  const livePods = useMemo<LivePodOption[]>(() => {
    const out: LivePodOption[] = [];
    for (const cluster of instancesState.data?.clusters ?? []) {
      const clusterName = cluster.cluster || cluster.cluster_id;
      for (const pod of cluster.pods) {
        out.push({
          key: `${cluster.cluster_id}:${pod.name}`,
          pod,
          clusterId: cluster.cluster_id,
          clusterName,
        });
      }
    }
    return out;
  }, [instancesState.data]);

  const [selectedPodKey, setSelectedPodKey] = useState("");
  const [selectedContainer, setSelectedContainer] = useState("");
  const [liveTail, setLiveTail] = useState(200);
  const [liveLines, setLiveLines] = useState<AppLogLine[]>([]);
  const [liveLoading, setLiveLoading] = useState(false);
  const [liveFollowing, setLiveFollowing] = useState(false);
  const [liveFailure, setLiveFailure] = useState<ApiFailure | null>(null);
  const [liveStreamReason, setLiveStreamReason] = useState<string | null>(null);
  const [liveTruncated, setLiveTruncated] = useState(false);
  const liveNextSinceRef = useRef<string | undefined>(undefined);

  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const stickToBottomRef = useRef(true);
  const appliedInitialTargetRef = useRef<string>("");

  // Reset buffered log lines and stream states when switching app or environment.
  useEffect(() => {
    setEntries([]);
    setHasMore(false);
    setNextCursor({});
    setOlderFailure(null);
    setStreamError(null);
    setFollowing(false);
    setLiveLines([]);
    setLiveFailure(null);
    setLiveStreamReason(null);
    setLiveTruncated(false);
    setLiveFollowing(false);
    liveNextSinceRef.current = undefined;
    appliedFilterRef.current = "";
    appliedInitialTargetRef.current = "";
  }, [app.id, environmentId]);

  const initialPod = initialTarget?.pod ?? "";
  const initialClusterId = initialTarget?.clusterId ?? "";

  // Sync navigation from DeploymentModule directly to that Pod in live mode once livePods load.
  useEffect(() => {
    if (!initialPod) {
      appliedInitialTargetRef.current = "";
      return;
    }
    const targetSig = `${initialClusterId}:${initialPod}`;
    if (appliedInitialTargetRef.current === targetSig) return;
    const match = initialClusterId
      ? livePods.find((item) => item.key === targetSig)
      : livePods.find((item) => item.pod.name === initialPod);
    if (!match) return;
    appliedInitialTargetRef.current = targetSig;
    setInstance(initialPod);
    setMode("live");
    setSelectedPodKey(match.key);
  }, [initialPod, initialClusterId, livePods]);

  // Keep a valid live pod selected when livePods load or environment changes.
  useEffect(() => {
    if (livePods.length === 0) {
      setSelectedPodKey("");
      return;
    }
    setSelectedPodKey((cur) => (cur && livePods.some((item) => item.key === cur) ? cur : livePods[0]!.key));
  }, [livePods]);

  const selectedLivePod = useMemo(
    () => livePods.find((item) => item.key === selectedPodKey) ?? null,
    [livePods, selectedPodKey],
  );
  const selectedPodName = selectedLivePod?.pod.name ?? "";
  const selectedClusterId = selectedLivePod?.clusterId ?? "";
  const selectedContainerNames = (selectedLivePod?.pod.containers ?? []).map((c) => c.name);
  const effectiveContainer =
    selectedContainer && selectedContainerNames.includes(selectedContainer)
      ? selectedContainer
      : (selectedContainerNames[0] ?? "");

  // Debounce keyword input to avoid querying on every keystroke.
  useEffect(() => {
    const timer = setTimeout(() => setKeyword(keywordInput.trim()), 280);
    return () => clearTimeout(timer);
  }, [keywordInput]);

  const filterSignature = `${environmentId ?? ""}|${instance}|${level}|${windowKey}|${keyword}`;
  const appliedFilterRef = useRef<string>("");

  const query = useMemo<UnifiedLogQuery>(() => {
    // Recompute window start on filter changes or explicit refresh clicks.
    void refreshTick;
    const from = new Date(Date.now() - WINDOW_MS[windowKey]).toISOString();
    return {
      instance: instance === ALL ? undefined : instance,
      level: level === ALL ? undefined : level,
      q: keyword || undefined,
      from,
      limit: 200,
    };
  }, [instance, level, windowKey, keyword, refreshTick]);

  const logsState = useAppEnvironmentLogs(
    session.config,
    app.id,
    environmentId,
    query,
    Boolean(environmentId) && mode === "history",
  );

  useEffect(() => {
    if (!logsState.data) return;
    const incoming = logsState.data.items ?? [];
    const sameFilter = appliedFilterRef.current === filterSignature;
    appliedFilterRef.current = filterSignature;

    if (!sameFilter) {
      setEntries(incoming);
      setHasMore(Boolean(logsState.data.has_more));
      setNextCursor({
        ts: logsState.data.next_before_ts,
        id: logsState.data.next_before_id,
      });
      setOlderFailure(null);
      return;
    }

    // Preserve older loaded lines when refreshing the same filter set.
    setEntries((cur) => (cur.length === 0 ? incoming : mergeUnifiedEntries(cur, incoming)));
    setNextCursor((cur) =>
      cur.ts
        ? cur
        : {
            ts: logsState.data?.next_before_ts,
            id: logsState.data?.next_before_id,
          },
    );
    setHasMore((cur) => cur || Boolean(logsState.data?.has_more));
  }, [logsState.data, filterSignature]);

  // Live SSE follow for unified PG logs over fetch stream with Bearer authorization.
  useEffect(() => {
    if (mode !== "history" || !following || !environmentId || !session.config.workspaceId) return;
    const controller = new AbortController();
    setStreamError(null);
    const url = unifiedLogStreamUrl(session.config, session.config.workspaceId, app.id, environmentId, {
      instance: instance === ALL ? undefined : instance,
      level: level === ALL ? undefined : level,
      q: keyword || undefined,
    });

    const headers: Record<string, string> = { Accept: "text/event-stream" };
    if (session.config.token) headers.Authorization = `Bearer ${session.config.token}`;

    (async () => {
      try {
        const res = await fetch(url, { headers, signal: controller.signal });
        if (!res.ok || !res.body) {
          if (!controller.signal.aborted) {
            setStreamError(t("apps.logs.streamDropped"));
          }
          return;
        }
        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let buffer = "";
        while (true) {
          const { done, value } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });
          const frames = buffer.split("\n\n");
          buffer = frames.pop() ?? "";
          for (const frame of frames) {
            const dataLine = frame
              .split("\n")
              .find((line) => line.startsWith("data:"));
            if (!dataLine) continue;
            try {
              const entry = JSON.parse(dataLine.slice(5).trim()) as UnifiedLogEntry;
              setEntries((cur) => mergeUnifiedEntries(cur, [entry]));
            } catch {
              // ignore malformed keep-alive frames
            }
          }
        }
      } catch {
        if (!controller.signal.aborted) {
          setStreamError(t("apps.logs.streamDropped"));
        }
      } finally {
        if (!controller.signal.aborted) {
          setFollowing(false);
        }
      }
    })();

    return () => controller.abort();
  }, [mode, following, environmentId, session.config, app.id, instance, level, keyword, t]);

  // Load initial snapshot for live kubelet Pod logs using primitive pod/cluster keys so 15s instance polling does not reset logs.
  const loadLiveSnapshot = useCallback(async () => {
    if (!environmentId || !session.config.workspaceId || !selectedPodName || !selectedClusterId) return;
    setLiveLoading(true);
    setLiveFailure(null);
    setLiveStreamReason(null);
    try {
      const page = await getAppInstanceLogs(
        session.config,
        session.config.workspaceId,
        app.id,
        environmentId,
        selectedPodName,
        {
          cluster_id: selectedClusterId,
          container: effectiveContainer || undefined,
          tail: liveTail,
          keyword: keyword || undefined,
        },
      );
      setLiveLines(page.lines ?? []);
      setLiveTruncated(Boolean(page.truncated));
      liveNextSinceRef.current = page.next_since || page.lines?.[page.lines.length - 1]?.timestamp;
    } catch (error) {
      setLiveFailure(normalizeFailure(error));
    } finally {
      setLiveLoading(false);
    }
  }, [environmentId, session.config, app.id, selectedPodName, selectedClusterId, effectiveContainer, liveTail, keyword]);

  useEffect(() => {
    if (mode !== "live" || !selectedPodName || !selectedClusterId) return;
    setLiveFollowing(false);
    liveNextSinceRef.current = undefined;
    void loadLiveSnapshot();
  }, [mode, selectedPodName, selectedClusterId, effectiveContainer, liveTail, keyword, loadLiveSnapshot]);

  // Live kubelet Pod SSE follow consuming line, eof (with next_since), and error events.
  useEffect(() => {
    if (mode !== "live" || !liveFollowing || !environmentId || !session.config.workspaceId || !selectedPodName || !selectedClusterId) return;
    const controller = new AbortController();
    setLiveStreamReason(null);
    const since = liveNextSinceRef.current;
    const url = logStreamUrl(
      session.config,
      session.config.workspaceId,
      app.id,
      environmentId,
      selectedPodName,
      {
        cluster_id: selectedClusterId,
        container: effectiveContainer || undefined,
        since: since || undefined,
        tail: since ? undefined : liveTail,
        keyword: keyword || undefined,
      },
    );

    const headers: Record<string, string> = { Accept: "text/event-stream" };
    if (session.config.token) headers.Authorization = `Bearer ${session.config.token}`;

    (async () => {
      try {
        const res = await fetch(url, { headers, signal: controller.signal });
        if (!res.ok || !res.body) {
          if (!controller.signal.aborted) {
            setLiveStreamReason(res.status === 403 ? "log_forbidden" : res.status === 404 ? "not_found" : "log_unavailable");
          }
          return;
        }
        const reader = res.body.getReader();
        const decoder = new TextDecoder();
        let buffer = "";
        while (true) {
          const { done, value } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true });
          const frames = buffer.split("\n\n");
          buffer = frames.pop() ?? "";
          for (const frame of frames) {
            const lines = frame.split("\n");
            let eventName = "message";
            const dataParts: string[] = [];
            for (const raw of lines) {
              if (raw.startsWith("event:")) {
                eventName = raw.slice(6).trim();
              } else if (raw.startsWith("data:")) {
                dataParts.push(raw.slice(5).trim());
              }
            }
            if (dataParts.length === 0) continue;
            const rawData = dataParts.join("\n");
            try {
              const parsed = JSON.parse(rawData) as Record<string, unknown>;
              if (eventName === "line") {
                const entry: AppLogLine = {
                  timestamp: typeof parsed.timestamp === "string" ? parsed.timestamp : undefined,
                  text: typeof parsed.text === "string" ? parsed.text : "",
                };
                if (entry.timestamp) liveNextSinceRef.current = entry.timestamp;
                setLiveLines((cur) => {
                  const next = [...cur, entry];
                  return next.length > MAX_LINES ? next.slice(next.length - MAX_LINES) : next;
                });
              } else if (eventName === "eof") {
                if (typeof parsed.next_since === "string" && parsed.next_since) {
                  liveNextSinceRef.current = parsed.next_since;
                }
              } else if (eventName === "error") {
                if (typeof parsed.reason === "string" && parsed.reason) {
                  setLiveStreamReason(parsed.reason);
                } else {
                  setLiveStreamReason("log_stream_broken");
                }
              }
            } catch {
              // ignore malformed keep-alive frames
            }
          }
        }
      } catch {
        if (!controller.signal.aborted) {
          setLiveStreamReason("network");
        }
      } finally {
        if (!controller.signal.aborted) {
          setLiveFollowing(false);
        }
      }
    })();

    return () => controller.abort();
  }, [mode, liveFollowing, environmentId, session.config, app.id, selectedPodName, selectedClusterId, effectiveContainer, liveTail, keyword]);

  const activeFollow = mode === "history" ? following : liveFollowing;

  const handleLogScroll = useCallback(() => {
    const el = scrollerRef.current;
    if (!el) return;
    stickToBottomRef.current = el.scrollHeight - el.scrollTop - el.clientHeight <= 40;
  }, []);

  // Re-engage auto-scroll when live follow is turned on or the active log source changes.
  useEffect(() => {
    if (activeFollow) stickToBottomRef.current = true;
  }, [activeFollow, mode, selectedPodKey]);

  // Auto-scroll to bottom while live follow is active unless the user scrolled up to read earlier lines.
  useEffect(() => {
    if (!activeFollow || !stickToBottomRef.current || !scrollerRef.current) return;
    scrollerRef.current.scrollTop = scrollerRef.current.scrollHeight;
  }, [entries, liveLines, activeFollow]);

  const loadOlder = async () => {
    if (!environmentId || !session.config.workspaceId || !nextCursor.ts || loadingOlder) return;
    setLoadingOlder(true);
    setOlderFailure(null);
    try {
      const page = await queryAppEnvironmentLogs(session.config, session.config.workspaceId, app.id, environmentId, {
        ...query,
        before_ts: nextCursor.ts,
        before_id: nextCursor.id,
      });
      setEntries((cur) => mergeUnifiedEntries(page.items ?? [], cur));
      setHasMore(Boolean(page.has_more));
      setNextCursor({ ts: page.next_before_ts, id: page.next_before_id });
    } catch (error) {
      setOlderFailure(normalizeFailure(error));
    } finally {
      setLoadingOlder(false);
    }
  };

  if (!environment) {
    return (
      <Card>
        <StatePanel kind="empty" prop="wrench" size="sm" title={t("apps.env.empty.title")} />
      </Card>
    );
  }

  const instances = logsState.data?.instances ?? [];
  const retentionDays = logsState.data?.retention_days ?? 7;
  const containers = selectedLivePod?.pod.containers ?? [];
  const multiClusterPods = new Set(livePods.map((p) => p.clusterId)).size > 1;

  return (
    <div className="flex flex-col gap-3 animate-rise">
      <div className="flex flex-wrap items-center gap-2">
        <Segmented<LogMode>
          value={mode}
          onValueChange={(next) => {
            setFollowing(false);
            setLiveFollowing(false);
            setMode(next);
          }}
          size="sm"
          label={t("apps.module.logs")}
          options={[
            { value: "history", label: t("apps.logs.source.history") },
            { value: "live", label: t("apps.logs.source.live") },
          ]}
        />

        {mode === "history" ? (
          <>
            <Select value={instance} onValueChange={setInstance}>
              <SelectTrigger className="h-8 w-[160px] text-mini">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value={ALL}>{t("apps.logs.allInstances")}</SelectItem>
                  {instances.map((pod) => (
                    <SelectItem key={pod} value={pod}>
                      <span className="font-mono">{pod}</span>
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>

            <Select value={level} onValueChange={setLevel}>
              <SelectTrigger className="h-8 w-[112px] text-mini">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value={ALL}>{t("apps.logs.allLevels")}</SelectItem>
                  <SelectItem value="error">Error</SelectItem>
                  <SelectItem value="warn">Warn</SelectItem>
                  <SelectItem value="info">Info</SelectItem>
                  <SelectItem value="debug">Debug</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>

            <Select value={windowKey} onValueChange={(v) => setWindowKey(v as TimeWindow)}>
              <SelectTrigger className="h-8 w-[96px] text-mini">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="15m">15m</SelectItem>
                  <SelectItem value="1h">1h</SelectItem>
                  <SelectItem value="6h">6h</SelectItem>
                  <SelectItem value="24h">24h</SelectItem>
                  <SelectItem value="7d">7d</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </>
        ) : (
          <>
            <Select value={selectedPodKey} onValueChange={setSelectedPodKey} disabled={livePods.length === 0}>
              <SelectTrigger className="h-8 w-[220px] text-mini">
                <SelectValue placeholder={t("apps.ops.logNoPod")} />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {livePods.map((item) => (
                    <SelectItem key={item.key} value={item.key}>
                      <span className="font-mono">
                        {multiClusterPods ? `${item.clusterName} / ${item.pod.name}` : item.pod.name}
                      </span>
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>

            {containers.length > 1 ? (
              <Select value={effectiveContainer} onValueChange={setSelectedContainer}>
                <SelectTrigger className="h-8 w-[136px] text-mini">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {containers.map((c) => (
                      <SelectItem key={c.name} value={c.name}>
                        <span className="font-mono">{c.name}</span>
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            ) : null}

            <Select value={String(liveTail)} onValueChange={(v) => setLiveTail(Number(v) || 200)}>
              <SelectTrigger className="h-8 w-[144px] text-mini">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="100">{t("apps.ops.logTailOption", { count: 100 })}</SelectItem>
                  <SelectItem value="200">{t("apps.ops.logTailOption", { count: 200 })}</SelectItem>
                  <SelectItem value="500">{t("apps.ops.logTailOption", { count: 500 })}</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </>
        )}

        <div className="relative min-w-[180px] flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-2 h-4 w-4 text-ink-4" aria-hidden="true" />
          <Input
            value={keywordInput}
            onChange={(e) => setKeywordInput(e.target.value)}
            placeholder={t("apps.logs.searchPlaceholder")}
            className="h-8 pl-8 text-[16px] desk:text-mini"
          />
        </div>

        {mode === "history" ? (
          <>
            <Button
              size="sm"
              variant={following ? "primary" : "outline"}
              className="h-8"
              onClick={() => setFollowing((cur) => !cur)}
            >
              <Radio className={cn("ic h-3.5 w-3.5", following && "animate-pulse")} aria-hidden="true" />
              {following ? t("apps.logs.following") : t("apps.logs.follow")}
            </Button>

            <Button
              size="icon-sm"
              variant="ghost"
              onClick={() => setRefreshTick((n) => n + 1)}
              aria-label={t("common.refresh")}
            >
              <RefreshCw className={cn("h-3.5 w-3.5", logsState.loading && "animate-spin")} aria-hidden="true" />
            </Button>

            <button
              type="button"
              onClick={() => navigate("settings/workspace")}
              className="ml-auto inline-flex items-center gap-1 text-micro text-ink-4 transition-colors hover:text-ink-2"
            >
              <Settings2 className="h-3 w-3" aria-hidden="true" />
              <span>{t("apps.logs.retention", { days: retentionDays })}</span>
            </button>
          </>
        ) : (
          <>
            <Button
              size="sm"
              variant={liveFollowing ? "primary" : "outline"}
              className="h-8"
              disabled={!selectedLivePod}
              onClick={() => setLiveFollowing((cur) => !cur)}
            >
              <Radio className={cn("ic h-3.5 w-3.5", liveFollowing && "animate-pulse")} aria-hidden="true" />
              {liveFollowing ? t("apps.logs.following") : t("apps.logs.follow")}
            </Button>

            <Button
              size="icon-sm"
              variant="ghost"
              disabled={!selectedLivePod || liveLoading}
              onClick={() => {
                instancesState.reload();
                void loadLiveSnapshot();
              }}
              aria-label={t("common.refresh")}
            >
              <RefreshCw className={cn("h-3.5 w-3.5", liveLoading && "animate-spin")} aria-hidden="true" />
            </Button>
          </>
        )}
      </div>

      {mode === "history" && logsState.failure ? (
        <ErrorNotice failure={logsState.failure} onRetry={() => setRefreshTick((n) => n + 1)} />
      ) : null}
      {mode === "history" && olderFailure ? (
        <ErrorNotice failure={olderFailure} onRetry={() => void loadOlder()} />
      ) : null}
      {mode === "history" && streamError ? (
        <div className="flex items-center justify-between gap-2 rounded-lg border border-warn-line bg-warn-bg/60 px-3 py-2 text-mini text-warn">
          <span className="inline-flex items-center gap-1.5">
            <AlertTriangle className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
            {streamError}
          </span>
          <Button size="sm" variant="ghost" className="h-7 px-2 text-micro" onClick={() => setFollowing(true)}>
            {t("apps.deploy.retry")}
          </Button>
        </div>
      ) : null}

      {mode === "live" && liveFailure ? (
        <ErrorNotice failure={liveFailure} onRetry={() => void loadLiveSnapshot()} />
      ) : null}
      {mode === "live" && liveStreamReason ? (
        <div className="flex items-center justify-between gap-2 rounded-lg border border-warn-line bg-warn-bg/60 px-3 py-2 text-mini text-warn">
          <span className="inline-flex items-center gap-1.5">
            <AlertTriangle className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
            {t(logReasonKey(liveStreamReason))}
          </span>
          <Button size="sm" variant="ghost" className="h-7 px-2 text-micro" onClick={() => setLiveFollowing(true)}>
            {t("apps.deploy.retry")}
          </Button>
        </div>
      ) : null}

      <Card className="overflow-hidden">
        {mode === "history" && hasMore ? (
          <div className="flex justify-center border-b border-line-soft bg-surface-2/40 py-1.5">
            <Button size="sm" variant="ghost" className="h-7 text-micro" disabled={loadingOlder} onClick={() => void loadOlder()}>
              {loadingOlder ? <MosaicSpinner size={12} /> : <ArrowUp className="mr-1 h-3 w-3" aria-hidden="true" />}
              {t("apps.logs.loadOlder")}
            </Button>
          </div>
        ) : null}

        {mode === "live" && liveTruncated ? (
          <div className="border-b border-line-soft bg-surface-2/40 px-3 py-1 text-center text-micro text-ink-4">
            {t("apps.ops.logTruncated")}
          </div>
        ) : null}

        <div
          ref={scrollerRef}
          onScroll={handleLogScroll}
          className="h-[55dvh] min-h-[300px] overflow-auto bg-surface font-mono text-micro leading-[1.6] desk:h-[540px]"
        >
          {mode === "history" ? (
            logsState.loading && entries.length === 0 ? (
              <div className="grid h-full place-items-center">
                <StatePanel kind="loading" title={t("common.loading")} />
              </div>
            ) : entries.length === 0 ? (
              <div className="grid h-full place-items-center text-small text-ink-4">
                {t("apps.logs.empty")}
              </div>
            ) : (
              <div className="divide-y divide-line-soft/50">
                {entries.map((entry, idx) => (
                  <div
                    key={`${entry.id}-${entry.ts}-${idx}`}
                    className={cn(
                      "flex flex-col gap-1 border-l-2 px-3 py-1.5 transition-colors hover:bg-surface-2/50 desk:flex-row desk:items-start desk:gap-2.5 desk:py-1",
                      entry.level === "error" && "border-l-err bg-err-bg/25",
                      entry.level === "warn" && "border-l-warn bg-warn-bg/25",
                      entry.level === "debug" && "border-l-line-2 text-ink-3",
                      entry.level === "info" && "border-l-transparent",
                    )}
                  >
                    <div className="flex flex-wrap items-center gap-2 desk:contents">
                      <span className="flex-none select-none text-ink-4">
                        {formatLogTime(entry.ts)}
                      </span>
                      <span
                        className={cn(
                          "flex-none text-center uppercase desk:w-[42px]",
                          entry.level === "error" && "font-semibold text-err",
                          entry.level === "warn" && "font-semibold text-warn",
                          entry.level === "info" && "text-ink-3",
                          entry.level === "debug" && "text-ink-4",
                        )}
                      >
                        {entry.level}
                      </span>
                      {entry.scope?.pod ? (
                        <span className="max-w-[160px] flex-none truncate rounded-xs bg-surface-2 px-1.5 text-ink-3 desk:max-w-[140px]" title={entry.scope.pod}>
                          {entry.scope.pod}
                        </span>
                      ) : null}
                    </div>
                    <span className="min-w-0 flex-1 whitespace-pre-wrap break-words text-ink">
                      {highlightText(entry.message, keyword)}
                    </span>
                  </div>
                ))}
              </div>
            )
          ) : instancesState.loading && livePods.length === 0 ? (
            <div className="grid h-full place-items-center">
              <StatePanel kind="loading" title={t("common.loading")} />
            </div>
          ) : !selectedLivePod ? (
            <div className="grid h-full place-items-center text-small text-ink-4">
              {t("apps.ops.logNoPod")}
            </div>
          ) : liveLoading && liveLines.length === 0 ? (
            <div className="grid h-full place-items-center">
              <StatePanel kind="loading" title={t("common.loading")} />
            </div>
          ) : liveLines.length === 0 ? (
            <div className="grid h-full place-items-center text-small text-ink-4">
              {t("apps.ops.logEmptyLog")}
            </div>
          ) : (
            <div className="divide-y divide-line-soft/50">
              {liveLines.map((line, idx) => {
                const lvl = logLevel(line.text);
                return (
                  <div
                    key={`${line.timestamp ?? ""}-${idx}`}
                    className={cn(
                      "flex flex-col gap-1 border-l-2 px-3 py-1.5 transition-colors hover:bg-surface-2/50 desk:flex-row desk:items-start desk:gap-2.5 desk:py-1",
                      lvl === "error" && "border-l-err bg-err-bg/25",
                      lvl === "warn" && "border-l-warn bg-warn-bg/25",
                      lvl === "info" && "border-l-transparent",
                    )}
                  >
                    {line.timestamp ? (
                      <span className="flex-none select-none text-ink-4">
                        {formatLogTime(line.timestamp)}
                      </span>
                    ) : null}
                    <span className="min-w-0 flex-1 whitespace-pre-wrap break-words text-ink">
                      {highlightText(line.text, keyword)}
                    </span>
                  </div>
                );
              })}
            </div>
          )}
        </div>
      </Card>
    </div>
  );
}

function formatLogTime(iso: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return iso;
  const pad = (n: number, len = 2) => String(n).padStart(len, "0");
  return `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}.${pad(d.getMilliseconds(), 3)}`;
}

function highlightText(text: string, keyword: string) {
  if (!keyword) return text;
  const lower = text.toLowerCase();
  const target = keyword.toLowerCase();
  const idx = lower.indexOf(target);
  if (idx < 0) return text;
  return (
    <>
      {text.slice(0, idx)}
      <mark className="rounded-xs bg-terra-200 px-0.5 text-ink">{text.slice(idx, idx + keyword.length)}</mark>
      {text.slice(idx + keyword.length)}
    </>
  );
}
