import { useCallback, useEffect, useRef, useState } from "react";
import { ArrowRight, BookOpen } from "lucide-react";

import { ArchitectureShowcase } from "@/components/site/ArchitectureShowcase";
import { ContactSection, type ContactTopic, type ContactTopicRequest } from "@/components/site/ContactSection";
import { CrewStudio } from "@/components/site/CrewStudio";
import { FeatureShowcases } from "@/components/site/FeatureShowcases";
import { HeroShowcase } from "@/components/site/HeroShowcase";
import { LicenseSection } from "@/components/site/LicenseSection";
import { RuntimeMarqueeStrip, RuntimeShowcase } from "@/components/site/RuntimeShowcase";
import { GITHUB_REPO_URL, GitHubIcon, SiteFooter, SiteHeader } from "@/components/site/SiteChrome";
import { SitePlaygroundPalette, useMosaicConfetti } from "@/components/site/SiteEasterEggs";
import { Button } from "@/components/ui/button";
import type { Plane } from "@/hooks/useControlPlane";
import { useI18n } from "@/lib/i18n";
import { navigate, replaceHash } from "@/lib/router";
import { useSession } from "@/lib/session";

/** Official PodGents product website served at the web application root. */
export function HomePage({ plane }: { plane: Plane }) {
  const { locale, t } = useI18n();
  const session = useSession();
  const zh = locale === "zh-CN";
  const meta = plane.meta.meta;
  const isSignedIn = session.status === "authenticated";
  const downloadUrl = meta?.desktop_download_url || `${GITHUB_REPO_URL}/releases`;

  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const progressBarRef = useRef<HTMLDivElement | null>(null);
  const [scrolled, setScrolled] = useState(false);
  const [playgroundOpen, setPlaygroundOpen] = useState(false);
  const [contactTopicRequest, setContactTopicRequest] = useState<ContactTopicRequest | null>(null);

  const { burst, ConfettiCanvas } = useMosaicConfetti();

  useEffect(() => {
    document.title = `PodGents — ${t("app.tagline")}`;
  }, [t]);

  // Global Cmd+K / Ctrl+K shortcut for the command palette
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

  // Update the hairline scroll bar imperatively via DOM ref to avoid root re-renders on scroll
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
        const ratio = Math.min(1, Math.max(0, top / max));
        if (progressBarRef.current) {
          progressBarRef.current.style.transform = `scaleX(${ratio.toFixed(4)})`;
        }
        const nextScrolled = top > 12;
        setScrolled((prev) => (prev === nextScrolled ? prev : nextScrolled));
      });
    };
    scroller.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      scroller.removeEventListener("scroll", onScroll);
      if (raf) window.cancelAnimationFrame(raf);
    };
  }, []);

  const jumpSection = useCallback((id: string) => {
    document.getElementById(id)?.scrollIntoView({ behavior: "smooth", block: "start" });
  }, []);

  // Scroll to a deferred section target when navigating to Home from another route (e.g. /docs)
  useEffect(() => {
    const consumeSectionTarget = () => {
      const hashQuery = window.location.hash.split("?")[1] ?? "";
      const params = new URLSearchParams(hashQuery || window.location.search);
      const section = params.get("section");
      if (!section) return;
      window.requestAnimationFrame(() => {
        document.getElementById(section)?.scrollIntoView({ behavior: "smooth", block: "start" });
        replaceHash("");
      });
    };
    consumeSectionTarget();
    window.addEventListener("hashchange", consumeSectionTarget);
    return () => window.removeEventListener("hashchange", consumeSectionTarget);
  }, []);

  const handleCelebrate = useCallback(
    (x?: number, y?: number) => {
      burst(x, y, 36);
    },
    [burst],
  );

  const jumpToContact = useCallback(
    (topic?: ContactTopic) => {
      if (topic) {
        setContactTopicRequest((prev) => ({ topic, seq: (prev?.seq ?? 0) + 1 }));
      }
      jumpSection("contact");
    },
    [jumpSection],
  );

  return (
    <div ref={scrollerRef} className="relative h-full overflow-y-auto scroll-smooth bg-bg text-ink">
      {/* Hairline scroll progress indicator updated via ref */}
      <div
        ref={progressBarRef}
        aria-hidden="true"
        className="pointer-events-none fixed left-0 top-0 z-40 h-[2px] w-full origin-left"
        style={{
          transform: "scaleX(0)",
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

      <main className="relative">
        {/* Editorial Hero + Live Free Discussion Workspace */}
        <section className="relative overflow-hidden pb-10 pt-7 desk:pb-14 desk:pt-10">
          {/* Static, lightweight botanical backdrop scoped to the hero section */}
          <div aria-hidden="true" className="pointer-events-none absolute inset-0 overflow-hidden">
            <div
              className="absolute -top-24 left-1/2 h-[440px] w-[960px] -translate-x-1/2 rounded-full opacity-70 blur-3xl"
              style={{
                background:
                  "radial-gradient(circle at 30% 42%, color-mix(in srgb, var(--jade) 18%, transparent), transparent 62%), radial-gradient(circle at 72% 38%, color-mix(in srgb, var(--terra) 14%, transparent), transparent 60%)",
              }}
            />
            <div
              className="absolute inset-x-0 top-0 h-[420px] opacity-40"
              style={{
                backgroundImage: "radial-gradient(var(--line-2) 1px, transparent 1px)",
                backgroundSize: "28px 28px",
                maskImage: "linear-gradient(to bottom, black 25%, transparent 100%)",
                WebkitMaskImage: "linear-gradient(to bottom, black 25%, transparent 100%)",
              }}
            />
          </div>

          <div className="relative mx-auto max-w-[1200px] px-4 desk:px-6">
            <div className="mx-auto flex max-w-[780px] flex-col items-center text-center">
              <h1 className="m-0 text-[28px] font-bold leading-[1.15] tracking-[-0.03em] text-ink sm:text-[46px] desk:text-[58px]">
                {t("login.headlineLead")}
                <br />
                <span className="relative inline-block text-terra">
                  {t("login.headlineAccent")}
                  <HeroBrushUnderline />
                </span>
              </h1>

              <p className="m-0 mt-3.5 max-w-[560px] text-[15px] leading-[1.65] text-ink-2 desk:text-[16.5px]">
                {zh
                  ? "多 Agent 自由讨论、傻瓜式多集群发布、7×24 自动运维——26+ 编程 CLI 在同一个可自部署空间里操控一切。"
                  : "Free multi-agent discussions, one-click multi-cluster delivery, and 24/7 Auto-Ops—26+ coding CLIs operating one self-hosted workspace."}
              </p>

              <div className="mt-5 flex flex-wrap items-center justify-center gap-2.5">
                <Button
                  variant="primary"
                  size="lg"
                  className="h-10 rounded-pill px-6 shadow transition-transform duration-200 ease-spring hover:-translate-y-0.5 active:scale-95"
                  onClick={() => navigate(isSignedIn ? "topics" : "login")}
                >
                  {isSignedIn ? (zh ? "进入工作空间" : "Open Workspace") : zh ? "开始使用" : "Get Started"}
                  <ArrowRight className="size-4" aria-hidden="true" />
                </Button>
                <Button
                  variant="default"
                  size="lg"
                  className="h-10 rounded-pill px-5 transition-transform duration-200 hover:-translate-y-0.5"
                  onClick={() => navigate("docs/quickstart")}
                >
                  <BookOpen className="size-4" aria-hidden="true" />
                  {zh ? "快速部署" : "Quick Start"}
                </Button>
                <Button
                  variant="outline"
                  size="lg"
                  className="h-10 rounded-pill px-5 transition-transform duration-200 hover:-translate-y-0.5"
                  asChild
                >
                  <a href={GITHUB_REPO_URL} target="_blank" rel="noopener noreferrer">
                    <GitHubIcon />
                    GitHub
                  </a>
                </Button>
              </div>
            </div>

            <div className="mt-7 desk:mt-8">
              <HeroShowcase onCelebrate={handleCelebrate} />
            </div>
          </div>
        </section>

        {/* Continuous 26+ CLI Ribbon */}
        <RuntimeMarqueeStrip />

        {/* Core Product Pillars: Delivery, Auto-Ops, Unified Agent Control & Scheduling */}
        <FeatureShowcases onCelebrate={handleCelebrate} />

        {/* 26+ Native Runtimes & Execution Hosts */}
        <RuntimeShowcase />

        {/* Brand-Native Interactive Gent Crew Showcase */}
        <CrewStudio onCelebrate={handleCelebrate} />

        {/* Deep-Forest Self-Hosting Topology */}
        <ArchitectureShowcase downloadUrl={downloadUrl} />

        {/* Licensing Overview & FAQ */}
        <LicenseSection onRequestLicense={() => jumpToContact("commercial")} />

        {/* Direct Cooperation Form & Copyable Email */}
        <ContactSection topicRequest={contactTopicRequest} />
      </main>

      <SitePlaygroundPalette
        open={playgroundOpen}
        onClose={() => setPlaygroundOpen(false)}
        onJumpSection={jumpSection}
        onCelebrate={() => handleCelebrate()}
      />

      <SiteFooter meta={meta} onJumpContact={() => jumpToContact()} />
    </div>
  );
}

/** Brush stroke accent beneath the hero headline emphasis. */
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
