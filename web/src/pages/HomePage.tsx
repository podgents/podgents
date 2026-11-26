import { useEffect, useRef, useState, type CSSProperties } from "react";
import { ArrowRight, BookOpen } from "lucide-react";

import { AgentAvatar } from "@/components/gent/AgentPresence";
import { ArchitectureShowcase } from "@/components/site/ArchitectureShowcase";
import { FeatureShowcases } from "@/components/site/FeatureShowcases";
import { HeroShowcase } from "@/components/site/HeroShowcase";
import { LicenseSection } from "@/components/site/LicenseSection";
import { RuntimeMarqueeStrip, RuntimeShowcase } from "@/components/site/RuntimeShowcase";
import { GITHUB_REPO_URL, GitHubIcon, SITE_EMAIL, SiteFooter, SiteHeader } from "@/components/site/SiteChrome";
import {
  InteractiveGentCompanion,
  SitePlaygroundPalette,
  useMosaicConfetti,
} from "@/components/site/SiteEasterEggs";
import { Button } from "@/components/ui/button";
import type { Plane } from "@/hooks/useControlPlane";
import { useMagnetic } from "@/hooks/useMotion";
import { useReveal } from "@/hooks/useReveal";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useReducedMotion } from "@/providers/preferences";

/** Official PodGents product website served at the web application root. */
export function HomePage({ plane }: { plane: Plane }) {
  const { locale } = useI18n();
  const session = useSession();
  const reduced = useReducedMotion();
  const zh = locale === "zh-CN";
  const meta = plane.meta.meta;
  const isSignedIn = session.status === "authenticated";
  const downloadUrl = meta?.desktop_download_url || `${GITHUB_REPO_URL}/releases`;

  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const [pageScrollRatio, setPageScrollRatio] = useState(0);
  const [scrolled, setScrolled] = useState(false);
  const [cursor, setCursor] = useState({ x: 50, y: 24 });
  const [playgroundOpen, setPlaygroundOpen] = useState(false);

  const primaryMagnetic = useMagnetic(0.18);
  const ctaReveal = useReveal();
  const { burst, ConfettiCanvas } = useMosaicConfetti();

  useEffect(() => {
    document.title = zh
      ? "PodGents — 把 AI 编程助手，变成并肩交付的团队"
      : "PodGents — Turn your coding agents into a team that ships";
  }, [zh]);

  // Global Cmd+K / Ctrl+K shortcut for the command playground
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        setPlaygroundOpen((open) => !open);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  // Track scroll progress for header border reveal and subtle ambient atmosphere drift
  useEffect(() => {
    const scroller = scrollerRef.current;
    if (!scroller) return;
    let raf = 0;
    const onScroll = () => {
      if (raf) return;
      raf = window.requestAnimationFrame(() => {
        raf = 0;
        const top = scroller.scrollTop;
        const max = Math.max(1, scroller.scrollHeight - scroller.clientHeight);
        setScrolled(top > 12);
        setPageScrollRatio(Math.min(1, Math.max(0, top / max)));
      });
    };
    scroller.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      scroller.removeEventListener("scroll", onScroll);
      if (raf) window.cancelAnimationFrame(raf);
    };
  }, []);

  function jumpSection(id: string) {
    document.getElementById(id)?.scrollIntoView({ behavior: "smooth", block: "start" });
  }

  return (
    <div
      ref={scrollerRef}
      onMouseMove={(event) => {
        if (reduced) return;
        const x = (event.clientX / Math.max(1, window.innerWidth)) * 100;
        const y = (event.clientY / Math.max(1, window.innerHeight)) * 100;
        setCursor({ x, y });
      }}
      className="relative h-full overflow-y-auto scroll-smooth bg-bg text-ink"
    >
      {/* Continuous botanical atmosphere with pointer-reactive dot matrix */}
      <div aria-hidden="true" className="pointer-events-none fixed inset-0 z-0 overflow-hidden">
        <div
          className="absolute -top-36 left-1/2 h-[540px] w-[1040px] -translate-x-1/2 rounded-full opacity-70 blur-3xl transition-transform duration-700"
          style={{
            transform: `translate3d(${(-50 + (cursor.x - 50) * 0.08).toFixed(1)}%, ${(pageScrollRatio * 120).toFixed(0)}px, 0)`,
            background:
              "radial-gradient(circle at 34% 42%, color-mix(in srgb, var(--jade) 20%, transparent), transparent 62%), radial-gradient(circle at 72% 38%, color-mix(in srgb, var(--terra) 15%, transparent), transparent 60%)",
          }}
        />
        <div
          className="absolute inset-0 opacity-50"
          style={{
            backgroundImage: "radial-gradient(var(--line-2) 1px, transparent 1px)",
            backgroundSize: "34px 34px",
            maskImage: `radial-gradient(460px circle at ${cursor.x.toFixed(1)}% ${cursor.y.toFixed(1)}%, black 0%, rgba(0,0,0,0.22) 55%, transparent 100%)`,
          }}
        />
      </div>

      {/* Hairline scroll progress ribbon */}
      <div
        aria-hidden="true"
        className="pointer-events-none fixed left-0 top-0 z-40 h-[2px] w-full origin-left"
        style={{
          transform: `scaleX(${pageScrollRatio.toFixed(4)})`,
          background: "linear-gradient(90deg, var(--jade), var(--terra))",
        }}
      />

      {ConfettiCanvas}

      <SiteHeader
        mode="home"
        scrolled={scrolled}
        onJumpSection={jumpSection}
        onOpenPlayground={() => setPlaygroundOpen(true)}
      />

      <main className="relative z-10">
        {/* Centered Editorial Hero with Signature Brush Underline and Floating Mosaic Shards */}
        <section className="relative overflow-hidden pb-14 pt-10 desk:pb-20 desk:pt-14">
          <div aria-hidden="true" className="pointer-events-none absolute inset-0 overflow-hidden">
            <FloatingStone
              className="left-[6%] top-16 hidden text-brand-400 opacity-25 desk:block"
              style={
                {
                  "--dx": "8px",
                  "--dy": "-12px",
                  "--r": "-8deg",
                  transform: `translate3d(${((50 - cursor.x) * 0.25).toFixed(1)}px, ${((30 - cursor.y) * 0.2).toFixed(1)}px, 0)`,
                } as CSSProperties
              }
              size={44}
            />
            <FloatingStone
              className="right-[7%] top-20 hidden text-terra opacity-30 desk:block"
              style={
                {
                  "--dx": "-10px",
                  "--dy": "10px",
                  "--r": "14deg",
                  animationDelay: "1.6s",
                  transform: `translate3d(${((cursor.x - 50) * 0.22).toFixed(1)}px, ${((30 - cursor.y) * 0.18).toFixed(1)}px, 0)`,
                } as CSSProperties
              }
              size={36}
            />
            <FloatingStone
              className="right-[10%] top-[270px] hidden text-jade opacity-25 desk:block"
              style={
                {
                  "--dx": "-8px",
                  "--dy": "-10px",
                  "--r": "-14deg",
                  animationDelay: "0.9s",
                  transform: `translate3d(${((50 - cursor.x) * 0.18).toFixed(1)}px, ${((cursor.y - 30) * 0.15).toFixed(1)}px, 0)`,
                } as CSSProperties
              }
              size={28}
            />
          </div>

          <div className="relative mx-auto max-w-[1200px] px-4 desk:px-6">
            <div className="mx-auto flex max-w-[780px] flex-col items-center text-center">
              <h1 className="m-0 text-[28px] font-bold leading-[1.15] tracking-[-0.03em] text-ink sm:text-[44px] desk:text-[58px]">
                {zh ? (
                  <>
                    把散落的 AI 助手，
                    <br />
                    <span className="relative inline-block text-terra">
                      变成一支一起交付的团队。
                      <HeroBrushUnderline />
                    </span>
                  </>
                ) : (
                  <>
                    Turn coding agents
                    <br />
                    <span className="relative inline-block text-terra">
                      into a team that ships.
                      <HeroBrushUnderline />
                    </span>
                  </>
                )}
              </h1>

              <p className="m-0 mt-5 max-w-[580px] text-[15.5px] leading-[1.7] text-ink-2 desk:text-[17.5px]">
                {zh
                  ? "把 Claude Code、Codex、Gemini 等 26+ 编程 CLI 请进同一个可自部署工作空间，一起讨论、写代码、点一下上线。"
                  : "Bring Claude Code, Codex, Gemini, and 26+ coding CLIs into one self-hosted workspace to plan, code, and ship together."}
              </p>

              <div className="mt-7 flex flex-wrap items-center justify-center gap-3">
                <div
                  onMouseMove={primaryMagnetic.onMouseMove}
                  onMouseLeave={primaryMagnetic.onMouseLeave}
                  style={primaryMagnetic.magneticStyle}
                >
                  <Button
                    variant="primary"
                    size="lg"
                    className="h-11 rounded-pill px-6 shadow transition-transform duration-200 ease-spring active:scale-95"
                    onClick={() => navigate(isSignedIn ? "topics" : "login")}
                  >
                    {isSignedIn ? (zh ? "进入工作空间" : "Open Workspace") : zh ? "开始使用" : "Get Started"}
                    <ArrowRight className="size-4" aria-hidden="true" />
                  </Button>
                </div>
                <Button
                  variant="default"
                  size="lg"
                  className="h-11 rounded-pill px-5 transition-transform duration-200 hover:-translate-y-0.5"
                  onClick={() => navigate("docs")}
                >
                  <BookOpen className="size-4" aria-hidden="true" />
                  {zh ? "阅读文档" : "Read Docs"}
                </Button>
                <Button
                  variant="outline"
                  size="lg"
                  className="h-11 rounded-pill px-5 transition-transform duration-200 hover:-translate-y-0.5"
                  asChild
                >
                  <a href={GITHUB_REPO_URL} target="_blank" rel="noopener noreferrer">
                    <GitHubIcon />
                    GitHub
                  </a>
                </Button>
              </div>
            </div>

            {/* Interactive Real-Component Hero Stage */}
            <div className="mt-8 desk:mt-10">
              <HeroShowcase onCelebrate={(x, y) => burst(x, y, 28)} />
            </div>
          </div>
        </section>

        {/* Borderless Dual-Row 26+ CLI Marquee Strip */}
        <RuntimeMarqueeStrip />

        {/* Original Varied-Rhythm Live Product Capabilities */}
        <FeatureShowcases onCelebrate={(x, y) => burst(x, y, 32)} />

        {/* Asymmetric Runtime Ecosystem */}
        <RuntimeShowcase />

        {/* Full-Width Deep-Forest Self-Hosting Contrast Band */}
        <ArchitectureShowcase downloadUrl={downloadUrl} />

        {/* Licensing Overview & Open FAQ */}
        <LicenseSection />

        {/* Clean Final CTA with Playful Eye-Tracking Gent Companion */}
        <section className="pb-24 pt-12 desk:pb-32 desk:pt-16">
          <div className="mx-auto max-w-[1200px] px-4 desk:px-6">
            <div
              ref={ctaReveal.ref}
              className={cn(
                "relative overflow-hidden rounded-[24px] border border-line bg-surface-2 px-6 py-12 transition-all duration-700 ease-ease desk:px-14 desk:py-16",
                ctaReveal.visible ? "translate-y-0 opacity-100" : "translate-y-6 opacity-0",
              )}
            >
              <div
                aria-hidden="true"
                className="pointer-events-none absolute -right-12 -top-12 size-[300px] rounded-full opacity-55 blur-3xl"
                style={{
                  background: "radial-gradient(circle, color-mix(in srgb, var(--terra) 22%, transparent), transparent 70%)",
                }}
              />

              <div className="relative grid items-center gap-8 desk:grid-cols-[1fr_auto]">
                <div className="max-w-[620px]">
                  <h2 className="m-0 text-[28px] font-bold leading-[1.2] tracking-[-0.025em] text-ink desk:text-[38px]">
                    {zh ? "准备好了吗？组建你的 AI 研发团队。" : "Ready to assemble your AI crew?"}
                  </h2>
                  <p className="m-0 mt-3 text-[15.5px] leading-[1.7] text-ink-2">
                    {zh
                      ? `个人与组织内部免费使用；商业授权咨询请联系 ${SITE_EMAIL}。`
                      : `Free for personal and internal use under the PodGents License. Contact ${SITE_EMAIL} for commercial licensing.`}
                  </p>
                  <div className="mt-7 flex flex-wrap items-center gap-3">
                    <Button
                      variant="primary"
                      size="lg"
                      className="rounded-pill px-6 transition-transform duration-200 hover:-translate-y-0.5"
                      onClick={() => navigate(isSignedIn ? "topics" : "login")}
                    >
                      {isSignedIn ? (zh ? "进入工作空间" : "Open Workspace") : zh ? "立即开始" : "Get Started"}
                      <ArrowRight className="size-4" aria-hidden="true" />
                    </Button>
                    <Button variant="default" size="lg" className="rounded-pill px-5" onClick={() => navigate("docs/quickstart")}>
                      {zh ? "3 分钟部署文档" : "Quick Start"}
                    </Button>
                    <Button variant="outline" size="lg" className="rounded-pill px-5" asChild>
                      <a href={GITHUB_REPO_URL} target="_blank" rel="noopener noreferrer">
                        <GitHubIcon />
                        GitHub
                      </a>
                    </Button>
                  </div>
                </div>

                <div className="hidden items-end gap-2 desk:flex">
                  <div className="-mb-1 flex flex-col gap-2">
                    <button
                      type="button"
                      onClick={(e) => burst(e.clientX, e.clientY, 18)}
                      aria-label="Atlas"
                      className="transition-transform duration-200 ease-spring hover:-translate-y-1 hover:scale-110"
                    >
                      <AgentAvatar who="atlas" size={38} state="done" />
                    </button>
                    <button
                      type="button"
                      onClick={(e) => burst(e.clientX, e.clientY, 18)}
                      aria-label="Pixel"
                      className="transition-transform duration-200 ease-spring hover:-translate-y-1 hover:scale-110"
                    >
                      <AgentAvatar who="pixel" size={34} state="thinking" />
                    </button>
                  </div>
                  <InteractiveGentCompanion
                    width={188}
                    onCelebrate={(x, y) => burst(x, y, 36)}
                    onOpenPalette={() => setPlaygroundOpen(true)}
                  />
                  <div className="-mb-1 flex flex-col gap-2">
                    <button
                      type="button"
                      onClick={(e) => burst(e.clientX, e.clientY, 18)}
                      aria-label="Forge"
                      className="transition-transform duration-200 ease-spring hover:-translate-y-1 hover:scale-110"
                    >
                      <AgentAvatar who="forge" size={38} state="working" />
                    </button>
                    <button
                      type="button"
                      onClick={(e) => burst(e.clientX, e.clientY, 18)}
                      aria-label="Beacon"
                      className="transition-transform duration-200 ease-spring hover:-translate-y-1 hover:scale-110"
                    >
                      <AgentAvatar who="beacon" size={34} state="done" />
                    </button>
                  </div>
                </div>
              </div>
            </div>
          </div>
        </section>
      </main>

      <SitePlaygroundPalette
        open={playgroundOpen}
        onClose={() => setPlaygroundOpen(false)}
        onJumpSection={jumpSection}
        onCelebrate={() => burst(undefined, undefined, 46)}
      />

      <SiteFooter meta={meta} />
    </div>
  );
}

/** Animated brush stroke accent beneath the hero headline emphasis. */
function HeroBrushUnderline() {
  return (
    <svg
      viewBox="0 0 320 14"
      fill="none"
      aria-hidden="true"
      className="pointer-events-none absolute -bottom-2 left-0 h-3 w-full text-terra opacity-65"
      preserveAspectRatio="none"
    >
      <path
        d="M3 10.5C74 3.5 224 2 317 9.5"
        stroke="currentColor"
        strokeWidth="4"
        strokeLinecap="round"
        strokeDasharray="420"
        className="animate-line-draw"
      />
    </svg>
  );
}

/** Floating brand mosaic shard drifting gently in the hero backdrop. */
function FloatingStone({
  size,
  className,
  style,
}: {
  size: number;
  className?: string;
  style?: CSSProperties;
}) {
  return (
    <svg
      viewBox="0 0 60 60"
      width={size}
      height={size}
      className={cn("absolute animate-tile-drift transition-transform duration-300", className)}
      style={style}
      aria-hidden="true"
    >
      <path
        d="M6 25A19 19 0 0 1 25 6H51V24.65A29.5 29.5 0 0 0 24.65 51H6Z"
        fill="currentColor"
      />
    </svg>
  );
}
