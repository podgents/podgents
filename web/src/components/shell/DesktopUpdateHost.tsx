import { useEffect, useRef, useState } from "react";
import { Check } from "lucide-react";

import { DEFAULT_DESKTOP_DOWNLOAD_URL } from "@/components/site/SiteChrome";
import { Markdown } from "@/components/topics/Markdown";
import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { Button } from "@/components/ui/button";
import { Modal } from "@/components/ui/modal";
import { useToast } from "@/components/ui/toast";
import { desktopBridge, type AppUpdateState } from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";

/**
 * In-app update surface for the desktop shell: version and release notes, download progress,
 * and the restart prompt. It also routes the native Settings menu item to the web settings page.
 */
export function DesktopUpdateHost() {
  const { t } = useI18n();
  const { toast } = useToast();
  const desktop = desktopBridge();
  const updates = desktop?.updates;
  const [state, setState] = useState<AppUpdateState | null>(null);
  const [open, setOpen] = useState(false);
  const dismissedReady = useRef<string | null>(null);
  const openedRequest = useRef<number | null>(null);

  useEffect(() => {
    const unsubscribe = desktop?.onOpenSettings?.(() => navigate("settings/desktop"));
    return () => unsubscribe?.();
  }, [desktop]);

  useEffect(() => {
    if (!updates) return;
    let active = true;

    const apply = (next: AppUpdateState) => {
      if (!active) return;
      setState(next);
      const opensRequest = next.manual && openedRequest.current !== next.requestId;
      if (next.phase === "downloaded") {
        if (opensRequest || dismissedReady.current !== next.version) {
          if (next.manual) openedRequest.current = next.requestId;
          setOpen(true);
        }
        return;
      }
      if ((next.phase === "available" || next.phase === "downloading") && opensRequest) {
        openedRequest.current = next.requestId;
        setOpen(true);
        return;
      }
      if (next.phase === "not-available") {
        setOpen(false);
        if (next.manual) toast({ message: t("desktop.update.upToDate") });
        return;
      }
      if (next.phase === "unsupported") {
        setOpen(false);
        if (next.manual) toast({ message: t("desktop.update.unsupported") });
        return;
      }
      if (next.phase === "error") {
        // A failure has a reason, and a bare "update failed" toast leaves the user with nothing
        // to act on, so a manual check opens the panel that shows it.
        if (next.manual) {
          openedRequest.current = next.requestId;
          setOpen(true);
        }
      }
    };

    const unsubscribeState = updates.onState(apply);
    void updates.state().then((initial) => {
      if (!active) return;
      setState(initial);
      if (
        initial.phase === "downloaded" ||
        (initial.manual && (initial.phase === "available" || initial.phase === "downloading"))
      ) {
        openedRequest.current = initial.requestId;
        setOpen(true);
      }
    });

    return () => {
      active = false;
      unsubscribeState();
    };
  }, [updates, t, toast]);

  if (!updates || !state) return null;

  const version = state.version ?? state.currentVersion;
  const percent = Math.max(0, Math.min(100, Math.round(state.percent ?? 0)));
  /** An unsigned macOS build updates via a release-feed script or a local checkout rebuild. */
  const scriptInstall = state.install === "script";
  const isRebuild = isRebuildState(state);
  /** True when the desktop shell can run the update script in the background. */
  const backgroundBuild = scriptInstall && state.canApply === true;
  const localUpdateCommand =
    state.updateCommand ?? (isRebuild ? buildLocalUpdateCommand() : buildReleaseInstallCommand(state.version));
  const close = () => {
    if (state.phase === "downloaded" && state.version) dismissedReady.current = state.version;
    setOpen(false);
  };
  const copyCommand = async () => {
    try {
      await navigator.clipboard?.writeText(localUpdateCommand);
      toast({ message: t("desktop.update.copied") });
    } catch {
      /* Clipboard access can fail in restricted environments; command remains selectable. */
    }
  };
  const retry = () => {
    if (backgroundBuild) void updates.apply?.();
    else if (state.version) void updates.download();
    else void updates.check();
  };

  return (
    <Modal
      open={open}
      onClose={close}
      title={titleFor(state, t)}
      description={state.version ? `v${state.version}` : `v${state.currentVersion}`}
      footer={
        state.phase === "available" ? (
          scriptInstall ? (
            backgroundBuild ? (
              <>
                <Button onClick={close}>{t("desktop.update.later")}</Button>
                <Button variant="primary" onClick={() => void updates.apply?.()}>
                  {t("desktop.update.apply")}
                </Button>
              </>
            ) : (
              <>
                <Button onClick={close}>{t("desktop.update.close")}</Button>
                <Button variant="primary" onClick={() => void copyCommand()}>
                  {t("desktop.update.copyCommand")}
                </Button>
              </>
            )
          ) : (
            <>
              <Button onClick={close}>{t("desktop.update.later")}</Button>
              <Button variant="primary" onClick={() => void updates.download()}>
                {t("desktop.update.download")}
              </Button>
            </>
          )
        ) : state.phase === "downloading" ? (
          <Button onClick={close}>{t("desktop.update.background")}</Button>
        ) : state.phase === "downloaded" ? (
          <>
            <Button onClick={close}>{t("desktop.update.later")}</Button>
            <Button variant="primary" onClick={() => void updates.install()}>
              {t("desktop.update.install")}
            </Button>
          </>
        ) : state.phase === "applying" ? (
          state.step === "install" ? null : (
            <Button onClick={() => void updates.cancel?.()}>{t("desktop.update.cancel")}</Button>
          )
        ) : state.phase === "applied" ? (
          <Button onClick={close}>{t("desktop.update.close")}</Button>
        ) : state.phase === "error" ? (
          <>
            <Button onClick={close}>{t("desktop.update.close")}</Button>
            {backgroundBuild ? (
              <Button onClick={() => void copyCommand()}>{t("desktop.update.copyCommand")}</Button>
            ) : null}
            <Button variant="primary" onClick={retry}>
              {t("desktop.update.retry")}
            </Button>
          </>
        ) : state.phase === "checking" ? (
          <Button onClick={close}>{t("desktop.update.close")}</Button>
        ) : null
      }
    >
      <div key={state.phase} className="flex animate-rise flex-col gap-3.5">
      {state.phase === "available" ? (
        <>
          <div className="text-small text-ink-3">
            v{state.currentVersion} <span aria-hidden="true">→</span> v{version}
          </div>
          {backgroundBuild ? (
            <p className="m-0 text-small text-ink-2">
              {t(isRebuild ? "desktop.update.localAutoBody" : "desktop.update.scriptInstallAutoBody")}
            </p>
          ) : scriptInstall ? (
            <div className="flex flex-col gap-3">
              <p className="m-0 text-small text-ink-2">
                {t(isRebuild ? "desktop.update.localBody" : "desktop.update.scriptInstallBody")}
              </p>
              <pre className="m-0 overflow-x-auto rounded-[10px] border border-line-soft bg-surface-2 px-3.5 py-2.5 font-mono text-mini leading-relaxed text-ink">
                <code>{localUpdateCommand}</code>
              </pre>
            </div>
          ) : (
            <div className="flex flex-col gap-1.5">
              <b className="text-small font-semibold text-ink">{t("desktop.update.notes")}</b>
              <div className="max-h-[260px] overflow-y-auto rounded-[10px] border border-line-soft bg-surface-2 px-3.5 py-2.5 text-small text-ink-2">
                {state.releaseNotes ? (
                  <Markdown source={state.releaseNotes} variant="doc" />
                ) : (
                  <p className="m-0 py-1">{t("desktop.update.noNotes")}</p>
                )}
              </div>
            </div>
          )}
        </>
      ) : state.phase === "downloading" ? (
        <>
          <div className="flex items-baseline justify-between gap-3 text-mini text-ink-3">
            <span className="font-mono tabular-nums">{transferLabel(state)}</span>
            <span className="font-mono tabular-nums text-ink-2">{percent}%</span>
          </div>
          <div
            role="progressbar"
            aria-label={t("desktop.update.downloading")}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={percent}
            className="h-1.5 overflow-hidden rounded-full bg-surface-3"
          >
            <div
              className="relative h-full overflow-hidden rounded-full bg-brand-500 transition-[width] duration-500 ease-out"
              style={{ width: `${percent}%` }}
            >
              <span className="absolute inset-0 animate-shimmer bg-[linear-gradient(90deg,transparent,rgba(255,255,255,0.45),transparent)] bg-[length:200%_100%]" />
            </div>
          </div>
        </>
      ) : state.phase === "downloaded" ? (
        <div className="flex items-start gap-3">
          <span className="grid size-9 flex-none animate-pop place-items-center rounded-full bg-sage-100 text-brand-500">
            <Check className="ic" aria-hidden="true" />
          </span>
          <div className="flex min-w-0 flex-col gap-1 pt-0.5">
            <span className="text-small text-ink-2">{t("desktop.update.readyBody")}</span>
            <span className="text-small text-ink-3">
              v{state.currentVersion} <span aria-hidden="true">→</span> v{version}
            </span>
          </div>
        </div>
      ) : state.phase === "applying" ? (
        <div className="flex flex-col gap-3">
          <div className="flex items-center gap-2 text-small text-ink-2">
            <MosaicSpinner size={14} />
            {t(`desktop.update.step.${state.step ?? (isRebuild ? "pull" : "download")}`)}
          </div>
          <span className="text-small text-ink-3">
            {t(state.step === "install" ? "desktop.update.installHint" : "desktop.update.applyingHint")}
          </span>
        </div>
      ) : state.phase === "applied" ? (
        <div className="flex items-start gap-3">
          <span className="grid size-9 flex-none animate-pop place-items-center rounded-full bg-sage-100 text-brand-500">
            <Check className="ic" aria-hidden="true" />
          </span>
          <div className="flex min-w-0 flex-col gap-1 pt-0.5">
            <span className="text-small text-ink-2">{t("desktop.update.appliedBody")}</span>
            <span className="text-small text-ink-3">
              v{state.currentVersion} <span aria-hidden="true">→</span> v{version}
            </span>
          </div>
        </div>
      ) : state.phase === "checking" ? (
        <div className="flex items-center gap-2 py-1 text-small text-ink-3">
          <MosaicSpinner size={14} />
          {t("settings.desktop.checking")}
        </div>
      ) : state.phase === "error" ? (
        <div className="flex flex-col gap-3">
          <div className="text-small text-ink-2">{t("desktop.update.failed")}</div>
          {state.message ? (
            <div className="flex flex-col gap-1.5">
              <b className="text-small font-semibold text-ink">{t("desktop.update.reason")}</b>
              <pre className="m-0 max-h-[160px] overflow-auto rounded-[10px] border border-line-soft bg-surface-2 px-3.5 py-2.5 font-mono text-mini leading-relaxed text-ink-2">
                <code>{state.message}</code>
              </pre>
            </div>
          ) : null}
          {state.log ? (
            <div className="flex flex-col gap-1.5">
              <b className="text-small font-semibold text-ink">{t("desktop.update.log")}</b>
              <pre className="m-0 max-h-[220px] overflow-auto rounded-[10px] border border-line-soft bg-surface-2 px-3.5 py-2.5 font-mono text-mini leading-relaxed text-ink-2">
                <code>{state.log}</code>
              </pre>
            </div>
          ) : null}
        </div>
      ) : (
        <div className="text-small text-ink-2">{t("desktop.update.failed")}</div>
      )}
      </div>
    </Modal>
  );
}

function transferLabel(state: AppUpdateState): string {
  if (!state.total) return "";
  return `${formatBytes(state.transferred ?? 0)} / ${formatBytes(state.total)}`;
}

function formatBytes(value: number): string {
  if (!Number.isFinite(value) || value <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB"];
  const index = Math.min(units.length - 1, Math.floor(Math.log(value) / Math.log(1024)));
  const size = value / 1024 ** index;
  return `${size >= 10 || index === 0 ? Math.round(size) : size.toFixed(1)} ${units[index]}`;
}

function buildLocalUpdateCommand(): string {
  const origin =
    typeof window !== "undefined" && /^https?:\/\//i.test(window.location.origin)
      ? window.location.origin.replace(/\/+$/, "")
      : "";
  const prefix = origin ? `PODGENTS_DESKTOP_SERVER_URL=${origin} ` : "";
  return `${prefix}./scripts/update-desktop.sh`;
}

function buildReleaseInstallCommand(version?: string): string {
  const args = ["--feed", DEFAULT_DESKTOP_DOWNLOAD_URL];
  if (version?.trim()) {
    args.push("--version", version.trim());
  }
  return `curl -fsSL ${DEFAULT_DESKTOP_DOWNLOAD_URL}/install-desktop.sh | bash -s -- ${args.join(" ")}`;
}

function isRebuildState(state: AppUpdateState): boolean {
  if (state.scriptKind === "rebuild") return true;
  if (state.scriptKind === "install") return false;
  return state.step === "pull" || state.step === "deps" || state.step === "build";
}

function titleFor(state: AppUpdateState, t: (key: string) => string): string {
  switch (state.phase) {
    case "available":
      return t("desktop.update.available");
    case "applying":
      return t(isRebuildState(state) ? "desktop.update.applying" : "desktop.update.installing");
    case "applied":
      return t("desktop.update.applied");
    case "downloading":
      return t("desktop.update.downloading");
    case "downloaded":
      return t("desktop.update.ready");
    case "error":
      return t("desktop.update.failed");
    case "checking":
      return t("desktop.update.title");
    default:
      return t("desktop.update.title");
  }
}
