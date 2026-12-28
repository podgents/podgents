import { useState } from "react";
import {
  AlertCircle,
  AlertTriangle,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Circle,
  Copy,
  ExternalLink,
  FileCode2,
  Info,
  Loader2,
  Lock,
  MessageSquareQuote,
  MinusCircle,
  XCircle,
} from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { useOptionalToast } from "@/components/ui/toast";
import { copyTextToClipboard } from "@/lib/clipboard";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import {
  isSafeBlockUrl,
  type CalloutBlock,
  type ChecklistBlock,
  type CollapsibleBlock,
  type DiffBlock,
  type KeyValueBlock,
  type MessageInteraction,
  type SemanticTone,
  type TabsBlock,
  type TimelineBlock,
} from "@/lib/richBlocks";
import { useFormat } from "@/lib/useFormat";
import { formatDiffSnippetCitation, formatFilesCitation } from "@/lib/reviewDelta";
import { Markdown } from "../Markdown";

const TONE_TEXT: Record<SemanticTone, string> = {
  neutral: "text-ink",
  ok: "text-ok",
  warn: "text-warn",
  err: "text-err",
  run: "text-brand-soft",
};

const TONE_DOT: Record<SemanticTone, string> = {
  neutral: "bg-ink-4",
  ok: "bg-ok",
  warn: "bg-warn",
  err: "bg-err",
  run: "bg-run animate-pulse-dot",
};

/** Semantic callout banner supporting info, success, warn, and error states. */
export function CalloutBlockCard({ block }: { block: CalloutBlock }) {
  const toneStyles: Record<CalloutBlock["tone"], { box: string; icon: string }> = {
    info: { box: "border-info-line bg-info-bg", icon: "text-info" },
    success: { box: "border-ok-line bg-ok-bg", icon: "text-ok" },
    warn: { box: "border-warn-line bg-warn-bg", icon: "text-warn" },
    error: { box: "border-err-line bg-err-bg", icon: "text-err" },
  };
  const style = toneStyles[block.tone] ?? toneStyles.info;
  const Icon =
    block.tone === "success"
      ? CheckCircle2
      : block.tone === "warn"
        ? AlertTriangle
        : block.tone === "error"
          ? AlertCircle
          : Info;

  return (
    <div
      data-rich-block="callout"
      data-tone={block.tone}
      className={cn("flex items-start gap-2.5 rounded-2xl border px-3.5 py-3 text-small", style.box)}
    >
      <Icon className={cn("mt-0.5 h-4 w-4 flex-none", style.icon)} aria-hidden="true" />
      <div className="min-w-0 flex-1">
        {block.title ? <div className="mb-0.5 font-semibold text-ink">{block.title}</div> : null}
        <div className="text-ink-2">
          <Markdown source={block.body} />
        </div>
        {block.link && isSafeBlockUrl(block.link.url) ? (
          <a
            href={block.link.url}
            target={block.link.url.startsWith("#/") ? undefined : "_blank"}
            rel={block.link.url.startsWith("#/") ? undefined : "noreferrer noopener"}
            className="mt-1.5 inline-flex items-center gap-1 text-tiny font-semibold text-brand-500 hover:underline"
          >
            {block.link.label}
            {!block.link.url.startsWith("#/") ? <ExternalLink className="h-3 w-3" aria-hidden="true" /> : null}
          </a>
        ) : null}
      </div>
    </div>
  );
}

/** Structured key-value metadata grid with optional monospace styling and one-click copy. */
export function KeyValueBlockCard({
  block,
  compactLayout = false,
}: {
  block: KeyValueBlock;
  compactLayout?: boolean;
}) {
  const { t } = useI18n();
  const toastCtx = useOptionalToast();
  const [copiedKey, setCopiedKey] = useState<string | null>(null);

  const copy = async (key: string, value: string) => {
    const ok = await copyTextToClipboard(value);
    if (!ok) {
      toastCtx?.toast({ message: t("common.copyFailed"), tone: "error" });
      return;
    }
    setCopiedKey(key);
    window.setTimeout(() => setCopiedKey((curr) => (curr === key ? null : curr)), 1400);
  };

  const singleCol = compactLayout || block.columns === 1 || block.items.length <= 1;

  return (
    <div
      data-rich-block="key_value"
      className="console-widget-card rich-block-container flex min-w-0 max-w-full flex-col gap-2 overflow-hidden rounded-[18px] p-3.5"
    >
      {block.title ? <b className="min-w-0 [overflow-wrap:anywhere] text-body font-semibold text-ink">{block.title}</b> : null}
      <dl className={cn("m-0 gap-2", singleCol ? "grid grid-cols-1" : "rich-kv-grid")}>
        {block.items.map((item, idx) => {
          const key = `${idx}:${item.label}`;
          const tone = item.tone ?? "neutral";
          return (
            <div key={key} className="console-inset-tile group/kv flex min-w-0 flex-col gap-0.5 rounded-xl px-3 py-2">
              <dt className="min-w-0 [overflow-wrap:anywhere] text-micro leading-snug text-ink-3">{item.label}</dt>
              <dd className="m-0 flex min-w-0 items-start justify-between gap-1.5">
                <span
                  className={cn(
                    "min-w-0 flex-1 [overflow-wrap:anywhere] text-tiny font-medium leading-snug",
                    TONE_TEXT[tone],
                    item.mono && "font-mono",
                  )}
                >
                  {item.value}
                </span>
                {item.copyable ? (
                  <button
                    type="button"
                    aria-label={copiedKey === key ? t("common.copied") : t("common.copy")}
                    title={copiedKey === key ? t("common.copied") : t("common.copy")}
                    onClick={() => void copy(key, item.value)}
                    className="grid size-5 flex-none place-items-center rounded-md text-ink-4 hover:bg-surface hover:text-ink"
                  >
                    {copiedKey === key ? (
                      <Check className="h-3 w-3 text-ok" aria-hidden="true" />
                    ) : (
                      <Copy className="h-3 w-3" aria-hidden="true" />
                    )}
                  </button>
                ) : null}
              </dd>
            </div>
          );
        })}
      </dl>
    </div>
  );
}

/** Progress or interactive verification checklist card. */
export function ChecklistBlockCard({
  block,
  interaction,
  isOwner,
  onSubmit,
}: {
  block: ChecklistBlock;
  interaction?: MessageInteraction;
  isOwner: boolean;
  onSubmit?: (payload: Record<string, unknown>) => Promise<void>;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const [checked, setChecked] = useState<Set<string>>(
    () => new Set(block.items.filter((item) => item.checked || item.status === "done").map((item) => item.id)),
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const submittedIds = interaction && Array.isArray(interaction.payload["checked"])
    ? new Set(interaction.payload["checked"] as string[])
    : null;

  const isInteractive = Boolean(block.interactive) && !interaction;
  const lockedForViewer = isInteractive && block.respondent === "owner" && !isOwner;

  const doneCount = submittedIds
    ? submittedIds.size
    : isInteractive
      ? checked.size
      : block.items.filter((i) => i.status === "done" || i.checked).length;
  const pct = block.items.length > 0 ? Math.round((doneCount / block.items.length) * 100) : 0;

  const toggleItem = (id: string) => {
    if (!isInteractive || lockedForViewer || busy) return;
    setChecked((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const submit = async () => {
    if (!onSubmit || !isInteractive || lockedForViewer || busy) return;
    setBusy(true);
    setError(null);
    try {
      await onSubmit({ checked: [...checked] });
    } catch (err) {
      const failure = err instanceof ApiFailure ? err : null;
      setError(failure ? t(failure.messageKey) || t("chat.blocks.submitFailed") : t("chat.blocks.submitFailed"));
    } finally {
      setBusy(false);
    }
  };

  return (
    <div data-rich-block="checklist" className="console-widget-card flex flex-col gap-2.5 rounded-[18px] p-3.5">
      <div className="flex items-center gap-2">
        {block.title ? <b className="min-w-0 flex-1 truncate text-body font-semibold text-ink">{block.title}</b> : null}
        <span className="ml-auto font-mono text-micro tabular-nums text-ink-3">
          {doneCount}/{block.items.length}
        </span>
        {interaction ? (
          <span className="text-micro text-ink-4">
            · {interaction.actor_name ? `${interaction.actor_name} ` : ""}
            {format.time(interaction.created_at)}
          </span>
        ) : null}
      </div>

      <div className="h-1.5 w-full overflow-hidden rounded-pill bg-surface-3">
        <div className="h-full rounded-pill bg-ok transition-all duration-300" style={{ width: `${pct}%` }} />
      </div>

      <ul className="m-0 flex list-none flex-col gap-1 p-0">
        {block.items.map((item) => {
          const isChecked = submittedIds ? submittedIds.has(item.id) : isInteractive ? checked.has(item.id) : item.status === "done" || item.checked;
          const status = submittedIds ? (isChecked ? "done" : "pending") : item.status ?? (isChecked ? "done" : "pending");
          return (
            <li key={item.id}>
              {isInteractive ? (
                <button
                  type="button"
                  disabled={lockedForViewer || busy}
                  onClick={() => toggleItem(item.id)}
                  className={cn(
                    "console-inset-tile flex w-full items-start gap-2.5 rounded-xl px-2.5 py-2 text-left transition-colors hover:bg-surface-3",
                    lockedForViewer && "opacity-60",
                  )}
                >
                  <span
                    className={cn(
                      "mt-0.5 grid size-4 flex-none place-items-center rounded-[5px] border transition-colors",
                      isChecked ? "border-brand bg-brand-solid text-on-brand" : "border-line-2 bg-surface",
                    )}
                  >
                    {isChecked ? <Check className="h-3 w-3 stroke-[2.5]" aria-hidden="true" /> : null}
                  </span>
                  <span className="min-w-0 flex-1">
                    <span className={cn("block text-small", isChecked ? "text-ink-3 line-through" : "text-ink")}>
                      {item.label}
                    </span>
                    {item.detail ? <span className="block text-micro text-ink-4">{item.detail}</span> : null}
                  </span>
                </button>
              ) : (
                <div className="console-inset-tile flex items-start gap-2.5 rounded-xl px-2.5 py-1.5">
                  <ChecklistStatusIcon status={status} />
                  <div className="min-w-0 flex-1">
                    <div className={cn("text-small", status === "done" ? "text-ink-3 line-through" : "text-ink")}>
                      {item.label}
                    </div>
                    {item.detail ? <div className="text-micro text-ink-4">{item.detail}</div> : null}
                  </div>
                </div>
              )}
            </li>
          );
        })}
      </ul>

      {error ? <p className="m-0 text-tiny text-err">{error}</p> : null}

      {isInteractive ? (
        <div className="flex items-center justify-between border-t border-line-soft pt-2.5">
          {lockedForViewer ? (
            <span className="inline-flex items-center gap-1 text-micro text-ink-3">
              <Lock className="h-3 w-3" aria-hidden="true" />
              {t("chat.blocks.ownerOnly")}
            </span>
          ) : (
            <span />
          )}
          <Button type="button" size="sm" variant="primary" disabled={lockedForViewer || busy || !onSubmit} onClick={() => void submit()}>
            {busy ? <MosaicSpinner size={14} /> : <Check className="h-3.5 w-3.5" aria-hidden="true" />}
            {block.submit_label || t("chat.blocks.checklistSubmit")}
          </Button>
        </div>
      ) : null}
    </div>
  );
}

function ChecklistStatusIcon({ status }: { status: string }) {
  switch (status) {
    case "done":
      return <CheckCircle2 className="mt-0.5 h-4 w-4 flex-none text-ok" aria-hidden="true" />;
    case "active":
      return <Loader2 className="mt-0.5 h-4 w-4 flex-none animate-spin text-brand-500" aria-hidden="true" />;
    case "failed":
      return <XCircle className="mt-0.5 h-4 w-4 flex-none text-err" aria-hidden="true" />;
    case "skipped":
      return <MinusCircle className="mt-0.5 h-4 w-4 flex-none text-ink-4" aria-hidden="true" />;
    default:
      return <Circle className="mt-0.5 h-4 w-4 flex-none text-ink-4" aria-hidden="true" />;
  }
}

/** Vertical timeline card for incident sequences, release phases, or audit steps. */
export function TimelineBlockCard({ block }: { block: TimelineBlock }) {
  return (
    <div data-rich-block="timeline" className="console-widget-card flex flex-col gap-2.5 rounded-[18px] p-3.5">
      {block.title ? <b className="text-body font-semibold text-ink">{block.title}</b> : null}
      <ol className="m-0 flex list-none flex-col p-0">
        {block.items.map((item, idx) => {
          const isLast = idx === block.items.length - 1;
          const tone = item.tone ?? "neutral";
          return (
            <li key={idx} className="relative flex gap-3 pb-3 last:pb-0">
              <div className="flex flex-col items-center">
                <span className={cn("mt-1.5 size-2.5 flex-none rounded-full ring-4 ring-surface", TONE_DOT[tone])} />
                {!isLast ? <span className="mt-1 w-px flex-1 bg-line-soft" /> : null}
              </div>
              <div className="min-w-0 flex-1 pb-0.5">
                <div className="flex flex-wrap items-baseline justify-between gap-2">
                  <span className="text-small font-medium text-ink">{item.title}</span>
                  {item.time ? <span className="font-mono text-micro tabular-nums text-ink-4">{item.time}</span> : null}
                </div>
                {item.detail ? <p className="m-0 mt-0.5 text-tiny text-ink-3">{item.detail}</p> : null}
              </div>
            </li>
          );
        })}
      </ol>
    </div>
  );
}

/** Multi-file collapsible diff card with per-file counts, line selection, and draft citation. */
export function DiffBlockCard({
  block,
  authorName,
  onQuoteToDraft,
}: {
  block: DiffBlock;
  authorName?: string;
  onQuoteToDraft?: (snippet: { text: string; mentionName?: string }) => void;
}) {
  const { t } = useI18n();
  const toastCtx = useOptionalToast();
  const [openMap, setOpenMap] = useState<Record<number, boolean>>(() => {
    const init: Record<number, boolean> = {};
    block.files.forEach((f, idx) => {
      init[idx] = !f.collapsed && block.files.length <= 3;
    });
    if (block.files.length > 3) init[0] = !block.files[0]?.collapsed;
    return init;
  });
  const [copiedIdx, setCopiedIdx] = useState<number | null>(null);
  const [selection, setSelection] = useState<{ fileIdx: number; anchor: number; start: number; end: number } | null>(null);

  const totals = block.files.reduce(
    (acc, f) => {
      const lines = f.patch.split("\n");
      const added = f.added ?? lines.filter((l) => l.startsWith("+") && !l.startsWith("+++")).length;
      const removed = f.removed ?? lines.filter((l) => l.startsWith("-") && !l.startsWith("---")).length;
      return { added: acc.added + added, removed: acc.removed + removed };
    },
    { added: 0, removed: 0 },
  );

  const copyPatch = async (idx: number, patch: string) => {
    const ok = await copyTextToClipboard(patch);
    if (!ok) {
      toastCtx?.toast({ message: t("common.copyFailed"), tone: "error" });
      return;
    }
    setCopiedIdx(idx);
    window.setTimeout(() => setCopiedIdx((c) => (c === idx ? null : c)), 1400);
  };

  const toggleLine = (fileIdx: number, lineIdx: number, shiftKey: boolean) => {
    if (!onQuoteToDraft) return;
    setSelection((prev) => {
      if (shiftKey && prev && prev.fileIdx === fileIdx) {
        return {
          fileIdx,
          anchor: prev.anchor,
          start: Math.min(prev.anchor, lineIdx),
          end: Math.max(prev.anchor, lineIdx),
        };
      }
      if (prev && prev.fileIdx === fileIdx && prev.start === lineIdx && prev.end === lineIdx) {
        return null;
      }
      return { fileIdx, anchor: lineIdx, start: lineIdx, end: lineIdx };
    });
  };

  const quoteSelectedLines = (fileIdx: number, path: string, lines: string[]) => {
    if (!onQuoteToDraft || !selection || selection.fileIdx !== fileIdx) return;
    const picked = lines.slice(selection.start, selection.end + 1);
    let hunkHeader: string | undefined;
    for (let i = selection.start; i >= 0; i -= 1) {
      if (lines[i]?.startsWith("@@")) {
        hunkHeader = lines[i];
        break;
      }
    }
    const text = formatDiffSnippetCitation({ path, lines: picked, hunkHeader });
    onQuoteToDraft({ text, mentionName: authorName });
    setSelection(null);
  };

  const quoteFile = (path: string, added: number, removed: number) => {
    if (!onQuoteToDraft) return;
    const text = formatFilesCitation({ files: [{ path, added, removed }] });
    onQuoteToDraft({ text, mentionName: authorName });
  };

  return (
    <div data-rich-block="diff" className="console-widget-card overflow-hidden rounded-[18px]">
      <div className="flex items-center justify-between gap-2 border-b border-line-soft px-3.5 py-2.5">
        <div className="flex min-w-0 items-center gap-2">
          <FileCode2 className="h-3.5 w-3.5 flex-none text-brand-500" aria-hidden="true" />
          <b className="truncate text-small font-semibold text-ink">
            {block.title || t("chat.blocks.filesCount", { count: block.files.length })}
          </b>
        </div>
        <div className="flex flex-none items-center gap-2 font-mono text-micro tabular-nums">
          <span className="text-ok">+{totals.added}</span>
          <span className="text-err">-{totals.removed}</span>
        </div>
      </div>

      <div className="divide-y divide-line-soft">
        {block.files.map((file, idx) => {
          const open = Boolean(openMap[idx]);
          const lines = file.patch.split("\n");
          const added = file.added ?? lines.filter((l) => l.startsWith("+") && !l.startsWith("+++")).length;
          const removed = file.removed ?? lines.filter((l) => l.startsWith("-") && !l.startsWith("---")).length;
          const fileSel = selection && selection.fileIdx === idx ? selection : null;
          const selectedCount = fileSel ? fileSel.end - fileSel.start + 1 : 0;

          return (
            <div key={`${file.path}:${idx}`}>
              <div className="flex items-center gap-2 bg-surface-2 px-3 py-1.5">
                <button
                  type="button"
                  onClick={() => setOpenMap((prev) => ({ ...prev, [idx]: !open }))}
                  className="flex min-w-0 flex-1 items-center gap-1.5 text-left"
                >
                  {open ? (
                    <ChevronDown className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
                  ) : (
                    <ChevronRight className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
                  )}
                  <span className="min-w-0 truncate font-mono text-tiny text-ink">{file.path}</span>
                </button>
                <span className="flex flex-none items-center gap-1.5 font-mono text-micro tabular-nums">
                  {added > 0 ? <span className="text-ok">+{added}</span> : null}
                  {removed > 0 ? <span className="text-err">-{removed}</span> : null}
                </span>
                {onQuoteToDraft && selectedCount > 0 ? (
                  <button
                    type="button"
                    onClick={() => quoteSelectedLines(idx, file.path, lines)}
                    className="inline-flex h-6 flex-none items-center gap-1 rounded-md bg-brand-solid px-2 text-micro font-medium text-on-brand transition-colors hover:bg-brand-solid-hover"
                  >
                    <MessageSquareQuote className="h-3 w-3" aria-hidden="true" />
                    <span>{t("run.changes.quoteLines", { count: selectedCount })}</span>
                  </button>
                ) : onQuoteToDraft ? (
                  <button
                    type="button"
                    aria-label={t("run.changes.quoteFile", { path: file.path })}
                    title={t("run.changes.quote")}
                    onClick={() => quoteFile(file.path, added, removed)}
                    className="grid size-6 flex-none place-items-center rounded-md text-ink-4 hover:bg-surface-3 hover:text-ink"
                  >
                    <MessageSquareQuote className="h-3 w-3" aria-hidden="true" />
                  </button>
                ) : null}
                <button
                  type="button"
                  aria-label={copiedIdx === idx ? t("common.copied") : t("common.copy")}
                  onClick={() => void copyPatch(idx, file.patch)}
                  className="grid size-6 flex-none place-items-center rounded-md text-ink-4 hover:bg-surface-3 hover:text-ink"
                >
                  {copiedIdx === idx ? (
                    <Check className="h-3 w-3 text-ok" aria-hidden="true" />
                  ) : (
                    <Copy className="h-3 w-3" aria-hidden="true" />
                  )}
                </button>
              </div>
              {open ? (
                <div className="max-h-[360px] overflow-auto bg-[var(--code-bg,#121715)] py-1.5 font-mono text-[12px] leading-relaxed text-[var(--code-ink,#e6ece9)]">
                  {lines.map((line, lIdx) => {
                    const isAdd = line.startsWith("+") && !line.startsWith("+++");
                    const isDel = line.startsWith("-") && !line.startsWith("---");
                    const isHunk = line.startsWith("@@");
                    const isSelected = Boolean(fileSel && lIdx >= fileSel.start && lIdx <= fileSel.end);
                    return (
                      <div
                        key={lIdx}
                        data-diff-line={lIdx}
                        data-selected={isSelected ? "true" : undefined}
                        onClick={onQuoteToDraft ? (event) => toggleLine(idx, lIdx, event.shiftKey) : undefined}
                        className={cn(
                          "whitespace-pre px-3",
                          onQuoteToDraft && "cursor-pointer select-text hover:brightness-125",
                          isAdd && "bg-code-add text-[#9ef0b8]",
                          isDel && "bg-code-del text-code-del-fg",
                          isHunk && "bg-code-head text-code-muted",
                          isSelected && "border-l-[3px] border-[#60a5fa] bg-[#1e3a5f] pl-[9px] text-white",
                        )}
                      >
                        {line || " "}
                      </div>
                    );
                  })}
                </div>
              ) : null}
            </div>
          );
        })}
      </div>
    </div>
  );
}

/** Collapsible disclosure card to keep verbose logs, stack traces, or SQL tidy. */
export function CollapsibleBlockCard({ block }: { block: CollapsibleBlock }) {
  const [open, setOpen] = useState(Boolean(block.default_open));
  return (
    <div data-rich-block="collapsible" className="console-widget-card overflow-hidden rounded-[18px]">
      <button
        type="button"
        aria-expanded={open}
        onClick={() => setOpen((v) => !v)}
        className="flex w-full items-center gap-2 px-3.5 py-2.5 text-left transition-colors hover:bg-surface-2"
      >
        {open ? (
          <ChevronDown className="h-4 w-4 flex-none text-ink-4" aria-hidden="true" />
        ) : (
          <ChevronRight className="h-4 w-4 flex-none text-ink-4" aria-hidden="true" />
        )}
        <span className="min-w-0 flex-1 truncate text-small font-medium text-ink">{block.title}</span>
        {block.badge ? (
          <span className="console-inset-tile flex-none rounded-pill px-2 py-0.5 font-mono text-micro text-ink-3">
            {block.badge}
          </span>
        ) : null}
      </button>
      {open ? (
        <div className="border-t border-line-soft px-3.5 py-3">
          <Markdown source={block.body} />
        </div>
      ) : null}
    </div>
  );
}

/** Multi-tab container for grouping related views (e.g. languages, root cause vs mitigation). */
export function TabsBlockCard({ block }: { block: TabsBlock }) {
  const [activeId, setActiveId] = useState(block.items[0]?.id ?? "");
  const active = block.items.find((item) => item.id === activeId) ?? block.items[0];
  if (!active) return null;

  return (
    <div data-rich-block="tabs" className="console-widget-card overflow-hidden rounded-[18px]">
      <div className="flex items-center gap-1 overflow-x-auto border-b border-line-soft bg-surface-2 px-2.5 py-1.5" role="tablist">
        {block.items.map((item) => {
          const isCurrent = item.id === active.id;
          return (
            <button
              key={item.id}
              type="button"
              role="tab"
              aria-selected={isCurrent}
              onClick={() => setActiveId(item.id)}
              className={cn(
                "h-7 flex-none rounded-pill px-2.5 text-tiny font-medium transition-colors",
                isCurrent ? "bg-brand-solid text-on-brand" : "text-ink-3 hover:bg-surface-3 hover:text-ink",
              )}
            >
              {item.label}
            </button>
          );
        })}
      </div>
      <div className="px-3.5 py-3" role="tabpanel">
        <Markdown source={active.body} />
      </div>
    </div>
  );
}
