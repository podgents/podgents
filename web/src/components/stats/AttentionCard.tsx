import { AlertTriangle, ChevronRight, RefreshCw, X } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Table, TableBody, TableCell, TableRow } from "@/components/ui/table";
import { useFormat } from "@/lib/useFormat";
import { useStatsT, type StatsMessageKey } from "@/lib/statsMessages";
import type { StatsAttentionItem } from "@/lib/stats";
import { navigate } from "@/lib/router";
import { cn } from "@/lib/cn";

export interface AttentionNames {
  agent: Map<string, string>;
  app: Map<string, string>;
  environment: Map<string, string>;
}

/**
 * Attention items table.
 *
 * The server only returns stable machine codes and locator fields
 * (`kind`/`code`/`resource_type`/`resource_id`); human-readable text is
 * localized by code here. Clicking opens the original record directly,
 * with no second detail panel on the stats page.
 */
export function AttentionCard({
  items,
  names,
  onDrilldown,
}: {
  items: StatsAttentionItem[];
  names: AttentionNames;
  onDrilldown: (kind: "runs" | "releases") => void;
}) {
  const t = useStatsT();
  const { dateTime } = useFormat();

  return (
    <Card className="flex min-w-0 flex-col overflow-hidden">
      <CardHeader>
        <CardTitle className="whitespace-nowrap">{t("stats.attention.title")}</CardTitle>
        <span className="hidden text-mini text-ink-3 desk:inline">{t("stats.attention.subtitle")}</span>
        <div className="ml-auto flex items-center gap-1">
          <Button size="sm" variant="ghost" onClick={() => onDrilldown("runs")}>
            {t("stats.drilldown.runs")}
          </Button>
          <Button size="sm" variant="ghost" onClick={() => onDrilldown("releases")}>
            {t("stats.drilldown.releases")}
          </Button>
        </div>
      </CardHeader>
      {items.length === 0 ? (
        <CardContent className="grid min-h-[160px] place-items-center text-body text-ink-3">
          {t("stats.attention.empty")}
        </CardContent>
      ) : (
        <Table>
          <TableBody>
            {items.map((item) => {
              const code = attentionTitleKey(item);
              const title = t(code, { count: item.attempt_count ?? 0 });
              const detail = attentionDetail(item, names, dateTime);
              return (
                <TableRow
                  key={`${item.resource_type}:${item.resource_id}:${item.code}`}
                  className="cursor-pointer"
                  tabIndex={0}
                  role="link"
                  aria-label={`${title} ${detail}`}
                  onClick={() => openResource(item)}
                  onKeyDown={(event) => {
                    if (event.key === "Enter" || event.key === " ") {
                      event.preventDefault();
                      openResource(item);
                    }
                  }}
                >
                  <TableCell className="w-10 py-2.5 pr-0">
                    <span
                      className={cn(
                        "grid h-7 w-7 place-items-center rounded-pill",
                        item.severity === "error" ? "bg-err-bg text-err" : item.severity === "warn" ? "bg-warn-bg text-warn" : "bg-info-bg text-info",
                      )}
                    >
                      {item.severity === "error" ? (
                        <X className="ic h-4 w-4" aria-hidden="true" />
                      ) : item.severity === "warn" ? (
                        <AlertTriangle className="ic h-4 w-4" aria-hidden="true" />
                      ) : (
                        <RefreshCw className="ic h-4 w-4" aria-hidden="true" />
                      )}
                    </span>
                  </TableCell>
                  <TableCell className="py-2.5">
                    <div className="font-semibold text-ink">{title}</div>
                    <div className="text-small text-ink-3">{detail}</div>
                  </TableCell>
                  <TableCell className="w-8 text-right text-ink-4">
                    <ChevronRight className="ic ml-auto h-4 w-4" aria-hidden="true" />
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      )}
    </Card>
  );
}

function attentionTitleKey(item: StatsAttentionItem): StatsMessageKey {
  if (item.kind === "run_retried") return "stats.attention.run_retried";
  if (item.kind === "run_failed") return "stats.attention.run_failed";
  if (item.code === "release_partial") return "stats.attention.release_partial";
  if (item.code === "release_failed") return "stats.attention.release_failed";
  return "stats.attention.release_not_succeeded";
}

/**
 * The subtitle only joins locator fields from the server: agent/app/environment
 * names come from directories, and the time is an absolute instant. Missing
 * names are left blank; no resource title is invented.
 */
function attentionDetail(
  item: StatsAttentionItem,
  names: AttentionNames,
  dateTime: (value: string) => string,
): string {
  const parts: string[] = [];
  if (item.agent_id) {
    const name = names.agent.get(item.agent_id);
    if (name) parts.push(name);
  }
  if (item.app_id) {
    const name = names.app.get(item.app_id);
    if (name) parts.push(name);
  }
  if (item.environment_id) {
    const name = names.environment.get(item.environment_id);
    if (name) parts.push(name);
  }
  parts.push(dateTime(item.occurred_at));
  return parts.join(" · ");
}

/** Runs navigate to their topic (run details are a dialog in the conversation); releases navigate to their app. */
function openResource(item: StatsAttentionItem): void {
  if (item.resource_type === "run") {
    if (item.topic_id) navigate(`topics/${item.topic_id}`);
    return;
  }
  if (item.app_id) navigate(`apps/${item.app_id}`);
}

