import { useEffect, useRef, useState } from "react";
import {
  Accessibility,
  BellRing,
  Check,
  ExternalLink,
  Monitor,
} from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Pill, type PillTone } from "@/components/ui/pill";
import { useToast } from "@/components/ui/toast";
import {
  desktopPermissionsBridge,
  type DesktopPermissionId,
  type DesktopPermissionItem,
  type DesktopPermissionState,
  type DesktopPermissionsSnapshot,
} from "@/lib/desktop";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

const PERMISSION_ICON: Record<DesktopPermissionId, typeof BellRing> = {
  notifications: BellRing,
  accessibility: Accessibility,
  screen_recording: Monitor,
};

const STATE_TONE: Record<DesktopPermissionState, PillTone> = {
  granted: "ok",
  prompt: "warn",
  denied: "warn",
  unsupported: "neutral",
};

const POLL_INTERVAL_MS = 1_500;

/**
 * Unified OS permission list for the desktop shell and bundled runtime.
 * Granted items stay compact; pending or blocked items show numbered visual steps and poll
 * automatically so toggling switches in System Settings reflects live.
 */
export function DesktopPermissionsPanel({
  snapshot,
  onSnapshot,
  active = true,
}: {
  snapshot: DesktopPermissionsSnapshot;
  onSnapshot: (next: DesktopPermissionsSnapshot) => void;
  active?: boolean;
}) {
  const { t } = useI18n();
  const { toast } = useToast();
  const bridge = desktopPermissionsBridge();
  const [busyId, setBusyId] = useState<DesktopPermissionId | null>(null);
  const onSnapshotRef = useRef(onSnapshot);
  onSnapshotRef.current = onSnapshot;

  const hasPending = snapshot.items.some(
    (item) => item.state !== "granted" && item.state !== "unsupported",
  );

  useEffect(() => {
    if (!bridge || !active || !hasPending) return;
    let cancelled = false;
    let inFlight = false;
    const poll = async () => {
      if (inFlight || cancelled) return;
      inFlight = true;
      try {
        const next = await bridge.status();
        if (!cancelled) onSnapshotRef.current(next);
      } catch {
        /* Keep the previous snapshot on transient IPC failures. */
      } finally {
        inFlight = false;
      }
    };
    const timer = window.setInterval(() => {
      void poll();
    }, POLL_INTERVAL_MS);
    return () => {
      cancelled = true;
      window.clearInterval(timer);
    };
  }, [bridge, active, hasPending]);

  if (!bridge) return null;

  const triggerRequest = async (item: DesktopPermissionItem) => {
    if (busyId) return;
    setBusyId(item.id);
    try {
      const result = await bridge.request(item.id);
      onSnapshot(result.snapshot);
      if (item.id === "notifications") {
        const current = result.snapshot.items.find((entry) => entry.id === "notifications");
        if (current?.state === "granted" || (!result.needsSettings && !result.error)) {
          toast({ message: t("notifications.system.testSent") });
        } else {
          toast({ message: t("notifications.system.testFailed"), tone: "error" });
        }
      }
    } catch {
      toast({ message: t("error.unavailable"), tone: "error" });
    } finally {
      setBusyId(null);
    }
  };

  const openSystemSettings = async (id: DesktopPermissionId) => {
    if (busyId) return;
    setBusyId(id);
    try {
      await bridge.openSettings(id);
    } finally {
      setBusyId(null);
    }
  };

  return (
    <div className="flex flex-col gap-2.5">
      {snapshot.items.map((item) => {
        const Icon = PERMISSION_ICON[item.id];
        const busy = busyId === item.id;
        const granted = item.state === "granted";
        const steps = stepsForPermission(item.id, snapshot.platform, t);
        const showGuide = !granted && item.state !== "unsupported" && steps.length > 0;

        return (
          <div
            key={item.id}
            className={cn(
              "rounded-[10px] border bg-surface transition-colors duration-200",
              granted ? "border-line" : "border-warn-line bg-surface",
            )}
          >
            <div className="flex flex-wrap items-center gap-3 px-3.5 py-3">
              <span
                className={cn(
                  "grid size-8 flex-none place-items-center rounded-[10px] transition-colors duration-200",
                  granted ? "bg-ok-bg text-ok" : "bg-sage-100 text-brand-500",
                )}
              >
                {granted ? <Check className="ic" aria-hidden="true" /> : <Icon className="ic" aria-hidden="true" />}
              </span>

              <div className="flex min-w-0 flex-1 items-center gap-2">
                <b className="truncate text-body font-semibold text-ink">
                  {t(`desktop.permissions.${item.id}.name`)}
                </b>
                <Pill tone={STATE_TONE[item.state]} size="sm">
                  {t(`desktop.permissions.state.${item.state}`)}
                </Pill>
              </div>

              <div className="flex flex-none items-center gap-1.5">
                {item.canRequest && item.state !== "unsupported" && (!granted || item.id === "notifications") ? (
                  <Button
                    size="sm"
                    variant={granted ? "default" : "primary"}
                    disabled={busy}
                    aria-busy={busy}
                    onClick={() => void triggerRequest(item)}
                  >
                    {busy ? <MosaicSpinner size={12} /> : null}
                    {item.id === "notifications"
                      ? t("notifications.system.test")
                      : t("desktop.permissions.grant")}
                  </Button>
                ) : null}

                {item.canOpenSettings && (!granted || item.id === "notifications") ? (
                  <Button
                    size="sm"
                    variant="ghost"
                    disabled={busy}
                    onClick={() => void openSystemSettings(item.id)}
                  >
                    <ExternalLink className="ic h-3.5 w-3.5" aria-hidden="true" />
                    {t("desktop.permissions.openSettings")}
                  </Button>
                ) : null}
              </div>
            </div>

            {showGuide ? (
              <ol className="m-0 flex animate-rise list-none flex-col gap-1.5 border-t border-line-soft bg-surface-2 px-3.5 py-2.5">
                {steps.map((step, index) => (
                  <li key={step} className="flex items-center gap-2.5 text-small text-ink-2">
                    <span className="grid size-5 flex-none place-items-center rounded-full bg-surface-3 font-mono text-micro font-semibold text-ink-2">
                      {index + 1}
                    </span>
                    <span className="min-w-0 flex-1">{step}</span>
                  </li>
                ))}
              </ol>
            ) : null}
          </div>
        );
      })}
    </div>
  );
}

function stepsForPermission(
  id: DesktopPermissionId,
  platform: string,
  t: (key: string) => string,
): string[] {
  if (id === "notifications") {
    return platform === "darwin"
      ? [
          t("desktop.permissions.notifications.macStep1"),
          t("desktop.permissions.notifications.macStep2"),
          t("desktop.permissions.notifications.macStep3"),
        ]
      : [
          t("desktop.permissions.notifications.otherStep1"),
          t("desktop.permissions.notifications.otherStep2"),
        ];
  }
  if (id === "screen_recording") {
    return [
      t("desktop.permissions.screen_recording.step1"),
      t("desktop.permissions.screen_recording.step2"),
      t("desktop.permissions.screen_recording.step3"),
    ];
  }
  return [
    t("desktop.permissions.accessibility.step1"),
    t("desktop.permissions.accessibility.step2"),
    t("desktop.permissions.accessibility.step3"),
  ];
}
