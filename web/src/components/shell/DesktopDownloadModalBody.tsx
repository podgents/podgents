import { useCallback, useEffect, useMemo, useState } from "react";
import { Check, ChevronDown, Copy, Download, RefreshCw, Terminal } from "lucide-react";

async function copyTextToClipboard(text: string): Promise<boolean> {
  try {
    if (navigator.clipboard?.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    /* Fall through to textarea copy fallback */
  }
  try {
    const textarea = document.createElement("textarea");
    textarea.value = text;
    textarea.setAttribute("readonly", "");
    textarea.style.position = "fixed";
    textarea.style.opacity = "0";
    document.body.appendChild(textarea);
    textarea.select();
    const ok = document.execCommand("copy");
    document.body.removeChild(textarea);
    return ok;
  } catch {
    return false;
  }
}
import { Button } from "@/components/ui/button";
import {
  CodeBlock,
  CodeBlockActions,
  CodeBlockContent,
  CodeBlockHeader,
  CodeBlockTitle,
} from "@/components/ui/code-block";
import { Modal } from "@/components/ui/modal";
import { useToast } from "@/components/ui/toast";
import { cn } from "@/lib/cn";
import {
  detectSystemAsync,
  detectSystemSync,
  pickRecommendedPackage,
  type DetectedSystem,
} from "@/lib/desktopPlatform";
import {
  DEFAULT_MACOS_INSTALL_COMMAND,
  fetchDesktopRelease,
  formatPackageSize,
  type DesktopPackage,
  type DesktopPlatform,
  type DesktopRelease,
} from "@/lib/desktopRelease";
import { useI18n } from "@/lib/i18n";

export interface DesktopDownloadModalProps {
  open: boolean;
  onClose: () => void;
  baseUrl?: string;
  downloadUrl?: string | null;
  /** Optional override for tests or previews. */
  detectedSystem?: DetectedSystem;
}

/**
 * Modal for downloading the latest PodGents desktop client directly without redirecting to GitHub Releases.
 * Auto-detects the host OS to highlight the matching package and shows the local CLI command when macOS has no package.
 */
export function DesktopDownloadModal({
  open,
  onClose,
  baseUrl = "",
  downloadUrl,
  detectedSystem,
}: DesktopDownloadModalProps) {
  const { t } = useI18n();
  const { toast } = useToast();

  const [system, setSystem] = useState<DetectedSystem>(() => detectedSystem ?? detectSystemSync());
  const [release, setRelease] = useState<DesktopRelease | null>(null);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);
  const [macExpanded, setMacExpanded] = useState(false);
  const [reloadSeq, setReloadSeq] = useState(0);

  useEffect(() => {
    if (detectedSystem) {
      setSystem(detectedSystem);
      return;
    }
    if (!open) return;
    let active = true;
    void detectSystemAsync().then((next) => {
      if (active) setSystem(next);
    });
    return () => {
      active = false;
    };
  }, [detectedSystem, open]);

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    setLoading(true);
    setFailed(false);
    fetchDesktopRelease({
      baseUrl,
      downloadUrl,
      signal: controller.signal,
      force: reloadSeq > 0,
    })
      .then((data) => {
        setRelease(data);
        setLoading(false);
      })
      .catch((error) => {
        if (controller.signal.aborted) return;
        void error;
        setFailed(true);
        setLoading(false);
      });
    return () => controller.abort();
  }, [open, baseUrl, downloadUrl, reloadSeq]);

  const packages = release?.packages ?? [];
  const hasMacPackage = useMemo(() => packages.some((pkg) => pkg.platform === "macos"), [packages]);
  const macCommand = release?.macos_command || DEFAULT_MACOS_INSTALL_COMMAND;

  const recommendedPkg = useMemo(
    () => pickRecommendedPackage(packages, system),
    [packages, system],
  );
  const isCustomLinkOnly = release?.source === "custom" && Boolean(release.custom_url) && packages.length === 0;
  const recommendMacCommand = system.os === "macos" && !hasMacPackage && !isCustomLinkOnly;

  const otherPackages = useMemo(() => {
    if (!recommendedPkg) return packages;
    return packages.filter(
      (pkg) => !(pkg.platform === recommendedPkg.platform && pkg.arch === recommendedPkg.arch && pkg.filename === recommendedPkg.filename),
    );
  }, [packages, recommendedPkg]);

  const showMacRowInList = !hasMacPackage && !recommendMacCommand && !isCustomLinkOnly;
  const hasRecommendation = Boolean(recommendedPkg || recommendMacCommand);

  const handleDownloadStart = useCallback(
    (pkg: DesktopPackage) => {
      toast({
        message: t("desktop.download.started", { filename: pkg.filename }),
        expression: "happy",
      });
    },
    [t, toast],
  );

  const versionDescription = release?.version ? `v${release.version}` : undefined;

  return (
    <Modal
      open={open}
      onClose={onClose}
      title={t("desktop.download")}
      description={versionDescription}
    >
      {loading && !release ? (
        <DownloadSkeleton />
      ) : failed && !release ? (
        <div className="flex flex-col gap-3">
          {system.os === "macos" ? (
            <MacOSCommandCard
              command={DEFAULT_MACOS_INSTALL_COMMAND}
              recommended
            />
          ) : null}
          <div className="flex items-center justify-between gap-3 rounded-[10px] border border-line-soft bg-surface-2 px-3.5 py-3">
            <span className="text-small text-ink-2">{t("desktop.download.unavailable")}</span>
            <Button
              size="sm"
              variant="outline"
              onClick={() => setReloadSeq((seq) => seq + 1)}
            >
              <RefreshCw className="size-3.5" aria-hidden="true" />
              {t("desktop.download.retry")}
            </Button>
          </div>
        </div>
      ) : isCustomLinkOnly && release?.custom_url ? (
        <div className="flex items-center justify-between gap-3 rounded-[12px] border border-brand-400/50 bg-surface-2 p-4">
          <div className="flex min-w-0 items-center gap-3">
            <span className="grid size-10 shrink-0 place-items-center rounded-[10px] border border-line bg-surface text-ink">
              <PlatformIcon platform={system.os === "unknown" ? "linux" : system.os} className="size-5" />
            </span>
            <div className="min-w-0">
              <div className="truncate text-body-lg font-semibold text-ink">PodGents Desktop</div>
              <div className="truncate text-tiny text-ink-3">{release.custom_url}</div>
            </div>
          </div>
          <Button variant="primary" size="default" asChild className="shrink-0">
            <a href={release.custom_url} target="_blank" rel="noopener noreferrer">
              <Download className="size-4" aria-hidden="true" />
              {t("desktop.download.action")}
            </a>
          </Button>
        </div>
      ) : (
        <div className="flex flex-col gap-4">
          {/* Auto-detected platform recommendation */}
          {recommendedPkg ? (
            <RecommendedPackageCard
              pkg={recommendedPkg}
              onDownload={handleDownloadStart}
            />
          ) : recommendMacCommand ? (
            <MacOSCommandCard command={macCommand} recommended />
          ) : null}

          {/* All other platforms */}
          {otherPackages.length > 0 || showMacRowInList ? (
            <div className="flex flex-col gap-2">
              {hasRecommendation ? (
                <div className="px-0.5 text-micro font-medium uppercase tracking-wider text-ink-4">
                  {t("desktop.download.otherPlatforms")}
                </div>
              ) : null}

              <div className="flex flex-col gap-1.5" role="list">
                {otherPackages.map((pkg) => (
                  <PackageRow
                    key={`${pkg.platform}-${pkg.arch}-${pkg.filename}`}
                    pkg={pkg}
                    onDownload={handleDownloadStart}
                  />
                ))}

                {showMacRowInList ? (
                  <div role="listitem" className="flex flex-col gap-2">
                    <button
                      type="button"
                      onClick={() => setMacExpanded((prev) => !prev)}
                      aria-expanded={macExpanded}
                      className={cn(
                        "group flex w-full items-center gap-3 rounded-[10px] border border-line-soft bg-surface px-3.5 py-2.5 text-left transition-colors",
                        "hover:border-brand-400/60 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring",
                        macExpanded && "border-brand-400/50 bg-surface-2",
                      )}
                    >
                      <span className="grid size-8 shrink-0 place-items-center rounded-[8px] border border-line-soft bg-surface-2 text-ink-2 transition-colors group-hover:text-ink">
                        <PlatformIcon platform="macos" className="size-4" />
                      </span>
                      <span className="flex min-w-0 flex-1 items-center gap-2">
                        <span className="truncate text-body font-medium text-ink">macOS</span>
                        <span className="rounded-pill bg-surface-3 px-2 py-0.5 font-mono text-micro text-ink-3">
                          Apple Silicon
                        </span>
                      </span>
                      <span className="inline-flex shrink-0 items-center gap-1.5 text-tiny text-ink-3">
                        <Terminal className="size-3.5" aria-hidden="true" />
                        <span>{t("desktop.download.cli")}</span>
                        <ChevronDown
                          className={cn("size-3.5 transition-transform duration-150", macExpanded && "rotate-180")}
                          aria-hidden="true"
                        />
                      </span>
                    </button>

                    {macExpanded ? (
                      <CommandBlock command={macCommand} />
                    ) : null}
                  </div>
                ) : null}
              </div>
            </div>
          ) : null}
        </div>
      )}
    </Modal>
  );
}

function RecommendedPackageCard({
  pkg,
  onDownload,
}: {
  pkg: DesktopPackage;
  onDownload: (pkg: DesktopPackage) => void;
}) {
  const { t } = useI18n();
  const sizeLabel = formatPackageSize(pkg.size);
  const spec = [archLabel(pkg.platform, pkg.arch), formatLabel(pkg.format), sizeLabel].filter(Boolean).join(" · ");

  return (
    <a
      data-testid="desktop-download-recommended"
      href={pkg.download_url}
      download={pkg.filename}
      onClick={() => onDownload(pkg)}
      className={cn(
        "group flex flex-wrap items-center justify-between gap-3 rounded-[12px] border border-brand-500/35 bg-surface-2 p-4 text-left no-underline transition-colors",
        "hover:border-brand-500/70 hover:bg-surface-3/60 focus-visible:outline-none focus-visible:shadow-ring",
      )}
    >
      <div className="flex min-w-0 items-center gap-3">
        <span className="grid size-10 shrink-0 place-items-center rounded-[10px] border border-line bg-surface text-ink">
          <PlatformIcon platform={pkg.platform} className="size-5" />
        </span>
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <span className="truncate text-body-lg font-semibold text-ink">{platformLabel(pkg.platform)}</span>
            <span className="rounded-pill border border-brand-500/20 bg-brand-500/12 px-2 py-0.5 text-micro font-medium text-brand-600 dark:bg-brand-500/20">
              {t("desktop.download.recommended")}
            </span>
          </div>
          <div className="mt-0.5 truncate font-mono text-tiny text-ink-3">{spec}</div>
        </div>
      </div>

      <span className="inline-flex h-9 shrink-0 items-center gap-1.5 rounded-[10px] bg-brand-solid px-3.5 text-body font-medium text-on-brand transition-colors group-hover:bg-brand-solid-hover">
        <Download className="size-4" aria-hidden="true" />
        {t("desktop.download.action")}
      </span>
    </a>
  );
}

function PackageRow({
  pkg,
  onDownload,
}: {
  pkg: DesktopPackage;
  onDownload: (pkg: DesktopPackage) => void;
}) {
  const sizeLabel = formatPackageSize(pkg.size);
  const meta = [formatLabel(pkg.format), sizeLabel].filter(Boolean).join(" · ");

  return (
    <div role="listitem">
      <a
        href={pkg.download_url}
        download={pkg.filename}
        onClick={() => onDownload(pkg)}
        className={cn(
          "group flex items-center gap-3 rounded-[10px] border border-line-soft bg-surface px-3.5 py-2.5 text-left no-underline transition-colors",
          "hover:border-brand-400/60 hover:bg-surface-2 focus-visible:outline-none focus-visible:shadow-ring",
        )}
      >
        <span className="grid size-8 shrink-0 place-items-center rounded-[8px] border border-line-soft bg-surface-2 text-ink-2 transition-colors group-hover:text-ink">
          <PlatformIcon platform={pkg.platform} className="size-4" />
        </span>
        <span className="flex min-w-0 flex-1 items-center gap-2">
          <span className="truncate text-body font-medium text-ink">{platformLabel(pkg.platform)}</span>
          <span className="rounded-pill bg-surface-3 px-2 py-0.5 font-mono text-micro text-ink-3">
            {archLabel(pkg.platform, pkg.arch)}
          </span>
        </span>
        <span className="flex shrink-0 items-center gap-2 font-mono text-tiny text-ink-3">
          <span>{meta}</span>
          <Download
            className="size-3.5 text-ink-4 transition-colors group-hover:text-brand-500"
            aria-hidden="true"
          />
        </span>
      </a>
    </div>
  );
}

function MacOSCommandCard({ command, recommended }: { command: string; recommended?: boolean }) {
  const { t } = useI18n();
  return (
    <div
      data-testid="desktop-download-macos-cli"
      className="flex flex-col gap-3 rounded-[12px] border border-brand-500/35 bg-surface-2 p-4"
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-3">
          <span className="grid size-10 shrink-0 place-items-center rounded-[10px] border border-line bg-surface text-ink">
            <PlatformIcon platform="macos" className="size-5" />
          </span>
          <div className="flex items-center gap-2">
            <span className="text-body-lg font-semibold text-ink">macOS</span>
            {recommended ? (
              <span className="rounded-pill border border-brand-500/20 bg-brand-500/12 px-2 py-0.5 text-micro font-medium text-brand-600 dark:bg-brand-500/20">
                {t("desktop.download.recommended")}
              </span>
            ) : null}
          </div>
        </div>
        <span className="rounded-pill border border-line-soft bg-surface px-2.5 py-0.5 font-mono text-micro text-ink-3">
          {t("desktop.download.macosRequires")}
        </span>
      </div>

      <CommandBlock command={command} />
    </div>
  );
}

function CommandBlock({ command }: { command: string }) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [copied, setCopied] = useState(false);

  const handleCopy = async () => {
    const ok = await copyTextToClipboard(command);
    if (!ok) return;
    setCopied(true);
    toast({ message: t("desktop.download.copied"), expression: "happy" });
    window.setTimeout(() => setCopied(false), 1800);
  };

  return (
    <CodeBlock className="my-0">
      <CodeBlockHeader>
        <CodeBlockTitle className="flex items-center gap-1.5">
          <Terminal className="size-3.5" aria-hidden="true" />
          Terminal
        </CodeBlockTitle>
        <CodeBlockActions>
          <Button
            type="button"
            variant="ghost"
            size="sm"
            onClick={() => void handleCopy()}
            aria-label={copied ? t("common.copied") : t("common.copy")}
            className="h-6 gap-1 px-2 text-tiny text-code-muted hover:bg-code-head hover:text-code-fg"
          >
            {copied ? <Check className="size-3" aria-hidden="true" /> : <Copy className="size-3" aria-hidden="true" />}
            {copied ? t("common.copied") : t("common.copy")}
          </Button>
        </CodeBlockActions>
      </CodeBlockHeader>
      <CodeBlockContent>{command}</CodeBlockContent>
    </CodeBlock>
  );
}

function DownloadSkeleton() {
  return (
    <div className="flex flex-col gap-3" aria-busy="true">
      <div className="h-[78px] animate-pulse rounded-[12px] border border-line-soft bg-surface-2" />
      <div className="h-[52px] animate-pulse rounded-[10px] border border-line-soft bg-surface-2" />
      <div className="h-[52px] animate-pulse rounded-[10px] border border-line-soft bg-surface-2" />
    </div>
  );
}

function formatLabel(format: string): string {
  if (format.toLowerCase() === "appimage") return "AppImage";
  return format.toUpperCase();
}

function platformLabel(platform: DesktopPlatform): string {
  switch (platform) {
    case "macos":
      return "macOS";
    case "windows":
      return "Windows";
    case "linux":
      return "Linux";
  }
}

function archLabel(platform: DesktopPlatform, arch: DesktopPackage["arch"]): string {
  if (platform === "macos") {
    if (arch === "arm64") return "Apple Silicon";
    if (arch === "universal") return "Universal";
    return "Intel";
  }
  if (arch === "arm64") return "ARM64";
  return platform === "linux" ? "x86_64" : "x64";
}

function PlatformIcon({ platform, className }: { platform: DesktopPlatform; className?: string }) {
  if (platform === "macos") {
    return (
      <svg viewBox="0 0 24 24" className={cn("fill-current", className)} aria-hidden="true">
        <path d="M18.71 19.5c-.83 1.24-1.71 2.45-3.05 2.47-1.34.03-1.77-.79-3.29-.79-1.53 0-2 .77-3.27.82-1.31.05-2.3-1.32-3.14-2.53C4.25 17 2.94 12.45 4.7 9.39c.87-1.52 2.43-2.48 4.12-2.51 1.28-.02 2.5.87 3.29.87.78 0 2.26-1.07 3.8-.91.65.03 2.47.26 3.64 1.98-.09.06-2.17 1.28-2.15 3.81.03 3.02 2.65 4.03 2.68 4.04-.03.07-.42 1.44-1.37 2.83M13 3.5c.73-.83 1.94-1.46 2.94-1.5.13 1.17-.34 2.35-1.04 3.19-.69.85-1.83 1.51-2.95 1.42-.15-1.15.41-2.35 1.05-3.11z" />
      </svg>
    );
  }
  if (platform === "windows") {
    return (
      <svg viewBox="0 0 24 24" className={cn("fill-current", className)} aria-hidden="true">
        <path d="M3 5.55 10.35 4.5v7.1H3V5.55zm0 12.9 7.35 1.05V12.5H3v5.95zm8.25 1.18L21 21v-8.5h-9.75v7.13zm0-15.26V11.6H21V3l-9.75 1.37z" />
      </svg>
    );
  }
  return (
    <svg viewBox="0 0 24 24" className={cn("fill-current", className)} aria-hidden="true">
      <path d="M12 2c-2.6 0-4.3 2.1-4.3 5.2 0 1.4.2 2.5-.5 3.6-.8 1.2-2.2 2.8-2.2 5 0 2.1 1.2 3.6 3.1 4.1-.4.4-.9.7-1.6.9-.4.1-.6.5-.5.8.1.3.4.4.7.4 1.3 0 2.4-.5 3.2-1.1.7.1 1.4.2 2.1.2s1.4-.1 2.1-.2c.8.6 1.9 1.1 3.2 1.1.3 0 .6-.1.7-.4.1-.3-.1-.7-.5-.8-.7-.2-1.2-.5-1.6-.9 1.9-.5 3.1-2 3.1-4.1 0-2.2-1.4-3.8-2.2-5-.7-1.1-.5-2.2-.5-3.6C16.3 4.1 14.6 2 12 2zm-1.6 4.7a.85.85 0 1 1 0 1.7.85.85 0 0 1 0-1.7zm3.2 0a.85.85 0 1 1 0 1.7.85.85 0 0 1 0-1.7zM12 9.2c.9 0 1.7.4 1.7.9 0 .4-.8.9-1.7.9s-1.7-.5-1.7-.9c0-.5.8-.9 1.7-.9zm0 3.3c2.2 0 3.7 1.7 3.7 4 0 1.8-1.4 3-3.7 3s-3.7-1.2-3.7-3c0-2.3 1.5-4 3.7-4z" />
    </svg>
  );
}
