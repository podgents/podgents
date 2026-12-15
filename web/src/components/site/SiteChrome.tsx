import { useState } from "react";
import { ArrowRight, BookOpen, Check, Copy, ExternalLink, Mail, Menu, Moon, Search, Sun } from "lucide-react";

import { LogoMark } from "@/components/brand/Logo";
import { Button } from "@/components/ui/button";
import { Sheet, SheetContent, SheetHeader, SheetTitle, SheetTrigger } from "@/components/ui/sheet";
import { useToast } from "@/components/ui/toast";
import { useLocalePreference } from "@/hooks/useProfilePreference";
import type { Meta } from "@/lib/api";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useDesktopDownloadTrigger } from "@/providers/desktopDownload";
import { usePreferences } from "@/providers/preferences";

export const SITE_DOMAIN = "podgents.com";
export const SITE_URL = "https://podgents.com";
export const SITE_EMAIL = "info@podgents.com";
export const GITHUB_REPO_URL = "https://github.com/podgents/podgents";
export const DEFAULT_DESKTOP_DOWNLOAD_URL = "https://dl.podgents.com/desktop";
export const DEFAULT_ICP_URL = "https://beian.miit.gov.cn/";

export function GitHubIcon({ className }: { className?: string }) {
  return (
    <svg viewBox="0 0 24 24" className={cn("size-4 fill-current", className)} aria-hidden="true">
      <path d="M12 2a10 10 0 0 0-3.2 19.5c.5.1.7-.2.7-.5v-1.7c-2.8.6-3.4-1.3-3.4-1.3-.4-1.2-1.1-1.5-1.1-1.5-.9-.6.1-.6.1-.6 1 .1 1.5 1 1.5 1 .9 1.6 2.4 1.1 3 .9.1-.7.4-1.1.6-1.4-2.2-.3-4.6-1.1-4.6-5a3.9 3.9 0 0 1 1-2.7 3.6 3.6 0 0 1 .1-2.7s.8-.3 2.8 1a9.6 9.6 0 0 1 5 0c1.9-1.3 2.8-1 2.8-1 .5 1.4.2 2.4.1 2.7a3.9 3.9 0 0 1 1 2.7c0 3.9-2.3 4.7-4.6 5 .4.3.7.9.7 1.9V21c0 .3.2.6.7.5A10 10 0 0 0 12 2z" />
    </svg>
  );
}

/** Copies text to the clipboard with a fallback for restricted browser contexts. */
export async function copyTextToClipboard(text: string): Promise<boolean> {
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

/** Inline copy trigger for the official PodGents contact email. */
export function CopyEmailButton({
  email = SITE_EMAIL,
  compact = false,
  className,
}: {
  email?: string;
  compact?: boolean;
  className?: string;
}) {
  const { locale } = useI18n();
  const { toast } = useToast();
  const zh = locale === "zh-CN";
  const [copied, setCopied] = useState(false);

  const handleCopy = async () => {
    const ok = await copyTextToClipboard(email);
    if (!ok) {
      toast({
        message: zh ? "复制失败，请手动复制邮箱地址" : "Unable to copy automatically",
        tone: "error",
      });
      return;
    }
    setCopied(true);
    toast({
      message: zh ? `已复制 ${email}` : `Copied ${email}`,
      expression: "happy",
    });
    window.setTimeout(() => setCopied(false), 1800);
  };

  return (
    <button
      type="button"
      onClick={() => void handleCopy()}
      aria-label={zh ? `复制邮箱 ${email}` : `Copy ${email}`}
      data-testid="copy-email-button"
      className={cn(
        "inline-flex items-center gap-1 rounded-pill border border-line bg-surface px-2 py-0.5 text-micro font-medium text-ink-2 transition-colors hover:border-brand-400 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring",
        compact ? "h-6 px-2" : "h-7 px-2.5",
        copied && "border-ok-line bg-ok-bg text-ok hover:border-ok-line hover:text-ok",
        className,
      )}
    >
      {copied ? <Check className="size-3 shrink-0" aria-hidden="true" /> : <Copy className="size-3 shrink-0" aria-hidden="true" />}
      <span>{copied ? (zh ? "已复制" : "Copied") : zh ? "复制" : "Copy"}</span>
    </button>
  );
}

interface SiteHeaderProps {
  mode: "home" | "docs" | "contact";
  scrolled?: boolean;
  onJumpSection?: (id: string) => void;
  onOpenSearch?: () => void;
  onOpenPlayground?: () => void;
  mobileDocsTrigger?: React.ReactNode;
}

/** Shared sticky navigation bar for the official website and documentation. */
export function SiteHeader({
  mode,
  scrolled = false,
  onJumpSection,
  onOpenSearch,
  onOpenPlayground,
  mobileDocsTrigger,
}: SiteHeaderProps) {
  const { locale } = useI18n();
  const { available, setLocale } = useLocalePreference();
  const { resolvedTheme, setTheme } = usePreferences();
  const session = useSession();
  const [menuOpen, setMenuOpen] = useState(false);

  const zh = locale === "zh-CN";
  const isSignedIn = session.status === "authenticated";
  const nextLocale = available.find((item) => item !== locale) ?? (zh ? "en" : "zh-CN");
  const showBorder = mode === "docs" || mode === "contact" || scrolled;

  function goSection(id: string) {
    setMenuOpen(false);
    if (mode === "home" && onJumpSection) {
      onJumpSection(id);
      return;
    }
    navigate("", { section: id });
  }

  return (
    <header
      className={cn(
        "sticky top-0 z-30 border-b pt-[var(--safe-top)] backdrop-blur-md transition-[border-color,background-color] duration-200",
        showBorder ? "border-line" : "border-transparent",
      )}
      style={{
        backgroundColor: showBorder
          ? "color-mix(in srgb, var(--bg) 92%, transparent)"
          : "color-mix(in srgb, var(--bg) 78%, transparent)",
      }}
    >
      <div className="mx-auto flex h-14 max-w-[1240px] items-center justify-between gap-2 px-3 desk:h-16 desk:gap-3 desk:px-6">
        <div className="flex min-w-0 items-center gap-1.5 desk:gap-2.5">
          {mobileDocsTrigger}
          <button
            type="button"
            onClick={() => navigate("")}
            className="group flex min-w-0 items-center gap-2 rounded-sm focus-visible:outline-none focus-visible:shadow-ring desk:gap-2.5"
          >
            <LogoMark className="size-7 shrink-0 transition-transform duration-200 ease-spring group-hover:scale-105" />
            <span className="truncate text-[16px] font-bold tracking-[-0.02em] text-ink desk:text-[17px]">PodGents</span>
          </button>
          {mode === "docs" ? (
            <span className="hidden items-center gap-1.5 rounded-pill border border-line bg-surface px-2.5 py-0.5 text-tiny font-medium text-ink-3 desk:inline-flex">
              <BookOpen className="size-3 text-brand-500" aria-hidden="true" />
              {zh ? "文档" : "Docs"}
            </span>
          ) : null}
        </div>

        <nav className="hidden items-center gap-0.5 desk:flex" aria-label={zh ? "主导航" : "Primary"}>
          <NavLink onClick={() => goSection("features")}>{zh ? "能力" : "Features"}</NavLink>
          <NavLink onClick={() => goSection("runtimes")}>{zh ? "运行时" : "Runtimes"}</NavLink>
          <NavLink onClick={() => goSection("self-host")}>{zh ? "自部署" : "Self-Host"}</NavLink>
          <NavLink onClick={() => goSection("license")}>{zh ? "许可" : "License"}</NavLink>
          <NavLink onClick={() => goSection("contact")}>{zh ? "联系" : "Contact"}</NavLink>
          <NavLink active={mode === "docs"} onClick={() => navigate("docs")}>
            {zh ? "文档" : "Docs"}
          </NavLink>
        </nav>

        <div className="flex shrink-0 items-center gap-1 desk:gap-2">
          {mode === "docs" && onOpenSearch ? (
            <button
              type="button"
              onClick={onOpenSearch}
              aria-label={zh ? "搜索文档" : "Search docs"}
              className="flex size-8 items-center justify-center gap-2 rounded-pill border border-line-2 bg-surface text-small text-ink-3 transition-colors hover:border-ink-4 hover:text-ink desk:w-auto desk:px-3"
            >
              <Search className="size-3.5" aria-hidden="true" />
              <span className="hidden desk:inline">{zh ? "搜索文档" : "Search docs"}</span>
              <kbd className="hidden text-[10px] desk:inline">⌘K</kbd>
            </button>
          ) : null}

          {mode === "home" && onOpenPlayground ? (
            <button
              type="button"
              onClick={onOpenPlayground}
              aria-label={zh ? "打开快捷命令面板" : "Open command palette"}
              className="hidden h-8 items-center gap-1 rounded-pill border border-line bg-surface px-2.5 font-mono text-[11px] font-medium text-ink-3 transition-colors duration-200 hover:border-brand-400 hover:text-ink desk:inline-flex"
            >
              <span>⌘K</span>
            </button>
          ) : null}

          <a
            href={GITHUB_REPO_URL}
            target="_blank"
            rel="noopener noreferrer"
            aria-label="GitHub"
            className="hidden size-8 items-center justify-center rounded-pill text-ink-2 transition-colors hover:bg-surface-3 hover:text-ink desk:inline-flex"
          >
            <GitHubIcon />
          </a>

          <Button
            variant="ghost"
            size="icon"
            className="rounded-pill"
            aria-label={
              resolvedTheme === "dark"
                ? zh
                  ? "切换浅色模式"
                  : "Switch to light mode"
                : zh
                  ? "切换深色模式"
                  : "Switch to dark mode"
            }
            onClick={() => setTheme(resolvedTheme === "dark" ? "light" : "dark")}
          >
            {resolvedTheme === "dark" ? <Sun className="size-4" /> : <Moon className="size-4" />}
          </Button>

          {available.length > 1 ? (
            <Button
              variant="ghost"
              size="sm"
              className="rounded-pill px-2 font-mono text-tiny text-ink-2 desk:px-2.5"
              onClick={() => void setLocale(nextLocale)}
            >
              {zh ? "EN" : "中文"}
            </Button>
          ) : null}

          {mode === "contact" ? (
            <>
              <Button variant="ghost" size="sm" className="hidden rounded-pill px-3 desk:inline-flex" onClick={() => navigate("")}>
                {zh ? "返回官网" : "Home"}
              </Button>
              <Button variant="primary" size="sm" className="hidden rounded-pill px-3.5 desk:inline-flex" onClick={() => navigate("docs/quickstart")}>
                {zh ? "快速部署" : "Quick Start"}
                <ArrowRight className="size-3.5" aria-hidden="true" />
              </Button>
            </>
          ) : isSignedIn ? (
            <Button variant="primary" size="sm" className="hidden rounded-pill px-3.5 desk:inline-flex" onClick={() => navigate("topics")}>
              {zh ? "进入工作空间" : "Workspace"}
              <ArrowRight className="size-3.5" aria-hidden="true" />
            </Button>
          ) : (
            <>
              <Button variant="ghost" size="sm" className="hidden rounded-pill px-3 desk:inline-flex" onClick={() => navigate("login")}>
                {zh ? "登录" : "Sign in"}
              </Button>
              <Button variant="primary" size="sm" className="hidden rounded-pill px-3.5 desk:inline-flex" onClick={() => navigate("login")}>
                {zh ? "开始使用" : "Get Started"}
              </Button>
            </>
          )}

          <Sheet open={menuOpen} onOpenChange={setMenuOpen}>
            <SheetTrigger asChild>
              <Button variant="ghost" size="icon" className="desk:hidden" aria-label={zh ? "打开菜单" : "Open menu"}>
                <Menu className="size-4" />
              </Button>
            </SheetTrigger>
            <SheetContent side="right" className="w-[min(85vw,280px)] overflow-y-auto bg-surface p-5 pt-[calc(1.25rem+var(--safe-top))] pb-[calc(1.25rem+var(--safe-bottom))]">
              <SheetHeader className="text-left">
                <SheetTitle className="flex items-center gap-2 text-base font-bold text-ink">
                  <LogoMark className="size-5" />
                  PodGents
                </SheetTitle>
              </SheetHeader>
              <div className="mt-6 flex flex-col gap-1">
                <MobileNavItem onClick={() => goSection("features")}>{zh ? "核心能力" : "Features"}</MobileNavItem>
                <MobileNavItem onClick={() => goSection("runtimes")}>{zh ? "30+ 运行时" : "30+ Runtimes"}</MobileNavItem>
                <MobileNavItem onClick={() => goSection("self-host")}>{zh ? "自部署" : "Self-Host"}</MobileNavItem>
                <MobileNavItem onClick={() => goSection("license")}>{zh ? "许可与 FAQ" : "License & FAQ"}</MobileNavItem>
                <MobileNavItem onClick={() => goSection("contact")}>{zh ? "合作与联系" : "Contact"}</MobileNavItem>
                <MobileNavItem
                  onClick={() => {
                    setMenuOpen(false);
                    navigate("docs");
                  }}
                >
                  {zh ? "产品文档" : "Documentation"}
                </MobileNavItem>
                <a
                  href={GITHUB_REPO_URL}
                  target="_blank"
                  rel="noopener noreferrer"
                  className="flex items-center justify-between rounded-sm px-3 py-2.5 text-body font-medium text-ink-2 transition-colors hover:bg-surface-3 hover:text-ink"
                >
                  <span className="flex items-center gap-2">
                    <GitHubIcon />
                    GitHub
                  </span>
                  <ExternalLink className="size-3.5 text-ink-4" aria-hidden="true" />
                </a>
              </div>
              <div className="mt-6 flex flex-col gap-2 border-t border-line pt-5">
                {mode === "contact" ? (
                  <>
                    <Button
                      variant="primary"
                      size="lg"
                      className="w-full rounded-pill"
                      onClick={() => {
                        setMenuOpen(false);
                        navigate("docs/quickstart");
                      }}
                    >
                      {zh ? "快速部署" : "Quick Start"}
                    </Button>
                    <Button
                      variant="outline"
                      size="lg"
                      className="w-full rounded-pill"
                      onClick={() => {
                        setMenuOpen(false);
                        navigate("");
                      }}
                    >
                      {zh ? "返回官网" : "Home"}
                    </Button>
                  </>
                ) : isSignedIn ? (
                  <Button
                    variant="primary"
                    size="lg"
                    className="w-full rounded-pill"
                    onClick={() => {
                      setMenuOpen(false);
                      navigate("topics");
                    }}
                  >
                    {zh ? "进入工作空间" : "Open Workspace"}
                    <ArrowRight className="size-4" aria-hidden="true" />
                  </Button>
                ) : (
                  <>
                    <Button
                      variant="primary"
                      size="lg"
                      className="w-full rounded-pill"
                      onClick={() => {
                        setMenuOpen(false);
                        navigate("login");
                      }}
                    >
                      {zh ? "开始使用" : "Get Started"}
                    </Button>
                    <Button
                      variant="outline"
                      size="lg"
                      className="w-full rounded-pill"
                      onClick={() => {
                        setMenuOpen(false);
                        navigate("docs/quickstart");
                      }}
                    >
                      {zh ? "快速部署" : "Quick Start"}
                    </Button>
                  </>
                )}
              </div>
            </SheetContent>
          </Sheet>
        </div>
      </div>
    </header>
  );
}

function NavLink({
  children,
  active,
  onClick,
}: {
  children: React.ReactNode;
  active?: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={cn(
        "rounded-pill px-3.5 py-1.5 text-body font-medium transition-colors",
        active ? "bg-surface-3 text-ink" : "text-ink-2 hover:bg-surface-3 hover:text-ink",
      )}
    >
      {children}
    </button>
  );
}

function MobileNavItem({ children, onClick }: { children: React.ReactNode; onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="flex w-full items-center rounded-sm px-3 py-2.5 text-left text-body font-medium text-ink-2 transition-colors hover:bg-surface-3 hover:text-ink"
    >
      {children}
    </button>
  );
}

/** Shared website footer featuring product links, copyable contact email, and optional ICP filing. */
export function SiteFooter({
  meta,
  onJumpContact,
  onOpenDownload,
}: {
  meta?: Meta | null;
  onJumpContact?: () => void;
  onOpenDownload?: () => void;
}) {
  const { locale, t } = useI18n();
  const zh = locale === "zh-CN";
  const icpNumber = meta?.icp_number?.trim() || "";
  const icpUrl = meta?.icp_url?.trim() || DEFAULT_ICP_URL;
  const { openDownload, fallbackModal } = useDesktopDownloadTrigger({
    downloadUrl: meta ? meta.desktop_download_url : DEFAULT_DESKTOP_DOWNLOAD_URL,
  });
  const handleDesktopDownload = onOpenDownload ?? openDownload;

  function handleContactClick() {
    if (onJumpContact) {
      onJumpContact();
      return;
    }
    const el = document.getElementById("contact");
    if (el) {
      el.scrollIntoView({ behavior: "smooth", block: "start" });
      return;
    }
    navigate("", { section: "contact" });
  }

  return (
    <footer className="border-t border-line bg-surface-2">
      <div className="mx-auto max-w-[1240px] px-4 py-14 desk:px-6 desk:py-16">
        <div className="grid gap-10 desk:grid-cols-[1.45fr_1fr_1fr_1fr]">
          <div className="flex flex-col gap-3">
            <button
              type="button"
              onClick={() => navigate("")}
              className="flex w-fit items-center gap-2.5 text-left"
            >
              <LogoMark className="size-7" />
              <span className="text-[17px] font-bold tracking-[-0.02em] text-ink">PodGents</span>
            </button>
            <p className="m-0 max-w-[290px] text-body text-ink-3">
              {t("app.tagline")}
            </p>
            <div className="mt-1 flex flex-wrap items-center gap-2 text-small text-ink-2">
              <a
                href={`mailto:${SITE_EMAIL}`}
                className="inline-flex items-center gap-1.5 font-mono text-tiny transition-colors hover:text-ink"
              >
                <Mail className="size-3.5 text-brand-500" aria-hidden="true" />
                {SITE_EMAIL}
              </a>
              <CopyEmailButton compact />
            </div>
          </div>

          <FooterCol title={zh ? "产品" : "Product"}>
            <FooterButton onClick={() => navigate("login")}>{zh ? "进入工作空间" : "Workspace"}</FooterButton>
            <FooterButton onClick={handleDesktopDownload}>{zh ? "桌面客户端" : "Desktop App"}</FooterButton>
            <FooterExternal href={`${GITHUB_REPO_URL}/releases`}>{zh ? "版本发布" : "Releases"}</FooterExternal>
            <FooterButton onClick={() => navigate("docs/self-hosting")}>{zh ? "自部署指南" : "Self-Hosting"}</FooterButton>
          </FooterCol>

          <FooterCol title={zh ? "文档" : "Documentation"}>
            <FooterButton onClick={() => navigate("docs/quickstart")}>{zh ? "快速开始" : "Quick Start"}</FooterButton>
            <FooterButton onClick={() => navigate("docs/topics")}>{zh ? "多 Agent 协作" : "Multi-Agent Topics"}</FooterButton>
            <FooterButton onClick={() => navigate("docs/runtimes")}>{zh ? "Agent 运行时" : "Agent Runtimes"}</FooterButton>
            <FooterButton onClick={() => navigate("docs/delivery")}>{zh ? "构建与多集群发布" : "Kubernetes Delivery"}</FooterButton>
            <FooterButton onClick={() => navigate("docs/configuration")}>{zh ? "配置参考" : "Configuration"}</FooterButton>
          </FooterCol>

          <FooterCol title={zh ? "源码与联系" : "Source & Contact"}>
            <FooterExternal href={GITHUB_REPO_URL}>GitHub</FooterExternal>
            <FooterExternal href={`${GITHUB_REPO_URL}/issues`}>Issues</FooterExternal>
            <FooterExternal href={`${GITHUB_REPO_URL}/blob/main/LICENSE`}>PodGents License (Source-Available)</FooterExternal>
            <FooterButton onClick={() => navigate("docs/licensing")}>{zh ? "许可协议与 FAQ" : "Licensing & FAQ"}</FooterButton>
            <FooterButton onClick={() => navigate("docs/third-party-notices")}>{zh ? "第三方组件声明" : "Third-Party Notices"}</FooterButton>
            <FooterButton onClick={handleContactClick}>{zh ? "合作与联系" : "Contact & Partnerships"}</FooterButton>
          </FooterCol>
        </div>

        <div className="mt-10 flex flex-col items-start justify-between gap-3 border-t border-line pt-6 text-tiny text-ink-3 desk:flex-row desk:items-center">
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <span>© {new Date().getFullYear()} PodGents</span>
            <span aria-hidden="true" className="text-ink-4">·</span>
            <span>PodGents License (Apache-2.0 + Additional Conditions)</span>
          </div>

          <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
            {icpNumber ? (
              <a
                href={icpUrl}
                target="_blank"
                rel="noopener noreferrer"
                data-testid="site-icp-link"
                className="transition-colors hover:text-ink hover:underline"
              >
                {icpNumber}
              </a>
            ) : null}
          </div>
        </div>
      </div>
      {onOpenDownload ? null : fallbackModal}
    </footer>
  );
}

function FooterCol({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-2.5">
      <h3 className="m-0 text-small font-semibold text-ink">{title}</h3>
      <div className="flex flex-col items-start gap-2">{children}</div>
    </div>
  );
}

function FooterButton({ children, onClick }: { children: React.ReactNode; onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className="text-body text-ink-3 transition-colors hover:text-ink"
    >
      {children}
    </button>
  );
}

function FooterExternal({ children, href }: { children: React.ReactNode; href: string }) {
  return (
    <a
      href={href}
      target="_blank"
      rel="noopener noreferrer"
      className="text-body text-ink-3 transition-colors hover:text-ink"
    >
      {children}
    </a>
  );
}
