import { useState } from "react";
import { AlertTriangle, Check, ExternalLink, Lock, ShieldAlert, X } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Pill } from "@/components/ui/pill";
import { cn } from "@/lib/cn";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { isSafeBlockUrl, type ActionsBlock, type ConfirmBlock, type MessageInteraction } from "@/lib/richBlocks";
import { useFormat } from "@/lib/useFormat";

/** Operational confirmation card inspired by ElevationCard for high-impact business actions. */
export function ConfirmBlockCard({
  block,
  interaction,
  isOwner,
  onSubmit,
}: {
  block: ConfirmBlock;
  interaction?: MessageInteraction;
  isOwner: boolean;
  onSubmit?: (payload: Record<string, unknown>) => Promise<void>;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const [typed, setTyped] = useState("");
  const [busy, setBusy] = useState<"confirmed" | "cancelled" | null>(null);
  const [error, setError] = useState<string | null>(null);

  const severity = block.severity ?? "warn";
  const lockedForViewer = block.respondent === "owner" && !isOwner;
  const decided = interaction ? String(interaction.payload["decision"] ?? "") : "";
  const isConfirmed = decided === "confirmed";
  const isCancelled = decided === "cancelled";

  const needsPhrase = Boolean(block.confirm_text?.trim());
  const phraseMatches = !needsPhrase || typed.trim() === block.confirm_text?.trim();

  const decide = async (decision: "confirmed" | "cancelled") => {
    if (!onSubmit || busy || lockedForViewer) return;
    if (decision === "confirmed" && !phraseMatches) return;
    setBusy(decision);
    setError(null);
    try {
      await onSubmit({
        decision,
        ...(decision === "confirmed" && needsPhrase ? { confirm_text: typed.trim() } : {}),
      });
    } catch (err) {
      const failure = err instanceof ApiFailure ? err : null;
      setError(failure ? t(failure.messageKey) || t("chat.blocks.submitFailed") : t("chat.blocks.submitFailed"));
    } finally {
      setBusy(null);
    }
  };

  return (
    <div
      data-rich-block="confirm"
      data-state={decided || "pending"}
      className={cn(
        "console-widget-card rich-block-container min-w-0 max-w-full overflow-hidden rounded-[18px] border",
        isConfirmed
          ? "border-ok-line bg-surface-2"
          : isCancelled
            ? "border-line-soft bg-surface-2"
            : severity === "danger"
              ? "border-err-line"
              : severity === "warn"
                ? "border-warn-line"
                : "border-line",
      )}
    >
      <div className="flex items-start gap-3 px-4 py-3">
        <span
          className={cn(
            "grid size-8 flex-none place-items-center rounded-xl",
            isConfirmed
              ? "bg-ok-bg text-ok"
              : isCancelled
                ? "bg-surface-3 text-ink-4"
                : severity === "danger"
                  ? "bg-err-bg text-err"
                  : severity === "warn"
                    ? "bg-warn-bg text-warn"
                    : "bg-surface-3 text-ink-2",
          )}
        >
          {isConfirmed ? (
            <Check className="h-4 w-4" aria-hidden="true" />
          ) : isCancelled ? (
            <X className="h-4 w-4" aria-hidden="true" />
          ) : severity === "danger" ? (
            <ShieldAlert className="h-4 w-4" aria-hidden="true" />
          ) : (
            <AlertTriangle className="h-4 w-4" aria-hidden="true" />
          )}
        </span>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <b className="min-w-0 flex-1 truncate text-body font-semibold text-ink">{block.title}</b>
            {isConfirmed ? (
              <Pill tone="ok" size="sm">
                {t("chat.blocks.confirmed")}
              </Pill>
            ) : isCancelled ? (
              <Pill tone="neutral" size="sm">
                {t("chat.blocks.cancelled")}
              </Pill>
            ) : null}
          </div>
          {block.description ? <p className="m-0 mt-0.5 text-tiny text-ink-3">{block.description}</p> : null}
        </div>
      </div>

      {block.details && block.details.length > 0 ? (
        <dl
          className={cn(
            "m-0 gap-2 border-t border-line-soft px-3 py-2.5 sm:px-4",
            block.details.length > 1 ? "rich-kv-grid" : "grid grid-cols-1",
          )}
        >
          {block.details.map((row, idx) => (
            <div
              key={idx}
              className="console-inset-tile flex min-w-0 flex-col gap-0.5 rounded-xl px-3 py-2"
            >
              <dt className="min-w-0 [overflow-wrap:anywhere] text-micro leading-snug text-ink-3">{row.label}</dt>
              <dd
                className={cn(
                  "m-0 min-w-0 [overflow-wrap:anywhere] text-tiny font-medium leading-snug text-ink",
                  row.mono && "font-mono",
                )}
              >
                {row.value}
              </dd>
            </div>
          ))}
        </dl>
      ) : null}

      {interaction ? (
        <div className="flex items-center justify-between border-t border-line-soft px-4 py-2 text-micro text-ink-4">
          <span>{interaction.actor_name || ""}</span>
          <time dateTime={interaction.created_at}>{format.time(interaction.created_at)}</time>
        </div>
      ) : (
        <div className="flex flex-wrap items-center gap-2 border-t border-line-soft px-3 py-2.5 sm:px-4">
          {lockedForViewer ? (
            <span className="inline-flex items-center gap-1 text-micro text-ink-3">
              <Lock className="h-3 w-3" aria-hidden="true" />
              {t("chat.blocks.ownerOnly")}
            </span>
          ) : needsPhrase ? (
            <Input
              value={typed}
              onChange={(e) => setTyped(e.target.value)}
              disabled={Boolean(busy)}
              placeholder={t("chat.blocks.confirmInputPlaceholder", { text: block.confirm_text ?? "" })}
              className="h-8 w-full min-w-0 flex-1 basis-[200px] font-mono text-tiny sm:w-auto sm:max-w-[300px]"
            />
          ) : null}
          <div className="ml-auto flex max-w-full flex-wrap items-center justify-end gap-2">
            <Button
              type="button"
              size="sm"
              variant="ghost"
              className="max-w-full"
              disabled={Boolean(busy) || lockedForViewer || !onSubmit}
              onClick={() => void decide("cancelled")}
            >
              <span className="truncate">{block.cancel_label || t("chat.blocks.cancel")}</span>
            </Button>
            <Button
              type="button"
              size="sm"
              variant={severity === "danger" ? "danger" : "primary"}
              className="max-w-full"
              disabled={Boolean(busy) || lockedForViewer || !phraseMatches || !onSubmit}
              onClick={() => void decide("confirmed")}
            >
              {busy === "confirmed" ? <MosaicSpinner size={14} /> : <Check className="h-3.5 w-3.5" aria-hidden="true" />}
              <span className="truncate">{block.confirm_label || t("chat.blocks.confirm")}</span>
            </Button>
          </div>
        </div>
      )}

      {error ? (
        <p className="m-0 border-t border-line-soft px-4 py-2 text-tiny text-err" role="alert">
          {error}
        </p>
      ) : null}
    </div>
  );
}

/** Quick-action pill bar at the bottom of a message for one-click replies or navigation. */
export function ActionsBlockBar({
  block,
  onQuickReply,
}: {
  block: ActionsBlock;
  onQuickReply?: (text: string) => Promise<void> | void;
}) {
  const { t } = useI18n();
  const [sendingId, setSendingId] = useState<string | null>(null);
  const [sentIds, setSentIds] = useState<Set<string>>(() => new Set());
  const [error, setError] = useState<string | null>(null);

  const triggerReply = async (id: string, text: string) => {
    if (!onQuickReply || sendingId) return;
    setSendingId(id);
    setError(null);
    try {
      await onQuickReply(text);
      setSentIds((prev) => new Set(prev).add(id));
    } catch (err) {
      const failure = err instanceof ApiFailure ? err : null;
      setError(failure ? t(failure.messageKey) || t("chat.blocks.submitFailed") : t("chat.blocks.submitFailed"));
    } finally {
      setSendingId(null);
    }
  };

  return (
    <div data-rich-block="actions" className="flex flex-col gap-1.5 pt-0.5">
      <div className="flex flex-wrap items-center gap-1.5">
        {block.items.map((item, idx) => {
          const key = item.id || `act_${idx}`;
          const styleClass =
            item.style === "primary"
              ? "border-brand bg-brand-solid text-on-brand hover:bg-brand-solid-hover"
              : item.style === "danger"
                ? "border-err-line bg-err-bg text-err hover:opacity-90"
                : "border-line bg-surface-2 text-ink hover:border-line-2 hover:bg-surface-3";

          if (item.kind === "link" && isSafeBlockUrl(item.url)) {
            const external = !item.url!.startsWith("#/");
            return (
              <a
                key={key}
                href={item.url}
                target={external ? "_blank" : undefined}
                rel={external ? "noreferrer noopener" : undefined}
                className={cn(
                  "inline-flex h-8 max-w-full items-center gap-1.5 rounded-pill border px-3 text-tiny font-medium transition-colors",
                  styleClass,
                )}
              >
                <span className="truncate">{item.label}</span>
                {external ? <ExternalLink className="h-3 w-3 flex-none opacity-75" aria-hidden="true" /> : null}
              </a>
            );
          }

          const isSending = sendingId === key;
          const alreadySent = sentIds.has(key);
          return (
            <button
              key={key}
              type="button"
              disabled={!onQuickReply || Boolean(sendingId)}
              onClick={() => void triggerReply(key, item.reply_text || item.label)}
              className={cn(
                "inline-flex h-8 max-w-full items-center gap-1.5 rounded-pill border px-3 text-tiny font-medium transition-all disabled:opacity-55",
                styleClass,
              )}
            >
              {isSending ? (
                <MosaicSpinner size={12} />
              ) : alreadySent ? (
                <Check className="h-3 w-3 flex-none" aria-hidden="true" />
              ) : null}
              <span className="truncate">{item.label}</span>
            </button>
          );
        })}
      </div>
      {error ? (
        <p className="m-0 text-tiny text-err" role="alert">
          {error}
        </p>
      ) : null}
    </div>
  );
}
