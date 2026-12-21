import { useEffect } from "react";
import { Bell, BellRing } from "lucide-react";

import { toggleAlertSubscription, useAlertSubmit } from "@/components/alerting/alertPrimitives";
import { useAbortableData } from "@/components/infra/uiKit";
import { Button } from "@/components/ui/button";
import { Pill } from "@/components/ui/pill";
import { listAlertEvents, listAlertSubscriptions, type AlertScopeKind, type AlertSubscription } from "@/lib/alerting";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";

const SUB_SYNC_EVENT = "podgents:alert-sub-changed";
type SubSyncDetail = { scopeKind: AlertScopeKind; scopeId: string };

export const notifyAlertSubscriptionChanged = (scopeKind: AlertScopeKind, scopeId: string) => { if (typeof window !== "undefined") window.dispatchEvent(new CustomEvent(SUB_SYNC_EVENT, { detail: { scopeKind, scopeId } })); };
export function subscribeAlertSubscriptionChanges(handler: (d: SubSyncDetail) => void) {
  if (typeof window === "undefined") return () => {};
  const fn = (e: Event) => { const d = (e as CustomEvent<SubSyncDetail>).detail; if (d) handler(d); };
  window.addEventListener(SUB_SYNC_EVENT, fn);
  return () => window.removeEventListener(SUB_SYNC_EVENT, fn);
}

/** Shared object-level subscription toggle button used in detail headers and embedded sections. */
export function ObjectSubscribeButton({ subscribed, busy, onClick }: { subscribed: boolean; busy: boolean; onClick: () => void }) {
  const { t } = useI18n();
  const Icon = subscribed ? BellRing : Bell;
  return <Button size="sm" variant={subscribed ? "default" : "ghost"} disabled={busy} className={subscribed ? "border-brand/40 bg-brand/10 text-brand hover:bg-brand/15" : undefined} onClick={onClick}><Icon className="ic" aria-hidden="true" />{t(subscribed ? "alerting.subs.subscribed" : "alerting.subs.subscribeObject")}</Button>;
}

/** Compact object-level alert indicator and one-click subscription toggle for detail headers. */
export function ObjectAlertControls({ scopeKind, scopeId, onOpenAlerts, onActiveCountChange }: {
  scopeKind: Exclude<AlertScopeKind, "system">; scopeId: string; onOpenAlerts?: () => void; onActiveCountChange?: (count: number) => void;
}) {
  const { t, config, ws, busy, submit } = useAlertSubmit();
  const { data: st, setData: setSt, reload } = useAbortableData<{ sub: AlertSubscription | null; count: number }>({ sub: null, count: 0 }, async (signal) => {
    const [subs, events] = await Promise.all([listAlertSubscriptions(config, ws, signal), listAlertEvents(config, ws, { status: "active", scope_kind: scopeKind, scope_id: scopeId, limit: 20 }, signal)]);
    onActiveCountChange?.(events.length);
    return { sub: subs.find((i) => i.target_type === "object" && i.scope_kind === scopeKind && i.scope_id === scopeId && i.enabled) ?? null, count: events.length };
  }, Boolean(ws && scopeId), `${ws}:${scopeKind}:${scopeId}`, { swallowError: true });

  useEffect(() => subscribeAlertSubscriptionChanges((d) => { if (d.scopeKind === scopeKind && d.scopeId === scopeId) reload(); }), [scopeKind, scopeId, reload]);
  const toggle = () => {
    void submit((w) => toggleAlertSubscription(config, w, st.sub, { target_type: "object", scope_kind: scopeKind, scope_id: scopeId }), st.sub ? "alerting.subs.removed" : "alerting.subs.saved", (sub) => { setSt((s) => ({ ...s, sub })); notifyAlertSubscriptionChanged(scopeKind, scopeId); });
  };

  return (
    <div className="flex items-center gap-1.5">
      {st.count > 0 ? <button type="button" className="transition-opacity hover:opacity-85" onClick={() => (onOpenAlerts ? onOpenAlerts() : navigate("monitoring/alerts", { target_kind: scopeKind, target_id: scopeId }))}><Pill tone="err" size="sm">{st.count} {t("alerting.state.firing")}</Pill></button> : null}
      <ObjectSubscribeButton subscribed={Boolean(st.sub)} busy={busy} onClick={toggle} />
    </div>
  );
}
