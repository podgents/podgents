import { useCallback, useEffect, useRef, useState } from "react";
import { Command, Copy, Mail, MessageSquare, Moon, Rocket, Sparkles, Sun, Users, X } from "lucide-react";

import { LogoMark } from "@/components/brand/Logo";
import { copyTextToClipboard, SITE_EMAIL } from "@/components/site/SiteChrome";
import { useToast } from "@/components/ui/toast";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { usePreferences, useReducedMotion } from "@/providers/preferences";

interface Particle {
  x: number;
  y: number;
  vx: number;
  vy: number;
  rot: number;
  vrot: number;
  size: number;
  color: string;
  alpha: number;
}

const CONFETTI_COLORS = ["#173F35", "#D36B49", "#1FA07E", "#6B8A77", "#D9A21E", "#3A7FC2"];

/**
 * Full-viewport 60fps canvas renderer for PodGents mosaic stone confetti bursts.
 * Uses imperative rAF drawing without triggering React state updates.
 */
export function useMosaicConfetti() {
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const particlesRef = useRef<Particle[]>([]);
  const rafRef = useRef<number | null>(null);
  const reduced = useReducedMotion();

  const burst = useCallback(
    (originX?: number, originY?: number, count = 32) => {
      if (reduced || typeof window === "undefined") return;
      if (typeof navigator !== "undefined" && /jsdom/i.test(navigator.userAgent)) return;
      const canvas = canvasRef.current;
      if (!canvas) return;
      const dpr = Math.min(2, window.devicePixelRatio || 1);
      const nextW = window.innerWidth * dpr;
      const nextH = window.innerHeight * dpr;
      if (canvas.width !== nextW || canvas.height !== nextH) {
        canvas.width = nextW;
        canvas.height = nextH;
      }
      const cx = originX ?? window.innerWidth * 0.5;
      const cy = originY ?? window.innerHeight * 0.42;

      for (let i = 0; i < count; i++) {
        const angle = (Math.PI * 2 * i) / count + (Math.random() - 0.5) * 0.45;
        const speed = 3.2 + Math.random() * 6.8;
        particlesRef.current.push({
          x: cx,
          y: cy,
          vx: Math.cos(angle) * speed,
          vy: Math.sin(angle) * speed - 3,
          rot: Math.random() * Math.PI * 2,
          vrot: (Math.random() - 0.5) * 0.2,
          size: 6.5 + Math.random() * 6.5,
          color: CONFETTI_COLORS[i % CONFETTI_COLORS.length] ?? "#1FA07E",
          alpha: 1,
        });
      }

      if (rafRef.current !== null) return;
      let ctx: CanvasRenderingContext2D | null = null;
      try {
        ctx = canvas.getContext("2d");
      } catch {
        return;
      }
      if (!ctx) return;

      const tick = () => {
        ctx.save();
        ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
        ctx.clearRect(0, 0, window.innerWidth, window.innerHeight);

        const next: Particle[] = [];
        for (const p of particlesRef.current) {
          p.x += p.vx;
          p.y += p.vy;
          p.vy += 0.23;
          p.vx *= 0.985;
          p.rot += p.vrot;
          p.alpha -= 0.016;
          if (p.alpha <= 0.02) continue;
          next.push(p);

          ctx.save();
          ctx.globalAlpha = Math.max(0, p.alpha);
          ctx.translate(p.x, p.y);
          ctx.rotate(p.rot);
          ctx.fillStyle = p.color;
          const s = p.size;
          ctx.beginPath();
          ctx.roundRect(-s / 2, -s / 2, s, s, [s * 0.35, 2, 2, 2]);
          ctx.fill();
          ctx.restore();
        }
        ctx.restore();

        particlesRef.current = next;
        if (next.length > 0) {
          rafRef.current = window.requestAnimationFrame(tick);
        } else {
          rafRef.current = null;
        }
      };
      rafRef.current = window.requestAnimationFrame(tick);
    },
    [reduced],
  );

  useEffect(() => {
    return () => {
      if (rafRef.current !== null) window.cancelAnimationFrame(rafRef.current);
    };
  }, []);

  const ConfettiCanvas = (
    <canvas
      ref={canvasRef}
      aria-hidden="true"
      className="pointer-events-none fixed inset-0 z-50 size-full"
    />
  );

  return { burst, ConfettiCanvas };
}

/**
 * Interactive Cmd+K command palette for jumping across sections, copying contact info,
 * toggling theme, and triggering celebrations on the official website.
 */
export function SitePlaygroundPalette({
  open,
  onClose,
  onJumpSection,
  onCelebrate,
}: {
  open: boolean;
  onClose: () => void;
  onJumpSection: (id: string) => void;
  onCelebrate: () => void;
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
      id: "crew",
      icon: <Users className="size-4 text-sky" />,
      label: zh ? "和 Gent 小队互动" : "Meet the Gent crew",
      cmd: "#crew",
      run: () => {
        onClose();
        onJumpSection("crew");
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
      id: "party",
      icon: <Sparkles className="size-4 text-amber" />,
      label: zh ? "放一场马赛克礼花" : "Launch mosaic confetti",
      cmd: "podgents ship --celebrate",
      run: () => {
        onCelebrate();
        setOutput(zh ? "26 个编程 Agent 正在为你鼓掌！" : "All 26 coding agents are cheering!");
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
      className="fixed inset-0 z-50 flex items-start justify-center px-3 pt-[max(1rem,calc(8vh+var(--safe-top)))] backdrop-blur-sm sm:px-4 sm:pt-[14vh]"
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
