import { useEffect, useMemo, useState } from "react";
import { ArrowUpRight, Check, CheckCheck, ChevronDown, MessageSquareQuote, TriangleAlert } from "lucide-react";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Menu, MenuItem, MenuLabel, MenuSeparator } from "@/components/ui/menu";
import { Segmented } from "@/components/ui/segmented";
import { cn } from "@/lib/cn";
import type { Run } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import {
  buildReviewRounds,
  computeIncrementalReview,
  createReviewCheckpoint,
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
import type { Directory } from "./directory";

const COLLAPSED_FILE_LIMIT = 8;

/**
 * Topic-side incremental code changes inspector.
 *
 * Focuses on changes introduced since the last reviewed checkpoint or previous round,
 * tracks exact reviewed run IDs so late-finishing concurrent runs are never missed,
 * and quotes selected files with per-file provenance directly into the composer draft.
 */
export function TopicChanges({
  topicId,
  workspaceId,
  runs,
  directory,
  hasMoreHistory = false,
  loadingMoreHistory = false,
  onLoadMoreHistory,
  onOpenRun,
  onQuoteToDraft,
  onReviewed,
}: {
  topicId: string;
  workspaceId?: string;
  runs: readonly Run[];
  directory: Directory;
  hasMoreHistory?: boolean;
  loadingMoreHistory?: boolean;
  onLoadMoreHistory?: () => void;
  onOpenRun: (runId: string) => void;
  onQuoteToDraft?: (snippet: { text: string; mentionName?: string }) => void;
  onReviewed?: () => void;
}) {
  const { t } = useI18n();
  const scope = reviewCheckpointScope(workspaceId, topicId);
  const [checkpoint, setCheckpoint] = useState<ReviewCheckpoint | null>(() => readReviewCheckpoint(scope));
  useEffect(() => {
    setCheckpoint(readReviewCheckpoint(scope));
    return subscribeReviewCheckpoint(scope, () => setCheckpoint(readReviewCheckpoint(scope)));
  }, [scope]);

  const rounds = useMemo(() => buildReviewRounds(runs), [runs]);
  const latestRound = rounds[rounds.length - 1] ?? null;

  const [mode, setMode] = useState<"incremental" | "all">("incremental");
  const [customBaselineId, setCustomBaselineId] = useState<string | null | undefined>(undefined);
  const [expanded, setExpanded] = useState(false);
  const [selectedPaths, setSelectedPaths] = useState<Set<string>>(() => new Set());

  // Reset per-topic local selection when switching topics.
  useEffect(() => {
    setCustomBaselineId(undefined);
    setExpanded(false);
    setSelectedPaths(new Set());
  }, [topicId]);

  const defaultBaselineId = useMemo(
    () => resolveDefaultBaselineId(rounds, latestRound?.run.id ?? null, checkpoint),
    [rounds, latestRound?.run.id, checkpoint],
  );
  const activeBaselineId = customBaselineId !== undefined ? customBaselineId : defaultBaselineId;
  const useCheckpoint = mode === "incremental" && customBaselineId === undefined && Boolean(checkpoint);

  const summary = useMemo(
    () =>
      computeIncrementalReview(rounds, {
        mode: rounds.length > 1 || checkpoint ? mode : "all",
        targetRunId: latestRound?.run.id ?? null,
        baselineRunId: mode === "incremental" ? activeBaselineId : null,
        checkpoint,
        useCheckpoint,
      }),
    [rounds, checkpoint, mode, latestRound?.run.id, activeBaselineId, useCheckpoint],
  );

  const upToDateSinceReview = mode === "incremental" && customBaselineId === undefined && summary.upToDate;
  const files = upToDateSinceReview ? [] : summary.files;
  const visibleFiles = expanded ? files : files.slice(0, COLLAPSED_FILE_LIMIT);
  const hiddenCount = Math.max(0, files.length - visibleFiles.length);
  const duplicateNames = useMemo(() => {
    const counts = new Map<string, number>();
    for (const file of files) {
      const { name } = splitFilePath(file.path);
      counts.set(name, (counts.get(name) ?? 0) + 1);
    }
    return new Set([...counts.entries()].filter(([, count]) => count > 1).map(([name]) => name));
  }, [files]);

  useEffect(() => {
    setSelectedPaths((prev) => {
      if (prev.size === 0) return prev;
      const valid = new Set(files.map((item) => item.path));
      const next = new Set([...prev].filter((path) => valid.has(path)));
      return next.size === prev.size ? prev : next;
    });
  }, [files]);

  const resolveAgentName = useMemo(
    () => (agentId: string) => directory.get("agent", agentId).name,
    [directory],
  );

  if (rounds.length === 0 || !latestRound) return null;

  const priorRounds = rounds.slice(0, -1);
  const baselineMatchesCheckpoint = Boolean(checkpoint && summary.baselineRound?.run.id === checkpoint.runId);
  const selectedEntries = files.filter((file) => selectedPaths.has(file.path));
  // Mark reviewed is disabled only when every round currently in view is already covered by the checkpoint.
  const reviewedSet = new Set<string>(checkpoint?.reviewedRunIds ?? []);
  if (checkpoint?.runId) reviewedSet.add(checkpoint.runId);
  const allShownReviewed = Boolean(
    checkpoint &&
      summary.includedRounds.every((round) =>
        checkpoint.reviewedRunIds && checkpoint.reviewedRunIds.length > 0
          ? reviewedSet.has(round.run.id)
          : round.run.id === checkpoint.runId || rounds.findIndex((item) => item.run.id === checkpoint.runId) >= round.index - 1,
      ),
  );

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
    const mentionName = resolveCitationMention(items, resolveAgentName);
    const text = formatFilesCitation({
      files: items,
      resolveAgentName,
    });
    onQuoteToDraft({ text, mentionName });
    setSelectedPaths(new Set());
  };

  const markReviewed = () => {
    writeReviewCheckpoint(
      scope,
      createReviewCheckpoint(summary.includedRounds, latestRound.run.id, checkpoint, latestRound.changes.base, rounds),
    );
    setCustomBaselineId(undefined);
    onReviewed?.();
  };

  return (
    <section className="detail-sec" data-slot="topic-changes" aria-label={t("run.changes.title")}>
      <h4>
        <span>{t("run.changes.title")}</span>
        {!upToDateSinceReview && files.length > 0 ? (
          <span className="font-mono text-micro font-normal tabular-nums tracking-normal">
            <span className="text-ok">+{summary.totalAdded}</span>{" "}
            <span className="text-err">−{summary.totalRemoved}</span>
          </span>
        ) : null}
        <span className="right flex items-center gap-1">
          <button
            type="button"
            className={cn("detail-link", allShownReviewed && "text-ok")}
            onClick={markReviewed}
            disabled={allShownReviewed}
            title={allShownReviewed ? t("run.changes.reviewed") : t("run.changes.markReviewed")}
          >
            {allShownReviewed ? (
              <CheckCheck className="size-3" aria-hidden="true" />
            ) : (
              <Check className="size-3" aria-hidden="true" />
            )}
            <span>{allShownReviewed ? t("run.changes.reviewed") : t("run.changes.markReviewed")}</span>
          </button>
        </span>
      </h4>

      {rounds.length > 1 || summary.upToDate || summary.checkpointMissing ? (
        <div className="mb-2 flex flex-wrap items-center gap-1.5">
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
          {mode === "incremental" && !upToDateSinceReview && priorRounds.length > 0 ? (
            <Menu
              align="start"
              trigger={({ open }) => (
                <button
                  type="button"
                  aria-expanded={open}
                  className="inline-flex h-6 items-center gap-1 rounded-md border border-line-soft bg-surface px-1.5 text-[11px] font-medium text-ink-2 transition-colors hover:border-line hover:text-ink"
                >
                  <span className="truncate">
                    {baselineMatchesCheckpoint
                      ? t("run.changes.sinceReviewed")
                      : summary.baselineRound
                        ? t("run.changes.since", { n: summary.baselineRound.index })
                        : t("run.changes.compareNone")}
                  </span>
                  <ChevronDown className="size-3 flex-none text-ink-4" aria-hidden="true" />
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
                          active={summary.baselineRound?.run.id === round.run.id}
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
                    active={summary.baselineRound === null}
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
        </div>
      ) : null}

      {summary.checkpointMissing ? (
        <div
          data-slot="baseline-outside-window"
          className="mb-2 flex items-center justify-between gap-2 rounded-lg bg-warn-bg px-2 py-1.5 text-micro text-warn"
        >
          <span className="inline-flex min-w-0 items-center gap-1">
            <TriangleAlert className="size-3 flex-none" aria-hidden="true" />
            <span className="truncate">{t("run.changes.baselineOutsideWindow", { count: rounds.length })}</span>
          </span>
          {hasMoreHistory && onLoadMoreHistory ? (
            <button
              type="button"
              disabled={loadingMoreHistory}
              onClick={onLoadMoreHistory}
              className="flex-none font-medium text-ink underline-offset-2 hover:underline disabled:opacity-50"
            >
              {t("run.changes.loadEarlier")}
            </button>
          ) : null}
        </div>
      ) : null}

      {!upToDateSinceReview && summary.truncated ? (
        <div
          data-slot="file-changes-truncated"
          className="mb-2 flex items-center gap-1 rounded-lg bg-warn-bg px-2 py-1 text-micro text-warn"
        >
          <TriangleAlert className="size-3 flex-none" aria-hidden="true" />
          <span>{t("run.outputs.truncated")}</span>
        </div>
      ) : null}

      {upToDateSinceReview ? (
        <div className="flex items-center justify-between gap-2 rounded-lg bg-surface px-2.5 py-2 text-tiny text-ink-3">
          <span className="inline-flex items-center gap-1.5 text-ok">
            <CheckCheck className="size-3.5" aria-hidden="true" />
            <span>{t("run.changes.upToDate")}</span>
          </span>
          <button
            type="button"
            className="text-micro font-medium text-ink-2 hover:text-ink hover:underline"
            onClick={() => setMode("all")}
          >
            {t("run.changes.all")}
          </button>
        </div>
      ) : (
        <>
          <div className="-mx-1 flex flex-col gap-0.5">
            {visibleFiles.map((file) => {
              const { dir, name } = splitFilePath(file.path);
              const parentSegment = dir ? dir.replace(/\/$/, "").split("/").pop() : "";
              const displayName = duplicateNames.has(name) && parentSegment ? `${parentSegment}/${name}` : name;
              const checked = selectedPaths.has(file.path);
              return (
                <div
                  key={file.path}
                  data-topic-change-file={file.path}
                  data-change-status={file.status}
                  className={cn(
                    "group/tc flex min-w-0 items-center gap-1.5 rounded-lg px-1.5 py-1 transition-colors",
                    checked ? "bg-surface-3" : "hover:bg-surface-3/70",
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
                        "grid size-3.5 flex-none place-items-center rounded-[4px] border transition-colors",
                        checked
                          ? "border-brand bg-brand-solid text-on-brand"
                          : "border-line-2 bg-surface hover:border-ink-3",
                      )}
                    >
                      {checked ? <Check className="size-2.5 stroke-[2.5]" aria-hidden="true" /> : null}
                    </button>
                  ) : null}

                  <span
                    className={cn(
                      "size-1.5 flex-none rounded-full",
                      summary.baselineRound
                        ? file.status === "new"
                          ? "bg-brand-500"
                          : "bg-amber"
                        : file.untracked
                          ? "bg-ok"
                          : "bg-ink-4",
                    )}
                    title={
                      summary.baselineRound
                        ? file.status === "new"
                          ? t("run.changes.newFile")
                          : t("run.changes.updatedFile")
                        : file.untracked
                          ? t("run.changes.untracked")
                          : undefined
                    }
                    aria-hidden="true"
                  />

                  <button
                    type="button"
                    onClick={() => onOpenRun(file.latestRunId)}
                    title={file.fromPath ? `${file.fromPath} → ${file.path}` : file.path}
                    className="flex min-w-0 flex-1 items-baseline text-left font-mono text-[11.5px] outline-none focus-visible:underline"
                  >
                    <span className="truncate font-medium text-ink">{displayName}</span>
                  </button>

                  <span className="flex flex-none items-center gap-1 font-mono text-[10.5px] tabular-nums">
                    {file.binary ? (
                      <span className="text-ink-4">{t("run.changes.binary")}</span>
                    ) : (
                      <>
                        {file.added > 0 ? <span className="text-ok">+{file.added}</span> : null}
                        {file.removed > 0 ? <span className="text-err">−{file.removed}</span> : null}
                      </>
                    )}
                  </span>

                  {onQuoteToDraft ? (
                    <button
                      type="button"
                      aria-label={t("run.changes.quoteFile", { path: file.path })}
                      title={t("run.changes.quote")}
                      onClick={() => quoteFiles([file])}
                      className="grid size-5 flex-none place-items-center rounded text-ink-4 opacity-100 transition-opacity hover:bg-surface hover:text-ink desk:opacity-0 desk:group-hover/tc:opacity-100 desk:focus-visible:opacity-100"
                    >
                      <MessageSquareQuote className="size-3" aria-hidden="true" />
                    </button>
                  ) : null}
                </div>
              );
            })}
          </div>

          <div className="mt-1.5 flex items-center justify-between gap-2">
            {hiddenCount > 0 ? (
              <button
                type="button"
                className="text-micro font-medium text-ink-3 hover:text-ink"
                onClick={() => setExpanded(true)}
              >
                +{hiddenCount}
              </button>
            ) : expanded && files.length > COLLAPSED_FILE_LIMIT ? (
              <button
                type="button"
                className="text-micro font-medium text-ink-3 hover:text-ink"
                onClick={() => setExpanded(false)}
              >
                {t("chat.blocks.collapse")}
              </button>
            ) : (
              <span />
            )}
            <button
              type="button"
              onClick={() => onOpenRun(latestRound.run.id)}
              className="inline-flex items-center gap-0.5 text-micro font-medium text-ink-3 transition-colors hover:text-ink"
            >
              <span>{t("run.changes.viewRun")}</span>
              <ArrowUpRight className="size-3" aria-hidden="true" />
            </button>
          </div>
        </>
      )}

      {onQuoteToDraft && selectedEntries.length > 0 ? (
        <div className="mt-2 flex items-center justify-between gap-2 rounded-lg border border-line-soft bg-surface px-2 py-1.5">
          <span className="text-micro font-medium text-ink-2">
            {t("run.changes.selected", { count: selectedEntries.length })}
          </span>
          <div className="flex items-center gap-1">
            <Button
              type="button"
              size="sm"
              variant="ghost"
              className="h-6 px-1.5 text-micro"
              onClick={() => setSelectedPaths(new Set())}
            >
              {t("common.clear")}
            </Button>
            <Button
              type="button"
              size="sm"
              variant="primary"
              className="h-6 gap-1 px-2 text-micro"
              onClick={() => quoteFiles(selectedEntries)}
            >
              <MessageSquareQuote className="size-3" aria-hidden="true" />
              {t("run.changes.quote")}
            </Button>
          </div>
        </div>
      ) : null}
    </section>
  );
}
