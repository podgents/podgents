import { useState } from "react";
import { Activity, Columns3, LayoutGrid, MessageSquare, Rocket } from "lucide-react";

import { LiveConsoleDemo } from "@/components/site/LiveConsoleDemo";
import { LiveAutoOpsDemo, LiveDeliveryDemo } from "@/components/site/LiveDeliveryOpsDemo";
import { LiveTopicsDemo } from "@/components/site/LiveTopicsDemo";
import type { LiveDemoSurface } from "@/components/site/LiveWorkspaceChrome";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

type HeroChapterId = "console" | "topics-cards" | "topics-split" | "delivery" | "autoops";

interface HeroChapter {
  id: HeroChapterId;
  index: string;
  label: string;
  icon: React.ReactNode;
}

/** Interactive 1:1 live vector PodGents workspace showcase with five core surfaces. */
export function HeroShowcase() {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const [active, setActive] = useState<HeroChapterId>("console");

  const chapters: readonly [HeroChapter, ...HeroChapter[]] = [
    {
      id: "console",
      index: "01",
      label: zh ? "空间控制台" : "Spatial Console",
      icon: <LayoutGrid className="size-3.5" aria-hidden="true" />,
    },
    {
      id: "topics-cards",
      index: "02",
      label: zh ? "话题卡片墙" : "Topic Card Wall",
      icon: <Columns3 className="size-3.5" aria-hidden="true" />,
    },
    {
      id: "topics-split",
      index: "03",
      label: zh ? "深度协作线程" : "Deep Thread",
      icon: <MessageSquare className="size-3.5" aria-hidden="true" />,
    },
    {
      id: "delivery",
      index: "04",
      label: zh ? "多集群发布" : "Multi-Cluster Deploy",
      icon: <Rocket className="size-3.5" aria-hidden="true" />,
    },
    {
      id: "autoops",
      index: "05",
      label: zh ? "7×24 自动运维" : "24/7 Auto-Ops",
      icon: <Activity className="size-3.5" aria-hidden="true" />,
    },
  ];

  const handleSelectNav = (nav: LiveDemoSurface) => {
    if (nav === "console") setActive("console");
    else if (nav === "topics") setActive("topics-cards");
    else if (nav === "apps") setActive("delivery");
    else if (nav === "monitoring") setActive("autoops");
  };

  const handleKeyDown = (event: React.KeyboardEvent<HTMLDivElement>) => {
    const idx = chapters.findIndex((item) => item.id === active);
    if (event.key === "ArrowRight") {
      event.preventDefault();
      const next = chapters[(idx + 1) % chapters.length];
      if (next) setActive(next.id);
    } else if (event.key === "ArrowLeft") {
      event.preventDefault();
      const prev = chapters[(idx - 1 + chapters.length) % chapters.length];
      if (prev) setActive(prev.id);
    }
  };

  const panelId = "hero-showcase-panel";

  return (
    <div id="hero-stage" data-testid="hero-showcase" className="mx-auto w-full max-w-[1240px] scroll-mt-20">
      <div id={panelId} role="tabpanel">
        {active === "console" ? <LiveConsoleDemo onSelectNav={handleSelectNav} /> : null}
        {active === "topics-cards" ? (
          <LiveTopicsDemo key="hero-cards" initialLayout="cards" onSelectNav={handleSelectNav} />
        ) : null}
        {active === "topics-split" ? (
          <LiveTopicsDemo key="hero-split" initialLayout="split" onSelectNav={handleSelectNav} />
        ) : null}
        {active === "delivery" ? <LiveDeliveryDemo onSelectNav={handleSelectNav} /> : null}
        {active === "autoops" ? <LiveAutoOpsDemo onSelectNav={handleSelectNav} /> : null}
      </div>

      {/* Unified segmented chapter switcher with concentric geometry below the live workspace */}
      <div
        role="tablist"
        aria-label={zh ? "核心界面视图" : "Workspace views"}
        onKeyDown={handleKeyDown}
        className="mt-4 grid grid-cols-2 gap-1 rounded-[14px] border border-line bg-surface-2 p-1.5 sm:grid-cols-5"
      >
        {chapters.map((chapter) => {
          const selected = chapter.id === active;
          return (
            <button
              key={chapter.id}
              type="button"
              role="tab"
              aria-selected={selected}
              aria-controls={panelId}
              onClick={() => setActive(chapter.id)}
              className={cn(
                "group flex min-h-[42px] items-center gap-2 rounded-[9px] border px-3.5 py-2 text-left transition-colors duration-200 focus-visible:outline-none last:col-span-2 sm:last:col-span-1",
                selected
                  ? "border-line-2 bg-surface text-ink shadow-[var(--seg-thumb-shadow)]"
                  : "border-transparent bg-transparent text-ink-3 hover:bg-surface-3 hover:text-ink",
                "focus-visible:shadow-ring",
              )}
            >
              <span
                className={cn(
                  "font-mono text-[11px] font-semibold tabular-nums",
                  selected ? "text-terra" : "text-ink-4 group-hover:text-ink-3",
                )}
              >
                {chapter.index}
              </span>
              <span className={cn("shrink-0", selected ? "text-brand-500" : "text-ink-4 group-hover:text-ink-2")}>
                {chapter.icon}
              </span>
              <span className="truncate text-[13px] font-medium">{chapter.label}</span>
            </button>
          );
        })}
      </div>
    </div>
  );
}
