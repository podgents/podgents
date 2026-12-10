import { useEffect, useMemo, useState } from "react";
import { AlertTriangle, ArrowLeft, Check, CheckCircle2, FileCode2, GitMerge, Play, X } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import { Pill, StatusDot, Tag } from "@/components/ui/pill";
import { Segmented } from "@/components/ui/segmented";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { useAppDeploy } from "@/hooks/useDelivery";
import { cancelAppDeploy, resolveAppDeployConflict, type App, type ConflictFile } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";

const BINARY_OURS = "__podgents_binary__:ours";
const BINARY_THEIRS = "__podgents_binary__:theirs";

function containsConflictMarkers(text: string): boolean {
  return text.split("\n").some((line) => line.startsWith("<<<<<<< ") || line === "=======" || line.startsWith(">>>>>>> "));
}

function isBinarySentinel(value: string): boolean {
  return value === BINARY_OURS || value === BINARY_THEIRS;
}

/**
 * Interactive merge conflict resolution view for paused integration deploys.
 * Users resolve every conflicting file (accept trunk, accept branch, keep both, or edit inline)
 * and resume the deploy without leaving the application workspace.
 */
export function ConflictResolverView({
  app,
  deployId,
  onBack,
  onResumed,
}: {
  app: App;
  deployId: string;
  onBack: () => void;
  onResumed: () => void;
}) {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const deployState = useAppDeploy(session.config, app.id, deployId);
  const deploy = deployState.data;
  const conflict = deploy?.conflict ?? null;

  const [activePath, setActivePath] = useState<string>("");
  const [viewMode, setViewMode] = useState<"edit" | "diff">("edit");
  const [drafts, setDrafts] = useState<Record<string, string>>({});
  const [resolvedFiles, setResolvedFiles] = useState<Record<string, boolean>>({});
  const [busy, setBusy] = useState<"submit" | "cancel" | null>(null);
  const [failure, setFailure] = useState<ApiFailure | null>(null);

  const files = conflict?.files ?? [];

  useEffect(() => {
    if (!conflict || conflict.files.length === 0) return;
    setActivePath((cur) => (cur && conflict.files.some((f) => f.path === cur) ? cur : (conflict.files[0]?.path ?? "")));
    setDrafts((cur) => {
      const next = { ...cur };
      for (const file of conflict.files) {
        if (next[file.path] === undefined) {
          next[file.path] = file.binary ? "" : (file.conflict_content ?? "");
        }
      }
      return next;
    });
  }, [conflict]);

  const activeFile: ConflictFile | null = useMemo(
    () => files.find((f) => f.path === activePath) ?? files[0] ?? null,
    [files, activePath],
  );

  const activeContent = activeFile ? (drafts[activeFile.path] ?? (activeFile.binary ? "" : (activeFile.conflict_content ?? ""))) : "";
  const activeIsBinary = Boolean(activeFile?.binary);
  const activeHasMarkers = !activeIsBinary && containsConflictMarkers(activeContent);
  const isFileResolved = (file: ConflictFile) => {
    const value = drafts[file.path] ?? "";
    if (file.binary) return isBinarySentinel(value);
    return Boolean(resolvedFiles[file.path]) && !containsConflictMarkers(value);
  };
  const resolvedCount = files.filter(isFileResolved).length;
  const allResolved = files.length > 0 && resolvedCount === files.length;

  const setFileDraft = (path: string, content: string, autoResolve = false) => {
    setDrafts((cur) => ({ ...cur, [path]: content }));
    if (autoResolve && !containsConflictMarkers(content)) {
      setResolvedFiles((cur) => ({ ...cur, [path]: true }));
    } else if (containsConflictMarkers(content)) {
      setResolvedFiles((cur) => ({ ...cur, [path]: false }));
    }
  };

  const applyStrategy = (strategy: "ours" | "theirs" | "both") => {
    if (!activeFile) return;
    if (activeFile.binary) {
      if (strategy === "both") return;
      const sentinel = strategy === "ours" ? BINARY_OURS : BINARY_THEIRS;
      setDrafts((cur) => ({ ...cur, [activeFile.path]: sentinel }));
      setResolvedFiles((cur) => ({ ...cur, [activeFile.path]: true }));
      return;
    }
    let next = "";
    if (strategy === "ours") {
      next = activeFile.ours ?? "";
    } else if (strategy === "theirs") {
      next = activeFile.theirs ?? "";
    } else {
      const left = activeFile.ours ?? "";
      const right = activeFile.theirs ?? "";
      next = [left.replace(/\n$/, ""), right].filter(Boolean).join("\n");
    }
    setFileDraft(activeFile.path, next, true);
    setViewMode("edit");
  };

  const submitResolution = async () => {
    if (!conflict || !allResolved || busy) return;
    setBusy("submit");
    setFailure(null);
    try {
      const payload: Record<string, string> = {};
      for (const file of files) {
        payload[file.path] = drafts[file.path] ?? "";
      }
      await resolveAppDeployConflict(session.config, session.config.workspaceId ?? "", app.id, deployId, {
        branch: conflict.branch,
        files: payload,
      });
      toast({ message: t("apps.conflict.resumed") });
      onResumed();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(null);
    }
  };

  const handleCancelDeploy = async () => {
    if (busy) return;
    setBusy("cancel");
    setFailure(null);
    try {
      await cancelAppDeploy(session.config, session.config.workspaceId ?? "", app.id, deployId);
      onBack();
    } catch (error) {
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setBusy(null);
    }
  };

  if (deployState.loading && !deploy) {
    return (
      <Card>
        <StatePanel kind="loading" title={t("common.loading")} />
      </Card>
    );
  }

  if (!deploy || deploy.state !== "conflict" || !conflict) {
    return (
      <Card className="p-6">
        <div className="flex items-center justify-between gap-3">
          <span className="text-body text-ink-2">{t("apps.conflict.resumed")}</span>
          <Button size="sm" onClick={onBack}>
            <ArrowLeft className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.conflict.back")}
          </Button>
        </div>
      </Card>
    );
  }

  return (
    <div className="flex flex-col gap-4 animate-rise">
      <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-warn-line bg-warn-bg/50 px-4 py-3">
        <div className="flex flex-wrap items-center gap-2.5">
          <Button size="sm" variant="ghost" onClick={onBack}>
            <ArrowLeft className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.conflict.back")}
          </Button>
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            <GitMerge className="h-4 w-4 text-warn" aria-hidden="true" />
            <span className="font-semibold text-ink">{t("apps.conflict.title")}</span>
            <Tag className="font-mono">{conflict.branch}</Tag>
            <span className="text-micro text-ink-4">→</span>
            <Tag className="font-mono">{conflict.trunk_branch}</Tag>
          </div>
          <Pill tone={allResolved ? "ok" : "warn"} size="sm">
            {t("apps.conflict.progress", { done: resolvedCount, total: files.length })}
          </Pill>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <Button size="sm" variant="ghost" disabled={busy !== null} onClick={() => void handleCancelDeploy()}>
            <X className="ic h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.conflict.cancelDeploy")}
          </Button>
          <Button size="sm" variant="primary" disabled={!allResolved || busy !== null} onClick={() => void submitResolution()}>
            {busy === "submit" ? <MosaicSpinner size={14} /> : <Play className="ic h-3.5 w-3.5" aria-hidden="true" />}
            {t("apps.conflict.continueDeploy")}
          </Button>
        </div>
      </div>

      {failure ? <ErrorNotice failure={failure} /> : null}

      <div className="grid gap-4 lg:grid-cols-[260px_minmax(0,1fr)]">
        <Card className="flex flex-col overflow-hidden">
          <div className="border-b border-line px-3.5 py-2.5 text-mini font-medium text-ink-2">
            {files.length}
          </div>
          <div className="flex max-h-[220px] flex-col divide-y divide-line-soft overflow-y-auto lg:max-h-none">
            {files.map((file) => {
              const isSelected = activeFile?.path === file.path;
              const isDone = isFileResolved(file);
              return (
                <button
                  key={file.path}
                  type="button"
                  onClick={() => setActivePath(file.path)}
                  className={cn(
                    "flex items-center gap-2.5 px-3.5 py-2.5 text-left transition-colors",
                    isSelected ? "bg-surface-2 text-ink" : "text-ink-2 hover:bg-surface-2/50",
                  )}
                >
                  {isDone ? (
                    <CheckCircle2 className="h-3.5 w-3.5 flex-none text-ok" aria-hidden="true" />
                  ) : (
                    <StatusDot tone="warn" />
                  )}
                  <span className="min-w-0 flex-1 truncate font-mono text-mini" title={file.path}>
                    {file.path}
                  </span>
                </button>
              );
            })}
          </div>
        </Card>

        {activeFile ? (
          <Card className="flex min-w-0 flex-col overflow-hidden">
            <div className="flex flex-wrap items-center justify-between gap-2 border-b border-line bg-surface-2/40 px-4 py-2.5">
              <div className="flex min-w-0 items-center gap-2">
                <FileCode2 className="h-4 w-4 flex-none text-ink-3" aria-hidden="true" />
                <span className="truncate font-mono text-mini font-medium text-ink">{activeFile.path}</span>
              </div>

              <div className="flex flex-wrap items-center gap-1.5">
                <Button
                  size="sm"
                  variant={activeIsBinary && activeContent === BINARY_OURS ? "primary" : "outline"}
                  className="h-7 px-2.5 text-micro"
                  onClick={() => applyStrategy("ours")}
                >
                  {t("apps.conflict.acceptOurs")}
                </Button>
                <Button
                  size="sm"
                  variant={activeIsBinary && activeContent === BINARY_THEIRS ? "primary" : "outline"}
                  className="h-7 px-2.5 text-micro"
                  onClick={() => applyStrategy("theirs")}
                >
                  {t("apps.conflict.acceptTheirs")}
                </Button>
                {!activeIsBinary ? (
                  <>
                    <Button size="sm" variant="outline" className="h-7 px-2.5 text-micro" onClick={() => applyStrategy("both")}>
                      {t("apps.conflict.acceptBoth")}
                    </Button>
                    <Segmented<"edit" | "diff">
                      value={viewMode}
                      onValueChange={setViewMode}
                      size="sm"
                      label={activeFile.path}
                      options={[
                        { value: "edit", label: t("apps.conflict.editTab") },
                        { value: "diff", label: t("apps.conflict.diffTab") },
                      ]}
                    />
                    <Button
                      size="sm"
                      variant={resolvedFiles[activeFile.path] && !activeHasMarkers ? "primary" : "outline"}
                      className="h-7 px-2.5 text-micro"
                      disabled={activeHasMarkers}
                      onClick={() =>
                        setResolvedFiles((cur) => ({
                          ...cur,
                          [activeFile.path]: !cur[activeFile.path],
                        }))
                      }
                    >
                      <Check className="mr-1 h-3 w-3" aria-hidden="true" />
                      {resolvedFiles[activeFile.path] && !activeHasMarkers
                        ? t("apps.conflict.resolved")
                        : t("apps.conflict.markResolved")}
                    </Button>
                  </>
                ) : null}
              </div>
            </div>

            {activeHasMarkers ? (
              <div className="flex items-center gap-2 border-b border-warn-line bg-warn-bg/60 px-4 py-1.5 text-micro text-warn">
                <AlertTriangle className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
                <span>{t("apps.conflict.markersWarning")}</span>
              </div>
            ) : null}

            {activeIsBinary ? (
              <div className="flex min-h-[260px] flex-1 flex-col items-center justify-center gap-4 p-8 text-center">
                <span className="text-body text-ink-2">{t("apps.conflict.binaryHint")}</span>
                {activeContent === BINARY_OURS ? (
                  <Pill tone="ok" size="sm">{t("apps.conflict.binarySelectedOurs")}</Pill>
                ) : activeContent === BINARY_THEIRS ? (
                  <Pill tone="ok" size="sm">{t("apps.conflict.binarySelectedTheirs")}</Pill>
                ) : null}
              </div>
            ) : viewMode === "edit" ? (
              <textarea
                value={activeContent}
                onChange={(e) => setFileDraft(activeFile.path, e.target.value, false)}
                spellCheck={false}
                className="min-h-[460px] w-full flex-1 resize-y bg-surface p-4 font-mono text-[16px] leading-relaxed text-ink outline-none desk:text-mini"
              />
            ) : (
              <div className="grid min-h-[460px] divide-y divide-line md:grid-cols-2 md:divide-x md:divide-y-0">
                <div className="flex min-w-0 flex-col">
                  <div className="border-b border-line-soft bg-surface-2/50 px-3.5 py-2 text-micro font-medium text-ink-2">
                    {t("apps.conflict.oursLabel", { branch: conflict.trunk_branch })}
                  </div>
                  <pre className="m-0 flex-1 overflow-auto p-3.5 font-mono text-micro leading-relaxed text-ink">
                    {activeFile.ours || ""}
                  </pre>
                </div>
                <div className="flex min-w-0 flex-col">
                  <div className="border-b border-line-soft bg-surface-2/50 px-3.5 py-2 text-micro font-medium text-ink-2">
                    {t("apps.conflict.theirsLabel", { branch: conflict.branch })}
                  </div>
                  <pre className="m-0 flex-1 overflow-auto p-3.5 font-mono text-micro leading-relaxed text-ink">
                    {activeFile.theirs || ""}
                  </pre>
                </div>
              </div>
            )}
          </Card>
        ) : null}
      </div>
    </div>
  );
}
