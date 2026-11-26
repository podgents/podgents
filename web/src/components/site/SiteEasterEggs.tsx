import { useCallback, useEffect, useRef, useState } from "react";
import { Command, Moon, Rocket, Sparkles, Sun, Terminal, Wand2, X } from "lucide-react";

import { LogoMark } from "@/components/brand/Logo";
import { GentFigure } from "@/components/gent/GentFigure";
import type { GentExpression } from "@/components/gent/geometry";
import { cn } from "@/lib/cn";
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
 * Exposes an imperative trigger callback so any mascot interaction or Easter egg can launch particles.
 */
export function useMosaicConfetti() {
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const particlesRef = useRef<Particle[]>([]);
  const rafRef = useRef<number | null>(null);
  const reduced = useReducedMotion();

  const burst = useCallback(
    (originX?: number, originY?: number, count = 34) => {
      if (reduced || typeof window === "undefined") return;
      const canvas = canvasRef.current;
      if (!canvas) return;
      const dpr = Math.min(2, window.devicePixelRatio || 1);
      canvas.width = window.innerWidth * dpr;
      canvas.height = window.innerHeight * dpr;
      const cx = originX ?? window.innerWidth * 0.5;
      const cy = originY ?? window.innerHeight * 0.45;

      for (let i = 0; i < count; i++) {
        const angle = (Math.PI * 2 * i) / count + (Math.random() - 0.5) * 0.45;
        const speed = 3.5 + Math.random() * 7.5;
        particlesRef.current.push({
          x: cx,
          y: cy,
          vx: Math.cos(angle) * speed,
          vy: Math.sin(angle) * speed - 3.2,
          rot: Math.random() * Math.PI * 2,
          vrot: (Math.random() - 0.5) * 0.22,
          size: 7 + Math.random() * 7,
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
          p.vy += 0.24;
          p.vx *= 0.985;
          p.rot += p.vrot;
          p.alpha -= 0.015;
          if (p.alpha <= 0.02) continue;
          next.push(p);

          ctx.save();
          ctx.globalAlpha = Math.max(0, p.alpha);
          ctx.translate(p.x, p.y);
          ctx.rotate(p.rot);
          ctx.fillStyle = p.color;
          // Draw tiny PodGents stone shard shape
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
 * Playful clickable Gent mascot that tracks mouse direction, cycles expressions,
 * whispers witty bilingual remarks, and launches mosaic confetti when clicked.
 */
export function InteractiveGentCompanion({
  onCelebrate,
  onOpenPalette,
  width = 168,
  className,
}: {
  onCelebrate: (x: number, y: number) => void;
  onOpenPalette: () => void;
  width?: number;
  className?: string;
}) {
  const { locale } = useI18n();
  const zh = locale === "zh-CN";
  const reduced = useReducedMotion();
  const wrapRef = useRef<HTMLButtonElement | null>(null);
  const [clicks, setClicks] = useState(0);
  const [gaze, setGaze] = useState({ x: 0, y: 0 });
  const [bubble, setBubble] = useState<string | null>(null);
  const hideRef = useRef<number | null>(null);

  const expressions: GentExpression[] = ["happy", "wink", "working", "thinking"];
  const expression = expressions[clicks % expressions.length] ?? "happy";

  const lines = zh
    ? [
        "26 个编程助手已就位，随时开干！",
        "试试按 ⌘K 呼出隐藏终端 🤫",
        "点一下批准，4 个 Pod 秒级滚动！",
        "Zero Redis · Zero Kafka · 100% 可自部署",
      ]
    : [
        "26+ coding CLIs standing by!",
        "Psst… press ⌘K for the secret playground 🤫",
        "One approval click → 4/4 Pods rolling!",
        "Zero Redis · Zero Kafka · 100% self-hosted",
      ];

  useEffect(() => {
    if (reduced || typeof window === "undefined") return;
    const onMove = (event: MouseEvent) => {
      const node = wrapRef.current;
      if (!node) return;
      const rect = node.getBoundingClientRect();
      const cx = rect.left + rect.width / 2;
      const cy = rect.top + rect.height / 2;
      const dx = Math.max(-1, Math.min(1, (event.clientX - cx) / 420));
      const dy = Math.max(-1, Math.min(1, (event.clientY - cy) / 420));
      setGaze({ x: dx * 5, y: dy * 3.5 });
    };
    window.addEventListener("mousemove", onMove, { passive: true });
    return () => window.removeEventListener("mousemove", onMove);
  }, [reduced]);

  useEffect(() => {
    return () => {
      if (hideRef.current !== null) window.clearTimeout(hideRef.current);
    };
  }, []);

  const handleClick = (event: React.MouseEvent<HTMLButtonElement>) => {
    const next = clicks + 1;
    setClicks(next);
    setBubble(lines[next % lines.length] ?? lines[0] ?? "");
    onCelebrate(event.clientX, event.clientY);
    if (next % 4 === 0) {
      window.setTimeout(() => onOpenPalette(), 420);
    }
    if (hideRef.current !== null) window.clearTimeout(hideRef.current);
    hideRef.current = window.setTimeout(() => setBubble(null), 3200);
  };

  return (
    <button
      ref={wrapRef}
      type="button"
      onClick={handleClick}
      aria-label={zh ? "点一下和 Gent 互动" : "Say hi to Gent"}
      className={cn(
        "group relative inline-flex cursor-pointer flex-col items-center rounded-xl p-1 transition-transform duration-300 ease-spring hover:scale-105 active:scale-95 focus-visible:outline-none focus-visible:shadow-ring",
        className,
      )}
    >
      {bubble ? (
        <div className="pointer-events-none absolute -top-11 left-1/2 z-20 w-max max-w-[240px] -translate-x-1/2 rounded-pill border border-brand-400/50 bg-surface px-3 py-1 text-micro font-medium text-ink shadow-lg animate-pop">
          {bubble}
        </div>
      ) : null}
      <div
        style={{
          transform: `translate3d(${gaze.x.toFixed(1)}px, ${gaze.y.toFixed(1)}px, 0)`,
          transition: "transform 160ms cubic-bezier(0.2, 0.8, 0.2, 1)",
        }}
      >
        <GentFigure expression={expression} pose="wave" width={width} />
      </div>
    </button>
  );
}

/**
 * Interactive Cmd+K playground command palette for jumping across chapters,
 * toggling theme, and triggering playful Easter eggs on the official website.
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
      id: "party",
      icon: <Sparkles className="size-4 text-terra" />,
      label: zh ? "放一场马赛克礼花" : "Launch mosaic confetti",
      cmd: "podgents party",
      run: () => {
        onCelebrate();
        setOutput(zh ? "🎉 26 个编程 Agent 正在为你鼓掌！" : "🎉 All 26 coding agents are cheering!");
      },
    },
    {
      id: "ssh",
      icon: <Terminal className="size-4 text-jade" />,
      label: zh ? "体验零端口 SSH 握手" : "Test zero-port SSH handshake",
      cmd: "podgents ssh pod/prod/payment-api",
      run: () => {
        setOutput("✓ wss://podgents.com/api/v1/shell/ssh · Ed25519 verified · readyz: ok (24ms)");
      },
    },
    {
      id: "theme",
      icon: resolvedTheme === "dark" ? <Sun className="size-4 text-amber" /> : <Moon className="size-4 text-sky" />,
      label: resolvedTheme === "dark" ? (zh ? "切换到浅色画布" : "Switch to light canvas") : zh ? "切换到深色画布" : "Switch to dark canvas",
      cmd: `theme ${resolvedTheme === "dark" ? "light" : "dark"}`,
      run: () => {
        setTheme(resolvedTheme === "dark" ? "light" : "dark");
        onClose();
      },
    },
    {
      id: "features",
      icon: <Wand2 className="size-4 text-brand-500" />,
      label: zh ? "前往沉浸式功能长卷" : "Jump to interactive feature story",
      cmd: "#features",
      run: () => {
        onClose();
        onJumpSection("features");
      },
    },
    {
      id: "self-host",
      icon: <Rocket className="size-4 text-ok" />,
      label: zh ? "查看 3 分钟自部署架构" : "Jump to 3-minute self-hosting",
      cmd: "#self-host",
      run: () => {
        onClose();
        onJumpSection("self-host");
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
      className="fixed inset-0 z-50 flex items-start justify-center bg-brand-950/45 px-4 pt-[14vh] backdrop-blur-sm animate-fade"
      onClick={onClose}
      role="dialog"
      aria-modal="true"
      aria-label={zh ? "PodGents 快捷命令" : "PodGents Command Playground"}
    >
      <div
        className="w-full max-w-[540px] overflow-hidden rounded-xl border border-line-2 bg-surface shadow-lg animate-step-reveal"
        onClick={(e) => e.stopPropagation()}
      >
        <div className="flex items-center gap-2.5 border-b border-line px-4 py-3">
          <LogoMark className="size-4.5 shrink-0" />
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={zh ? "输入命令或搜索（试试 party / ssh / theme）…" : "Type a command (try party, ssh, theme)…"}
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

        <div className="flex flex-col gap-1 p-2">
          {filtered.map((item) => (
            <button
              key={item.id}
              type="button"
              onClick={item.run}
              className="flex w-full items-center justify-between gap-3 rounded-lg px-3 py-2.5 text-left transition-colors hover:bg-surface-3"
            >
              <span className="flex items-center gap-2.5 text-body font-medium text-ink">
                {item.icon}
                {item.label}
              </span>
              <span className="font-mono text-micro text-ink-3">{item.cmd}</span>
            </button>
          ))}
        </div>

        {output ? (
          <div className="border-t border-code-line bg-code-bg px-4 py-3 font-mono text-tiny text-jade animate-fade">
            {output}
          </div>
        ) : null}
      </div>
    </div>
  );
}
