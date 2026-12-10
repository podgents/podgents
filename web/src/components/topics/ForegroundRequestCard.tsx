import { useState } from "react";
import { ArrowRight, Check, Clock3, Hand, Monitor, Square, X } from "lucide-react";

import { AgentAvatar } from "@/components/gent/AgentPresence";
import { Button } from "@/components/ui/button";
import { useNow } from "@/hooks/useNow";
import { agentWho } from "@/lib/agentIdentity";
import { cn } from "@/lib/cn";
import type { DesktopForegroundState } from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import type { MessageKey } from "@/lib/messages";

const FOREGROUND_COMMAND_KEYS: Record<string, MessageKey> = {
  "focus-window": "chat.foreground.cmd.focus-window",
  click: "chat.foreground.cmd.click",
  "double-click": "chat.foreground.cmd.double-click",
  "triple-click": "chat.foreground.cmd.triple-click",
  "right-click": "chat.foreground.cmd.right-click",
  hover: "chat.foreground.cmd.hover",
  drag: "chat.foreground.cmd.drag",
  "mouse-move": "chat.foreground.cmd.mouse-move",
  "mouse-click": "chat.foreground.cmd.mouse-click",
  "mouse-wheel": "chat.foreground.cmd.mouse-wheel",
  type: "chat.foreground.cmd.type",
  press: "chat.foreground.cmd.press",
  "key-down": "chat.foreground.cmd.key-down",
  launch: "chat.foreground.cmd.launch",
  open: "chat.foreground.cmd.open",
  goto: "chat.foreground.cmd.open",
  navigate: "chat.foreground.cmd.open",
  restore: "chat.foreground.cmd.restore",
  maximize: "chat.foreground.cmd.maximize",
  "open-system-surface": "chat.foreground.cmd.open-system-surface",
  batch: "chat.foreground.cmd.batch",
};

export function foregroundCommandLabel(
  command: string | undefined,
  t: (key: MessageKey, params?: Record<string, string | number>) => string,
): string {
  const normalized = (command ?? "").trim().toLowerCase();
  if (!normalized) return "";
  const key = FOREGROUND_COMMAND_KEYS[normalized];
  return key ? t(key) : normalized;
}

export interface ForegroundRequestCardProps {
  state: DesktopForegroundState;
  agentAvatar?: string | null;
  compact?: boolean;
  onApprove: (id?: string) => Promise<boolean>;
  onDeny: (id?: string) => Promise<boolean>;
  onReclaim: () => Promise<boolean>;
  className?: string;
}

/**
 * Inline message-stream card for desktop foreground approval requests, active control leases,
 * and brief settlement confirmations. Keeps foreground prompts actionable even when the stage
 * is embedded and the right sidebar is collapsed.
 */
export function ForegroundRequestCard({
  state,
  agentAvatar,
  compact = false,
  onApprove,
  onDeny,
  onReclaim,
  className,
}: ForegroundRequestCardProps) {
  const { t } = useI18n();
  const [busy, setBusy] = useState(false);
  const now = useNow(state.kind === "pending");

  const runAction = async (fn: () => Promise<boolean>) => {
    if (busy) return;
    setBusy(true);
    try {
      await fn();
    } finally {
      setBusy(false);
    }
  };

  if (state.kind === "notice") {
    const returned = state.outcome === "restored" || state.outcome === "reclaimed";
    const label = returned
      ? state.previousApp
        ? t("chat.foreground.returnedTo", { app: state.previousApp })
        : t("chat.foreground.returned")
      : state.outcome === "denied"
        ? t("chat.foreground.denied", { app: state.appName })
        : t("chat.foreground.expired", { app: state.appName });

    return (
      <div
        data-foreground-card="notice"
        data-outcome={state.outcome}
        className={cn(
          "flex items-center gap-2 rounded-xl border border-line-soft bg-surface-2/70 text-mini text-ink-2 animate-rise",
          compact ? "px-2.5 py-1.5" : "px-3.5 py-2",
          className,
        )}
      >
        <span
          className={cn(
            "grid size-5 flex-none place-items-center rounded-full",
            returned
              ? "bg-ok-bg text-ok"
              : state.outcome === "denied"
                ? "bg-surface-3 text-ink-3"
                : "bg-warn-bg text-warn",
          )}
          aria-hidden="true"
        >
          {returned ? (
            <Check className="size-3" />
          ) : state.outcome === "denied" ? (
            <X className="size-3" />
          ) : (
            <Clock3 className="size-3" />
          )}
        </span>
        <span className="min-w-0 flex-1 truncate font-medium">{label}</span>
      </div>
    );
  }

  if (state.kind === "active") {
    const cmdText = foregroundCommandLabel(state.command, t);
    const detail = state.reason || cmdText || (state.windowTitle && state.windowTitle !== state.appName ? state.windowTitle : "");
    const stopLabel = state.previousApp
      ? t("chat.foreground.stopAndReturn", { app: state.previousApp })
      : t("chat.foreground.stop");

    return (
      <div
        data-foreground-card="active"
        data-lease={state.leaseId}
        className={cn(
          "relative overflow-hidden rounded-[14px] border border-ok-line bg-surface shadow-xs animate-rise",
          className,
        )}
      >
        <div
          aria-hidden="true"
          className="pointer-events-none absolute inset-x-0 top-0 h-[2px]"
          style={{
            background: "linear-gradient(90deg, transparent 0%, #24d1a0 28%, #5ff0c6 50%, #24d1a0 72%, transparent 100%)",
          }}
        />
        <div className={cn("flex flex-wrap items-center gap-2.5", compact ? "px-3 py-2" : "px-3.5 py-2.5")}>
          <div className="flex min-w-0 flex-1 items-center gap-2">
            {state.agentId ? (
              <AgentAvatar
                who={agentWho(state.agentId)}
                avatar={agentAvatar}
                size={compact ? 22 : 24}
                name={state.agentName ?? state.appName}
              />
            ) : (
              <span className="grid size-6 flex-none place-items-center rounded-full bg-ok-bg text-ok" aria-hidden="true">
                <Monitor className="size-3.5" />
              </span>
            )}
            <span className="relative flex size-2 flex-none items-center justify-center" aria-hidden="true">
              <span className="absolute inset-0 animate-ping rounded-full bg-[#24d1a0] opacity-55 motion-reduce:animate-none" />
              <span className="relative size-2 rounded-full bg-[#24d1a0]" />
            </span>
            <span className="truncate text-small font-semibold text-ink">
              {state.agentName || t("chat.foreground.active")}
            </span>
            <span className="inline-flex max-w-[180px] items-center truncate rounded-pill border border-ok-line bg-ok-bg px-2 py-0.5 text-tiny font-medium text-ok">
              {state.appName}
            </span>
            {detail ? (
              <span className="hidden min-w-0 truncate text-micro text-ink-3 sm:inline">{detail}</span>
            ) : null}
          </div>

          <Button
            size="sm"
            variant="ghost"
            disabled={busy}
            onClick={() => void runAction(onReclaim)}
            className="h-7 flex-none gap-1.5 border border-err-line bg-err-bg/60 px-2.5 text-micro font-medium text-err hover:bg-err-bg"
          >
            <Square className="size-2.5 fill-current" aria-hidden="true" />
            <span className="max-w-[180px] truncate">{stopLabel}</span>
          </Button>
        </div>
      </div>
    );
  }

  const remainingSec = Math.max(0, Math.ceil((state.expiresAt - now) / 1000));
  const cmdText = foregroundCommandLabel(state.command, t);
  const contextNote =
    state.reason ||
    (state.windowTitle && state.windowTitle !== state.appName ? state.windowTitle : "") ||
    cmdText;
  const showPreviousRoute = Boolean(
    state.previousApp && state.previousApp.trim().toLowerCase() !== state.appName.trim().toLowerCase(),
  );

  return (
    <div
      data-foreground-card="pending"
      data-request={state.id}
      role="region"
      aria-label={t("chat.foreground.request")}
      className={cn(
        "relative overflow-hidden rounded-[14px] border border-warn-line bg-surface shadow-xs animate-rise",
        className,
      )}
    >
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-x-0 top-0 h-[2px]"
        style={{
          background: "linear-gradient(90deg, transparent 0%, #f2b84b 24%, #ffd479 50%, #f2b84b 76%, transparent 100%)",
        }}
      />

      <div className={cn("flex flex-col gap-2.5", compact ? "px-3 py-2.5" : "px-3.5 py-3")}>
        <div className="flex flex-wrap items-center gap-2">
          <div className="flex min-w-0 flex-1 items-center gap-2">
            {state.agentId ? (
              <AgentAvatar
                who={agentWho(state.agentId)}
                avatar={agentAvatar}
                size={compact ? 22 : 24}
                name={state.agentName ?? state.appName}
              />
            ) : (
              <span className="grid size-6 flex-none place-items-center rounded-full bg-warn-bg text-warn" aria-hidden="true">
                <Hand className="size-3.5" />
              </span>
            )}
            <b className="truncate text-small font-semibold text-ink">
              {state.agentName || t("chat.foreground.request")}
            </b>

            <span className="inline-flex min-w-0 items-center gap-1 rounded-pill border border-line bg-surface-2 px-2 py-0.5 text-tiny font-medium text-ink">
              {showPreviousRoute ? (
                <>
                  <span className="max-w-[96px] truncate text-ink-3">{state.previousApp}</span>
                  <ArrowRight className="size-3 flex-none text-warn" aria-hidden="true" />
                </>
              ) : null}
              <span className="max-w-[140px] truncate">{state.appName}</span>
            </span>
          </div>

          <div className="flex flex-none items-center gap-1.5 font-mono text-micro text-ink-3 tabular-nums">
            {state.queuedCount > 0 ? (
              <span className="rounded-pill bg-surface-2 px-1.5 py-0.5 text-[10.5px] font-medium text-ink-2">
                +{state.queuedCount}
              </span>
            ) : null}
            <span className="rounded-pill bg-warn-bg px-2 py-0.5 text-[11px] font-semibold text-warn">
              {remainingSec}s
            </span>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          {contextNote ? (
            <span className="min-w-0 flex-1 truncate text-micro text-ink-2" title={contextNote}>
              {contextNote}
            </span>
          ) : (
            <span className="flex-1" />
          )}

          <div className="flex flex-none items-center gap-1.5">
            <Button
              size="sm"
              variant="default"
              disabled={busy}
              onClick={() => void runAction(() => onDeny(state.id))}
              className="h-7 px-2.5 text-micro"
            >
              {t("chat.foreground.deny")}
            </Button>
            <Button
              size="sm"
              variant="primary"
              disabled={busy}
              onClick={() => void runAction(() => onApprove(state.id))}
              className="h-7 gap-1 px-3 text-micro"
            >
              <Check className="size-3.5" aria-hidden="true" />
              {t("chat.foreground.allow")}
            </Button>
          </div>
        </div>
      </div>
    </div>
  );
}
