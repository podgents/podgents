import { useState } from "react";
import { ArrowRight, Boxes, Database, Laptop, Server, Terminal } from "lucide-react";

import { LogoMark } from "@/components/brand/Logo";
import { RuntimeLogo } from "@/components/brand/RuntimeLogo";
import { Button } from "@/components/ui/button";
import {
  CodeBlock,
  CodeBlockActions,
  CodeBlockContent,
  CodeBlockCopyButton,
  CodeBlockHeader,
  CodeBlockTitle,
} from "@/components/ui/code-block";
import { useReveal } from "@/hooks/useReveal";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";

type DeployTab = "compose" | "daemon" | "desktop";
type ArchLayer = "clients" | "plane" | "execution";

function desktopInstallFeedUrl(downloadUrl: string): string {
  const trimmed = downloadUrl.trim().replace(/\/+$/, "");
  if (/^https:\/\/github\.com\/[^/]+\/[^/]+\/releases$/i.test(trimmed)) {
    return `${trimmed}/latest/download`;
  }
  if (/^https:\/\/github\.com\/[^/]+\/[^/]+\/releases\/latest$/i.test(trimmed)) {
    return `${trimmed}/download`;
  }
  return trimmed || "https://github.com/podgents/podgents/releases/latest/download";
}

/** Full-width deep-forest self-hosting band with interactive topology and copy-ready commands. */
export function ArchitectureShowcase({ downloadUrl }: { downloadUrl: string }) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const { ref, visible } = useReveal();

  const [deployTab, setDeployTab] = useState<DeployTab>("compose");
  const [activeLayer, setActiveLayer] = useState<ArchLayer>("plane");

  const deploySnippets: Record<DeployTab, { title: string; code: string }> = {
    compose: {
      title: "deploy/self-hosted",
      code: `# 1. Build the all-in-one PodGents image
docker build -t "podgents/podgents:$(./scripts/version.sh get controlplane)" .

# 2. Configure database password, public URL & encryption key
cp deploy/self-hosted/env.example deploy/self-hosted/.env

# 3. Start PostgreSQL 16, run migrations, and launch PodGents
./scripts/self-hosted.sh up`,
    },
    daemon: {
      title: "podgents daemon",
      code: `# Connect your laptop or build server with a one-time token
podgents daemon enroll --server https://podgents.com --token <connect-token>

# Install as a managed background service (macOS launchd / Linux systemd)
podgents daemon service install --managed

# Check which coding CLIs are ready on this machine
podgents daemon tools --output=json`,
    },
    desktop: {
      title: "PodGents Desktop",
      code: `# macOS (Apple Silicon) — verifies SHA256 and clears Gatekeeper quarantine
curl -fsSL ${desktopInstallFeedUrl(downloadUrl)}/install-desktop.sh | bash

# Windows / Linux / all installers:
# ${downloadUrl}`,
    },
  };

  return (
    <section
      id="self-host"
      className="relative scroll-mt-16 overflow-hidden bg-brand-950 py-24 text-on-brand desk:py-32"
    >
      <div
        aria-hidden="true"
        className="pointer-events-none absolute -right-32 -top-32 size-[460px] rounded-full opacity-30 blur-3xl animate-orb-float"
        style={{ background: "radial-gradient(circle, var(--jade), transparent 70%)" }}
      />
      <div
        aria-hidden="true"
        className="pointer-events-none absolute -bottom-32 left-10 size-[380px] rounded-full opacity-20 blur-3xl"
        style={{ background: "radial-gradient(circle, var(--terra), transparent 70%)" }}
      />

      <div
        ref={ref}
        className={cn(
          "relative mx-auto flex max-w-[1200px] flex-col gap-12 px-4 transition-all duration-700 ease-ease desk:px-6",
          visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
        )}
      >
        {/* Top headline */}
        <div className="max-w-[660px]">
          <h2 className="m-0 text-[28px] font-bold leading-[1.18] tracking-[-0.025em] text-on-brand desk:text-[42px]">
            {zh ? "一个二进制，一个数据库，三分钟跑在自己机器上" : "One binary. One database. Live in three minutes."}
          </h2>
          <p className="m-0 mt-3 text-[15.5px] leading-[1.7] text-code-muted">
            {zh
              ? "零 Redis、零 Kafka、零云端黑盒。把代码、密钥、对话记录与运维终端牢牢留在自己的服务器或内网里。"
              : "Zero Redis, zero Kafka, zero cloud lock-in. Keep code, secrets, and history strictly on your own servers—even completely offline."}
          </p>
        </div>

        {/* Interactive Live System Topology with dedicated inline SVG connector columns */}
        <div className="rounded-2xl border border-code-line bg-code-bg p-5 desk:p-7">
          <div className="grid items-center gap-4 desk:grid-cols-[minmax(0,1fr)_52px_minmax(0,1.22fr)_52px_minmax(0,1fr)] desk:gap-0">
            <button
              type="button"
              onClick={() => setActiveLayer("clients")}
              className={cn(
                "flex h-full flex-col gap-3 rounded-xl border p-4 text-left transition-all duration-200",
                activeLayer === "clients"
                  ? "border-jade bg-brand-900 shadow-sm"
                  : "border-code-line bg-code-head hover:border-brand-500",
              )}
            >
              <div className="flex items-center justify-between font-mono text-[10.5px] uppercase tracking-wider text-jade">
                <span>{zh ? "客户端入口" : "Clients"}</span>
                <span>REST · SSE · WSS</span>
              </div>
              <div className="flex flex-col gap-2 text-small text-on-brand">
                <span className="inline-flex items-center gap-2"><Laptop className="size-3.5 text-jade" />Web / Docs / Desktop</span>
                <span className="inline-flex items-center gap-2"><Terminal className="size-3.5 text-jade" />podgents CLI</span>
              </div>
            </button>

            <svg viewBox="0 0 52 24" className="hidden h-6 w-full desk:block" aria-hidden="true">
              <line x1="0" y1="12" x2="52" y2="12" stroke="var(--code-line)" strokeWidth="2" />
              <line
                x1="0"
                y1="12"
                x2="52"
                y2="12"
                stroke="var(--jade)"
                strokeWidth="2.4"
                strokeDasharray="6 6"
                className={cn(
                  "animate-beam-flow transition-opacity duration-300",
                  activeLayer === "execution" ? "opacity-35" : "opacity-100",
                )}
              />
            </svg>

            <button
              type="button"
              onClick={() => setActiveLayer("plane")}
              className={cn(
                "flex h-full flex-col gap-3 rounded-xl border p-4 text-left transition-all duration-200",
                activeLayer === "plane"
                  ? "border-jade bg-brand-900 shadow-sm"
                  : "border-code-line bg-code-head hover:border-brand-500",
              )}
            >
              <div className="flex items-center justify-between">
                <span className="inline-flex items-center gap-2 text-small font-bold text-on-brand">
                  <LogoMark className="size-4.5" />
                  podgents-controlplane
                </span>
                <span className="rounded-pill bg-brand-800 px-2 py-0.5 font-mono text-[10px] text-jade">Go</span>
              </div>
              <div className="grid grid-cols-2 gap-1.5 font-mono text-[10.5px] text-code-muted">
                <span className="rounded-xs bg-code-bg px-2 py-1">Topics · Groups</span>
                <span className="rounded-xs bg-code-bg px-2 py-1">Pool · Failover</span>
                <span className="rounded-xs bg-code-bg px-2 py-1">K8s · Automations</span>
                <span className="rounded-xs bg-code-bg px-2 py-1">Vault · WSS SSH</span>
              </div>
              <div className="flex items-center justify-between rounded-sm border border-code-line bg-code-bg px-2.5 py-1.5 font-mono text-[11px] text-on-brand">
                <span className="inline-flex items-center gap-1.5">
                  <Database className="size-3.5 text-jade" aria-hidden="true" />
                  PostgreSQL 16
                </span>
                <span className="text-code-muted">Queue · Events · Vault</span>
              </div>
            </button>

            <svg viewBox="0 0 52 24" className="hidden h-6 w-full desk:block" aria-hidden="true">
              <line x1="0" y1="12" x2="52" y2="12" stroke="var(--code-line)" strokeWidth="2" />
              <line
                x1="0"
                y1="12"
                x2="52"
                y2="12"
                stroke="var(--terra)"
                strokeWidth="2.4"
                strokeDasharray="6 6"
                className={cn(
                  "animate-beam-flow transition-opacity duration-300",
                  activeLayer === "clients" ? "opacity-35" : "opacity-100",
                )}
              />
            </svg>

            <button
              type="button"
              onClick={() => setActiveLayer("execution")}
              className={cn(
                "flex h-full flex-col gap-3 rounded-xl border p-4 text-left transition-all duration-200",
                activeLayer === "execution"
                  ? "border-terra bg-brand-900 shadow-sm"
                  : "border-code-line bg-code-head hover:border-brand-500",
              )}
            >
              <div className="flex items-center justify-between font-mono text-[10.5px] uppercase tracking-wider text-terra">
                <span>{zh ? "执行与集群" : "Execution"}</span>
                <span>Heartbeat &amp; Lease</span>
              </div>
              <div className="flex flex-col gap-2 text-small text-on-brand">
                <span className="inline-flex items-center gap-2"><Server className="size-3.5 text-terra" />podgents daemon</span>
                <span className="inline-flex items-center gap-2"><Boxes className="size-3.5 text-terra" />Kubernetes Clusters</span>
              </div>
              <div className="flex items-center gap-1.5 pt-0.5">
                {(["claude-code", "codex", "gemini", "pi", "cursor"] as const).map((tool) => (
                  <RuntimeLogo key={tool} tool={tool} className="size-4" />
                ))}
                <span className="font-mono text-[10px] text-code-muted">+21</span>
              </div>
            </button>
          </div>
        </div>

        {/* Bottom Quick-Start Command Tabs */}
        <div className="grid items-start gap-8 border-t border-code-line pt-10 desk:grid-cols-[0.82fr_1.18fr]">
          <div className="flex flex-col gap-5">
            <div className="flex flex-wrap gap-1.5">
              {(
                [
                  { id: "compose", label: "Docker Compose" },
                  { id: "daemon", label: zh ? "接入机器" : "Connect Machine" },
                  { id: "desktop", label: zh ? "桌面端" : "Desktop App" },
                ] as const
              ).map((tab) => (
                <button
                  key={tab.id}
                  type="button"
                  onClick={() => setDeployTab(tab.id)}
                  className={cn(
                    "rounded-pill border px-3.5 py-1.5 text-small font-medium transition-all duration-200",
                    deployTab === tab.id
                      ? "border-jade bg-brand-600 text-on-brand"
                      : "border-code-line bg-code-head text-code-muted hover:border-brand-500 hover:text-on-brand",
                  )}
                >
                  {tab.label}
                </button>
              ))}
            </div>
            <p className="m-0 text-[15px] leading-[1.7] text-code-muted">
              {zh
                ? "支持 Docker Compose 一键部署、裸机二进制运行、内网离线环境与桌面端开箱即用。"
                : "Run with Docker Compose, bare-metal binary, air-gapped networks, or the all-in-one Desktop app."}
            </p>
            <div>
              <Button
                variant="accent"
                size="lg"
                className="rounded-pill px-5 transition-transform duration-200 hover:-translate-y-0.5"
                onClick={() => navigate("docs/self-hosting")}
              >
                {zh ? "查看自部署与反代指南" : "Read self-hosting guide"}
                <ArrowRight className="size-4" aria-hidden="true" />
              </Button>
            </div>
          </div>

          <CodeBlock className="my-0 border-code-line shadow-lg">
            <CodeBlockHeader>
              <CodeBlockTitle>{deploySnippets[deployTab].title}</CodeBlockTitle>
              <CodeBlockActions>
                <CodeBlockCopyButton value={deploySnippets[deployTab].code} />
              </CodeBlockActions>
            </CodeBlockHeader>
            <CodeBlockContent>{deploySnippets[deployTab].code}</CodeBlockContent>
          </CodeBlock>
        </div>
      </div>
    </section>
  );
}
