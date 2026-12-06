import { useEffect, useMemo, useRef, useState } from "react";
import { ArrowUp, Radio, RefreshCw, Search, Settings2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { StatePanel } from "@/components/ui/state-panel";
import { useAppEnvironmentLogs } from "@/hooks/useDelivery";
import {
  queryAppEnvironmentLogs,
  unifiedLogStreamUrl,
  type App,
  type UnifiedLogEntry,
  type UnifiedLogQuery,
} from "@/lib/delivery";
import { useI18n } from "@/lib/i18n";
import type { Environment } from "@/lib/infra";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";

type TimeWindow = "15m" | "1h" | "6h" | "24h" | "7d";
const WINDOW_MS: Record<TimeWindow, number> = {
  "15m": 15 * 60_000,
  "1h": 60 * 60_000,
  "6h": 6 * 60 * 60_000,
  "24h": 24 * 60 * 60_000,
  "7d": 7 * 24 * 60 * 60_000,
};

const ALL = "__all__";

/** Unified PG-backed log explorer with keyword search, level/instance/time filters, and live SSE tail. */
export function LogsModule({
  app,
  environment,
  initialInstance,
}: {
  app: App;
  environment: Environment | null;
  initialInstance?: string;
}) {
  const { t } = useI18n();
  const session = useSession();
  const environmentId = environment?.id ?? null;

  const [instance, setInstance] = useState(initialInstance || ALL);

  useEffect(() => {
    if (initialInstance) {
      setInstance(initialInstance);
    }
  }, [initialInstance]);
  const [level, setLevel] = useState(ALL);
  const [windowKey, setWindowKey] = useState<TimeWindow>("1h");
  const [keywordInput, setKeywordInput] = useState("");
  const [keyword, setKeyword] = useState("");
  const [following, setFollowing] = useState(false);

  const [entries, setEntries] = useState<UnifiedLogEntry[]>([]);
  const [hasMore, setHasMore] = useState(false);
  const [nextCursor, setNextCursor] = useState<{ ts?: string; id?: number }>({});
  const [loadingOlder, setLoadingOlder] = useState(false);

  const scrollerRef = useRef<HTMLDivElement | null>(null);

  // Debounce keyword input to avoid querying on every keystroke.
  useEffect(() => {
    const timer = setTimeout(() => setKeyword(keywordInput.trim()), 280);
    return () => clearTimeout(timer);
  }, [keywordInput]);

  const query = useMemo<UnifiedLogQuery>(() => {
    const from = new Date(Date.now() - WINDOW_MS[windowKey]).toISOString();
    return {
      instance: instance === ALL ? undefined : instance,
      level: level === ALL ? undefined : level,
      q: keyword || undefined,
      from,
      limit: 200,
    };
  }, [instance, level, windowKey, keyword]);

  const logsState = useAppEnvironmentLogs(session.config, app.id, environmentId, query, Boolean(environmentId));

  useEffect(() => {
    if (!logsState.data) return;
    setEntries(logsState.data.items ?? []);
    setHasMore(Boolean(logsState.data.has_more));
    setNextCursor({
      ts: logsState.data.next_before_ts,
      id: logsState.data.next_before_id,
    });
  }, [logsState.data]);

  // Live SSE follow over fetch stream with Bearer authorization.
  useEffect(() => {
    if (!following || !environmentId || !session.config.workspaceId) return;
    const controller = new AbortController();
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
          setFollowing(false);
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
              setEntries((cur) => {
                const next = [...cur, entry];
                return next.length > 2000 ? next.slice(next.length - 2000) : next;
              });
            } catch {
              // ignore malformed keep-alive frames
            }
          }
        }
      } catch {
        // stream aborted or disconnected
      }
    })();

    return () => controller.abort();
  }, [following, environmentId, session.config, app.id, instance, level, keyword]);

  // Auto-scroll to bottom while live follow is active.
  useEffect(() => {
    if (!following || !scrollerRef.current) return;
    scrollerRef.current.scrollTop = scrollerRef.current.scrollHeight;
  }, [entries, following]);

  const loadOlder = async () => {
    if (!environmentId || !session.config.workspaceId || !nextCursor.ts || loadingOlder) return;
    setLoadingOlder(true);
    try {
      const page = await queryAppEnvironmentLogs(session.config, session.config.workspaceId, app.id, environmentId, {
        ...query,
        before_ts: nextCursor.ts,
        before_id: nextCursor.id,
      });
      setEntries((cur) => [...(page.items ?? []), ...cur]);
      setHasMore(Boolean(page.has_more));
      setNextCursor({ ts: page.next_before_ts, id: page.next_before_id });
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

  return (
    <div className="flex flex-col gap-3 animate-rise">
      <div className="flex flex-wrap items-center gap-2">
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

        <div className="relative min-w-[180px] flex-1">
          <Search className="pointer-events-none absolute left-2.5 top-2 h-4 w-4 text-ink-4" aria-hidden="true" />
          <Input
            value={keywordInput}
            onChange={(e) => setKeywordInput(e.target.value)}
            placeholder={t("apps.logs.searchPlaceholder")}
            className="h-8 pl-8 text-mini"
          />
        </div>

        <Button
          size="sm"
          variant={following ? "primary" : "outline"}
          className="h-8"
          onClick={() => setFollowing((cur) => !cur)}
        >
          <Radio className={cn("ic h-3.5 w-3.5", following && "animate-pulse")} aria-hidden="true" />
          {following ? t("apps.logs.following") : t("apps.logs.follow")}
        </Button>

        <Button size="icon-sm" variant="ghost" onClick={logsState.reload} aria-label={t("common.refresh")}>
          <RefreshCw className="h-3.5 w-3.5" aria-hidden="true" />
        </Button>

        <button
          type="button"
          onClick={() => navigate("settings/workspace")}
          className="ml-auto inline-flex items-center gap-1 text-micro text-ink-4 transition-colors hover:text-ink-2"
        >
          <Settings2 className="h-3 w-3" aria-hidden="true" />
          <span>{t("apps.logs.retention", { days: retentionDays })}</span>
        </button>
      </div>

      {logsState.failure ? <ErrorNotice failure={logsState.failure} onRetry={logsState.reload} /> : null}

      <Card className="overflow-hidden">
        {hasMore ? (
          <div className="flex justify-center border-b border-line-soft bg-surface-2/40 py-1.5">
            <Button size="sm" variant="ghost" className="h-7 text-micro" disabled={loadingOlder} onClick={() => void loadOlder()}>
              {loadingOlder ? <MosaicSpinner size={12} /> : <ArrowUp className="mr-1 h-3 w-3" aria-hidden="true" />}
              {t("apps.logs.loadOlder")}
            </Button>
          </div>
        ) : null}

        <div
          ref={scrollerRef}
          className="h-[55dvh] min-h-[300px] overflow-auto bg-surface font-mono text-micro leading-[1.6] desk:h-[540px]"
        >
          {logsState.loading && entries.length === 0 ? (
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
