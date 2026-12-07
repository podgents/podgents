import { useEffect, useMemo, useRef, useState } from "react";
import { AlertTriangle, Eye, Pencil, Save, Trash2 } from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { ConfirmDialog } from "@/components/settings/shared";
import { Markdown } from "@/components/topics/Markdown";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { useToast } from "@/components/ui/toast";
import type { ClientConfig } from "@/lib/api";
import {
  DEFAULT_MEMORY_MAX_BYTES,
  clearBotMemory,
  formatBytesCompact,
  setBotMemory,
  utf8ByteLength,
  type BotMemory,
} from "@/lib/bot";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { useFormat } from "@/lib/useFormat";

interface MemoryConflict {
  latestVersion: number;
  latestContent?: string;
}

/**
 * Right-panel MEMORY.md viewer and Markdown editor with live UTF-8 byte capacity bar
 * and optimistic-lock conflict recovery (reload latest or overwrite).
 */
export function BotMemoryTab({
  config,
  agentId,
  memory,
  loading,
  failure,
  onReload,
  onUpdated,
}: {
  config: ClientConfig;
  agentId: string;
  memory: BotMemory | null;
  loading: boolean;
  failure: ApiFailure | null;
  onReload: () => void;
  onUpdated: (next: BotMemory) => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const { toast } = useToast();
  const workspaceId = config.workspaceId ?? "";

  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState("");
  const [baseVersion, setBaseVersion] = useState(0);
  const baseContentRef = useRef("");
  const [saving, setSaving] = useState(false);
  const [saveFailure, setSaveFailure] = useState<ApiFailure | null>(null);
  const [conflict, setConflict] = useState<MemoryConflict | null>(null);
  const [clearOpen, setClearOpen] = useState(false);
  const [clearing, setClearing] = useState(false);
  const [clearFailure, setClearFailure] = useState<ApiFailure | null>(null);

  // Reset local editor state when switching to a different Bot.
  useEffect(() => {
    setEditing(false);
    setDraft(memory?.content ?? "");
    setBaseVersion(memory?.version ?? 0);
    baseContentRef.current = memory?.content ?? "";
    setSaveFailure(null);
    setConflict(null);
  }, [agentId]);

  // Reconcile incoming SSE / manual reloads without discarding unsaved local edits.
  useEffect(() => {
    if (!memory || memory.agent_id !== agentId) return;
    const dirty = editing && draft !== baseContentRef.current;
    if (dirty && memory.version !== baseVersion) {
      setConflict({ latestVersion: memory.version, latestContent: memory.content });
      return;
    }
    if (!dirty) {
      setDraft(memory.content);
      setBaseVersion(memory.version);
      baseContentRef.current = memory.content;
      setConflict(null);
    }
  }, [memory?.agent_id, memory?.version, memory?.content, agentId, editing, draft, baseVersion]);

  const maxBytes = memory?.max_bytes && memory.max_bytes > 0 ? memory.max_bytes : DEFAULT_MEMORY_MAX_BYTES;
  const activeContent = editing ? draft : (memory?.content ?? "");
  const byteCount = useMemo(() => utf8ByteLength(activeContent), [activeContent]);
  const ratio = Math.min(1, byteCount / maxBytes);
  const overBytes = Math.max(0, byteCount - maxBytes);
  const isDirty = editing && draft !== baseContentRef.current;
  const barTone =
    overBytes > 0 || ratio >= 0.95 ? "bg-err" : ratio >= 0.75 ? "bg-amber" : "bg-sage";

  const commitSave = async (targetVersion: number) => {
    if (!workspaceId || saving || overBytes > 0) return;
    setSaving(true);
    setSaveFailure(null);
    try {
      const saved = await setBotMemory(config, workspaceId, agentId, draft, targetVersion);
      baseContentRef.current = saved.content;
      setDraft(saved.content);
      setBaseVersion(saved.version);
      setConflict(null);
      setEditing(false);
      onUpdated(saved);
      toast({ message: t("bot.memory.saved") });
    } catch (error) {
      const err = error instanceof ApiFailure ? error : null;
      if (err?.code === "precondition_failed") {
        const actualRaw = err.details?.actual;
        const actual = typeof actualRaw === "number" && Number.isInteger(actualRaw) ? actualRaw : memory?.version ?? baseVersion;
        setConflict({ latestVersion: actual });
        onReload();
      } else {
        setSaveFailure(err);
        const reason = err ? errorReasonKey(err.code, err.details?.reason) : null;
        toast({ message: t(reason ?? err?.messageKey ?? "error.internal_error"), tone: "error" });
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
      baseContentRef.current = cleared.content;
      setDraft(cleared.content);
      setBaseVersion(cleared.version);
      setConflict(null);
      setEditing(false);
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
    if (memory) {
      baseContentRef.current = memory.content;
      setDraft(memory.content);
      setBaseVersion(memory.version);
    }
    setConflict(null);
    setSaveFailure(null);
    onReload();
  };

  if (loading && !memory) {
    return (
      <div className="space-y-3">
        <div className="h-6 animate-pulse rounded-[8px] bg-surface-3/50" />
        <div className="h-36 animate-pulse rounded-[12px] bg-surface-3/40" />
      </div>
    );
  }

  if (failure && !memory) {
    return <ErrorNotice failure={failure} onRetry={onReload} />;
  }

  const hasContent = Boolean((memory?.content ?? "").trim());

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-col gap-1.5 rounded-[12px] border border-line-soft bg-surface px-3 py-2.5">
        <div className="flex items-center justify-between gap-2 text-micro tabular-nums">
          <span className="font-mono font-medium text-ink-2">MEMORY.md</span>
          <span className={cn("font-mono", overBytes > 0 ? "font-semibold text-err" : "text-ink-3")}>
            {formatBytesCompact(byteCount)} / {formatBytesCompact(maxBytes)}
          </span>
        </div>
        <div className="h-1.5 w-full overflow-hidden rounded-pill bg-surface-3" role="progressbar" aria-valuenow={Math.min(byteCount, maxBytes)} aria-valuemax={maxBytes}>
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
            <span />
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
                    setDraft(baseContentRef.current);
                    setConflict(null);
                    setSaveFailure(null);
                    setEditing(false);
                  }}
                >
                  <Eye className="mr-1 h-3 w-3" aria-hidden="true" />
                  {t("common.cancel")}
                </Button>
                <Button
                  size="sm"
                  variant="primary"
                  className="h-6 px-2 text-micro"
                  disabled={saving || overBytes > 0 || (!isDirty && !conflict)}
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
                    baseContentRef.current = memory?.content ?? "";
                    setDraft(memory?.content ?? "");
                    setBaseVersion(memory?.version ?? 0);
                    setConflict(null);
                    setSaveFailure(null);
                    setEditing(true);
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

      {conflict ? (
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
              onClick={() => void commitSave(memory?.version && memory.version >= conflict.latestVersion ? memory.version : conflict.latestVersion)}
            >
              {t("bot.memory.overwrite")}
            </Button>
          </div>
        </div>
      ) : null}

      {saveFailure ? <ErrorNotice failure={saveFailure} /> : null}

      {editing ? (
        <Textarea
          autoFocus
          rows={16}
          value={draft}
          disabled={saving}
          aria-label="MEMORY.md"
          placeholder={t("bot.memory.placeholder")}
          onChange={(event) => setDraft(event.target.value)}
          onKeyDown={(event) => {
            if ((event.metaKey || event.ctrlKey) && event.key === "Enter" && !saving && overBytes === 0 && isDirty) {
              event.preventDefault();
              void commitSave(baseVersion);
            }
          }}
          className="min-h-[260px] resize-y rounded-[12px] bg-surface font-mono text-[12.5px] leading-relaxed"
        />
      ) : hasContent ? (
        <div className="rounded-[12px] border border-line-soft bg-surface px-3.5 py-3 text-small leading-relaxed text-ink [&_.md-doc>h1]:text-base [&_.md-doc>h2]:text-body [&_.md-doc>*:first-child]:mt-0">
          <Markdown source={memory?.content ?? ""} variant="doc" />
        </div>
      ) : (
        <div className="flex flex-col items-center gap-2.5 rounded-[12px] border border-dashed border-line bg-surface/50 px-3 py-8 text-center">
          <span className="text-tiny text-ink-4">{t("bot.memory.empty")}</span>
          <Button
            size="sm"
            variant="default"
            onClick={() => {
              baseContentRef.current = "";
              setDraft("");
              setBaseVersion(memory?.version ?? 0);
              setEditing(true);
            }}
          >
            <Pencil className="mr-1.5 h-3.5 w-3.5" aria-hidden="true" />
            {t("bot.memory.startEdit")}
          </Button>
        </div>
      )}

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
    </div>
  );
}
