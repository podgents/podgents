import { useCallback, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { AlertTriangle, Check, Copy, RefreshCw, ShieldCheck, ShieldOff, Timer } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Gent } from "@/components/gent/Gent";
import { GentLoader } from "@/components/gent/GentLoader";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { StatusDot, Tag } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import { copyTextToClipboard } from "@/lib/clipboard";
import { createConnectToken, getInstallSession, type ConnectToken, type InstallSession } from "@/lib/infra";
import { ApiFailure } from "@/lib/errors";
import { MIN_LOADING_MS } from "@/hooks/useMinimumVisible";
import { useI18n } from "@/lib/i18n";
import {
  installFailureReasonKey, installFailureStageKey, installPhase, installStageKey,
  keepsPolling, platformLabelKey, type InstallPhase,
} from "@/lib/installSession";
import { useFormat } from "@/lib/useFormat";
import { useSession } from "@/lib/session";
import { cn } from "@/lib/cn";
import { useAsyncAction } from "./primitives";
import { formatCountdown, InfraError } from "./shared";

const CARD_TONE = {
  ok: ["border-ok-line bg-ok-bg", "text-ok"],
  warn: ["border-warn-line bg-warn-bg", "text-warn"],
  err: ["border-err-line bg-err-bg", "text-err"],
} as const;

/** Issues a one-time machine connect command and polls the install session until the host comes online. */
export function ConnectMachineDialog({ open, onClose, onConnected }: { open: boolean; onClose: () => void; onConnected: () => void }) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();
  const { toast } = useToast();
  const config = useMemo(() => ({ baseUrl: session.config.baseUrl, token: session.config.token }), [session.config.baseUrl, session.config.token]);
  const workspaceId = session.config.workspaceId ?? "";
  const workspaceName = session.workspace?.name ?? t("app.name");

  const [token, setToken] = useState<ConnectToken | null>(null);
  const [installSession, setInstallSession] = useState<InstallSession | null>(null);
  const [unavailable, setUnavailable] = useState(false);
  const [pollFailures, setPollFailures] = useState(0);
  const [now, setNow] = useState(() => Date.now());
  const loadAct = useAsyncAction(MIN_LOADING_MS);

  const notified = useRef(false);
  const onConnectedRef = useRef(onConnected); onConnectedRef.current = onConnected;

  const sessionId = token?.session_id ?? null;
  const phase: InstallPhase = unavailable ? "unavailable" : installPhase(installSession, Boolean(sessionId));
  const connected = phase === "connected";
  const tokenUnused = !installSession || installSession.state === "pending";
  const expired = token !== null && Date.parse(token.expires_at) <= now;

  const generate = useCallback(() => {
    notified.current = false;
    setInstallSession(null); setUnavailable(false); setPollFailures(0);
    void loadAct.run(async () => {
      setToken(await createConnectToken(config, workspaceId));
      setNow(Date.now());
    }, () => setToken(null));
  }, [config, workspaceId, loadAct.run]);

  useEffect(() => {
    setToken(null); setInstallSession(null); setUnavailable(false); setPollFailures(0); loadAct.setFailure(null);
    if (open) generate();
  }, [open, workspaceId, generate, loadAct.setFailure]);

  useEffect(() => {
    if (!open || !token || !tokenUnused || expired) return;
    const timer = window.setInterval(() => setNow(Date.now()), 1000);
    return () => window.clearInterval(timer);
  }, [open, token, tokenUnused, expired]);

  const polling = Boolean(open && sessionId) && keepsPolling(phase);
  useEffect(() => {
    if (!polling || !sessionId) return;
    let cancelled = false, timer: number | undefined;
    const ctrl = new AbortController();
    const poll = async () => {
      try {
        const next = await getInstallSession(config, sessionId, ctrl.signal);
        if (cancelled) return;
        setInstallSession(next); setPollFailures(0);
        if (!keepsPolling(installPhase(next, true))) return;
      } catch (e) {
        if (cancelled) return;
        if (e instanceof ApiFailure && e.code === "not_found") { setUnavailable(true); return; }
        setPollFailures((n) => n + 1);
      }
      if (!cancelled) timer = window.setTimeout(poll, 2500);
    };
    timer = window.setTimeout(poll, 1200);
    return () => { cancelled = true; ctrl.abort(); if (timer) window.clearTimeout(timer); };
  }, [polling, sessionId, config]);

  useEffect(() => {
    if (connected && !notified.current) { notified.current = true; onConnectedRef.current(); }
  }, [connected]);

  const timerLabel = tokenUnused
    ? expired ? t("infra.connect.expired") : t("infra.connect.expiresIn", { time: token ? formatCountdown(token.expires_at, now) : "—" })
    : t(installSession?.state === "reused" ? "infra.connect.tokenReused" : installSession?.state === "expired" ? "infra.connect.expired" : "infra.connect.tokenUsed");

  const regen = <Button size="sm" onClick={generate}>{t("infra.connect.regenerate")}</Button>;
  const phaseCards: Record<string, { tone: "ok" | "warn" | "err"; Icon: typeof Check; title: string; hint: string; action?: ReactNode }> = {
    connected: { tone: "ok", Icon: Check, title: t("infra.connect.connected"), hint: t("infra.connect.connectedHint", { workspace: workspaceName }) },
    expired: { tone: "warn", Icon: Timer, title: t("infra.connect.expired"), hint: t("infra.connect.expiredHint"), action: regen },
    revoked: { tone: "warn", Icon: ShieldOff, title: t("infra.connect.revoked"), hint: t("infra.connect.revokedHint"), action: regen },
    failed: { tone: "err", Icon: AlertTriangle, title: t(installFailureStageKey(installSession?.failure?.stage)), hint: t(installFailureReasonKey(installSession?.failure?.reason)), action: regen },
    unavailable: { tone: "warn", Icon: AlertTriangle, title: t("infra.connect.noSession"), hint: t("infra.connect.noSessionHint"), action: regen },
  };
  const card = phaseCards[phase];
  const infoKey = phase === "reused" ? "reused" : phase === "registered" ? (installSession?.machine_state === "offline" ? "offline" : "registered") : null;

  return (
    <Modal
      open={open} onClose={onClose} parent={t("infra.title")} title={t("infra.connect.title")} description={t("infra.connect.description")}
      lead={<span className="block w-9"><Gent expression={connected ? "happy" : "idle"} /></span>}
      footer={<><Button onClick={onClose}>{t("infra.connect.later")}</Button><Button variant="primary" onClick={onClose} disabled={!connected}>{t("infra.connect.done")}</Button></>}
    >
      {loadAct.busyVisible ? (
        <div className="flex items-center gap-2.5 rounded-xl border border-line bg-surface-2 px-3.5 py-3 text-mini text-ink-2"><MosaicSpinner size={14} className="text-terra" />{t("infra.connect.loading")}</div>
      ) : loadAct.failure ? (
        <InfraError failure={loadAct.failure} onRetry={generate} />
      ) : token ? (
        <>
          <div className="flex flex-wrap items-center gap-1.5">
            {(token.platforms ?? []).map((p) => { const k = platformLabelKey(p); return <Tag key={p} className="h-[22px] gap-1.5 px-2">{k ? t(k) : p}</Tag>; })}
            <Tag className="h-[22px] font-mono">{t("infra.connect.tokenOnce")}</Tag>
          </div>
          <div className="rounded-lg border border-[#1C3029] bg-[#0F1F1A] px-3.5 py-3 font-mono text-mini text-[#CFE3D9]">
            <div className="flex items-start gap-2.5">
              <span className="flex-none select-none pt-px text-[#F09A7B]" aria-hidden="true">$</span>
              <code className="min-w-0 flex-1 select-all whitespace-pre-wrap break-words leading-relaxed">{token.install_command}</code>
              <Button size="icon" variant="ghost" className="flex-none text-[#9FD9C3] hover:bg-[#18302A] hover:text-[#CFE3D9]" aria-label={t("infra.connect.copy")} title={t("infra.connect.copy")} onClick={() => void copyTextToClipboard(token.install_command).then((ok) => toast(ok ? { message: t("infra.connect.copied") } : { message: t("infra.connect.copyFailed"), tone: "error" }))}>
                <Copy className="ic" aria-hidden="true" />
              </Button>
            </div>
          </div>
          <div className="flex flex-wrap items-center gap-x-4 gap-y-1.5 text-tiny text-ink-3">
            <span className="inline-flex items-center gap-1.5">{tokenUnused ? <Timer className="ic h-3.5 w-3.5" aria-hidden="true" /> : installSession?.state === "reused" ? <RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" /> : <Check className="ic h-3.5 w-3.5" aria-hidden="true" />}{timerLabel}</span>
            <span className="inline-flex items-center gap-1.5"><ShieldCheck className="ic h-3.5 w-3.5" aria-hidden="true" />{t("infra.connect.scope", { workspace: workspaceName })}</span>
            <span className="inline-flex items-center gap-1.5"><RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" />{t("infra.connect.reuse")}</span>
          </div>
          <div role="status" aria-live="polite">
            {card ? (
              <div className={cn("flex items-start gap-3 rounded-xl border px-3.5 py-3", CARD_TONE[card.tone][0])}>
                <span className={cn("grid h-8 w-8 flex-none place-items-center rounded-[10px] bg-surface", CARD_TONE[card.tone][1])}><card.Icon className="ic" aria-hidden="true" /></span>
                <div className="min-w-0 flex-1"><div className="text-mini font-semibold text-ink">{card.title}</div><div className="mt-0.5 text-tiny text-ink-2">{card.hint}</div></div>
                {card.action}
              </div>
            ) : infoKey ? (
              <div className="flex items-center gap-3 rounded-xl border border-info-line bg-info-bg px-3.5 py-3">
                <StatusDot tone="ok" className="ml-1" />
                <div className="min-w-0"><div className="text-mini font-semibold text-ink">{t(`infra.connect.${infoKey}`)}</div><div className="mt-0.5 text-tiny text-ink-2">{t(`infra.connect.${infoKey}Hint`)}</div></div>
              </div>
            ) : (
              <div className="flex items-center gap-3 rounded-xl border border-dashed border-line-2 bg-surface-2 px-3.5 py-3">
                <span className="block flex-none"><GentLoader size={44} /></span>
                <div className="min-w-0"><div className="text-mini font-semibold text-ink">{t(installStageKey(installSession?.stage))}</div><div className="mt-0.5 text-tiny text-ink-3">{t("infra.connect.waitingHint")}</div></div>
              </div>
            )}
          </div>
          {pollFailures >= 3 ? <div className="text-micro text-ink-4">{t("infra.connect.pollStalled")}</div> : null}
          {tokenUnused ? <div className="text-micro text-ink-4">{t("infra.connect.expiresAt", { time: format.dateTime(token.expires_at) })}</div> : null}
        </>
      ) : null}
    </Modal>
  );
}
