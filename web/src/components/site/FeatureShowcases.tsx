import { useState } from "react";

import { ShowcaseFrame, ShowcaseLightbox, type ShowcaseViewId } from "@/components/site/ShowcaseMedia";
import { useReveal } from "@/hooks/useReveal";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

interface BandTab {
  id: ShowcaseViewId;
  label: string;
  alt: string;
}

interface ProductBandProps {
  title: string;
  summary: string;
  views: readonly [BandTab, ...BandTab[]];
  onInspect: (view: ShowcaseViewId, alt: string) => void;
  bordered?: boolean;
}

/** Clean editorial capability band pairing concise copy with real PodGents product captures. */
function ProductBand({ title, summary, views, onInspect, bordered = true }: ProductBandProps) {
  const [selected, setSelected] = useState<ShowcaseViewId>(views[0].id);
  const { ref, visible } = useReveal();
  const active = views.find((item) => item.id === selected) ?? views[0];
  const panelId = `feature-panel-${views[0].id}`;

  return (
    <section
      ref={ref}
      className={cn(
        "py-16 transition-all duration-700 ease-ease desk:py-24",
        bordered && "border-t border-line",
        visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
      )}
    >
      <div className="mx-auto flex max-w-[1240px] flex-col gap-7 px-4 desk:px-6">
        <div className="flex flex-col justify-between gap-4 desk:flex-row desk:items-end">
          <div className="max-w-[740px]">
            <h2 className="m-0 text-balance text-[26px] font-bold leading-[1.18] tracking-[-0.025em] text-ink desk:text-[34px]">
              {title}
            </h2>
            <p className="m-0 mt-2.5 text-[15.5px] leading-[1.68] text-ink-2">{summary}</p>
          </div>

          {views.length > 1 ? (
            <div
              role="tablist"
              aria-label={title}
              className="inline-flex shrink-0 self-start rounded-pill border border-line bg-surface-2 p-1 desk:self-end"
            >
              {views.map((view) => {
                const isSelected = view.id === active.id;
                return (
                  <button
                    key={view.id}
                    type="button"
                    role="tab"
                    aria-selected={isSelected}
                    aria-controls={panelId}
                    onClick={() => setSelected(view.id)}
                    className={cn(
                      "inline-flex h-8 items-center rounded-pill px-4 text-small font-medium transition-colors duration-200 focus-visible:outline-none focus-visible:shadow-ring",
                      isSelected
                        ? "bg-brand-solid text-on-brand"
                        : "text-ink-2 hover:text-ink",
                    )}
                  >
                    {view.label}
                  </button>
                );
              })}
            </div>
          ) : null}
        </div>

        <ShowcaseFrame view={active.id} alt={active.alt} panelId={panelId} onInspect={onInspect} />
      </div>
    </section>
  );
}

/** Real product showcase sections highlighting PodGents' core engineering and operations surfaces. */
export function FeatureShowcases() {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const [inspecting, setInspecting] = useState<{ view: ShowcaseViewId; alt: string } | null>(null);

  const handleInspect = (view: ShowcaseViewId, alt: string) => setInspecting({ view, alt });

  return (
    <div id="features" className="scroll-mt-16">
      <ProductBand
        bordered={false}
        title={zh ? "像在工作群里一样，让多个 Agent 并肩推进" : "Multi-agent threads built for parallel engineering."}
        summary={
          zh
            ? "在卡片墙里同时跟进多条研发线程，或切入分栏模式深挖日志、代码 diff 与子话题压测——每个 Agent 按专长自然接力，无需手动来回复制。"
            : "Follow parallel workstreams on the live card wall or switch to split mode for deep log triage, code diffs, and isolated subtopic runs."
        }
        views={[
          {
            id: "topics-cards",
            label: zh ? "话题卡片墙" : "Card Wall",
            alt: zh
              ? "PodGents 话题卡片墙：并行查看多个活跃研发话题并直接在卡片内回复"
              : "PodGents Topic Card Wall displaying live parallel multi-agent threads",
          },
          {
            id: "topics-split",
            label: zh ? "分栏深挖" : "Split View",
            alt: zh
              ? "PodGents 话题分栏视图：完整对话流、diff 代码块与多 Agent 协作记录"
              : "PodGents split topic thread with agent handoffs and inline code diffs",
          },
        ]}
        onInspect={handleInspect}
      />

      <ProductBand
        title={zh ? "从提交代码到多集群上线与 7×24 值守，闭环在一处" : "Multi-cluster delivery and 24/7 Auto-Ops in one loop."}
        summary={
          zh
            ? "不可变快照把镜像、加密配置与集群目标原子锁定，一键回滚任意历史版本；值守 Agent 自动响应告警、定位根因并留存每一步操作审计。"
            : "Immutable snapshots lock image, encrypted config, and cluster targets for one-click rollbacks, while on-duty agents triage alerts with full audit trails."
        }
        views={[
          {
            id: "delivery",
            label: zh ? "多集群发布" : "Multi-Cluster Deploy",
            alt: zh
              ? "PodGents 应用发布页：多集群同步发布记录、值守 Agent 与一键回滚"
              : "PodGents multi-cluster app delivery with target cluster health and rollback controls",
          },
          {
            id: "autoops",
            label: zh ? "自动运维值守" : "24/7 Auto-Ops",
            alt: zh
              ? "PodGents 自动运维：值守 Agent 告警诊断结论与自动执行操作时间线"
              : "PodGents Auto-Ops incident drawer with autonomous diagnosis and executed actions",
          },
        ]}
        onInspect={handleInspect}
      />

      <ProductBand
        title={zh ? "工作群交接编排与多 CLI 备选运行时池" : "Structured work-group handoffs and multi-CLI runtime pools."}
        summary={
          zh
            ? "可视化配置首位响应、结果路由与定时巡检规则；同一个 Agent 可绑定多台主机与多个 CLI 作为备选槽位，额度触顶自动无感切换。"
            : "Route work across specialized agents with visual handoff rules and cron patrols, backed by multi-machine, multi-CLI fallback slots."
        }
        views={[
          {
            id: "workgroup",
            label: zh ? "工作群交接流" : "Work Group Flow",
            alt: zh
              ? "PodGents 工作群详情页：首位响应与条件交接流程图、名册与自动化规则"
              : "PodGents Work Group page showing the visual handoff graph, roster, and automation rules",
          },
          {
            id: "agents",
            label: zh ? "智能体与运行时池" : "Agents & Pools",
            alt: zh
              ? "PodGents 智能体管理页：混合调度 Claude Code、Codex、Gemini 与多备选运行时池"
              : "PodGents Agents directory mixing Claude Code, Codex, and Gemini with fallback pools",
          },
        ]}
        onInspect={handleInspect}
      />

      <ShowcaseLightbox item={inspecting} onClose={() => setInspecting(null)} />
    </div>
  );
}
