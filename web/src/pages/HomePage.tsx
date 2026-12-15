import { useCallback, useEffect, useRef, useState } from "react";
import { ArrowRight, BookOpen, MonitorDown } from "lucide-react";

import { ArchitectureShowcase } from "@/components/site/ArchitectureShowcase";
import { ContactSection, type ContactTopic, type ContactTopicRequest } from "@/components/site/ContactSection";
import { FeatureShowcases } from "@/components/site/FeatureShowcases";
import { HeroShowcase } from "@/components/site/HeroShowcase";
import { LicenseSection } from "@/components/site/LicenseSection";
import { RuntimeMarqueeStrip, RuntimeShowcase } from "@/components/site/RuntimeShowcase";
import {
  DEFAULT_DESKTOP_DOWNLOAD_URL,
  GITHUB_REPO_URL,
  GitHubIcon,
  SiteFooter,
  SiteHeader,
} from "@/components/site/SiteChrome";
import { SitePlaygroundPalette } from "@/components/site/SiteEasterEggs";
import { Button } from "@/components/ui/button";
import type { Plane } from "@/hooks/useControlPlane";
import { useI18n } from "@/lib/i18n";
import { navigate, replaceHash } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useDesktopDownloadTrigger } from "@/providers/desktopDownload";

/** Official PodGents product website served at the web application root. */
export function HomePage({ plane }: { plane: Plane }) {
  const { locale, t } = useI18n();
  const session = useSession();
  const zh = locale === "zh-CN";
  const meta = plane.meta.meta;
  const isSignedIn = session.status === "authenticated";
  const downloadUrl = meta?.desktop_download_url || DEFAULT_DESKTOP_DOWNLOAD_URL;
  const { openDownload, fallbackModal } = useDesktopDownloadTrigger({
    baseUrl: plane.baseUrl,
    downloadUrl: meta ? meta.desktop_download_url : DEFAULT_DESKTOP_DOWNLOAD_URL,
  });

  const scrollerRef = useRef<HTMLDivElement | null>(null);
  const progressBarRef = useRef<HTMLDivElement | null>(null);
  const [scrolled, setScrolled] = useState(false);
  const [playgroundOpen, setPlaygroundOpen] = useState(false);
  const [contactTopicRequest, setContactTopicRequest] = useState<ContactTopicRequest | null>(null);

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
    <div ref={scrollerRef} data-site-scroller className="relative h-full overflow-y-auto scroll-smooth bg-bg text-ink">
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

      <SiteHeader
        mode="home"
        scrolled={scrolled}
        onJumpSection={jumpSection}
        onOpenPlayground={() => setPlaygroundOpen(true)}
      />

      <main className="relative">
        {/* Precision Hero + Live Interactive PodGents Application Shell */}
        <section className="relative overflow-hidden pb-12 pt-10 desk:pb-18 desk:pt-14">
          {/* Crisp architectural grid & ambient botanical depth */}
          <div aria-hidden="true" className="pointer-events-none absolute inset-0 overflow-hidden">
            <div
              className="absolute -top-32 left-1/2 h-[480px] w-[1040px] -translate-x-1/2 rounded-full opacity-60 blur-3xl"
              style={{
                background:
                  "radial-gradient(circle at 32% 42%, color-mix(in srgb, var(--jade) 18%, transparent), transparent 60%), radial-gradient(circle at 68% 36%, color-mix(in srgb, var(--terra) 13%, transparent), transparent 58%)",
              }}
            />
            <div
              className="absolute inset-x-0 top-0 h-[520px] opacity-45"
              style={{
                backgroundImage:
                  "linear-gradient(to right, var(--line) 1px, transparent 1px), linear-gradient(to bottom, var(--line) 1px, transparent 1px)",
                backgroundSize: "48px 48px",
                maskImage: "radial-gradient(ellipse 75% 70% at 50% 15%, black 20%, transparent 100%)",
                WebkitMaskImage: "radial-gradient(ellipse 75% 70% at 50% 15%, black 20%, transparent 100%)",
              }}
            />
          </div>

          <div className="relative mx-auto max-w-[1240px] px-4 desk:px-6">
            <div className="mx-auto flex max-w-[820px] flex-col items-center text-center">
              <h1 className="m-0 text-[32px] font-bold leading-[1.12] tracking-[-0.035em] text-ink sm:text-[48px] desk:text-[62px]">
                {t("login.headlineLead")}
                <br />
                <span className="text-terra">{t("login.headlineAccent")}</span>
              </h1>

              <p className="m-0 mt-4 max-w-[600px] text-[15.5px] leading-[1.68] text-ink-2 desk:text-[17px]">
                {zh
                  ? "多 Agent 自由讨论、傻瓜式多集群发布、7×24 自动运维——30+ 编程 CLI 在同一个可自部署空间里操控一切。"
                  : "Free multi-agent discussions, one-click multi-cluster delivery, and 24/7 Auto-Ops—30+ coding CLIs operating one self-hosted workspace."}
              </p>

              <div className="mt-7 flex flex-wrap items-center justify-center gap-3">
                <Button
                  variant="primary"
                  size="lg"
                  className="h-11 rounded-pill px-6 text-[14px] font-medium transition-transform duration-200 ease-spring hover:-translate-y-0.5 active:scale-95"
                  onClick={() => navigate(isSignedIn ? "topics" : "login")}
                >
                  {isSignedIn ? (zh ? "进入工作空间" : "Open Workspace") : zh ? "开始使用" : "Get Started"}
                  <ArrowRight className="size-4" aria-hidden="true" />
                </Button>
                <Button
                  variant="default"
                  size="lg"
                  className="h-11 rounded-pill px-5 text-[14px] font-medium transition-transform duration-200 hover:-translate-y-0.5"
                  onClick={openDownload}
                >
                  <MonitorDown className="size-4" aria-hidden="true" />
                  {t("desktop.download")}
                </Button>
                <Button
                  variant="default"
                  size="lg"
                  className="h-11 rounded-pill px-5 text-[14px] font-medium transition-transform duration-200 hover:-translate-y-0.5"
                  onClick={() => navigate("docs/quickstart")}
                >
                  <BookOpen className="size-4" aria-hidden="true" />
                  {zh ? "快速部署" : "Quick Start"}
                </Button>
                <Button
                  variant="default"
                  size="lg"
                  className="h-11 rounded-pill px-5 text-[14px] font-medium transition-transform duration-200 hover:-translate-y-0.5"
                  asChild
                >
                  <a href={GITHUB_REPO_URL} target="_blank" rel="noopener noreferrer">
                    <GitHubIcon />
                    GitHub
                  </a>
                </Button>
              </div>
            </div>

            <div className="mt-9 desk:mt-11">
              <HeroShowcase />
            </div>
          </div>
        </section>

        {/* Continuous 30+ CLI Ribbon */}
        <RuntimeMarqueeStrip />

        {/* Real Product Showcase Sections */}
        <FeatureShowcases />

        {/* 30+ Native Runtimes & Execution Hosts */}
        <RuntimeShowcase />

        {/* Deep-Forest Self-Hosting Topology & Quick Start */}
        <ArchitectureShowcase downloadUrl={downloadUrl} onOpenDownload={openDownload} />

        {/* Licensing Overview & FAQ */}
        <LicenseSection onRequestLicense={() => jumpToContact("commercial")} />

        {/* Direct Cooperation Form & Copyable Email */}
        <ContactSection topicRequest={contactTopicRequest} />
      </main>

      <SitePlaygroundPalette
        open={playgroundOpen}
        onClose={() => setPlaygroundOpen(false)}
        onJumpSection={jumpSection}
      />

      <SiteFooter meta={meta} onJumpContact={() => jumpToContact()} onOpenDownload={openDownload} />
      {fallbackModal}
    </div>
  );
}
