import { useEffect, useMemo, useState } from "react";
import { Check, CheckCheck, ChevronDown, MessageSquareQuote, Search, TriangleAlert, X } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Empty, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from "@/components/ui/input-group";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { Segmented } from "@/components/ui/segmented";
import { cn } from "@/lib/cn";
import type { Run, RunFileChanges } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import {
  buildReviewRounds,
  computeIncrementalReview,
  createReviewCheckpoint,
  fileChangesOf,
  formatFilesCitation,
  readReviewCheckpoint,
  resolveCitationMention,
  resolveDefaultBaselineId,
  reviewCheckpointScope,
  splitFilePath,
  subscribeReviewCheckpoint,
  writeReviewCheckpoint,
  type IncrementalFileEntry,
  type ReviewCheckpoint,
} from "@/lib/reviewDelta";

/**
 * File changes and incremental round-comparison panel inside RunDetail.
 *
 * Shows either the current run's changes or the incremental delta since the last
 * reviewed checkpoint / earlier round, with per-file provenance citations back to the topic draft.
 */
export function RunChangesPanel({
  run,
  topicRuns,
  workspaceId,
  agentName,
  resolveAgentName,
  onQuoteToDraft,
  onReviewed,
  className,
}: {
  run: Run;
  topicRuns?: readonly Run[];
  workspaceId?: string;
  agentName?: string;
  resolveAgentName?: (agentId: string) => string | undefined;
  onQuoteToDraft?: (snippet: { text: string; mentionName?: string }) => void;
  onReviewed?: () => void;
  className?: string;
}) {
  const { t } = useI18n();
  const scope = reviewCheckpointScope(workspaceId, run.topic_id);
  const [checkpoint, setCheckpoint] = useState<ReviewCheckpoint | null>(() => readReviewCheckpoint(scope));
  useEffect(() => {
    setCheckpoint(readReviewCheckpoint(scope));
    return subscribeReviewCheckpoint(scope, () => setCheckpoint(readReviewCheckpoint(scope)));
  }, [scope]);

  const mergedRuns = useMemo(() => {
    const byId = new Map<string, Run>();
    for (const item of topicRuns ?? []) byId.set(item.id, item);
    byId.set(run.id, run);
    return [...byId.values()];
  }, [topicRuns, run]);

  const rounds = useMemo(() => buildReviewRounds(mergedRuns), [mergedRuns]);
  const currentChanges: RunFileChanges | null = useMemo(() => fileChangesOf(run)?.changes ?? null, [run]);
  const targetRound = useMemo(() => rounds.find((item) => item.run.id === run.id) ?? null, [rounds, run.id]);
  const priorRounds = useMemo(
    () => (targetRound ? rounds.filter((item) => item.index < targetRound.index) : []),
    [rounds, targetRound],
  );

  const defaultBaselineId = useMemo(
    () => resolveDefaultBaselineId(rounds, targetRound?.run.id ?? null, checkpoint),
    [rounds, targetRound?.run.id, checkpoint],
  );

  const [mode, setMode] = useState<"incremental" | "all">("incremental");
  const [customBaselineId, setCustomBaselineId] = useState<string | null | undefined>(undefined);
  const [query, setQuery] = useState("");
  const [selectedPaths, setSelectedPaths] = useState<Set<string>>(() => new Set());

  const activeBaselineId = customBaselineId !== undefined ? customBaselineId : defaultBaselineId;
  const useCheckpoint = mode === "incremental" && customBaselineId === undefined && Boolean(checkpoint);

  const summary = useMemo(() => {
    if (!targetRound) return null;
    return computeIncrementalReview(rounds, {
      mode: priorRounds.length > 0 || checkpoint ? mode : "all",
      targetRunId: targetRound.run.id,
      baselineRunId: mode === "incremental" ? activeBaselineId : null,
      checkpoint,
      useCheckpoint,
    });
  }, [rounds, targetRound, priorRounds.length, checkpoint, mode, activeBaselineId, useCheckpoint]);

  const files = summary?.files ?? [];
  const filteredFiles = useMemo(() => {
    const trimmed = query.trim().toLowerCase();
    if (!trimmed) return files;
    return files.filter(
      (file) =>
        file.path.toLowerCase().includes(trimmed) ||
        (file.fromPath?.toLowerCase().includes(trimmed) ?? false),
    );
  }, [files, query]);

  useEffect(() => {
    setSelectedPaths((prev) => {
      if (prev.size === 0) return prev;
      const valid = new Set(files.map((item) => item.path));
      const next = new Set([...prev].filter((path) => valid.has(path)));
      return next.size === prev.size ? prev : next;
    });
  }, [files]);

  const agentNameLookup = useMemo(
    () => (agentId: string) => resolveAgentName?.(agentId) ?? (agentId === run.agent_id ? agentName : undefined),
    [resolveAgentName, run.agent_id, agentName],
  );

  const reviewedSet = useMemo(() => {
    const set = new Set<string>(checkpoint?.reviewedRunIds ?? []);
    if (checkpoint?.runId) set.add(checkpoint.runId);
    return set;
  }, [checkpoint]);
  const isCurrentReviewed = Boolean(
    checkpoint &&
      (summary ? summary.includedRounds.every((item) => reviewedSet.has(item.run.id)) : reviewedSet.has(run.id)),
  );
  const baselineMatchesCheckpoint = Boolean(checkpoint && summary?.baselineRound?.run.id === checkpoint.runId);
  const isTruncated = Boolean(summary?.truncated || currentChanges?.truncated);

  const toggleSelect = (path: string) => {
    setSelectedPaths((prev) => {
      const next = new Set(prev);
      if (next.has(path)) next.delete(path);
      else next.add(path);
      return next;
    });
  };

  const quoteFiles = (items: readonly IncrementalFileEntry[]) => {
    if (!onQuoteToDraft || items.length === 0) return;
    const mentionName = resolveCitationMention(items, agentNameLookup);
    const text = formatFilesCitation({ files: items, resolveAgentName: agentNameLookup });
    onQuoteToDraft({ text, mentionName });
    setSelectedPaths(new Set());
  };

  const markReviewed = () => {
    const reviewedSlice = summary?.includedRounds ?? (targetRound ? [targetRound] : []);
    writeReviewCheckpoint(scope, createReviewCheckpoint(reviewedSlice, run.id, checkpoint, currentChanges?.base, rounds));
    setCustomBaselineId(undefined);
    onReviewed?.();
  };

  // Unavailable reason reported by daemon with no sampled items: display truthfully without fabricating zeros.
  if (currentChanges?.reason && currentChanges.items.length === 0) {
    const reasonKey = `run.outputs.reason.${currentChanges.reason}`;
    return (
      <div className={cn("grid min-h-0 flex-1 place-items-center p-6", className)}>
        <Empty className="py-6">
          <EmptyHeader>
            <EmptyTitle className="text-mini">{t(reasonKey) || t("run.outputs.reason.unknown")}</EmptyTitle>
          </EmptyHeader>
        </Empty>
      </div>
    );
  }

  if (!targetRound || (!summary?.upToDate && files.length === 0)) {
    return (
      <div className={cn("grid min-h-0 flex-1 place-items-center p-6", className)}>
        <Empty className="py-6">
          <EmptyHeader>
            <EmptyTitle className="text-mini">{t("run.changes.empty")}</EmptyTitle>
          </EmptyHeader>
        </Empty>
      </div>
    );
  }

  const maxLineDelta = Math.max(1, ...filteredFiles.map((file) => file.added + file.removed));
  const selectedEntries = files.filter((file) => selectedPaths.has(file.path));

  return (
    <div data-slot="run-changes-panel" className={cn("flex min-h-0 flex-1 flex-col", className)}>
      <div className="flex flex-none flex-wrap items-center gap-2 border-b border-line-soft px-4 py-2">
        {priorRounds.length > 0 || summary?.upToDate || summary?.checkpointMissing ? (
          <>
            <Segmented
              size="sm"
              value={mode}
              onValueChange={(next) => {
                setMode(next);
                if (next === "all") setCustomBaselineId(undefined);
              }}
              label={t("run.changes.title")}
              options={[
                { value: "incremental", label: t("run.changes.incremental") },
                { value: "all", label: t("run.changes.all") },
              ]}
            />
            {mode === "incremental" && priorRounds.length > 0 ? (
              <Menu
                align="start"
                trigger={({ open }) => (
                  <button
                    type="button"
                    aria-expanded={open}
                    className="inline-flex h-7 items-center gap-1 rounded-md border border-line-soft bg-surface-2 px-2 text-micro font-medium text-ink-2 transition-colors hover:border-line hover:text-ink"
                  >
                    <span>
                      {baselineMatchesCheckpoint
                        ? t("run.changes.sinceReviewed")
                        : summary?.baselineRound
                          ? t("run.changes.since", { n: summary.baselineRound.index })
                          : t("run.changes.compareNone")}
                    </span>
                    <ChevronDown className="size-3 text-ink-4" aria-hidden="true" />
                  </button>
                )}
              >
                {({ close }) => (
                  <>
                    <MenuLabel>{t("run.changes.baselineLabel")}</MenuLabel>
                    {priorRounds
                      .slice()
                      .reverse()
                      .map((round) => {
                        const isCp = checkpoint?.runId === round.run.id;
                        return (
                          <MenuItem
                            key={round.run.id}
                            active={summary?.baselineRound?.run.id === round.run.id}
                            onSelect={() => {
                              close();
                              setCustomBaselineId(round.run.id);
                            }}
                          >
                            <span className="flex items-center gap-1.5">
                              <span>{t("run.changes.since", { n: round.index })}</span>
                              {isCp ? (
                                <Badge variant="ok" size="tag" className="text-[10px]">
                                  {t("run.changes.reviewed")}
                                </Badge>
                              ) : null}
                            </span>
                          </MenuItem>
                        );
                      })}
                    <MenuSeparator />
                    <MenuItem
                      active={summary?.baselineRound === null}
                      onSelect={() => {
                        close();
                        setCustomBaselineId(null);
                      }}
                    >
                      {t("run.changes.compareNone")}
                    </MenuItem>
                  </>
                )}
              </Menu>
            ) : null}
          </>
        ) : null}

        {!summary?.upToDate ? (
          <div className="flex items-center gap-1.5 font-mono text-micro tabular-nums">
            <span className="text-ink-3">{files.length}</span>
            <span className="text-ok">+{summary?.totalAdded ?? 0}</span>
            <span className="text-err">−{summary?.totalRemoved ?? 0}</span>
          </div>
        ) : null}

        <Button
          type="button"
          size="sm"
          variant={isCurrentReviewed ? "ghost" : "secondary"}
          onClick={markReviewed}
          disabled={isCurrentReviewed}
          className={cn("ms-auto h-7 gap-1 px-2 text-micro", isCurrentReviewed && "text-ok opacity-100")}
        >
          {isCurrentReviewed ? (
            <>
              <CheckCheck className="size-3.5" aria-hidden="true" />
              {t("run.changes.reviewed")}
            </>
          ) : (
            <>
              <Check className="size-3.5" aria-hidden="true" />
              {t("run.changes.markReviewed")}
            </>
          )}
        </Button>
      </div>

      {summary?.checkpointMissing || isTruncated ? (
        <div className="flex flex-none flex-wrap items-center gap-x-3 gap-y-1 border-b border-line-soft bg-warn-bg px-4 py-1.5 text-micro text-warn">
          {summary?.checkpointMissing ? (
            <span data-slot="baseline-outside-window" className="inline-flex items-center gap-1">
              <TriangleAlert className="size-3 flex-none" aria-hidden="true" />
              <span>{t("run.changes.baselineOutsideWindow", { count: rounds.length })}</span>
            </span>
          ) : null}
          {isTruncated ? (
            <span data-slot="file-changes-truncated" className="inline-flex items-center gap-1">
              <TriangleAlert className="size-3 flex-none" aria-hidden="true" />
              <span>{t("run.outputs.truncated")}</span>
            </span>
          ) : null}
        </div>
      ) : null}

      {files.length > 6 ? (
        <div className="flex-none px-4 pt-2">
          <InputGroup className="h-7 rounded-md bg-surface-2">
            <InputGroupInput
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t("run.changes.filterPlaceholder")}
              aria-label={t("run.changes.filterPlaceholder")}
              className="h-7 text-tiny"
            />
            <InputGroupAddon align="inline-start" className="py-0 ps-2 [&_svg]:size-3.5">
              <Search className="ic text-ink-3" aria-hidden="true" />
            </InputGroupAddon>
            {query ? (
              <InputGroupButton onClick={() => setQuery("")} aria-label={t("common.clear")} size="icon-xs" className="me-0.5">
                <X className="ic" aria-hidden="true" />
              </InputGroupButton>
            ) : null}
          </InputGroup>
        </div>
      ) : null}

      {summary?.upToDate ? (
        <div className="grid min-h-0 flex-1 place-items-center p-6">
          <div className="flex items-center gap-2 text-tiny text-ok">
            <CheckCheck className="size-4" aria-hidden="true" />
            <span>{t("run.changes.upToDate")}</span>
            <Button type="button" size="sm" variant="ghost" className="h-7 px-2 text-tiny text-ink-2" onClick={() => setMode("all")}>
              {t("run.changes.all")}
            </Button>
          </div>
        </div>
      ) : (
        <div className="min-h-0 flex-1 overflow-y-auto px-3 py-2 desk:px-4">
          <div className="flex flex-col gap-0.5">
            {filteredFiles.map((file) => {
              const { dir, name } = splitFilePath(file.path);
              const checked = selectedPaths.has(file.path);
              const total = file.added + file.removed;
              const addWidth = total > 0 ? Math.round((file.added / maxLineDelta) * 100) : 0;
              const delWidth = total > 0 ? Math.round((file.removed / maxLineDelta) * 100) : 0;

              return (
                <div
                  key={file.path}
                  data-change-file={file.path}
                  data-change-status={file.status}
                  className={cn(
                    "group/file flex min-w-0 items-center gap-2 rounded-lg px-2 py-1.5 transition-colors",
                    checked ? "bg-surface-2 ring-1 ring-inset ring-brand-500" : "hover:bg-surface-2",
                  )}
                >
                  {onQuoteToDraft ? (
                    <button
                      type="button"
                      role="checkbox"
                      aria-checked={checked}
                      aria-label={file.path}
                      onClick={() => toggleSelect(file.path)}
                      className={cn(
                        "grid size-4 flex-none place-items-center rounded-[4px] border transition-colors",
                        checked
                          ? "border-brand bg-brand-solid text-on-brand"
                          : "border-line-2 bg-surface hover:border-ink-3",
                      )}
                    >
                      {checked ? <Check className="size-3 stroke-[2.5]" aria-hidden="true" /> : null}
                    </button>
                  ) : null}

                  <FileStatusDot file={file} hasBaseline={Boolean(summary?.baselineRound)} />

                  <div className="min-w-0 flex-1 font-mono text-tiny leading-snug" title={file.fromPath ? `${file.fromPath} → ${file.path}` : file.path}>
                    <div className="flex min-w-0 flex-col desk:flex-row desk:items-baseline desk:gap-1.5">
                      <span className="truncate font-medium text-ink desk:flex-none">{name}</span>
                      {dir ? <span className="truncate text-[11px] text-ink-4 desk:min-w-0">{dir}</span> : null}
                    </div>
                    {file.fromPath ? (
                      <div className="truncate text-[11px] text-ink-4">← {file.fromPath}</div>
                    ) : null}
                  </div>

                  {file.binary ? (
                    <span className="flex-none font-mono text-micro text-ink-4">{t("run.changes.binary")}</span>
                  ) : (
                    <div className="flex flex-none items-center gap-2">
                      <div className="hidden h-1.5 w-12 overflow-hidden rounded-full bg-surface-3 desk:flex" aria-hidden="true">
                        {file.added > 0 ? (
                          <span className="h-full bg-ok" style={{ width: `${Math.max(8, addWidth)}%` }} />
                        ) : null}
                        {file.removed > 0 ? (
                          <span className="h-full bg-err" style={{ width: `${Math.max(8, delWidth)}%` }} />
                        ) : null}
                      </div>
                      <span className="flex items-center gap-1 font-mono text-micro tabular-nums">
                        {file.added > 0 ? <span className="text-ok">+{file.added}</span> : null}
                        {file.removed > 0 ? <span className="text-err">−{file.removed}</span> : null}
                      </span>
                    </div>
                  )}

                  {onQuoteToDraft ? (
                    <Button
                      type="button"
                      size="icon-xs"
                      variant="ghost"
                      aria-label={t("run.changes.quoteFile", { path: file.path })}
                      title={t("run.changes.quote")}
                      onClick={() => quoteFiles([file])}
                      className="size-6 flex-none text-ink-4 opacity-100 transition-opacity hover:text-ink desk:opacity-0 desk:group-hover/file:opacity-100 desk:focus-visible:opacity-100"
                    >
                      <MessageSquareQuote className="size-3.5" aria-hidden="true" />
                    </Button>
                  ) : null}
                </div>
              );
            })}
          </div>
        </div>
      )}

      {onQuoteToDraft && selectedEntries.length > 0 ? (
        <div className="flex flex-none items-center justify-between gap-2 border-t border-line-soft bg-surface-2 px-4 py-2">
          <span className="text-tiny font-medium text-ink-2">
            {t("run.changes.selected", { count: selectedEntries.length })}
          </span>
          <div className="flex items-center gap-1.5">
            <Button type="button" size="sm" variant="ghost" className="h-7 px-2 text-tiny" onClick={() => setSelectedPaths(new Set())}>
              {t("common.clear")}
            </Button>
            <Button type="button" size="sm" variant="primary" className="h-7 gap-1 px-2.5 text-tiny" onClick={() => quoteFiles(selectedEntries)}>
              <MessageSquareQuote className="size-3.5" aria-hidden="true" />
              {t("run.changes.quote")}
            </Button>
          </div>
        </div>
      ) : null}
    </div>
  );
}

function FileStatusDot({ file, hasBaseline }: { file: IncrementalFileEntry; hasBaseline: boolean }) {
  const { t } = useI18n();
  if (hasBaseline) {
    return (
      <Badge
        variant={file.status === "new" ? "brand" : "warn"}
        size="tag"
        className="flex-none px-1.5 text-[10px]"
      >
        {file.status === "new" ? t("run.changes.newFile") : t("run.changes.updatedFile")}
      </Badge>
    );
  }
  if (file.untracked) {
    return (
      <Badge variant="ok" size="tag" className="flex-none px-1.5 text-[10px]">
        {t("run.changes.untracked")}
      </Badge>
    );
  }
  if (file.fromPath) {
    return (
      <Badge variant="neutral" size="tag" className="flex-none px-1.5 text-[10px]">
        {t("run.changes.renamed")}
      </Badge>
    );
  }
  return <span className="size-1.5 flex-none rounded-full bg-ink-4" aria-hidden="true" />;
}
