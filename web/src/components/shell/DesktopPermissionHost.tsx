import { useCallback, useEffect, useState } from "react";
import { RefreshCw } from "lucide-react";

import { DesktopPermissionsPanel } from "@/components/desktop/DesktopPermissionsPanel";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import {
  desktopPermissionsBridge,
  type DesktopPermissionsSnapshot,
} from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";

/**
 * First-launch OS permissions modal for the desktop shell.
 * Opens once after sign-in when required permissions are not yet granted, and refreshes
 * automatically when the user returns from System Settings.
 */
export function DesktopPermissionHost({ enabled = true }: { enabled?: boolean }) {
  const { t } = useI18n();
  const bridge = desktopPermissionsBridge();
  const [snapshot, setSnapshot] = useState<DesktopPermissionsSnapshot | null>(null);
  const [open, setOpen] = useState(false);

  const refresh = useCallback(async () => {
    if (!bridge) return;
    try {
      const next = await bridge.status();
      setSnapshot(next);
      return next;
    } catch {
      return undefined;
    }
  }, [bridge]);

  useEffect(() => {
    if (!bridge || !enabled) return;
    let active = true;
    void bridge
      .status()
      .then((initial) => {
        if (!active) return;
        setSnapshot(initial);
        if (initial.onboardingCompleted) return;
        const hasPending = initial.items.some(
          (item) => item.state !== "granted" && item.state !== "unsupported",
        );
        if (hasPending) {
          setOpen(true);
        } else {
          void bridge.completeOnboarding().catch(() => undefined);
        }
      })
      .catch(() => undefined);

    const unsubscribe = bridge.onStatus?.((next) => {
      if (active) setSnapshot(next);
    });
    const onFocus = () => {
      if (active) void refresh();
    };
    window.addEventListener("focus", onFocus);
    return () => {
      active = false;
      unsubscribe?.();
      window.removeEventListener("focus", onFocus);
    };
  }, [bridge, enabled, refresh]);

  if (!bridge || !snapshot) return null;

  const applicable = snapshot.items.filter((item) => item.state !== "unsupported");
  const ready = applicable.filter((item) => item.state === "granted").length;
  const total = applicable.length;
  const percent = total > 0 ? Math.round((ready / total) * 100) : 100;
  const allReady = total > 0 && ready === total;

  const finish = () => {
    setOpen(false);
    void bridge
      .completeOnboarding()
      .then((next) => setSnapshot(next))
      .catch(() => undefined);
  };

  return (
    <Modal
      open={open}
      onClose={finish}
      title={t("desktop.permissions.onboardingTitle")}
      headerAction={
        <Button
          size="icon-sm"
          variant="ghost"
          aria-label={t("desktop.permissions.refresh")}
          onClick={() => void refresh()}
        >
          <RefreshCw className="ic h-3.5 w-3.5" aria-hidden="true" />
        </Button>
      }
      footer={
        <>
          {!allReady ? (
            <Button onClick={finish}>{t("desktop.permissions.later")}</Button>
          ) : null}
          <Button variant="primary" onClick={finish}>
            {t("desktop.permissions.done")}
          </Button>
        </>
      }
    >
      <div className="flex flex-col gap-3.5">
        <div className="flex flex-col gap-1.5">
          <div className="flex items-center justify-between text-small text-ink-3">
            <span>{allReady ? t("desktop.permissions.allReady") : t("desktop.permissions.progress", { ready, total })}</span>
            <span className="font-mono text-mini tabular-nums text-ink-2">{percent}%</span>
          </div>
          <div className="h-1.5 overflow-hidden rounded-full bg-surface-3">
            <div
              className="h-full rounded-full bg-brand-500 transition-[width] duration-300 ease-out"
              style={{ width: `${percent}%` }}
            />
          </div>
        </div>

        <DesktopPermissionsPanel snapshot={snapshot} onSnapshot={setSnapshot} active={open} />
      </div>
    </Modal>
  );
}
