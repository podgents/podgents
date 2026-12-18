import { memo, type ReactNode, useCallback, useEffect, useRef, useState } from "react";
import { Activity, Ban, Check, CheckCircle2, ChevronRight, Radar, ShieldQuestion, X, XCircle, Zap, type LucideIcon } from "lucide-react";
import { ErrorNotice } from "@/components/ErrorNotice";
import { AgentAvatar } from "@/components/gent/AgentPresence";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { EditorSheetHeader } from "@/components/shell/EditorSheetHeader";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { Pill, Tag } from "@/components/ui/pill";
import { Sheet, SheetContent } from "@/components/ui/sheet";
import { useToast } from "@/components/ui/toast";
import { agentWho } from "@/lib/agentIdentity";
import type { ClientConfig } from "@/lib/api";
import { cn } from "@/lib/cn";
import type { EntityKind } from "@/lib/entityRoutes";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { isIncidentActive, objectDetailRoute, subscribeOpsChanges, type OpsActionRecord, type OpsIncident, type OpsIncidentState, type OpsObjectKind, type OpsOnDutyAgent } from "@/lib/ops";
import { permissionLabel } from "@/lib/permissions";
import type { PresenceState } from "@/lib/presence";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";

export { Button, EntityLink, ErrorNotice, Pill, Tag, cn, isIncidentActive, navigate, objectDetailRoute, permissionLabel, useFormat, useI18n };
export type OpsTone = "ok" | "warn" | "err" | "info" | "neutral";
type OpsEvent = { objectKind?: OpsObjectKind; objectId?: string; agentId?: string };

const INCIDENT_META: Record<OpsIncidentState, [PresenceState, OpsTone]> = {
  queued: ["thinking", "info"], investigating: ["thinking", "info"], acting: ["working", "info"],
  awaiting_approval: ["waiting", "warn"], resolved: ["done", "ok"], failed: ["error", "err"], cancelled: ["idle", "neutral"],
};
const DUTY_PRESENCE: Record<OpsOnDutyAgent["live_state"], PresenceState> = { guarding: "done", investigating: "thinking", acting: "working", awaiting_approval: "waiting", paused: "silent" };
export const incidentPresence = (s?: OpsIncidentState): PresenceState => (s ? INCIDENT_META[s][0] : "idle");
export const incidentTone = (s?: OpsIncidentState): OpsTone => (s ? INCIDENT_META[s][1] : "neutral");
export const dutyPresence = (s: OpsOnDutyAgent["live_state"]): PresenceState => DUTY_PRESENCE[s] ?? "done";
export const OUTCOME_META: Record<OpsActionRecord["outcome"], { tone: OpsTone; icon: LucideIcon; badgeIcon: LucideIcon; text: string; indicator: string; label: string }> = {
  succeeded: { tone: "ok", icon: CheckCircle2, badgeIcon: Check, text: "text-ok", indicator: "border-ok-line bg-ok-bg/85 text-ok", label: "text-ok" },
  awaiting_approval: { tone: "warn", icon: ShieldQuestion, badgeIcon: ShieldQuestion, text: "text-warn", indicator: "border-warn-line bg-warn-bg/85 text-warn", label: "font-medium text-warn" },
  denied: { tone: "neutral", icon: Ban, badgeIcon: Ban, text: "text-ink-3", indicator: "border-line-2 bg-surface text-ink-3", label: "font-medium text-ink-3" },
  failed: { tone: "err", icon: XCircle, badgeIcon: X, text: "text-err", indicator: "border-err-line bg-err-bg/85 text-err", label: "font-medium text-err" },
};
export const incidentSurfaceClass = (s?: OpsIncidentState, fallback = "border-line bg-surface", failedBg = "bg-err-bg/45") =>
  isIncidentActive(s) ? "border-terra-200 bg-terra-50/55" : s === "resolved" ? "border-ok-line bg-ok-bg/45" : s === "failed" ? cn("border-err-line", failedBg) : fallback;

/** Shared abortable ops query hook supporting live change subscription and optional polling. */
export function useOpsQuery<T>(key: string, fetcher: (config: ClientConfig, ws: string, signal?: AbortSignal) => Promise<T>, opts: { initial: T; enabled?: boolean; subscribe?: boolean; filter?: (ev: OpsEvent) => boolean; pollMs?: number | ((d: T) => number | undefined); reset?: boolean }) {
  const { config } = useSession();
  const ws = config.workspaceId ?? "";
  const on = (opts.enabled ?? true) && Boolean(ws);
  const [st, setSt] = useState<{ data: T; loading: boolean; failure: ApiFailure | null }>({ data: opts.initial, loading: on, failure: null });
  const ref = useRef({ fetcher, filter: opts.filter, initial: opts.initial, config });
  ref.current = { fetcher, filter: opts.filter, initial: opts.initial, config };
  const reload = useCallback(async (signal?: AbortSignal) => {
    if (!on) return;
    try { const data = await ref.current.fetcher(ref.current.config, ws, signal); if (!signal?.aborted) setSt({ data, loading: false, failure: null }); }
    catch (err) { if (!signal?.aborted) setSt((s) => ({ ...s, loading: false, failure: err instanceof ApiFailure ? err : null })); }
  }, [config.baseUrl, config.token, ws, on, key]);
  useEffect(() => {
    if (!on) { setSt((s) => ({ data: opts.reset ? ref.current.initial : s.data, loading: false, failure: null })); return; }
    if (opts.reset) setSt((s) => ({ ...s, loading: true }));
    const c = new AbortController();
    void reload(c.signal);
    const unsub = opts.subscribe ? subscribeOpsChanges((ev) => { if (!ref.current.filter || ref.current.filter(ev)) void reload(); }) : undefined;
    return () => { c.abort(); unsub?.(); };
  }, [on, opts.reset, opts.subscribe, reload]);
  const poll = typeof opts.pollMs === "function" ? opts.pollMs(st.data) : opts.pollMs;
  useEffect(() => { if (!poll || !on) return; const id = window.setInterval(() => void reload(), poll); return () => window.clearInterval(id); }, [on, poll, reload]);
  const setData = useCallback((u: T | ((p: T) => T)) => setSt((s) => ({ ...s, data: typeof u === "function" ? (u as (p: T) => T)(s.data) : u })), []);
  return { ...st, setData, reload, config, ws };
}

/** Shared mutation runner with busy tracking, toast notifications, and error handling. */
export function useOpsAction(ws: string, errorToastFallback?: string) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [busy, setBusy] = useState<string | null>(null);
  const [failure, setFailure] = useState<ApiFailure | null>(null);
  const run = useCallback(async <T,>(key: string, fn: () => Promise<T>, toastKey?: string, after?: (res: T) => void) => {
    if (!ws || busy) return;
    setBusy(key); setFailure(null);
    try { const res = await fn(); if (toastKey) toast({ message: t(toastKey) }); after?.(res); }
    catch (err) {
      if (errorToastFallback) toast({ message: err instanceof ApiFailure ? t(err.messageKey) || err.code : t(errorToastFallback), tone: "error" });
      else if (err instanceof ApiFailure) setFailure(err);
    } finally { setBusy(null); }
  }, [ws, busy, toast, t, errorToastFallback]);
  return { busy, failure, run };
}

/** Declarative horizontal row layout shared across ops lists, banners, and pickers. */
export function OpsRow(p: { as?: "div" | "button"; onClick?: () => void; disabled?: boolean; className?: string; innerClass?: string; trailingClass?: string; leading?: ReactNode; title: ReactNode; meta?: ReactNode; trailing?: ReactNode }) {
  const El = p.as ?? "div";
  return (
    <El {...(El === "button" ? { type: "button" as const, onClick: p.onClick, disabled: p.disabled } : {})} className={cn("flex items-center justify-between gap-3", p.className)}>
      <div className={cn("flex min-w-0 flex-1 items-center gap-2.5", p.innerClass)}>
        {p.leading}
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">{p.title}</div>
          {p.meta && <div className="mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-micro text-ink-4">{p.meta}</div>}
        </div>
      </div>
      {p.trailing && <div className={cn("flex flex-none items-center gap-1.5", p.trailingClass)}>{p.trailing}</div>}
    </El>
  );
}
export const OpsSection = (p: { title: ReactNode; extra?: ReactNode; className?: string; children: ReactNode }) => (
  <div className={cn("flex flex-col gap-2", p.className)}><div className="flex items-center justify-between"><span className="inline-flex items-center gap-1.5 text-small font-semibold text-ink">{p.title}</span>{p.extra}</div>{p.children}</div>
);
export const OpsSheetShell = (p: { parent: string; title: string; widthClass: string; bodyClass?: string; failure?: ApiFailure | null; onRetry?: () => void; onClose: () => void; footer?: ReactNode; children: ReactNode }) => (
  <Sheet open onOpenChange={(open) => { if (!open) p.onClose(); }}><SheetContent className={cn("w-full", p.widthClass)} aria-describedby={undefined}>
    <EditorSheetHeader parent={p.parent} title={p.title} />
    <div className={cn("flex min-h-0 flex-1 flex-col gap-5 overflow-y-auto px-4 py-4 desk:px-5 desk:py-5", p.bodyClass)}>{p.failure && <ErrorNotice failure={p.failure} onRetry={p.onRetry} />}{p.children}</div>
    {p.footer}
  </SheetContent></Sheet>
);
export const OpsAgentAvatar = (p: { id: string; name: string; avatar?: string; size: number; state?: PresenceState; showRing?: boolean; linked?: boolean; onLinkClick?: () => void }) => {
  const node = <AgentAvatar who={agentWho(p.id)} avatar={p.avatar} size={p.size} state={p.state} name={p.name} showRing={p.showRing} />;
  return p.linked ? <EntityLink kind="agent" id={p.id} name={p.name} variant="avatar" onClick={p.onLinkClick}>{node}</EntityLink> : node;
};
export const OpsMissionBar = ({ state, variant = "strip", className }: { state: OpsIncidentState; variant?: "strip" | "hero"; className?: string }) => {
  const width = variant === "hero" ? (state === "queued" ? "28%" : state === "investigating" ? "56%" : "80%") : (state === "queued" ? "25%" : state === "investigating" ? "55%" : state === "acting" || state === "awaiting_approval" ? "78%" : "100%");
  const fill = state === "resolved" ? "bg-ok" : state === "failed" ? "bg-err" : state === "awaiting_approval" ? "bg-warn" : "bg-terra";
  return <div className={cn("ops-mission-track", className)}><div className={cn("ops-mission-fill", isIncidentActive(state) && "is-live", fill)} style={{ width }} /></div>;
};
export const OpsEmptyState = ({ icon: Icon, text, compact }: { icon?: LucideIcon; text: string; compact?: boolean }) => (
  <div className={cn("flex flex-col items-center justify-center gap-2 border border-dashed border-line text-center", compact ? "rounded-xl px-4 py-6 text-small text-ink-4" : "rounded-2xl py-14")}>{Icon && <Icon className="h-7 w-7 text-ink-4" aria-hidden="true" />}<span className={compact ? undefined : "text-small font-medium text-ink-2"}>{text}</span></div>
);
export const OpsLoading = ({ size = 24, className = "py-12" }: { size?: number; className?: string }) => <div className={cn("grid place-items-center", className)}><MosaicSpinner size={size} /></div>;
export const OpsPatrolButton = ({ busy, label, onClick }: { busy: boolean; label: string; onClick: () => void }) => <Button size="sm" variant="outline" disabled={busy} onClick={onClick}><Radar className={cn("ic", busy && "animate-spin")} aria-hidden="true" />{label}</Button>;

/** Memoized incident row shared across rail, drawer sheet, and workbench views. */
export const OpsIncidentRow = memo(function OpsIncidentRow({ incident: inc, variant, onOpen }: { incident: OpsIncident; variant: "compact" | "card" | "full"; onOpen: (id: string) => void }) {
  const { t } = useI18n();
  const format = useFormat();
  const active = isIncidentActive(inc.state);
  const full = variant === "full";
  const pill = <Pill tone={incidentTone(inc.state)} size="sm">{t(`ops.state.${inc.state}`)}</Pill>;
  const actionsText = t("ops.actionsCount", { count: inc.actions_count });
  const cls = variant === "compact" ? "group w-full gap-2 py-2.5 text-left focus-visible:outline-none focus-visible:shadow-ring"
    : full ? cn("group gap-4 rounded-xl border px-4 py-3 text-left transition-all duration-150 hover:border-brand/35 hover:shadow-xs", active ? "border-terra-200 bg-terra-50/35" : "border-line bg-surface")
    : "rounded-xl border border-line bg-surface px-3 py-2.5 text-left transition-colors hover:border-brand/35 hover:bg-surface-2/60";
  return (
    <OpsRow
      as="button" onClick={() => onOpen(inc.id)} className={cls} innerClass={full ? "gap-3" : undefined}
      leading={variant !== "compact" && <OpsAgentAvatar id={inc.agent_id} name={inc.agent_name} size={full ? 32 : 24} state={incidentPresence(inc.state)} showRing={full && active} />}
      title={<><span className={cn("truncate text-small text-ink", full ? "font-semibold" : "font-medium", variant === "compact" && "transition-colors group-hover:text-brand")}>{inc.title}</span>{full && <>{pill}<Tag>{t(`ops.object.${inc.object_kind}`)}</Tag></>}</>}
      meta={full ? <><span className="text-ink-3">{inc.agent_name}</span><span>·</span><span className="inline-flex items-center gap-1 tabular-nums text-ink-3"><Zap className="h-3 w-3 text-terra" aria-hidden="true" />{actionsText}</span><span>·</span><span>{format.relative(inc.started_at)}</span></> : `${format.relative(inc.started_at)} · ${actionsText}`}
      trailing={<>{!full && pill}<ChevronRight className={cn("flex-none text-ink-4", variant === "compact" ? "h-3.5 w-3.5" : "h-4 w-4", full && "transition-transform group-hover:translate-x-0.5 group-hover:text-ink")} aria-hidden="true" /></>}
    />
  );
});

/** Memoized action record row shared across rail, audit log, and assignment sheet views. */
export const OpsActionRow = memo(function OpsActionRow({ action: act, variant, onOpenReplay }: { action: OpsActionRecord; variant: "rail" | "audit" | "sheet"; onOpenReplay?: (id: string) => void }) {
  const { t } = useI18n();
  const format = useFormat();
  const { icon: Icon, text } = OUTCOME_META[act.outcome];
  const rel = format.relative(act.created_at);
  const href = objectDetailRoute(act.object_kind, act.object_id);
  const clickable = variant === "sheet" && Boolean(act.incident_id && onOpenReplay);
  const sheetTone: OpsTone = act.outcome === "succeeded" ? "ok" : act.outcome === "awaiting_approval" ? "warn" : "err";
  const label = variant === "sheet" ? act.action_label || permissionLabel(t, act.permission_point) : permissionLabel(t, act.permission_point, act.action_label);
  const railTarget = act.object_name && (act.object_kind && act.object_id
    ? <><span className="text-ink-4"> · </span><EntityLink kind={act.object_kind as EntityKind} id={act.object_id} name={act.object_name} className="text-ink-3" /></>
    : <span className="text-ink-4"> · {act.object_name}</span>);
  return (
    <OpsRow
      as={clickable ? "button" : "div"} onClick={clickable ? () => onOpenReplay!(act.incident_id!) : undefined}
      className={variant === "rail" ? "gap-2 py-2.5" : variant === "sheet" ? cn("rounded-xl border border-line bg-surface px-3 py-2", clickable && "text-left transition-colors hover:border-brand/35 hover:bg-surface-2/60") : "flex-wrap px-4 py-3 transition-colors hover:bg-surface-2/50"}
      innerClass={variant === "audit" ? "gap-3" : "gap-2"} trailingClass={variant === "audit" ? "gap-2" : undefined}
      leading={variant === "rail" ? <Icon className={cn("h-3.5 w-3.5 flex-none", text)} aria-hidden="true" /> : variant === "sheet" ? <Tag className="flex-none font-mono">{act.http_method}</Tag> : <><Icon className={cn("h-4 w-4 flex-none", text)} aria-hidden="true" /><OpsAgentAvatar id={act.agent_id} name={act.agent_name} size={26} showRing={false} linked /></>}
      title={variant === "rail"
        ? <span className="min-w-0 truncate text-small"><span className="font-medium text-ink">{label}</span>{railTarget}</span>
        : <><span className="truncate text-small font-medium text-ink">{label}</span>{variant === "audit" && act.object_name && <button type="button" disabled={!href} onClick={() => href && navigate(href)} className="truncate text-micro font-medium text-brand hover:underline disabled:no-underline">{act.object_name}</button>}</>}
      meta={variant === "rail" ? undefined : variant === "sheet" ? `${act.agent_name} · ${rel}` : <><EntityLink kind="agent" id={act.agent_id} name={act.agent_name} />{act.duration_ms > 0 && <span className="font-mono tabular-nums">{act.duration_ms}ms</span>}</>}
      trailing={variant === "rail" ? <span className="text-micro text-ink-4">{rel}</span>
        : variant === "sheet" ? <><Pill tone={sheetTone} size="sm">{t(`ops.outcome.${act.outcome}`)}</Pill>{act.incident_id && <ChevronRight className="h-4 w-4 text-ink-4" aria-hidden="true" />}</>
        : <><Pill tone={act.auth_mode === "pregranted" ? "ok" : "info"} size="sm">{t(`ops.authMode.${act.auth_mode}`)}</Pill>{act.incident_id && onOpenReplay && <Button size="sm" variant="ghost" onClick={() => onOpenReplay(act.incident_id!)}><Activity className="ic" aria-hidden="true" />{t("ops.replay.open")}</Button>}<span className="text-micro text-ink-4">{rel}</span></>}
    />
  );
});
