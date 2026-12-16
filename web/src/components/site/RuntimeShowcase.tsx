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
  protocol: string;
  group: Exclude<ProtocolGroup, "all">;
}

export const SUPPORTED_RUNTIMES: RuntimeItem[] = [
  { tool: "claude-code", name: "Claude Code", protocol: "stream-json", group: "claude" },
  { tool: "codex", name: "OpenAI Codex", protocol: "app-server", group: "core" },
  { tool: "pi", name: "Pi", protocol: "Pi RPC", group: "core" },
  { tool: "gemini", name: "Gemini CLI", protocol: "ACP v1", group: "acp" },
  { tool: "cursor", name: "Cursor Agent", protocol: "native", group: "native" },
  { tool: "antigravity", name: "Antigravity", protocol: "ACP v1", group: "acp" },
  { tool: "copilot", name: "GitHub Copilot", protocol: "native", group: "native" },
  { tool: "opencode", name: "OpenCode", protocol: "native", group: "native" },
  { tool: "qwen", name: "Qwen Code", protocol: "stream-json", group: "claude" },
  { tool: "kimi", name: "Kimi Code", protocol: "ACP v1", group: "acp" },
  { tool: "codebuddy", name: "CodeBuddy", protocol: "stream-json", group: "claude" },
  { tool: "qoder", name: "Qoder CLI", protocol: "stream-json", group: "claude" },
  { tool: "qoderclicn", name: "Qoder CN", protocol: "stream-json", group: "claude" },
  { tool: "kiro", name: "Kiro CLI", protocol: "ACP v1", group: "acp" },
  { tool: "traecli", name: "TRAE CLI", protocol: "ACP v1", group: "acp" },
  { tool: "grok", name: "Grok Build", protocol: "ACP v1", group: "acp" },
  { tool: "hermes", name: "Hermes", protocol: "ACP v1", group: "acp" },
  { tool: "reasonix", name: "Reasonix", protocol: "ACP v1", group: "acp" },
  { tool: "mcode", name: "MiniMax Code", protocol: "ACP v1", group: "acp" },
  { tool: "deveco", name: "DevEco Code", protocol: "native", group: "native" },
  { tool: "codearts", name: "CodeArts Agent", protocol: "native", group: "native" },
  { tool: "openclaw", name: "OpenClaw", protocol: "native", group: "native" },
  { tool: "qwenpaw", name: "QwenPaw", protocol: "ACP v1", group: "acp" },
  { tool: "dim", name: "DimCode", protocol: "ACP v1", group: "acp" },
  { tool: "zeroclaw", name: "ZeroClaw", protocol: "ACP v1", group: "acp" },
  { tool: "cline", name: "Cline CLI", protocol: "ACP v1", group: "acp" },
  { tool: "kilo", name: "Kilo Code CLI", protocol: "ACP v1", group: "acp" },
  { tool: "goose", name: "Goose", protocol: "ACP v1", group: "acp" },
  { tool: "command-code", name: "Command Code", protocol: "ACP v1", group: "acp" },
  { tool: "mistral-vibe", name: "Mistral Vibe", protocol: "ACP v1", group: "acp" },
  { tool: "openhands", name: "OpenHands", protocol: "ACP v1", group: "acp" },
  { tool: "dsh", name: "DSH", protocol: "native", group: "native" },
];

const MARQUEE_SPLIT = Math.ceil(SUPPORTED_RUNTIMES.length / 2);
const MARQUEE_ROW_A = SUPPORTED_RUNTIMES.slice(0, MARQUEE_SPLIT);
const MARQUEE_ROW_B = SUPPORTED_RUNTIMES.slice(MARQUEE_SPLIT);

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
          "mx-auto grid max-w-[1240px] gap-12 px-4 transition-all duration-700 ease-ease desk:grid-cols-[0.82fr_1.18fr] desk:items-start desk:gap-16 desk:px-6",
          visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
        )}
      >
        {/* Left: Editorial summary + stacked execution hosts */}
        <div className="flex flex-col gap-8">
          <div>
            <h2 className="m-0 text-[28px] font-bold leading-[1.16] tracking-[-0.025em] text-ink desk:text-[38px]">
              {zh ? `${SUPPORTED_RUNTIMES.length} 种编程 CLI，原生协议直连` : `${SUPPORTED_RUNTIMES.length} coding CLIs, wired over native protocols.`}
            </h2>
            <p className="m-0 mt-3 text-[15.5px] leading-[1.7] text-ink-2">
              {zh
                ? "直接沿用团队已有的订阅账号、本地工具链与自定义技能，不转售 Token，零迁移成本接入统一协作流。"
                : "Bring your own subscriptions, local toolchains, and custom skills. Zero token markup, zero migration friction."}
            </p>
          </div>

          <div className="flex flex-col divide-y divide-line border-t border-line">
            {hosts.map((host) => (
              <div key={host.title} className="flex items-start gap-3 py-4">
                <span className="mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-lg border border-line bg-surface">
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

        {/* Right: Filterable fluid runtime cards with protocol tags */}
        <div className="flex flex-col gap-5">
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

          <div className="grid min-h-[260px] content-start grid-cols-2 gap-2.5 sm:grid-cols-3">
            {visibleRuntimes.map((item) => (
              <div
                key={item.tool}
                className="group flex items-center gap-2.5 rounded-xl border border-line bg-surface px-3 py-2.5 transition-[transform,border-color,box-shadow] duration-200 ease-spring hover:-translate-y-0.5 hover:border-brand-400 hover:shadow-sm"
              >
                <RuntimeLogo
                  tool={item.tool}
                  className="size-4.5 shrink-0 transition-transform duration-200 ease-spring group-hover:scale-110"
                />
                <div className="min-w-0 flex-1">
                  <div className="truncate text-small font-semibold text-ink">{item.name}</div>
                  <div className="truncate font-mono text-[10px] text-ink-4">{item.protocol}</div>
                </div>
              </div>
            ))}
          </div>
        </div>
      </div>
    </section>
  );
}
