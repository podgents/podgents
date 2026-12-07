import type { ReactNode } from "react";
import { Bell, Moon, Plus, Search, Sun } from "lucide-react";

import { LogoMark } from "@/components/brand/Logo";
import { DEFAULT_NAV } from "@/components/shell/nav";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { usePreferences } from "@/providers/preferences";

export type LiveDemoSurface = "console" | "topics" | "apps" | "monitoring" | "groups" | "agents";

interface LiveWorkspaceFrameProps {
  activeNav: LiveDemoSurface;
  crumbs?: string[];
  showHeader?: boolean;
  onSelectNav?: (nav: LiveDemoSurface) => void;
  supportedNavs?: readonly LiveDemoSurface[];
  children: ReactNode;
  className?: string;
}

const DEFAULT_CLICKABLE_NAVS: readonly LiveDemoSurface[] = ["console", "topics", "apps", "monitoring"];

/**
 * 1:1 PodGents application shell used by live vector product demos on the official website.
 * Renders the exact 56px icon sidebar from DEFAULT_NAV and the optional h-12 breadcrumb header.
 */
export function LiveWorkspaceFrame({
  activeNav,
  crumbs = [],
  showHeader = true,
  onSelectNav,
  supportedNavs = DEFAULT_CLICKABLE_NAVS,
  children,
  className,
}: LiveWorkspaceFrameProps) {
  const { locale } = useI18n();
  const { resolvedTheme } = usePreferences();
  const zh = locale === "zh-CN";
  const clickableSet = new Set<string>(supportedNavs);

  return (
    <div
      className={cn(
        "flex h-[640px] w-full overflow-hidden rounded-2xl border border-line bg-bg text-ink shadow-lg desk:h-[700px]",
        className,
      )}
    >
      {/* Left icon rail matching AppSidebar */}
      <aside
        aria-label={zh ? "工作空间导航预览" : "Workspace navigation preview"}
        className="hidden w-[56px] flex-none flex-col items-center border-r border-line bg-surface py-3 desk:flex"
      >
        <div className="mb-3 flex size-9 items-center justify-center rounded-[10px] border border-line bg-surface-2">
          <LogoMark className="size-5" />
        </div>

        <nav className="flex flex-1 flex-col items-center gap-1 overflow-hidden">
          {DEFAULT_NAV.map((item) => {
            const isActive = item.key === activeNav;
            const canClick = Boolean(onSelectNav && clickableSet.has(item.key));
            return (
              <button
                key={item.key}
                type="button"
                disabled={!canClick}
                onClick={canClick ? () => onSelectNav?.(item.key as LiveDemoSurface) : undefined}
                aria-label={item.key}
                className={cn(
                  "flex size-9 items-center justify-center rounded-[10px] border transition-colors duration-150",
                  isActive
                    ? "border-terra-200 bg-terra-50 text-terra"
                    : "border-transparent text-ink-3",
                  canClick && !isActive && "cursor-pointer hover:bg-surface-3 hover:text-ink",
                  !canClick && "cursor-default opacity-80",
                )}
              >
                <span className="[&_svg]:size-[17px]">{item.icon}</span>
              </button>
            );
          })}
        </nav>

        <div className="mt-2 flex flex-col items-center gap-2 border-t border-line-soft pt-2.5">
          <span className="flex size-7 items-center justify-center rounded-pill bg-surface-3 text-micro font-semibold text-ink-2">
            {zh ? "陈" : "A"}
          </span>
          <span className="text-ink-3" aria-hidden="true">
            {resolvedTheme === "dark" ? <Moon className="size-3.5" /> : <Sun className="size-3.5" />}
          </span>
          <span className="font-mono text-[10px] font-medium text-ink-3">{zh ? "EN" : "中"}</span>
        </div>
      </aside>

      {/* Main workspace column */}
      <div className="flex min-w-0 flex-1 flex-col overflow-hidden bg-bg">
        {showHeader ? (
          <header className="flex h-12 flex-none items-center gap-2 border-b border-line bg-surface px-4">
            <div className="flex min-w-0 items-center gap-1.5 text-small">
              {crumbs.map((crumb, idx) => {
                const isLast = idx === crumbs.length - 1;
                return (
                  <span key={`${crumb}-${idx}`} className="flex min-w-0 items-center gap-1.5">
                    {idx > 0 ? <span className="text-ink-4">/</span> : null}
                    <span className={cn("truncate", isLast ? "font-semibold text-ink" : "text-ink-3")}>
                      {crumb}
                    </span>
                  </span>
                );
              })}
            </div>

            <span className="flex-1" />

            <div className="hidden h-7 items-center gap-2 rounded-lg border border-line bg-surface-2 px-2.5 text-tiny text-ink-3 sm:flex">
              <Search className="size-3.5" aria-hidden="true" />
              <span>{zh ? "搜索与命令" : "Search and commands"}</span>
              <kbd className="rounded-xs border border-line bg-surface px-1 font-mono text-[10px] text-ink-4">
                ⌘K
              </kbd>
            </div>

            <span className="flex size-7 items-center justify-center rounded-lg text-ink-3" aria-hidden="true">
              <Bell className="size-3.5" />
            </span>

            <span className="inline-flex h-7 items-center gap-1 rounded-pill border border-line bg-surface-2 px-2.5 text-tiny font-medium text-ink">
              <Plus className="size-3.5 text-brand-500" aria-hidden="true" />
              <span className="hidden sm:inline">{zh ? "新话题" : "New topic"}</span>
            </span>
          </header>
        ) : null}

        <div className="relative min-h-0 flex-1 overflow-hidden">{children}</div>
      </div>
    </div>
  );
}
