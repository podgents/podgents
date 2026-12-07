import { useState } from "react";
import { Activity, Columns3, LayoutGrid, MessageSquare, Rocket } from "lucide-react";

import { ShowcaseFrame, ShowcaseLightbox, type ShowcaseViewId } from "@/components/site/ShowcaseMedia";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

interface HeroChapter {
  id: ShowcaseViewId;
  index: string;
  label: string;
  alt: string;
  icon: React.ReactNode;
}

/** Flagship product showcase presenting real PodGents workspaces across five core surfaces. */
export function HeroShowcase() {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const [active, setActive] = useState<ShowcaseViewId>("console");
  const [inspecting, setInspecting] = useState<{ view: ShowcaseViewId; alt: string } | null>(null);

  const chapters: readonly [HeroChapter, ...HeroChapter[]] = [
    {
      id: "console",
      index: "01",
      label: zh ? "空间控制台" : "Spatial Console",
      alt: zh
        ? "PodGents 空间控制台：多区画布实时汇聚活跃话题、应用发布、自动化规则、在线智能体与集群监控"
        : "PodGents Spatial Console combining live topics, app releases, automations, agents, and cluster telemetry",
      icon: <LayoutGrid className="size-3.5" aria-hidden="true" />,
    },
    {
      id: "topics-cards",
      index: "02",
      label: zh ? "话题卡片墙" : "Topic Card Wall",
      alt: zh
        ? "PodGents 话题卡片墙：多个多 Agent 研发线程并行推进，每张卡片可直接回复与查看 diff"
        : "PodGents Topic Card Wall running parallel multi-agent engineering threads side by side",
      icon: <Columns3 className="size-3.5" aria-hidden="true" />,
    },
    {
      id: "topics-split",
      index: "03",
      label: zh ? "深度协作线程" : "Deep Thread",
      alt: zh
        ? "PodGents 深度协作线程：左栏切换话题，右侧多 Agent 自由排查日志、输出代码 diff 与回放压测"
        : "PodGents split topic workspace with multi-agent log triage, code diffs, and replay verification",
      icon: <MessageSquare className="size-3.5" aria-hidden="true" />,
    },
    {
      id: "delivery",
      index: "04",
      label: zh ? "多集群发布" : "Multi-Cluster Deploy",
      alt: zh
        ? "PodGents 应用交付页：不可变快照同步发布多集群、值守 Agent 绑定与一键回滚"
        : "PodGents multi-cluster app delivery with immutable snapshots, on-duty agent, and one-click rollback",
      icon: <Rocket className="size-3.5" aria-hidden="true" />,
    },
    {
      id: "autoops",
      index: "05",
      label: zh ? "7×24 自动运维" : "24/7 Auto-Ops",
      alt: zh
        ? "PodGents 自动运维中心：值守 Agent 自动响应告警、诊断根因并留存完整操作审计明细"
        : "PodGents 24/7 Auto-Ops console with autonomous incident remediation and audited action logs",
      icon: <Activity className="size-3.5" aria-hidden="true" />,
    },
  ];

  const current = chapters.find((item) => item.id === active) ?? chapters[0];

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
      <ShowcaseFrame
        view={current.id}
        alt={current.alt}
        panelId={panelId}
        priority
        onInspect={(view, alt) => setInspecting({ view, alt })}
        className="ring-1 ring-line"
      />

      {/* Architectural chapter rail seated cleanly below the product frame */}
      <div
        role="tablist"
        aria-label={zh ? "核心界面视图" : "Workspace views"}
        onKeyDown={handleKeyDown}
        className="mt-4 grid grid-cols-2 gap-1.5 sm:grid-cols-5"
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
                "group relative flex items-center gap-2 rounded-xl border px-3.5 py-2.5 text-left transition-all duration-200 focus-visible:outline-none focus-visible:shadow-ring last:col-span-2 sm:last:col-span-1",
                selected
                  ? "border-brand-solid bg-surface text-ink shadow-sm"
                  : "border-line bg-surface-2 text-ink-3 hover:border-line-2 hover:bg-surface hover:text-ink",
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
              <span className={cn("shrink-0", selected ? "text-brand-500" : "text-ink-4")}>
                {chapter.icon}
              </span>
              <span className="truncate text-small font-medium">{chapter.label}</span>
              {selected ? (
                <span
                  aria-hidden="true"
                  className="absolute inset-x-3.5 bottom-0 h-[2px] rounded-pill bg-terra"
                />
              ) : null}
            </button>
          );
        })}
      </div>

      <ShowcaseLightbox item={inspecting} onClose={() => setInspecting(null)} />
    </div>
  );
}
