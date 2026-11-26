import { useCallback, useEffect, useState } from "react";
import { Bell, BellRing } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Pill } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import {
  deleteAlertSubscription,
  listAlertEvents,
  listAlertSubscriptions,
  upsertAlertSubscription,
  type AlertScopeKind,
  type AlertSubscription,
} from "@/lib/alerting";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";

const SUB_SYNC_EVENT = "podgents:alert-sub-changed";

export function notifyAlertSubscriptionChanged(scopeKind: AlertScopeKind, scopeId: string) {
  if (typeof window === "undefined") return;
  window.dispatchEvent(new CustomEvent(SUB_SYNC_EVENT, { detail: { scopeKind, scopeId } }));
}

export function subscribeAlertSubscriptionChanges(
  handler: (detail: { scopeKind: AlertScopeKind; scopeId: string }) => void,
) {
  if (typeof window === "undefined") return () => {};
  const listener = (event: Event) => {
    const custom = event as CustomEvent<{ scopeKind: AlertScopeKind; scopeId: string }>;
    if (custom.detail) handler(custom.detail);
  };
  window.addEventListener(SUB_SYNC_EVENT, listener);
  return () => window.removeEventListener(SUB_SYNC_EVENT, listener);
}

/**
 * Compact object-level alert indicator and one-click subscription toggle embedded in
 * Machine, Cluster, Environment, and App detail headers.
 */
export function ObjectAlertControls({
  scopeKind,
  scopeId,
  onOpenAlerts,
  onActiveCountChange,
}: {
  scopeKind: Exclude<AlertScopeKind, "system">;
  scopeId: string;
  onOpenAlerts?: () => void;
  onActiveCountChange?: (count: number) => void;
}) {
  const { t } = useI18n();
  const { config } = useSession();
  const { toast } = useToast();
  const ws = config.workspaceId ?? "";

  const [sub, setSub] = useState<AlertSubscription | null>(null);
  const [activeCount, setActiveCount] = useState(0);
  const [busy, setBusy] = useState(false);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      if (!ws || !scopeId) return;
      try {
        const [subs, events] = await Promise.all([
          listAlertSubscriptions(config, ws, signal),
          listAlertEvents(config, ws, { status: "active", scope_kind: scopeKind, scope_id: scopeId, limit: 20 }, signal),
        ]);
        if (signal?.aborted) return;
        const found = subs.find(
          (item) => item.target_type === "object" && item.scope_kind === scopeKind && item.scope_id === scopeId && item.enabled,
        );
        const count = events.length;
        setSub(found ?? null);
        setActiveCount(count);
        onActiveCountChange?.(count);
      } catch {
        // Non-blocking widget; ignore transient errors.
      }
    },
    [config, ws, scopeKind, scopeId, onActiveCountChange],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  useEffect(() => {
    return subscribeAlertSubscriptionChanges((detail) => {
      if (detail.scopeKind === scopeKind && detail.scopeId === scopeId) {
        void load();
      }
    });
  }, [scopeKind, scopeId, load]);

  const toggleSubscribe = async () => {
    if (!ws || busy) return;
    setBusy(true);
    try {
      if (sub) {
        await deleteAlertSubscription(config, ws, sub.id);
        setSub(null);
        toast({ message: t("alerting.subs.removed") });
      } else {
        const created = await upsertAlertSubscription(config, ws, {
          target_type: "object",
          scope_kind: scopeKind,
          scope_id: scopeId,
        });
        setSub(created);
        toast({ message: t("alerting.subs.saved") });
      }
      notifyAlertSubscriptionChanged(scopeKind, scopeId);
    } finally {
      setBusy(false);
    }
  };

  const openAlerts = () => {
    if (onOpenAlerts) {
      onOpenAlerts();
    } else {
      navigate("monitoring/alerts", { target_kind: scopeKind, target_id: scopeId });
    }
  };

  return (
    <div className="flex items-center gap-1.5">
      {activeCount > 0 ? (
        <button
          type="button"
          onClick={openAlerts}
          className="transition-opacity hover:opacity-85"
        >
          <Pill tone="err" size="sm">
            {activeCount} {t("alerting.state.firing")}
          </Pill>
        </button>
      ) : null}
      <Button
        size="sm"
        variant={sub ? "default" : "ghost"}
        className={sub ? "border-brand/40 bg-brand/10 text-brand hover:bg-brand/15" : undefined}
        disabled={busy}
        onClick={() => void toggleSubscribe()}
      >
        {sub ? <BellRing className="ic" aria-hidden="true" /> : <Bell className="ic" aria-hidden="true" />}
        {sub ? t("alerting.subs.subscribed") : t("alerting.subs.subscribeObject")}
      </Button>
    </div>
  );
}
