import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import {
  AlertTriangle,
  Archive,
  ChevronDown,
  ChevronRight,
  Eye,
  Pencil,
  Pin,
  Plus,
  RotateCcw,
  Save,
  Search,
  Sparkles,
  Trash2,
  X,
} from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { BotContextCard } from "@/components/bot/BotContextCard";
import { ConfirmDialog } from "@/components/settings/shared";
import { Markdown } from "@/components/topics/Markdown";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import {
  DEFAULT_MEMORY_MAX_BYTES,
  clearBotMemory,
  consolidateBotMemory,
  createBotMemoryEntry,
  deleteBotMemoryEntry,
  formatBytesCompact,
  recallBotMemory,
  setBotMemory,
  updateBotMemoryEntry,
  utf8ByteLength,
  type BotContextStatus,
  type BotContextView,
  type BotMemory,
  type BotMemoryEntry,
  type BotMemoryKind,
  type BotMemoryRecallResult,
} from "@/lib/bot";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { useFormat } from "@/lib/useFormat";

export interface BotMemoryDraftSession {
  agentId: string;
  editing: boolean;
  content: string;
  baseContent: string;
  baseVersion: number;
  conflictVersion: number | null;
}

/** Reports whether the memory draft session holds unsaved edits for `agentId`. */
export function isBotMemoryDraftDirty(session: BotMemoryDraftSession | null, agentId: string): boolean {
  return Boolean(session && session.agentId === agentId && session.editing && session.content !== session.baseContent);
}

const MEMORY_KINDS: BotMemoryKind[] = ["semantic", "episodic", "procedural"];

function parseTagsInput(raw: string): string[] {
  const parts = raw
    .split(/[,\s，、]+/)
    .map((item) => item.trim().replace(/^#+/, "").toLowerCase())
    .filter(Boolean);
  return Array.from(new Set(parts)).slice(0, 12);
}

function kindBadgeTone(kind: BotMemoryKind): string {
  switch (kind) {
    case "semantic":
      return "bg-sage-100 text-brand-500 border-sage-300/60";
    case "procedural":
      return "bg-amber/12 text-amber border-amber/25";
    case "episodic":
    default:
      return "bg-surface-2 text-ink-2 border-line";
  }
}

function retentionBarTone(retention: number, pinned: boolean): string {
  if (pinned) return "bg-brand-solid";
  if (retention >= 0.6) return "bg-sage";
  if (retention >= 0.25) return "bg-amber";
  return "bg-ink-4";
}

interface EntryEditorState {
  mode: "create" | "edit";
  entryId?: string;
  version?: number;
  kind: BotMemoryKind;
  summary: string;
  content: string;
  tagsText: string;
  importance: number;
  pinned: boolean;
}

const EMPTY_EDITOR: EntryEditorState = {
  mode: "create",
  kind: "semantic",
  summary: "",
  content: "",
  tagsText: "",
  importance: 3,
  pinned: false,
};

/**
 * Right-panel Bot memory workspace combining the pinned MEMORY.md core anchor
 * with searchable, decaying, human-like long-term memory entries.
 */
export function BotMemoryTab({
  config,
  agentId,
  memory,
  loading,
  failure,
  entries = [],
  entriesLoading = false,
  entriesFailure = null,
  context,
  contextStatus,
  onContextUpdated,
  draftSession,
  onDraftSessionChange,
  onReload,
  onReloadEntries,
  onUpdated,
  onMutated,
}: {
  config: ClientConfig;
  agentId: string;
  memory: BotMemory | null;
  loading: boolean;
  failure: ApiFailure | null;
  entries?: BotMemoryEntry[];
  entriesLoading?: boolean;
  entriesFailure?: ApiFailure | null;
  context?: BotContextView | null;
  contextStatus?: BotContextStatus | null;
  onContextUpdated?: (next: BotContextView) => void;
  /** Optional parent-held draft so unsaved edits survive tab switches and panel collapse. */
  draftSession?: BotMemoryDraftSession | null;
  onDraftSessionChange?: (next: BotMemoryDraftSession | null) => void;
  onReload: () => void;
  onReloadEntries?: () => void;
  onUpdated: (next: BotMemory) => void;
  onMutated?: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const { toast } = useToast();
  const workspaceId = config.workspaceId ?? "";

  const controlled = onDraftSessionChange !== undefined;
  const [internalSession, setInternalSession] = useState<BotMemoryDraftSession | null>(null);
  const rawSession = controlled ? (draftSession ?? null) : internalSession;
  const activeSession = rawSession?.agentId === agentId ? rawSession : null;
  const setSession = useCallback(
    (next: BotMemoryDraftSession | null) => {
      if (controlled) onDraftSessionChange(next);
      else setInternalSession(next);
    },
    [controlled, onDraftSessionChange],
  );

  const editing = activeSession?.editing ?? false;
  const draft = activeSession ? activeSession.content : (memory?.content ?? "");
  const baseContent = activeSession ? activeSession.baseContent : (memory?.content ?? "");
  const baseVersion = activeSession ? activeSession.baseVersion : (memory?.version ?? 0);
  const conflictVersion = activeSession?.conflictVersion ?? null;

  const [coreExpanded, setCoreExpanded] = useState(true);
  const [saving, setSaving] = useState(false);
  const [saveFailure, setSaveFailure] = useState<ApiFailure | null>(null);
  const [clearOpen, setClearOpen] = useState(false);
  const [clearing, setClearing] = useState(false);
  const [clearFailure, setClearFailure] = useState<ApiFailure | null>(null);

  // Structured long-term memory state.
  const [query, setQuery] = useState("");
  const [kindFilter, setKindFilter] = useState<BotMemoryKind | "all">("all");
  const [showHistory, setShowHistory] = useState(false);
  const [recallResult, setRecallResult] = useState<BotMemoryRecallResult | null>(null);
  const [recalling, setRecalling] = useState(false);
  const [recallFailure, setRecallFailure] = useState<ApiFailure | null>(null);
  const [recallNonce, setRecallNonce] = useState(0);
  const [editor, setEditor] = useState<EntryEditorState | null>(null);
  const [entrySaving, setEntrySaving] = useState(false);
  const [busyEntryId, setBusyEntryId] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<BotMemoryEntry | null>(null);
  const [deleting, setDeleting] = useState(false);
  const [deleteFailure, setDeleteFailure] = useState<ApiFailure | null>(null);
  const [consolidating, setConsolidating] = useState(false);
  const [expandedIds, setExpandedIds] = useState<Record<string, boolean>>({});
  const recallSeqRef = useRef(0);

  // Reset transient UI state when switching to a different Bot.
  useEffect(() => {
    setSaveFailure(null);
    setClearFailure(null);
    setQuery("");
    setKindFilter("all");
    setShowHistory(false);
    setRecallResult(null);
    setRecallFailure(null);
    setEditor(null);
    setDeleteTarget(null);
    setDeleteFailure(null);
    setExpandedIds({});
  }, [agentId]);

  // Reconcile incoming SSE / manual reloads without discarding unsaved local edits.
  useEffect(() => {
    if (!memory || memory.agent_id !== agentId || !activeSession) return;
    if (memory.version === activeSession.baseVersion) return;
    const dirty = activeSession.editing && activeSession.content !== activeSession.baseContent;
    if (dirty) {
      if (activeSession.conflictVersion !== memory.version) {
        setSession({ ...activeSession, conflictVersion: memory.version });
      }
      return;
    }
    setSession({
      agentId,
      editing: activeSession.editing,
      content: memory.content,
      baseContent: memory.content,
      baseVersion: memory.version,
      conflictVersion: null,
    });
  }, [memory?.agent_id, memory?.version, memory?.content, agentId, activeSession, setSession]);

  // Debounced live recall query without reinforcing recall_count during browsing.
  const trimmedQuery = query.trim();
  useEffect(() => {
    if (!trimmedQuery || !workspaceId) {
      setRecallResult(null);
      setRecallFailure(null);
      setRecalling(false);
      return;
    }
    const seq = ++recallSeqRef.current;
    const controller = new AbortController();
    setRecalling(true);
    setRecallFailure(null);
    const timer = window.setTimeout(() => {
      void recallBotMemory(
        config,
        workspaceId,
        agentId,
        {
          query: trimmedQuery,
          kind: kindFilter === "all" ? undefined : kindFilter,
          limit: 12,
          include_archived: showHistory,
          reinforce: false,
        },
        controller.signal,
      )
        .then((res) => {
          if (recallSeqRef.current === seq) {
            setRecallResult(res);
          }
        })
        .catch((error) => {
          if (controller.signal.aborted || recallSeqRef.current !== seq) return;
          setRecallFailure(error instanceof ApiFailure ? error : null);
        })
        .finally(() => {
          if (recallSeqRef.current === seq) {
            setRecalling(false);
          }
        });
    }, 200);
    return () => {
      window.clearTimeout(timer);
      controller.abort();
    };
  }, [config, workspaceId, agentId, trimmedQuery, kindFilter, showHistory, recallNonce]);

  const showError = (error: unknown) => {
    const err = error instanceof ApiFailure ? error : null;
    const reason = err ? errorReasonKey(err.code, err.details?.reason) : null;
    toast({ message: t(reason ?? err?.messageKey ?? "error.internal_error"), tone: "error" });
  };

  const maxBytes = memory?.max_bytes && memory.max_bytes > 0 ? memory.max_bytes : DEFAULT_MEMORY_MAX_BYTES;
  const activeContent = editing ? draft : (memory?.content ?? "");
  const byteCount = useMemo(() => utf8ByteLength(activeContent), [activeContent]);
  const ratio = Math.min(1, byteCount / maxBytes);
  const overBytes = Math.max(0, byteCount - maxBytes);
  const isDirty = editing && draft !== baseContent;
  const barTone = overBytes > 0 || ratio >= 0.95 ? "bg-err" : ratio >= 0.75 ? "bg-amber" : "bg-sage";

  const commitSave = async (targetVersion: number) => {
    if (!workspaceId || saving || overBytes > 0) return;
    setSaving(true);
    setSaveFailure(null);
    try {
      const saved = await setBotMemory(config, workspaceId, agentId, draft, targetVersion);
      setSession(null);
      onUpdated(saved);
      toast({ message: t("bot.memory.saved") });
    } catch (error) {
      const err = error instanceof ApiFailure ? error : null;
      if (err?.code === "precondition_failed") {
        const actualRaw = err.details?.actual;
        const actual =
          typeof actualRaw === "number" && Number.isInteger(actualRaw) ? actualRaw : memory?.version ?? baseVersion;
        setSession({
          agentId,
          editing: true,
          content: draft,
          baseContent,
          baseVersion,
          conflictVersion: actual,
        });
        onReload();
      } else {
        setSaveFailure(err);
        showError(error);
      }
    } finally {
      setSaving(false);
    }
  };

  const handleClear = async () => {
    if (!workspaceId || clearing) return;
    setClearing(true);
    setClearFailure(null);
    try {
      const cleared = await clearBotMemory(config, workspaceId, agentId, memory?.version ?? baseVersion);
      setSession(null);
      setClearOpen(false);
      onUpdated(cleared);
      toast({ message: t("bot.memory.cleared") });
    } catch (error) {
      const err = error instanceof ApiFailure ? error : null;
      setClearFailure(err);
      if (err?.code === "precondition_failed") {
        onReload();
      }
    } finally {
      setClearing(false);
    }
  };

  const reloadLatest = () => {
    setSession(
      memory
        ? {
            agentId,
            editing: true,
            content: memory.content,
            baseContent: memory.content,
            baseVersion: memory.version,
            conflictVersion: null,
          }
        : null,
    );
    setSaveFailure(null);
    onReload();
  };

  const refreshEntries = () => {
    onReloadEntries?.();
    onMutated?.();
    if (trimmedQuery) {
      setRecallNonce((value) => value + 1);
    }
  };

  const submitEntry = async (event: React.FormEvent) => {
    event.preventDefault();
    if (!editor || !workspaceId || entrySaving) return;
    const summary = editor.summary.trim();
    const content = editor.content.trim();
    if (!summary || !content) return;
    const tags = parseTagsInput(editor.tagsText);
    setEntrySaving(true);
    try {
      if (editor.mode === "create") {
        await createBotMemoryEntry(config, workspaceId, agentId, {
          kind: editor.kind,
          summary,
          content,
          tags,
          importance: editor.importance,
          pinned: editor.pinned,
        });
        toast({ message: t("bot.memory.entries.created") });
      } else if (editor.entryId) {
        await updateBotMemoryEntry(
          config,
          workspaceId,
          agentId,
          editor.entryId,
          {
            kind: editor.kind,
            summary,
            content,
            tags,
            importance: editor.importance,
            pinned: editor.pinned,
          },
          editor.version,
        );
        toast({ message: t("bot.memory.entries.updated") });
      }
      setEditor(null);
      refreshEntries();
    } catch (error) {
      showError(error);
    } finally {
      setEntrySaving(false);
    }
  };

  const togglePin = async (entry: BotMemoryEntry) => {
    if (!workspaceId || busyEntryId) return;
    setBusyEntryId(entry.id);
    try {
      await updateBotMemoryEntry(config, workspaceId, agentId, entry.id, { pinned: !entry.pinned }, entry.version);
      refreshEntries();
    } catch (error) {
      showError(error);
    } finally {
      setBusyEntryId(null);
    }
  };

  const toggleArchive = async (entry: BotMemoryEntry) => {
    if (!workspaceId || busyEntryId) return;
    setBusyEntryId(entry.id);
    const nextStatus = entry.status === "active" ? "archived" : "active";
    try {
      await updateBotMemoryEntry(config, workspaceId, agentId, entry.id, { status: nextStatus }, entry.version);
      refreshEntries();
    } catch (error) {
      showError(error);
    } finally {
      setBusyEntryId(null);
    }
  };

  const confirmDelete = async () => {
    if (!deleteTarget || !workspaceId || deleting) return;
    setDeleting(true);
    setDeleteFailure(null);
    try {
      await deleteBotMemoryEntry(config, workspaceId, agentId, deleteTarget.id);
      setDeleteTarget(null);
      toast({ message: t("bot.memory.entries.deleted") });
      refreshEntries();
    } catch (error) {
      setDeleteFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setDeleting(false);
    }
  };

  const runConsolidate = async () => {
    if (!workspaceId || consolidating) return;
    setConsolidating(true);
    try {
      const res = await consolidateBotMemory(config, workspaceId, agentId, { distill: false });
      const changed = res.archived_count + res.superseded_count + res.distilled_count;
      toast({
        message:
          changed > 0
            ? t("bot.memory.entries.consolidated", {
                archived: res.archived_count,
                superseded: res.superseded_count,
              })
            : t("bot.memory.entries.consolidatedClean"),
      });
      if (changed > 0) refreshEntries();
    } catch (error) {
      showError(error);
    } finally {
      setConsolidating(false);
    }
  };

  const activeEntries = useMemo(() => entries.filter((item) => item.status === "active"), [entries]);
  const historyEntries = useMemo(() => entries.filter((item) => item.status !== "active"), [entries]);

  const displayedEntries = useMemo(() => {
    if (trimmedQuery && recallResult) {
      return recallResult.items.map((item) => ({
        entry: item.entry,
        score: item.score,
      }));
    }
    const base = showHistory ? historyEntries : activeEntries;
    const filtered = kindFilter === "all" ? base : base.filter((item) => item.kind === kindFilter);
    return filtered.map((entry) => ({ entry, score: null as number | null }));
  }, [trimmedQuery, recallResult, showHistory, historyEntries, activeEntries, kindFilter]);

  if (loading && !memory && entriesLoading && entries.length === 0) {
    return (
      <div className="space-y-3">
        <div className="h-12 animate-pulse rounded-[12px] bg-surface-3/50" />
        <div className="h-32 animate-pulse rounded-[12px] bg-surface-3/40" />
      </div>
    );
  }

  if (failure && !memory && entriesFailure && entries.length === 0) {
    return <ErrorNotice failure={failure} onRetry={onReload} />;
  }

  const hasContent = Boolean((memory?.content ?? "").trim());

  return (
    <div className="flex flex-col gap-4">
      {context || contextStatus ? (
        <BotContextCard
          config={config}
          agentId={agentId}
          context={context ?? null}
          fallbackStatus={contextStatus}
          onUpdated={(next) => onContextUpdated?.(next)}
        />
      ) : null}

      {/* Core Memory (MEMORY.md) */}
      <section className="flex flex-col gap-2">
        <div className="flex flex-col gap-1.5 rounded-[12px] border border-line-soft bg-surface px-3 py-2.5">
          <div className="flex items-center justify-between gap-2 text-micro tabular-nums">
            <button
              type="button"
              onClick={() => hasContent && !editing && setCoreExpanded((v) => !v)}
              className={cn(
                "flex items-center gap-1 font-mono font-medium text-ink-2",
                hasContent && !editing ? "cursor-pointer hover:text-ink" : "cursor-default",
              )}
            >
              {hasContent && !editing ? (
                coreExpanded ? (
                  <ChevronDown className="h-3 w-3 text-ink-4" aria-hidden="true" />
                ) : (
                  <ChevronRight className="h-3 w-3 text-ink-4" aria-hidden="true" />
                )
              ) : null}
              <span>MEMORY.md</span>
            </button>
            <span className={cn("font-mono", overBytes > 0 ? "font-semibold text-err" : "text-ink-3")}>
              {formatBytesCompact(byteCount)} / {formatBytesCompact(maxBytes)}
            </span>
          </div>
          <div
            className="h-1.5 w-full overflow-hidden rounded-pill bg-surface-3"
            role="progressbar"
            aria-valuenow={Math.min(byteCount, maxBytes)}
            aria-valuemax={maxBytes}
          >
            <div
              className={cn("h-full rounded-pill transition-[width,background-color] duration-200", barTone)}
              style={{ width: `${Math.max(byteCount > 0 ? 2 : 0, ratio * 100)}%` }}
            />
          </div>
          <div className="flex items-center justify-between gap-2 pt-0.5">
            {overBytes > 0 ? (
              <span className="text-[11px] font-medium text-err tabular-nums">
                {t("bot.memory.overLimit", { bytes: formatBytesCompact(overBytes) })}
              </span>
            ) : memory?.updated_at ? (
              <span className="text-[11px] text-ink-4 tabular-nums" title={format.dateTime(memory.updated_at)}>
                {t("bot.memory.updated", { time: format.relative(memory.updated_at) })}
              </span>
            ) : (
              <span className="text-[11px] text-ink-4">{t("bot.memory.empty")}</span>
            )}

            <div className="flex items-center gap-1">
              {editing ? (
                <>
                  <Button
                    size="sm"
                    variant="ghost"
                    className="h-6 px-2 text-micro"
                    disabled={saving}
                    onClick={() => {
                      setSession(null);
                      setSaveFailure(null);
                    }}
                  >
                    <Eye className="mr-1 h-3 w-3" aria-hidden="true" />
                    {t("common.cancel")}
                  </Button>
                  <Button
                    size="sm"
                    variant="primary"
                    className="h-6 px-2 text-micro"
                    disabled={saving || overBytes > 0 || (!isDirty && conflictVersion === null)}
                    onClick={() => void commitSave(baseVersion)}
                  >
                    <Save className="mr-1 h-3 w-3" aria-hidden="true" />
                    {t("bot.memory.save")}
                  </Button>
                </>
              ) : (
                <>
                  {hasContent ? (
                    <Button
                      size="icon-xs"
                      variant="ghost"
                      aria-label={t("bot.memory.clear")}
                      title={t("bot.memory.clear")}
                      onClick={() => {
                        setClearFailure(null);
                        setClearOpen(true);
                      }}
                      className="size-6 text-ink-4 hover:text-err"
                    >
                      <Trash2 className="h-3 w-3" aria-hidden="true" />
                    </Button>
                  ) : null}
                  <Button
                    size="sm"
                    variant="ghost"
                    className="h-6 px-2 text-micro text-ink-2 hover:text-ink"
                    onClick={() => {
                      const currentContent = memory?.content ?? "";
                      setCoreExpanded(true);
                      setSession({
                        agentId,
                        editing: true,
                        content: currentContent,
                        baseContent: currentContent,
                        baseVersion: memory?.version ?? 0,
                        conflictVersion: null,
                      });
                      setSaveFailure(null);
                    }}
                  >
                    <Pencil className="mr-1 h-3 w-3" aria-hidden="true" />
                    {t("bot.memory.edit")}
                  </Button>
                </>
              )}
            </div>
          </div>
        </div>

        {conflictVersion !== null ? (
          <div
            role="alert"
            className="flex flex-col gap-2 rounded-[10px] border border-warn-line bg-warn-bg px-3 py-2.5 text-micro text-warn"
          >
            <div className="flex items-center gap-1.5 font-medium">
              <AlertTriangle className="h-3.5 w-3.5 flex-none" aria-hidden="true" />
              <span>{t("bot.memory.conflict")}</span>
            </div>
            <div className="flex items-center gap-1.5">
              <Button size="sm" variant="default" className="h-6 px-2 text-micro" onClick={reloadLatest}>
                {t("bot.memory.reloadLatest")}
              </Button>
              <Button
                size="sm"
                variant="primary"
                className="h-6 px-2 text-micro"
                disabled={saving || overBytes > 0}
                onClick={() =>
                  void commitSave(
                    memory?.version && memory.version >= conflictVersion ? memory.version : conflictVersion,
                  )
                }
              >
                {t("bot.memory.overwrite")}
              </Button>
            </div>
          </div>
        ) : null}

        {saveFailure ? <ErrorNotice failure={saveFailure} /> : null}
        {failure && !memory ? <ErrorNotice failure={failure} onRetry={onReload} /> : null}

        {editing ? (
          <Textarea
            autoFocus
            rows={10}
            value={draft}
            disabled={saving}
            aria-label="MEMORY.md"
            placeholder={t("bot.memory.placeholder")}
            onChange={(event) =>
              setSession({
                agentId,
                editing: true,
                content: event.target.value,
                baseContent,
                baseVersion,
                conflictVersion,
              })
            }
            onKeyDown={(event) => {
              if ((event.metaKey || event.ctrlKey) && event.key === "Enter" && !saving && overBytes === 0 && isDirty) {
                event.preventDefault();
                void commitSave(baseVersion);
              }
            }}
            className="min-h-[180px] resize-y rounded-[12px] bg-surface font-mono text-[12.5px] leading-relaxed"
          />
        ) : hasContent && coreExpanded ? (
          <div className="max-h-[220px] overflow-y-auto rounded-[12px] border border-line-soft bg-surface px-3.5 py-2.5 text-small leading-relaxed text-ink [&_.md-doc>h1]:text-base [&_.md-doc>h2]:text-body [&_.md-doc>*:first-child]:mt-0">
            <Markdown source={memory?.content ?? ""} variant="doc" />
          </div>
        ) : null}
      </section>

      {/* Structured Long-Term Memory Store */}
      <section className="flex flex-col gap-2.5">
        <div className="flex items-center justify-between gap-2">
          <div className="flex items-center gap-1.5">
            <h3 className="m-0 text-micro font-semibold uppercase tracking-wide text-ink-3">
              {t("bot.memory.entries.title")}
            </h3>
            {activeEntries.length > 0 ? (
              <span className="rounded-pill bg-surface-3 px-1.5 py-0.2 font-mono text-[10px] leading-4 text-ink-2 tabular-nums">
                {activeEntries.length}
              </span>
            ) : null}
          </div>

          <div className="flex items-center gap-1">
            {activeEntries.length > 1 ? (
              <Button
                size="icon-xs"
                variant="ghost"
                disabled={consolidating}
                aria-label={t("bot.memory.entries.consolidate")}
                title={t("bot.memory.entries.consolidate")}
                onClick={() => void runConsolidate()}
                className="size-6 text-ink-3 hover:text-ink"
              >
                <Sparkles className={cn("h-3.5 w-3.5", consolidating && "animate-pulse")} aria-hidden="true" />
              </Button>
            ) : null}
            <Button
              size="sm"
              variant="ghost"
              className="h-6 gap-1 px-2 text-micro text-ink-2 hover:text-ink"
              onClick={() => setEditor((prev) => (prev ? null : { ...EMPTY_EDITOR }))}
            >
              {editor ? (
                <X className="h-3.5 w-3.5" aria-hidden="true" />
              ) : (
                <Plus className="h-3.5 w-3.5" aria-hidden="true" />
              )}
              {editor ? t("common.cancel") : t("bot.memory.entries.add")}
            </Button>
          </div>
        </div>

        {/* Live Recall Search */}
        <div className="relative flex items-center">
          <Search className="pointer-events-none absolute left-2.5 h-3.5 w-3.5 text-ink-4" aria-hidden="true" />
          <Input
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t("bot.memory.entries.searchPlaceholder")}
            aria-label={t("bot.memory.entries.searchPlaceholder")}
            className="h-8 rounded-[10px] bg-surface pl-8 pr-16 text-small"
          />
          <div className="absolute right-1.5 flex items-center gap-1">
            {trimmedQuery && recallResult ? (
              <span className="rounded-pill bg-surface-2 px-1.5 py-0.5 text-[10px] text-ink-3">
                {t(`bot.memory.entries.mode.${recallResult.mode}`)}
              </span>
            ) : null}
            {query ? (
              <button
                type="button"
                aria-label={t("bot.memory.entries.clearSearch")}
                onClick={() => setQuery("")}
                className="rounded-xs p-0.5 text-ink-4 hover:text-ink"
              >
                <X className="h-3.5 w-3.5" aria-hidden="true" />
              </button>
            ) : null}
          </div>
        </div>

        {/* Kind & Status Filter Pills */}
        <div className="flex flex-wrap items-center justify-between gap-1.5">
          <div className="flex flex-wrap items-center gap-1">
            {(["all", ...MEMORY_KINDS] as const).map((kind) => (
              <button
                key={kind}
                type="button"
                onClick={() => setKindFilter(kind)}
                className={cn(
                  "rounded-pill border px-2 py-0.5 text-[11px] transition-colors",
                  kindFilter === kind
                    ? "border-brand bg-brand-solid text-on-brand"
                    : "border-line bg-surface text-ink-3 hover:text-ink",
                )}
              >
                {kind === "all" ? t("bot.memory.entries.all") : t(`bot.memory.entries.kind.${kind}`)}
              </button>
            ))}
          </div>

          {historyEntries.length > 0 ? (
            <button
              type="button"
              onClick={() => setShowHistory((v) => !v)}
              className={cn(
                "rounded-pill border px-2 py-0.5 text-[11px] tabular-nums transition-colors",
                showHistory
                  ? "border-ink-3 bg-surface-3 text-ink"
                  : "border-line-soft bg-transparent text-ink-4 hover:text-ink-2",
              )}
            >
              {t("bot.memory.entries.status.history")} {historyEntries.length}
            </button>
          ) : null}
        </div>

        {/* Inline Create / Edit Form */}
        {editor ? (
          <form
            onSubmit={(event) => void submitEntry(event)}
            className="flex flex-col gap-2 rounded-[12px] border border-line bg-surface p-2.5"
          >
            <div className="flex flex-wrap items-center justify-between gap-1.5">
              <div className="flex items-center gap-1">
                {MEMORY_KINDS.map((kind) => (
                  <button
                    key={kind}
                    type="button"
                    onClick={() => setEditor((prev) => (prev ? { ...prev, kind } : prev))}
                    className={cn(
                      "rounded-pill border px-2 py-0.5 text-[11px] transition-colors",
                      editor.kind === kind
                        ? "border-brand bg-brand-solid text-on-brand"
                        : "border-line bg-surface-2 text-ink-3 hover:text-ink",
                    )}
                  >
                    {t(`bot.memory.entries.kind.${kind}`)}
                  </button>
                ))}
              </div>

              <div className="flex items-center gap-1.5">
                <div
                  className="flex items-center gap-0.5"
                  role="group"
                  aria-label={t("bot.memory.entries.importanceLabel", { level: editor.importance })}
                >
                  {[1, 2, 3, 4, 5].map((level) => (
                    <button
                      key={level}
                      type="button"
                      title={t("bot.memory.entries.importanceLabel", { level })}
                      onClick={() => setEditor((prev) => (prev ? { ...prev, importance: level } : prev))}
                      className={cn(
                        "size-4 rounded-xs font-mono text-[10px] leading-none transition-colors",
                        level <= editor.importance
                          ? "bg-amber/20 font-semibold text-amber"
                          : "bg-surface-2 text-ink-4 hover:text-ink-2",
                      )}
                    >
                      {level}
                    </button>
                  ))}
                </div>
                <button
                  type="button"
                  title={editor.pinned ? t("bot.memory.entries.unpin") : t("bot.memory.entries.pin")}
                  aria-label={editor.pinned ? t("bot.memory.entries.unpin") : t("bot.memory.entries.pin")}
                  aria-pressed={editor.pinned}
                  onClick={() => setEditor((prev) => (prev ? { ...prev, pinned: !prev.pinned } : prev))}
                  className={cn(
                    "rounded-xs p-1 transition-colors",
                    editor.pinned ? "bg-sage-100 text-brand-500" : "text-ink-4 hover:text-ink",
                  )}
                >
                  <Pin className={cn("h-3.5 w-3.5", editor.pinned && "fill-current")} aria-hidden="true" />
                </button>
              </div>
            </div>

            <Input
              autoFocus
              value={editor.summary}
              disabled={entrySaving}
              placeholder={t("bot.memory.entries.summaryPlaceholder")}
              aria-label={t("bot.memory.entries.summaryPlaceholder")}
              onChange={(event) => setEditor((prev) => (prev ? { ...prev, summary: event.target.value } : prev))}
              className="h-8 text-small"
            />
            <Textarea
              rows={3}
              value={editor.content}
              disabled={entrySaving}
              placeholder={t("bot.memory.entries.contentPlaceholder")}
              aria-label={t("bot.memory.entries.contentPlaceholder")}
              onChange={(event) => setEditor((prev) => (prev ? { ...prev, content: event.target.value } : prev))}
              className="min-h-[72px] resize-y text-small"
            />
            <div className="flex items-center gap-2">
              <Input
                value={editor.tagsText}
                disabled={entrySaving}
                placeholder={t("bot.memory.entries.tagsPlaceholder")}
                aria-label={t("bot.memory.entries.tagsPlaceholder")}
                onChange={(event) => setEditor((prev) => (prev ? { ...prev, tagsText: event.target.value } : prev))}
                className="h-7 flex-1 text-micro"
              />
              <Button
                type="submit"
                size="sm"
                variant="primary"
                className="h-7 px-2.5 text-micro"
                disabled={entrySaving || !editor.summary.trim() || !editor.content.trim()}
              >
                <Save className="mr-1 h-3 w-3" aria-hidden="true" />
                {t("bot.memory.save")}
              </Button>
            </div>
          </form>
        ) : null}

        {entriesFailure ? <ErrorNotice failure={entriesFailure} onRetry={onReloadEntries} /> : null}
        {recallFailure ? <ErrorNotice failure={recallFailure} /> : null}

        {recalling && !recallResult ? (
          <div className="space-y-1.5">
            <div className="h-16 animate-pulse rounded-[10px] bg-surface-3/45" />
            <div className="h-16 animate-pulse rounded-[10px] bg-surface-3/35" />
          </div>
        ) : entriesLoading && entries.length === 0 ? (
          <div className="space-y-1.5">
            <div className="h-16 animate-pulse rounded-[10px] bg-surface-3/45" />
            <div className="h-16 animate-pulse rounded-[10px] bg-surface-3/35" />
          </div>
        ) : displayedEntries.length === 0 ? (
          <div className="rounded-[12px] border border-dashed border-line bg-surface/50 px-3 py-6 text-center text-tiny text-ink-4">
            {trimmedQuery ? t("bot.memory.entries.noRecallMatch") : t("bot.memory.entries.empty")}
          </div>
        ) : (
          <ul className="m-0 flex list-none flex-col gap-1.5 p-0">
            {displayedEntries.map(({ entry, score }) => {
              const busy = busyEntryId === entry.id;
              const expanded = Boolean(expandedIds[entry.id]);
              const retentionPct = Math.round(Math.max(0, Math.min(1, entry.retention)) * 100);
              const isExternal = entry.provenance === "watcher" || entry.provenance === "webhook";
              return (
                <li
                  key={entry.id}
                  className={cn(
                    "group flex flex-col gap-1.5 rounded-[10px] border bg-surface px-3 py-2.5 transition-colors",
                    entry.status !== "active" ? "border-line-soft opacity-75" : "border-line-soft hover:border-line",
                  )}
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex min-w-0 flex-1 items-start gap-1.5">
                      <span
                        className={cn(
                          "mt-0.5 flex-none rounded-xs border px-1.5 py-0.2 text-[10px] font-medium leading-4",
                          kindBadgeTone(entry.kind),
                        )}
                      >
                        {t(`bot.memory.entries.kind.${entry.kind}`)}
                      </span>
                      <span className="min-w-0 flex-1 break-words text-small font-medium text-ink">
                        {entry.summary}
                      </span>
                    </div>

                    <div className="flex flex-none items-center gap-0.5 opacity-80 transition-opacity group-hover:opacity-100">
                      {entry.status === "active" ? (
                        <Button
                          size="icon-xs"
                          variant="ghost"
                          disabled={busy}
                          aria-label={entry.pinned ? t("bot.memory.entries.unpin") : t("bot.memory.entries.pin")}
                          title={entry.pinned ? t("bot.memory.entries.unpin") : t("bot.memory.entries.pin")}
                          onClick={() => void togglePin(entry)}
                          className={cn("size-6", entry.pinned ? "text-brand-500" : "text-ink-4 hover:text-ink")}
                        >
                          <Pin className={cn("h-3 w-3", entry.pinned && "fill-current")} aria-hidden="true" />
                        </Button>
                      ) : null}
                      {entry.status !== "superseded" ? (
                        <Button
                          size="icon-xs"
                          variant="ghost"
                          disabled={busy}
                          aria-label={t("bot.memory.edit")}
                          title={t("bot.memory.edit")}
                          onClick={() =>
                            setEditor({
                              mode: "edit",
                              entryId: entry.id,
                              version: entry.version,
                              kind: entry.kind,
                              summary: entry.summary,
                              content: entry.content,
                              tagsText: entry.tags.join(", "),
                              importance: entry.importance,
                              pinned: entry.pinned,
                            })
                          }
                          className="size-6 text-ink-4 hover:text-ink"
                        >
                          <Pencil className="h-3 w-3" aria-hidden="true" />
                        </Button>
                      ) : null}
                      {entry.status !== "superseded" ? (
                        <Button
                          size="icon-xs"
                          variant="ghost"
                          disabled={busy}
                          aria-label={
                            entry.status === "active"
                              ? t("bot.memory.entries.archive")
                              : t("bot.memory.entries.restore")
                          }
                          title={
                            entry.status === "active"
                              ? t("bot.memory.entries.archive")
                              : t("bot.memory.entries.restore")
                          }
                          onClick={() => void toggleArchive(entry)}
                          className="size-6 text-ink-4 hover:text-ink"
                        >
                          {entry.status === "active" ? (
                            <Archive className="h-3 w-3" aria-hidden="true" />
                          ) : (
                            <RotateCcw className="h-3 w-3" aria-hidden="true" />
                          )}
                        </Button>
                      ) : null}
                      <Button
                        size="icon-xs"
                        variant="ghost"
                        disabled={busy}
                        aria-label={t("bot.memory.entries.delete")}
                        title={t("bot.memory.entries.delete")}
                        onClick={() => {
                          setDeleteFailure(null);
                          setDeleteTarget(entry);
                        }}
                        className="size-6 text-ink-4 hover:text-err"
                      >
                        <Trash2 className="h-3 w-3" aria-hidden="true" />
                      </Button>
                    </div>
                  </div>

                  <p
                    onClick={() => setExpandedIds((prev) => ({ ...prev, [entry.id]: !prev[entry.id] }))}
                    className={cn(
                      "m-0 cursor-pointer whitespace-pre-wrap break-words text-tiny leading-relaxed text-ink-2",
                      !expanded && "line-clamp-3",
                    )}
                  >
                    {entry.content}
                  </p>

                  <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-[11px] text-ink-4 tabular-nums">
                    {/* Retention strength bar */}
                    <span
                      className="inline-flex items-center gap-1"
                      title={
                        entry.pinned
                          ? t("bot.memory.entries.pinned")
                          : t("bot.memory.entries.retention", { percent: retentionPct })
                      }
                    >
                      <span className="h-1 w-6 overflow-hidden rounded-pill bg-surface-3">
                        <span
                          className={cn("block h-full rounded-pill", retentionBarTone(entry.retention, entry.pinned))}
                          style={{ width: `${entry.pinned ? 100 : Math.max(8, retentionPct)}%` }}
                        />
                      </span>
                    </span>

                    {score !== null ? (
                      <span className="rounded-xs bg-sage-100 px-1.5 py-0.2 font-mono text-[10px] font-medium text-brand-500">
                        {t("bot.memory.entries.matchScore", { percent: Math.round(score * 100) })}
                      </span>
                    ) : null}

                    {entry.status !== "active" ? (
                      <span className="rounded-xs bg-surface-2 px-1 py-0.2 text-[10px] text-ink-3">
                        {t(`bot.memory.entries.status.${entry.status}`)}
                      </span>
                    ) : null}

                    {isExternal ? (
                      <span className="rounded-xs bg-warn-bg px-1 py-0.2 text-[10px] text-warn">
                        {t("bot.memory.entries.external")}
                      </span>
                    ) : null}

                    {entry.recall_count > 0 ? (
                      <span>{t("bot.memory.entries.recalledCount", { count: entry.recall_count })}</span>
                    ) : null}

                    <span title={format.dateTime(entry.updated_at)}>{format.relative(entry.updated_at)}</span>

                    {entry.tags.map((tag) => (
                      <button
                        key={tag}
                        type="button"
                        onClick={() => setQuery(tag)}
                        className="rounded-xs bg-surface-2 px-1 py-0.2 font-mono text-[10px] text-ink-3 hover:text-ink"
                      >
                        #{tag}
                      </button>
                    ))}
                  </div>
                </li>
              );
            })}
          </ul>
        )}
      </section>

      <ConfirmDialog
        open={clearOpen}
        onClose={() => setClearOpen(false)}
        title={t("bot.memory.clearTitle")}
        body={t("bot.memory.clearBody")}
        confirmLabel={t("bot.memory.clear")}
        danger
        busy={clearing}
        failure={clearFailure}
        onConfirm={() => void handleClear()}
      />

      <ConfirmDialog
        open={deleteTarget !== null}
        onClose={() => setDeleteTarget(null)}
        title={t("bot.memory.entries.deleteTitle")}
        body={t("bot.memory.entries.deleteBody", { summary: deleteTarget?.summary ?? "" })}
        confirmLabel={t("common.delete")}
        danger
        busy={deleting}
        failure={deleteFailure}
        onConfirm={() => void confirmDelete()}
      />
    </div>
  );
}
