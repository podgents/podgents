import { memo, useState } from "react";
import {
  Check,
  Clock3,
  ExternalLink,
  Hand,
  MessageSquarePlus,
  Monitor,
  SkipForward,
  X,
} from "lucide-react";

import { Button } from "@/components/ui/button";
import { StatusDot } from "@/components/ui/pill";
import { compactUrlLabel, isSafeHttpUrl, type BotTakeover } from "@/lib/bot";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { useFormat } from "@/lib/useFormat";

export interface BotTakeoverCardProps {
  takeover: BotTakeover;
  currentUserId: string | null;
  canManage?: boolean;
  canOpenScreen?: boolean;
  defaultSessionName?: string;
  busy?: boolean;
  onTakeScreen?: (takeover: BotTakeover) => void;
  onOpenScreen?: (takeover: BotTakeover) => void;
  onRelease?: (takeover: BotTakeover) => void;
  onComplete: (takeover: BotTakeover, note: string) => void;
  onSkip: (takeover: BotTakeover, note: string) => void;
  className?: string;
}

/**
 * Compact, non-blocking inline human-takeover card rendered inside a Bot's home conversation.
 * Transitions smoothly between active (`pending` / `in_control`) and settled states without
 * blocking ordinary chat messages.
 */
export const BotTakeoverCard = memo(function BotTakeoverCard({
  takeover,
  currentUserId,
  canManage = false,
  canOpenScreen = true,
  defaultSessionName,
  busy = false,
  onTakeScreen,
  onOpenScreen,
  onRelease,
  onComplete,
  onSkip,
  className,
}: BotTakeoverCardProps) {
  const { t } = useI18n();
  const format = useFormat();
  const [noteOpen, setNoteOpen] = useState(false);
  const [note, setNote] = useState("");

  const isPending = takeover.status === "pending";
  const isInControl = takeover.status === "in_control";
  const isActive = isPending || isInControl;
  const controlledByMe = isInControl && Boolean(currentUserId && takeover.controller_user_id === currentUserId);
  const controlledByOther = isInControl && !controlledByMe;
  const canAct = !controlledByOther || canManage;
  const controllerLabel = takeover.controller_name || takeover.controller_user_id?.slice(0, 8) || "";
  const safeUrl = isSafeHttpUrl(takeover.target_url) ? takeover.target_url : undefined;
  const showSessionTag = Boolean(takeover.session_name && defaultSessionName && takeover.session_name !== defaultSessionName);

  if (!isActive) {
    const done = takeover.status === "completed";
    const skipped = takeover.status === "skipped";
    const expired = takeover.status === "expired";
    const actorName = takeover.resolved_by_name || "";
    const settledAt = takeover.resolved_at || takeover.updated_at;

    return (
      <div
        data-takeover={takeover.id}
        data-status={takeover.status}
        className={cn(
          "flex flex-col gap-1.5 rounded-xl border border-line-soft bg-surface-2 px-3.5 py-2.5 text-small text-ink-2 animate-rise",
          className,
        )}
      >
        <div className="flex flex-wrap items-center gap-2">
          <span
            className={cn(
              "inline-flex size-5 flex-none items-center justify-center rounded-full",
              done && "bg-ok-bg text-ok",
              skipped && "bg-surface-3 text-ink-3",
              (expired || takeover.status === "cancelled") && "bg-surface-3 text-ink-4",
            )}
            aria-hidden="true"
          >
            {done ? (
              <Check className="h-3 w-3" />
            ) : skipped ? (
              <SkipForward className="h-3 w-3" />
            ) : expired ? (
              <Clock3 className="h-3 w-3" />
            ) : (
              <X className="h-3 w-3" />
            )}
          </span>
          <span className="min-w-0 flex-1 truncate font-medium text-ink-2">{takeover.reason}</span>
          <span
            className={cn(
              "inline-flex flex-none items-center rounded-pill px-2 py-0.5 text-[11px] font-medium",
              done ? "bg-ok-bg text-ok" : "bg-surface-3 text-ink-3",
            )}
          >
            {t(`bot.takeover.status.${takeover.status}`)}
          </span>
          {actorName ? <span className="flex-none text-micro text-ink-4">{actorName}</span> : null}
          {settledAt ? (
            <time className="flex-none text-micro text-ink-4 tabular-nums" title={format.dateTime(settledAt)}>
              {format.relative(settledAt)}
            </time>
          ) : null}
        </div>
        {takeover.note ? (
          <p className="m-0 pl-7 text-micro text-ink-3">{takeover.note}</p>
        ) : null}
      </div>
    );
  }

  return (
    <div
      data-takeover={takeover.id}
      data-status={takeover.status}
      className={cn(
        "flex flex-col gap-2.5 rounded-xl border bg-surface px-3.5 py-3 shadow-xs animate-rise",
        isInControl ? "border-ok-line" : "border-warn-line",
        className,
      )}
    >
      <div className="flex flex-wrap items-center gap-2">
        <span
          className={cn(
            "inline-flex flex-none items-center gap-1.5 rounded-pill px-2 py-0.5 text-[11px] font-medium",
            isInControl ? "bg-ok-bg text-ok" : "bg-warn-bg text-warn",
          )}
        >
          <StatusDot tone={isInControl ? "ok" : "warn"} className="h-1.5 w-1.5" aria-hidden="true" />
          <span>
            {controlledByOther && controllerLabel
              ? t("bot.takeover.controlledBy", { name: controllerLabel })
              : t(`bot.takeover.status.${takeover.status}`)}
          </span>
        </span>

        {safeUrl ? (
          <a
            href={safeUrl}
            target="_blank"
            rel="noopener noreferrer"
            title={safeUrl}
            className="inline-flex min-w-0 max-w-[260px] items-center gap-1 rounded-pill bg-surface-2 px-2 py-0.5 font-mono text-[11px] text-ink-2 transition-colors hover:bg-surface-3 hover:text-ink"
          >
            <span className="truncate">{compactUrlLabel(safeUrl)}</span>
            <ExternalLink className="h-2.5 w-2.5 flex-none text-ink-4" aria-hidden="true" />
          </a>
        ) : null}

        {showSessionTag ? (
          <code className="rounded-xs bg-surface-2 px-1.5 py-0.5 font-mono text-[10.5px] text-ink-3">
            {takeover.session_name}
          </code>
        ) : null}

        <time
          className="ml-auto flex-none text-micro text-ink-4 tabular-nums"
          title={format.dateTime(takeover.created_at)}
        >
          {format.relative(takeover.created_at)}
        </time>
      </div>

      <p className="m-0 whitespace-pre-wrap break-words text-small font-medium leading-snug text-ink">
        {takeover.reason}
      </p>

      {noteOpen ? (
        <input
          type="text"
          value={note}
          disabled={busy}
          maxLength={2000}
          onChange={(event) => setNote(event.target.value)}
          onKeyDown={(event) => {
            if (event.key === "Enter" && !event.nativeEvent.isComposing && canAct && !busy) {
              event.preventDefault();
              onComplete(takeover, note.trim());
            }
          }}
          placeholder={t("bot.takeover.notePlaceholder")}
          aria-label={t("bot.takeover.notePlaceholder")}
          className="h-8 w-full rounded-lg border border-line bg-surface-2 px-2.5 text-small text-ink placeholder:text-ink-4 focus:border-ok focus:outline-none"
        />
      ) : null}

      <div className="flex flex-wrap items-center gap-1.5">
        {canOpenScreen && isPending && onTakeScreen ? (
          <Button
            size="sm"
            variant="primary"
            disabled={busy}
            onClick={() => onTakeScreen(takeover)}
            className="h-7 gap-1.5 px-2.5 text-micro"
          >
            <Hand className="h-3.5 w-3.5" aria-hidden="true" />
            {t("bot.takeover.takeScreen")}
          </Button>
        ) : null}

        {canOpenScreen && isInControl && onOpenScreen ? (
          <Button
            size="sm"
            variant="default"
            disabled={busy}
            onClick={() => onOpenScreen(takeover)}
            className="h-7 gap-1.5 px-2.5 text-micro"
          >
            <Monitor className="h-3.5 w-3.5" aria-hidden="true" />
            {t("bot.takeover.openScreen")}
          </Button>
        ) : null}

        {isInControl && canAct && onRelease ? (
          <Button
            size="sm"
            variant="ghost"
            disabled={busy}
            onClick={() => onRelease(takeover)}
            className="h-7 px-2 text-micro text-ink-2 hover:text-ink"
          >
            {t("bot.takeover.release")}
          </Button>
        ) : null}

        <div className="ml-auto flex flex-wrap items-center gap-1.5">
          {canAct ? (
            <>
              <Button
                size="icon"
                variant="ghost"
                disabled={busy}
                aria-label={t("bot.takeover.addNote")}
                aria-pressed={noteOpen}
                title={t("bot.takeover.addNote")}
                onClick={() => setNoteOpen((open) => !open)}
                className={cn("size-7 text-ink-3 hover:text-ink", noteOpen && "bg-surface-3 text-ink")}
              >
                <MessageSquarePlus className="h-3.5 w-3.5" aria-hidden="true" />
              </Button>
              <Button
                size="sm"
                variant="ghost"
                disabled={busy}
                onClick={() => onSkip(takeover, note.trim())}
                className="h-7 px-2.5 text-micro text-ink-2 hover:text-ink"
              >
                {t("bot.takeover.skip")}
              </Button>
              <Button
                size="sm"
                variant={controlledByMe || !canOpenScreen ? "primary" : "default"}
                disabled={busy}
                onClick={() => onComplete(takeover, note.trim())}
                className="h-7 gap-1 px-2.5 text-micro"
              >
                <Check className="h-3.5 w-3.5" aria-hidden="true" />
                {t("bot.takeover.complete")}
              </Button>
            </>
          ) : null}
        </div>
      </div>
    </div>
  );
});
