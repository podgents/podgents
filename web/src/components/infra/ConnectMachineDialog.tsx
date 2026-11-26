import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { AlertTriangle, Check, Copy, RefreshCw, ShieldCheck, ShieldOff, Timer } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Gent } from "@/components/gent/Gent";
import { GentLoader } from "@/components/gent/GentLoader";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { StatusDot, Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { createConnectToken, getInstallSession, type ConnectToken, type InstallSession } from "@/lib/infra";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { useMinimumVisible } from "@/hooks/useMinimumVisible";
import {
  installFailureReasonKey,
  installFailureStageKey,
  installPhase,
  installStageKey,
  keepsPolling,
  platformLabelKey,
  type InstallPhase,
} from "@/lib/installSession";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";
import { formatCountdown, InfraError } from "./shared";

/** Session-state polling cadence: install and first heartbeat both become visible within seconds. */
const POLL_INTERVAL_MS = 2500;
const FIRST_POLL_MS = 1200;

/**
 * Connect machine dialog (prototype `#/infra`, screenshot 17).
 *
 * - Only copies the single-line command returned by the server's `POST /machines/connect-tokens`: it downloads, installs, configures, starts, and registers automatically;
 * - Platform and expiry come from the response; when the platform set is missing, make no support claims;
 * - Connection succeeds only when this session's `GET /install/sessions/{id}` reports `machine_id` + `machine_state=online`; a successful copy, script exit code, or another machine's registration does not count;
 * - Closing the dialog or switching workspace stops polling immediately; the command stays in memory only, never written to storage or logs.
 */
export function ConnectMachineDialog({
  open,
  onClose,
  onConnected,
}: {
  open: boolean;
  onClose: () => void;
  onConnected: () => void;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const config = useMemo(
    () => ({ baseUrl: session.config.baseUrl, token: session.config.token }),
    [session.config.baseUrl, session.config.token],
  );
  const workspaceId = session.config.workspaceId ?? "";
  const workspaceName = session.workspace?.name ?? t("app.name");

  const [token, setToken] = useState<ConnectToken | null>(null);
  const [loading, setLoading] = useState(false);
  // Minimum display duration for the loading state.
  const loadingVisible = useMinimumVisible(loading);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const [installSession, setInstallSession] = useState<InstallSession | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const [pollFailures, setPollFailures] = useState(0);
  const [now, setNow] = useState(() => Date.now());

  const notified = useRef(false);
  const onConnectedRef = useRef(onConnected);
  onConnectedRef.current = onConnected;

  const sessionId = token?.session_id ?? null;
  const phase: InstallPhase = unavailable ? "unavailable" : installPhase(installSession, Boolean(sessionId));
  const connected = phase === "connected";
  const tokenUnused = !installSession || installSession.state === "pending";
  const expired = token !== null && new Date(token.expires_at).getTime() <= now;

  const generate = useCallback(async () => {
    notified.current = false;
    setLoading(true);
    setFailure(null);
    setInstallSession(null);
    setUnavailable(false);
    setPollFailures(0);
    try {
      const result = await createConnectToken(config, workspaceId);
      setToken(result);
      setNow(Date.now());
    } catch (error) {
      setToken(null);
      setFailure(error instanceof ApiFailure ? error : null);
    } finally {
      setLoading(false);
    }
  }, [config, workspaceId]);

  // Regenerate on open and on workspace switch: the command is bound to the current workspace, and old sessions do not carry over.
  useEffect(() => {
    setToken(null);
    setInstallSession(null);
    setUnavailable(false);
    setPollFailures(0);
    setFailure(null);
    if (open) void generate();
  }, [open, workspaceId, generate]);

  // Countdown applies only to an unused command; once used or reused, it no longer falls back to expired via expires_at.
  useEffect(() => {
    if (!open || !token || !tokenUnused || expired) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [open, token, tokenUnused, expired]);

  // Real state of this session: success only when the server reports this machine online.
  const polling = Boolean(open && sessionId) && keepsPolling(phase);
  useEffect(() => {
    if (!polling || !sessionId) return;
    let cancelled = false;
    const controller = new AbortController();
    let timer: number | undefined;

    const poll = async () => {
      try {
        const next = await getInstallSession(config, sessionId, controller.signal);
        if (cancelled) return;
        setInstallSession(next);
        setPollFailures(0);
        if (!keepsPolling(installPhase(next, true))) return;
      } catch (error) {
        if (cancelled) return;
        if (error instanceof ApiFailure && error.code === "not_found") {
          setUnavailable(true);
          return;
        }
        setPollFailures((count) => count + 1);
      }
      if (!cancelled) timer = window.setTimeout(poll, POLL_INTERVAL_MS);
    };

    timer = window.setTimeout(poll, FIRST_POLL_MS);
    return () => {
      cancelled = true;
      controller.abort();
      if (timer) window.clearTimeout(timer);
    };
  }, [polling, sessionId, config]);

  // Refresh the machine list on success; notify only once per session.
  useEffect(() => {
    if (!connected || notified.current) return;
    notified.current = true;
    onConnectedRef.current();
  }, [connected]);

  const copy = async () => {
    if (!token) return;
    try {
      await navigator.clipboard.writeText(token.install_command);
      toast({ message: t("infra.connect.copied") });
    } catch {
      toast({ message: t("infra.connect.copyFailed"), tone: "error" });
    }
  };

  const platforms = token?.platforms ?? [];
  const timerLabel = tokenUnused
    ? expired
      ? t("infra.connect.expired")
      : t("infra.connect.expiresIn", { time: token ? formatCountdown(token.expires_at, now) : "—" })
    : installSession?.state === "reused"
      ? t("infra.connect.tokenReused")
      : installSession?.state === "expired"
        ? t("infra.connect.expired")
        : t("infra.connect.tokenUsed");

  return (
    <Modal
      open={open}
      onClose={onClose}
      parent={t("infra.title")}
      title={t("infra.connect.title")}
      description={t("infra.connect.description")}
      lead={<span className="block w-9"><Gent expression={connected ? "happy" : "idle"} /></span>}
      footer={
        <>
          <Button onClick={onClose}>{t("infra.connect.later")}</Button>
          <Button variant="primary" onClick={onClose} disabled={!connected}>
            {t("infra.connect.done")}
          </Button>
        </>
      }
    >
      {loadingVisible ? (
        <div className="flex items-center gap-2.5 rounded-xl border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2">
          <MosaicSpinner size={14} className="text-terra" />
          {t("infra.connect.loading")}
        </div>
      ) : failure ? (
        <InfraError failure={failure} onRetry={() => void generate()} />
      ) : token ? (
        <>
          <div className="flex flex-wrap items-center gap-1.5">
            {platforms.map((platform) => {
              const key = platformLabelKey(platform);
              return (
                <Tag key={platform} className="h-[22px] gap-1.5 px-2">
                  {key ? t(key) : platform}
                </Tag>
              );
            })}
            <Tag className="h-[22px] font-mono">{t("infra.connect.tokenOnce")}</Tag>
          </div>

          <div className="rounded-lg border border-[#1C3029] bg-[#0F1F1A] px-3.5 py-3 font-mono text-mini text-[#CFE3D9]">
            <div className="flex items-start gap-2.5">
              <span className="flex-none select-none pt-px text-[#F09A7B]" aria-hidden="true">$</span>
              <code className="min-w-0 flex-1 select-all whitespace-pre-wrap break-words leading-relaxed">
                {token.install_command}
              </code>
              <Button
                size="icon"
                variant="ghost"
                className="flex-none text-[#9FD9C3] hover:bg-[#18302A] hover:text-[#CFE3D9]"
                aria-label={t("infra.connect.copy")}
                title={t("infra.connect.copy")}
                onClick={() => void copy()}
              >
                <Copy className="ic" aria-hidden="true" />
              </Button>
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-tiny text-ink-3">
            <span className="inline-flex items-center gap-1.5">
              {tokenUnused ? (
                <Timer className="ic h-3.5 w-3.5" aria-hidden="true" />
              ) : installSession?.state === "reused" ? (
                <RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" />
              ) : (
                <Check className="ic h-3.5 w-3.5" aria-hidden="true" />
              )}
              {timerLabel}
            </span>
            <span className="inline-flex items-center gap-1.5">
              <ShieldCheck className="ic h-3.5 w-3.5" aria-hidden="true" />
              {t("infra.connect.scope", { workspace: workspaceName })}
            </span>
            <span className="inline-flex items-center gap-1.5">
              <RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" />
              {t("infra.connect.reuse")}
            </span>
          </div>

          <InstallStatus
            phase={phase}
            session={installSession}
            workspaceName={workspaceName}
            onRegenerate={() => void generate()}
          />

          {pollFailures >= 3 ? <div className="text-micro text-ink-4">{t("infra.connect.pollStalled")}</div> : null}

          {tokenUnused ? (
            <div className="text-micro text-ink-4">
              {t("infra.connect.expiresAt", { time: format.dateTime(token.expires_at) })}
            </div>
          ) : null}
        </>
      ) : null}
    </Modal>
  );
}

function Card({
  tone,
  icon,
  title,
  hint,
  action,
}: {
  tone: "ok" | "warn" | "err";
  icon: ReactNode;
  title: string;
  hint?: string;
  action?: ReactNode;
}) {
  return (
    <div
      className={cn(
        "flex items-start gap-3 rounded-xl border px-3.5 py-3",
        tone === "ok" && "border-ok-line bg-ok-bg",
        tone === "warn" && "border-warn-line bg-warn-bg",
        tone === "err" && "border-err-line bg-err-bg",
      )}
    >
      <span
        className={cn(
          "grid h-8 w-8 flex-none place-items-center rounded-[10px] bg-surface",
          tone === "ok" ? "text-ok" : tone === "warn" ? "text-warn" : "text-err",
        )}
      >
        {icon}
      </span>
      <div className="min-w-0 flex-1">
        <div className="text-mini font-semibold text-ink">{title}</div>
        {hint ? <div className="mt-0.5 text-tiny text-ink-2">{hint}</div> : null}
      </div>
      {action}
    </div>
  );
}

/** Session state → card; do not guess stages or reasons the server did not provide, fall back to a safe message. */
function InstallStatus({
  phase,
  session,
  workspaceName,
  onRegenerate,
}: {
  phase: InstallPhase;
  session: InstallSession | null;
  workspaceName: string;
  onRegenerate: () => void;
}) {
  const { t } = useI18n();
  const body = (() => {
    if (phase === "connected") {
      return (
        <Card
          tone="ok"
          icon={<Check className="ic" aria-hidden="true" />}
          title={t("infra.connect.connected")}
          hint={t("infra.connect.connectedHint", { workspace: workspaceName })}
        />
      );
    }
    if (phase === "expired") {
      return (
        <Card
          tone="warn"
          icon={<Timer className="ic" aria-hidden="true" />}
          title={t("infra.connect.expired")}
          hint={t("infra.connect.expiredHint")}
          action={<Button size="sm" onClick={onRegenerate}>{t("infra.connect.regenerate")}</Button>}
        />
      );
    }
    if (phase === "revoked") {
      return (
        <Card
          tone="warn"
          icon={<ShieldOff className="ic" aria-hidden="true" />}
          title={t("infra.connect.revoked")}
          hint={t("infra.connect.revokedHint")}
          action={<Button size="sm" onClick={onRegenerate}>{t("infra.connect.regenerate")}</Button>}
        />
      );
    }
    if (phase === "failed") {
      return (
        <Card
          tone="err"
          icon={<AlertTriangle className="ic" aria-hidden="true" />}
          title={t(installFailureStageKey(session?.failure?.stage))}
          hint={t(installFailureReasonKey(session?.failure?.reason))}
          action={<Button size="sm" onClick={onRegenerate}>{t("infra.connect.regenerate")}</Button>}
        />
      );
    }
    if (phase === "unavailable") {
      return (
        <Card
          tone="warn"
          icon={<AlertTriangle className="ic" aria-hidden="true" />}
          title={t("infra.connect.noSession")}
          hint={t("infra.connect.noSessionHint")}
          action={<Button size="sm" onClick={onRegenerate}>{t("infra.connect.regenerate")}</Button>}
        />
      );
    }
    if (phase === "reused" || phase === "registered") {
      const offline = phase === "registered" && session?.machine_state === "offline";
      return (
        <div className="flex items-center gap-3 rounded-xl border border-info-line bg-info-bg px-3.5 py-3">
          <StatusDot tone="ok" className="ml-1" />
          <div className="min-w-0">
            <div className="text-mini font-semibold text-ink">
              {phase === "reused" ? t("infra.connect.reused") : offline ? t("infra.connect.offline") : t("infra.connect.registered")}
            </div>
            <div className="mt-0.5 text-tiny text-ink-2">
              {phase === "reused"
                ? t("infra.connect.reusedHint")
                : offline
                  ? t("infra.connect.offlineHint")
                  : t("infra.connect.registeredHint")}
            </div>
          </div>
        </div>
      );
    }
    // waiting / installing: script stages show text progress only, no extra looping animation.
    return (
      <div className="flex items-center gap-3 rounded-xl border border-dashed border-line-2 bg-surface-2 px-3.5 py-3">
        <span className="block flex-none">
          <GentLoader size={44} />
        </span>
        <div className="min-w-0">
          <div className="text-mini font-semibold text-ink">{t(installStageKey(session?.stage))}</div>
          <div className="mt-0.5 text-tiny text-ink-3">{t("infra.connect.waitingHint")}</div>
        </div>
      </div>
    );
  })();

  return (
    <div role="status" aria-live="polite">
      {body}
    </div>
  );
}
