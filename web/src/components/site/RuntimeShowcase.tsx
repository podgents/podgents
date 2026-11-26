import { useState } from "react";
import { Laptop, Server, Sparkles } from "lucide-react";

import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { useReveal } from "@/hooks/useReveal";
import type { AgentTool } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";

type ProtocolGroup = "all" | "claude" | "acp" | "core" | "native";

interface RuntimeItem {
  tool: AgentTool;
  name: string;
  group: Exclude<ProtocolGroup, "all">;
}

export const SUPPORTED_RUNTIMES: RuntimeItem[] = [
  { tool: "claude-code", name: "Claude Code", group: "claude" },
  { tool: "codex", name: "OpenAI Codex", group: "core" },
  { tool: "pi", name: "Pi", group: "core" },
  { tool: "gemini", name: "Gemini CLI", group: "acp" },
  { tool: "cursor", name: "Cursor Agent", group: "native" },
  { tool: "antigravity", name: "Antigravity", group: "native" },
  { tool: "copilot", name: "GitHub Copilot", group: "native" },
  { tool: "opencode", name: "OpenCode", group: "native" },
  { tool: "qwen", name: "Qwen Code", group: "claude" },
  { tool: "kimi", name: "Kimi Code", group: "acp" },
  { tool: "codebuddy", name: "CodeBuddy", group: "claude" },
  { tool: "qoder", name: "Qoder CLI", group: "claude" },
  { tool: "qoderclicn", name: "Qoder CN", group: "claude" },
  { tool: "kiro", name: "Kiro CLI", group: "acp" },
  { tool: "traecli", name: "TRAE CLI", group: "acp" },
  { tool: "grok", name: "Grok Build", group: "acp" },
  { tool: "hermes", name: "Hermes", group: "acp" },
  { tool: "reasonix", name: "Reasonix", group: "acp" },
  { tool: "mcode", name: "MiniMax Code", group: "acp" },
  { tool: "deveco", name: "DevEco Code", group: "native" },
  { tool: "codearts", name: "CodeArts Agent", group: "native" },
  { tool: "openclaw", name: "OpenClaw", group: "native" },
  { tool: "qwenpaw", name: "QwenPaw", group: "acp" },
  { tool: "dim", name: "DimCode", group: "acp" },
  { tool: "zeroclaw", name: "ZeroClaw", group: "acp" },
  { tool: "dsh", name: "DSH", group: "native" },
];

const MARQUEE_ROW_A = SUPPORTED_RUNTIMES.slice(0, 13);
const MARQUEE_ROW_B = SUPPORTED_RUNTIMES.slice(13);

/** Continuous edge-faded dual-row marquee ribbon showcasing native coding CLI integrations. */
export function RuntimeMarqueeStrip() {
  const rowA = [...MARQUEE_ROW_A, ...MARQUEE_ROW_A];
  const rowB = [...MARQUEE_ROW_B, ...MARQUEE_ROW_B];

  return (
    <div
      className="marquee-group relative flex flex-col gap-3 overflow-hidden py-8"
      style={{
        maskImage: "linear-gradient(to right, transparent, black 12%, black 88%, transparent)",
        WebkitMaskImage: "linear-gradient(to right, transparent, black 12%, black 88%, transparent)",
      }}
      aria-label="Supported coding CLIs"
    >
      <div className="marquee-track flex w-max items-center gap-3 animate-marquee-left">
        {rowA.map((item, idx) => (
          <div
            key={`a-${item.tool}-${idx}`}
            className="flex shrink-0 items-center gap-2 rounded-pill border border-line bg-surface px-3.5 py-1.5 transition-all duration-200 hover:-translate-y-0.5 hover:border-brand-400"
          >
            <RuntimeLogo tool={item.tool} className="size-4 shrink-0" />
            <span className="whitespace-nowrap text-small font-medium text-ink">{item.name}</span>
          </div>
        ))}
      </div>
      <div className="marquee-track flex w-max items-center gap-3 animate-marquee-right">
        {rowB.map((item, idx) => (
          <div
            key={`b-${item.tool}-${idx}`}
            className="flex shrink-0 items-center gap-2 rounded-pill border border-line bg-surface-2 px-3.5 py-1.5 transition-all duration-200 hover:-translate-y-0.5 hover:border-brand-400"
          >
            <RuntimeLogo tool={item.tool} className="size-4 shrink-0" />
            <span className="whitespace-nowrap text-small font-medium text-ink">{item.name}</span>
          </div>
        ))}
      </div>
    </div>
  );
}

/** Asymmetric two-column runtime ecosystem band pairing execution surfaces with filterable CLI chips. */
export function RuntimeShowcase() {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const [filter, setFilter] = useState<ProtocolGroup>("all");
  const { ref, visible } = useReveal();

  const filters: { id: ProtocolGroup; label: string }[] = [
    { id: "all", label: zh ? `全部 (${SUPPORTED_RUNTIMES.length})` : `All (${SUPPORTED_RUNTIMES.length})` },
    { id: "claude", label: "Claude" },
    { id: "acp", label: "ACP v1" },
    { id: "core", label: "Codex · Pi" },
    { id: "native", label: zh ? "原生流" : "Native" },
  ];

  const visibleRuntimes =
    filter === "all" ? SUPPORTED_RUNTIMES : SUPPORTED_RUNTIMES.filter((item) => item.group === filter);

  const hosts = [
    {
      icon: <Server className="size-4 text-brand-500" aria-hidden="true" />,
      title: zh ? "你的电脑或服务器" : "Your own machines",
      detail: zh
        ? "一条命令接入，直接复用本机登录态、Skills 与 MCP。"
        : "Enroll in one command—reuse existing subscriptions, Skills, and MCP servers.",
    },
    {
      icon: <Laptop className="size-4 text-terra" aria-hidden="true" />,
      title: zh ? "桌面端开箱即用" : "PodGents Desktop",
      detail: zh
        ? "自带 Daemon、Pi 与浏览器操控工具，装好即跑。"
        : "Ships with Daemon, Pi, and browser tools bundled out of the box.",
    },
    {
      icon: <Sparkles className="size-4 text-jade" aria-hidden="true" />,
      title: zh ? "控制端内置官方 Pi" : "Built-in Official Pi",
      detail: zh
        ? "无需额外挂机器，配好模型密钥就能直接开工。"
        : "No extra host required—configure a model endpoint and start immediately.",
    },
  ];

  return (
    <section id="runtimes" className="scroll-mt-20 border-t border-line py-20 desk:py-28">
      <div
        ref={ref}
        className={cn(
          "mx-auto grid max-w-[1200px] gap-12 px-4 transition-all duration-700 ease-ease desk:grid-cols-[0.82fr_1.18fr] desk:items-start desk:gap-16 desk:px-6",
          visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
        )}
      >
        {/* Left: Editorial summary + stacked execution hosts */}
        <div className="flex flex-col gap-8">
          <div>
            <h2 className="m-0 text-[28px] font-bold leading-[1.18] tracking-[-0.025em] text-ink desk:text-[38px]">
              {zh ? "26 种编程 CLI，原生协议直连" : "26 coding CLIs, wired over native protocols."}
            </h2>
            <p className="m-0 mt-3 text-[15.5px] leading-[1.7] text-ink-2">
              {zh
                ? "直接沿用团队已有的订阅账号、本地工具链与自定义技能，零迁移成本接入统一协作流。"
                : "Keep your team's existing subscriptions, local toolchains, and custom skills with zero migration friction."}
            </p>
          </div>

          <div className="flex flex-col divide-y divide-line border-t border-line">
            {hosts.map((host) => (
              <div key={host.title} className="flex items-start gap-3 py-4">
                <span className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg bg-surface-3">
                  {host.icon}
                </span>
                <div>
                  <div className="text-body-lg font-semibold text-ink">{host.title}</div>
                  <p className="m-0 mt-0.5 text-small leading-[1.6] text-ink-3">{host.detail}</p>
                </div>
              </div>
            ))}
          </div>
        </div>

        {/* Right: Filterable fluid runtime pills */}
        <div className="flex flex-col gap-6">
          <div className="flex flex-wrap gap-1.5">
            {filters.map((item) => (
              <button
                key={item.id}
                type="button"
                onClick={() => setFilter(item.id)}
                className={cn(
                  "rounded-pill border px-3.5 py-1.5 text-small font-medium transition-all duration-200 ease-spring",
                  filter === item.id
                    ? "border-brand-solid bg-brand-solid text-on-brand shadow-sm"
                    : "border-line bg-surface-2 text-ink-2 hover:border-line-2 hover:bg-surface hover:text-ink",
                )}
              >
                {item.label}
              </button>
            ))}
          </div>

          <div className="flex min-h-[210px] content-start flex-wrap gap-2.5">
            {visibleRuntimes.map((item) => (
              <div
                key={item.tool}
                className="group inline-flex h-fit items-center gap-2.5 rounded-xl border border-line bg-surface px-3.5 py-2.5 transition-[transform,border-color,box-shadow] duration-200 ease-spring hover:-translate-y-0.5 hover:border-brand-400 hover:shadow-sm"
              >
                <RuntimeLogo
                  tool={item.tool}
                  className="size-4.5 shrink-0 transition-transform duration-200 ease-spring group-hover:scale-110"
                />
                <span className="text-body font-medium text-ink">{item.name}</span>
              </div>
            ))}
          </div>
        </div>
      </div>
    </section>
  );
}
