import { useEffect } from "react";
import { ArrowLeft, BookOpen, LogOut, RefreshCw } from "lucide-react";

import { MosaicSpinner } from "@/components/gent/MosaicSpinner";
import { ContactSection } from "@/components/site/ContactSection";
import { SiteFooter, SiteHeader } from "@/components/site/SiteChrome";
import { Button } from "@/components/ui/button";
import type { Meta } from "@/lib/api";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";

/** Public contact and quick-start fallback rendered when the web client has no reachable server instance. */
export function ServerContactPage({
  meta,
  onRetry,
  retrying = false,
  onSignOut,
}: {
  meta?: Meta | null;
  onRetry?: () => void;
  retrying?: boolean;
  onSignOut?: () => void;
}) {
  const { locale, t } = useI18n();
  const zh = locale === "zh-CN";

  useEffect(() => {
    document.title = `PodGents — ${zh ? "联系我们" : "Contact Us"}`;
  }, [zh]);

  return (
    <div className="flex h-full flex-col overflow-y-auto scroll-smooth bg-bg text-ink" data-testid="server-contact-page">
      <SiteHeader mode="contact" />

      <main className="flex-1">
        <ContactSection
          className="border-t-0 py-10 desk:py-16"
          defaultTopic="enterprise"
          title={zh ? "联系我们" : "Contact Us"}
          description={
            zh
              ? "如需托管工作空间、企业私有化部署支持或商业授权，请填写右侧意向单或直接发邮件联系我们；也可先按文档自部署运行。"
              : "Reach out for hosted workspace access, enterprise deployment support, or commercial licensing—or follow the quick-start guide to self-host."
          }
          actions={
            <div className="flex flex-wrap items-center gap-2.5 pt-1">
              <Button variant="default" size="sm" className="rounded-pill px-4" onClick={() => navigate("docs/quickstart")}>
                <BookOpen className="size-3.5" aria-hidden="true" />
                {zh ? "快速部署" : "Quick Start"}
              </Button>
              {onRetry ? (
                <Button variant="outline" size="sm" className="rounded-pill px-4" disabled={retrying} onClick={onRetry}>
                  {retrying ? <MosaicSpinner size={14} /> : <RefreshCw className="size-3.5" aria-hidden="true" />}
                  {t("error.retry")}
                </Button>
              ) : null}
              <Button variant="ghost" size="sm" className="rounded-pill px-3.5 text-ink-2" onClick={() => navigate("")}>
                <ArrowLeft className="size-3.5" aria-hidden="true" />
                {zh ? "返回官网" : "Home"}
              </Button>
              {onSignOut ? (
                <Button variant="ghost" size="sm" className="rounded-pill px-3.5 text-ink-3" onClick={onSignOut}>
                  <LogOut className="size-3.5" aria-hidden="true" />
                  {t("session.signOut")}
                </Button>
              ) : null}
            </div>
          }
        />
      </main>

      <SiteFooter meta={meta} />
    </div>
  );
}
