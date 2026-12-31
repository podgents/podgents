import { useEffect, useRef, useState } from "react";
import { Command, Copy, Cpu, Mail, MessageSquare, Moon, Rocket, Server, Sun, X } from "lucide-react";

import { LogoMark } from "@/components/brand/Logo";
import { SITE_EMAIL } from "@/components/site/SiteChrome";
import { copyTextToClipboard } from "@/lib/clipboard";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { usePreferences } from "@/providers/preferences";

/**
 * Interactive Cmd+K command palette for jumping across sections, copying contact info,
 * and toggling theme on the official website.
 */
export function SitePlaygroundPalette({
  open,
  onClose,
  onJumpSection,
}: {
  open: boolean;
  onClose: () => void;
  onJumpSection: (id: string) => void;
}) {
  const { locale } = useI18n();
  const { toast } = useToast();
  const zh = locale === "zh-CN";
  const { resolvedTheme, setTheme } = usePreferences();
  const [query, setQuery] = useState("");
  const [output, setOutput] = useState<string | null>(null);
  const inputRef = useRef<HTMLInputElement | null>(null);

  useEffect(() => {
    if (!open) {
      setQuery("");
      setOutput(null);
      return;
    }
    const timer = window.setTimeout(() => inputRef.current?.focus(), 40);
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") onClose();
    };
    window.addEventListener("keydown", onKey);
    return () => {
      window.clearTimeout(timer);
      window.removeEventListener("keydown", onKey);
    };
  }, [open, onClose]);

  if (!open) return null;

  const actions = [
    {
      id: "hero-stage",
      icon: <MessageSquare className="size-4 text-jade" />,
      label: zh ? "体验多 Agent 自由讨论" : "Try Free Discussion stage",
      cmd: "#hero-stage",
      run: () => {
        onClose();
        onJumpSection("hero-stage");
      },
    },
    {
      id: "features",
      icon: <Rocket className="size-4 text-terra" />,
      label: zh ? "查看一键发布与自动运维" : "Explore Auto-Ops & Deploy",
      cmd: "#features",
      run: () => {
        onClose();
        onJumpSection("features");
      },
    },
    {
      id: "runtimes",
      icon: <Cpu className="size-4 text-sky" />,
      label: zh ? "浏览 32+ 原生编程 CLI" : "Browse 32+ coding CLIs",
      cmd: "#runtimes",
      run: () => {
        onClose();
        onJumpSection("runtimes");
      },
    },
    {
      id: "self-host",
      icon: <Server className="size-4 text-amber" />,
      label: zh ? "查看自部署架构与快速开始" : "Self-hosting topology & quick start",
      cmd: "#self-host",
      run: () => {
        onClose();
        onJumpSection("self-host");
      },
    },
    {
      id: "copy-email",
      icon: <Copy className="size-4 text-brand-500" />,
      label: zh ? `复制官方邮箱 (${SITE_EMAIL})` : `Copy official email (${SITE_EMAIL})`,
      cmd: "copy email",
      run: async () => {
        const ok = await copyTextToClipboard(SITE_EMAIL);
        if (ok) {
          toast({ message: zh ? `已复制 ${SITE_EMAIL}` : `Copied ${SITE_EMAIL}`, expression: "happy" });
          setOutput(zh ? `✓ 已复制 ${SITE_EMAIL}` : `✓ Copied ${SITE_EMAIL}`);
        } else {
          toast({ message: zh ? "复制失败，请手动复制" : "Copy failed; please copy manually", tone: "error" });
        }
      },
    },
    {
      id: "contact",
      icon: <Mail className="size-4 text-ok" />,
      label: zh ? "提交合作 / 商业授权意向" : "Open contact & licensing form",
      cmd: "#contact",
      run: () => {
        onClose();
        onJumpSection("contact");
      },
    },
    {
      id: "theme",
      icon: resolvedTheme === "dark" ? <Sun className="size-4 text-amber" /> : <Moon className="size-4 text-sky" />,
      label: resolvedTheme === "dark" ? (zh ? "切换到浅色画布" : "Switch to light mode") : zh ? "切换到深色画布" : "Switch to dark mode",
      cmd: `theme ${resolvedTheme === "dark" ? "light" : "dark"}`,
      run: () => {
        setTheme(resolvedTheme === "dark" ? "light" : "dark");
        onClose();
      },
    },
    {
      id: "docs",
      icon: <Command className="size-4 text-plum" />,
      label: zh ? "打开产品文档" : "Open documentation",
      cmd: "/docs",
      run: () => {
        onClose();
        navigate("docs");
      },
    },
  ];

  const q = query.trim().toLowerCase();
  const filtered = q
    ? actions.filter((item) => item.label.toLowerCase().includes(q) || item.cmd.toLowerCase().includes(q))
    : actions;

  return (
    <div
      className="fixed inset-0 z-50 flex items-start justify-center px-3 pt-[max(1rem,calc(8dvh+var(--safe-top)))] backdrop-blur-sm sm:px-4 sm:pt-[14dvh]"
      style={{ backgroundColor: "color-mix(in srgb, var(--brand-950) 45%, transparent)" }}
      onClick={onClose}
      role="dialog"
      aria-modal="true"
      aria-label={zh ? "PodGents 快捷命令" : "PodGents Command Palette"}
    >
      <div
        className="w-full max-w-[540px] overflow-hidden rounded-xl border border-line-2 bg-surface shadow-lg"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-2.5 border-b border-line px-4 py-3">
          <LogoMark className="size-4.5 shrink-0" />
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={zh ? "输入命令或搜索（试试 deploy / email / theme）…" : "Type a command (try deploy, email, theme)…"}
            className="w-full bg-transparent text-base text-ink outline-none placeholder:text-ink-4"
          />
          <button
            type="button"
            onClick={onClose}
            aria-label={zh ? "关闭" : "Close"}
            className="rounded-xs p-1 text-ink-3 transition-colors hover:bg-surface-3 hover:text-ink"
          >
            <X className="size-4" />
          </button>
        </div>

        <div className="flex max-h-[min(60dvh,380px)] flex-col gap-0.5 overflow-y-auto p-2">
          {filtered.map((item) => (
            <button
              key={item.id}
              type="button"
              onClick={() => void item.run()}
              className="flex w-full items-center justify-between gap-3 rounded-lg px-3 py-2.5 text-left transition-colors hover:bg-surface-3"
            >
              <span className="flex min-w-0 items-center gap-2.5 text-body font-medium text-ink">
                <span className="shrink-0">{item.icon}</span>
                <span className="truncate">{item.label}</span>
              </span>
              <span className="hidden shrink-0 font-mono text-micro text-ink-3 sm:inline">{item.cmd}</span>
            </button>
          ))}
        </div>

        {output ? (
          <div className="border-t border-code-line bg-code-bg px-4 py-3 font-mono text-tiny text-jade">
            {output}
          </div>
        ) : null}
      </div>
    </div>
  );
}
