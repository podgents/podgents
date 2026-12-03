import { GitBranch } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill } from "@/components/ui/pill";
import { StatePanel } from "@/components/ui/state-panel";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useRepositories } from "@/hooks/useRepositories";
import { useFormat } from "@/lib/useFormat";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";

/**
 * Workspace repositories: registered automatically when an Agent clones a repo in a topic; later topics reuse the cache.
 * Only server-side summaries are shown; local paths and remote credentials are never exposed.
 */
export function RepositoriesPane() {
  const { t } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { data, loading, failure, reload } = useRepositories(session.config);
  const repositories = data ?? [];

  return (
    <Card className="overflow-hidden">
      <CardHeader>
        <CardTitle>{t("settings.repos.title")}</CardTitle>
        <span className="ml-auto text-mini text-ink-3">{t("settings.repos.count", { count: repositories.length })}</span>
      </CardHeader>

      {failure ? (
        <div className="p-4">
          <ErrorNotice failure={failure} onRetry={reload} />
        </div>
      ) : loading ? (
        <StatePanel kind="loading" title={t("common.loading")} />
      ) : repositories.length === 0 ? (
        <StatePanel
          kind="empty"
          title={t("settings.repos.empty")}
          prop="bubble"
          size="sm"
          className="py-6"
        />
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("settings.repos.col.repository")}</TableHead>
              <TableHead className="hidden desk:table-cell">{t("settings.repos.col.branch")}</TableHead>
              <TableHead>{t("settings.repos.col.machines")}</TableHead>
              <TableHead className="text-right">{t("settings.repos.col.worktrees")}</TableHead>
              <TableHead className="hidden desk:table-cell">{t("settings.repos.col.lastUsed")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {repositories.map((repository) => (
              <TableRow key={repository.id}>
                <TableCell>
                  <div className="flex min-w-0 items-center gap-2.5">
                    <span className="grid h-7 w-7 flex-none place-items-center rounded-[9px] bg-sage-100 text-brand-500">
                      <GitBranch className="ic h-3.5 w-3.5" aria-hidden="true" />
                    </span>
                    <div className="min-w-0">
                      <b className="block truncate text-body font-semibold text-ink">{repository.name}</b>
                      <span className="block truncate font-mono text-micro text-ink-4" title={repository.url}>
                        {repository.url}
                      </span>
                    </div>
                  </div>
                </TableCell>
                <TableCell className="hidden desk:table-cell">
                  <span className="font-mono text-small text-ink-2">{repository.default_branch || "—"}</span>
                </TableCell>
                <TableCell>
                  <div className="flex flex-wrap items-center gap-1">
                    {repository.caches.slice(0, 2).map((cache) => (
                      <EntityLink key={cache.machine_id} kind="machine" id={cache.machine_id} name={cache.machine_name} variant="chip" />
                    ))}
                    {repository.caches.length > 2 ? (
                      <Pill tone="outline">+{repository.caches.length - 2}</Pill>
                    ) : null}
                  </div>
                </TableCell>
                <TableCell className="text-right font-mono text-small tabular-nums text-ink-2">
                  {format.number(repository.worktree_count)}
                </TableCell>
                <TableCell className="hidden desk:table-cell text-small text-ink-3">
                  {repository.last_used_at ? format.relative(repository.last_used_at) : "—"}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </Card>
  );
}
