import {
  Activity,
  ArrowUpRight,
  BarChart3,
  Bot,
  Boxes,
  Check,
  Columns3,
  Folder,
  LayoutDashboard,
  MessageSquare,
  Package,
  Play,
  RotateCcw,
  Server,
  Settings,
  Sparkles,
} from "lucide-react";

import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Switch } from "@/components/ui/switch";
import { useToast } from "@/components/ui/toast";
import { cn } from "@/lib/cn";
import { useI18n } from "@/lib/i18n";
import { visiblePageGuides, type GuidePageId } from "@/lib/onboarding";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useOnboarding } from "@/providers/onboarding";

const PAGE_ICONS: Record<GuidePageId, typeof LayoutDashboard> = {
  console: LayoutDashboard,
  topics: MessageSquare,
  "topic-plaza": Columns3,
  agents: Bot,
  groups: Boxes,
  automations: Sparkles,
  projects: Folder,
  apps: Package,
  infra: Server,
  monitoring: Activity,
  stats: BarChart3,
  settings: Settings,
};

/**
 * Personal onboarding guides control panel inside Settings.
 * Allows toggling first-visit auto-guides, reopening the workspace welcome launchpad,
 * replaying any permitted page walkthrough, or resetting all seen progress.
 */
export function GuidesPane() {
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const onboarding = useOnboarding();

  const guides = visiblePageGuides(session.can);
  const seenSet = new Set(onboarding.seenPages);
  const doneCount = guides.filter((guide) => seenSet.has(guide.id)).length;
  const canReset = doneCount > 0 || !onboarding.enabled;

  const handleResetAll = () => {
    onboarding.resetAll();
    toast({ message: t("guide.resetDone") });
  };

  return (
    <>
      <Card>
        <CardContent className="flex flex-col divide-y divide-line-soft py-1">
          <div className="flex items-center justify-between gap-4 py-3.5">
            <b className="text-body font-medium text-ink">{t("guide.settings.autoTitle")}</b>
            <Switch
              checked={onboarding.enabled}
              onCheckedChange={onboarding.setEnabled}
              aria-label={t("guide.settings.autoTitle")}
            />
          </div>

          <div className="flex flex-wrap items-center justify-between gap-3 py-3.5">
            <b className="text-body font-medium text-ink">{t("guide.settings.welcomeTitle")}</b>
            <Button size="sm" onClick={() => navigate("welcome")}>
              {t("guide.action.openWelcome")}
              <ArrowUpRight className="h-3.5 w-3.5" aria-hidden="true" />
            </Button>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader className="flex-wrap gap-2">
          <CardTitle>{t("guide.settings.pagesTitle")}</CardTitle>
          <span className="ml-auto font-mono text-tiny text-ink-3">
            {t("guide.settings.progressSummary", { done: doneCount, total: guides.length })}
          </span>
          {canReset ? (
            <Button size="sm" variant="ghost" onClick={handleResetAll}>
              <RotateCcw className="h-3.5 w-3.5" aria-hidden="true" />
              {t("guide.action.resetAll")}
            </Button>
          ) : null}
        </CardHeader>
        <CardContent>
          <div className="grid grid-cols-1 gap-2.5 desk:grid-cols-2">
            {guides.map((guide) => {
              const Icon = PAGE_ICONS[guide.id];
              const seen = seenSet.has(guide.id);
              return (
                <div
                  key={guide.id}
                  className={cn(
                    "group flex items-center gap-3 rounded-[10px] border border-line bg-surface-2/60 px-3.5 py-2.5",
                    "transition-colors duration-150 hover:border-line-2 hover:bg-surface",
                  )}
                >
                  <span className="grid size-8 flex-none place-items-center rounded-[8px] border border-line-soft bg-surface text-ink-2">
                    <Icon className="h-4 w-4" aria-hidden="true" />
                  </span>
                  <div className="flex min-w-0 flex-1 items-center gap-2">
                    <span className="truncate text-body font-medium text-ink">{t(guide.titleKey)}</span>
                    {seen ? (
                      <span
                        className="inline-flex size-4 flex-none items-center justify-center rounded-full bg-ok-bg text-ok"
                        title={t("guide.settings.statusSeen")}
                        aria-label={t("guide.settings.statusSeen")}
                      >
                        <Check className="h-2.5 w-2.5" aria-hidden="true" />
                      </span>
                    ) : (
                      <span
                        className="size-1.5 flex-none rounded-full bg-brand-500"
                        title={t("guide.settings.statusNew")}
                        aria-label={t("guide.settings.statusNew")}
                      />
                    )}
                  </div>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => onboarding.startGuide(guide.id, { navigateToPage: true })}
                    className="flex-none text-ink-2 hover:text-ink"
                  >
                    <Play className="h-3 w-3" aria-hidden="true" />
                    {t("guide.action.replay")}
                  </Button>
                </div>
              );
            })}
          </div>
        </CardContent>
      </Card>
    </>
  );
}
