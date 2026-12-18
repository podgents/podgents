import { lazy, Suspense, type ReactNode } from "react";

import { AppFrame } from "@/components/shell/AppShell";
import type { Plane } from "@/hooks/useControlPlane";
import { desktopBridge } from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import type { Route } from "@/lib/router";
import { useSession } from "@/lib/session";
import { eventStreamStallTimeoutMs } from "@/lib/streamHealth";
import { BotDockProvider } from "@/providers/botDock";
import { NotificationProvider } from "@/providers/notifications";
import { OnboardingProvider } from "@/providers/onboarding";
import { TopicDrawerProvider } from "@/providers/topicDrawer";
import { TriageProvider } from "@/providers/triage";
import { UnreadProvider } from "@/providers/unread";

const DesktopPermissionHost = lazy(() =>
  import("@/components/shell/DesktopPermissionHost").then((module) => ({
    default: module.DesktopPermissionHost,
  })),
);
const PageGuideOverlay = lazy(() =>
  import("@/components/onboarding/PageGuideOverlay").then((module) => ({
    default: module.PageGuideOverlay,
  })),
);

export interface SignedInShellProps {
  plane: Plane;
  route: Route;
  active: string;
  crumbs: string[];
  routeKey: string;
  children: ReactNode;
}

/**
 * Post-login workspace shell and provider stack, code-split away from the initial entry
 * so anonymous landing, docs, and login routes never download workspace shell code.
 */
export function SignedInShell({ plane, route, active, crumbs, routeKey, children }: SignedInShellProps) {
  const session = useSession();
  const { t } = useI18n();
  const isDesktop = Boolean(desktopBridge());
  const scope = `${session.workspace?.id ?? ""}|${session.user?.id ?? ""}`;
  const stallTimeoutMs = eventStreamStallTimeoutMs(plane.meta.meta);
  const onTopics = route.name === "topics" || route.name === "topic-plaza" || route.name === "run";
  const currentTopicId = route.name === "topics" ? route.id : route.name === "run" ? route.topicId : null;

  return (
    <NotificationProvider config={session.config} scope={scope} enabled>
      {isDesktop ? (
        <Suspense fallback={null}>
          <DesktopPermissionHost enabled />
        </Suspense>
      ) : null}
      <UnreadProvider
        config={session.config}
        scope={scope}
        currentTopicId={currentTopicId}
        stallTimeoutMs={stallTimeoutMs}
        enabled={!onTopics}
      >
        <BotDockProvider
          config={session.config}
          scope={scope}
          stallTimeoutMs={stallTimeoutMs}
          enabled
        >
          <TopicDrawerProvider scope={scope}>
            <TriageProvider
              config={session.config}
              scope={scope}
              stallTimeoutMs={stallTimeoutMs}
              enabled
            >
              <OnboardingProvider userId={session.user?.id ?? null} route={route}>
                <AppFrame
                  active={active}
                  crumbs={crumbs.length > 0 ? crumbs : [session.workspace?.name ?? t("app.name")]}
                  routeKey={routeKey}
                  mobileHeader={
                    route.name !== "topics" &&
                    route.name !== "run" &&
                    route.name !== "topic-plaza" &&
                    route.name !== "bot"
                  }
                  desktopHeader={route.name !== "console"}
                  desktopDownloadUrl={plane.meta.meta?.desktop_download_url}
                >
                  {children}
                </AppFrame>
                <Suspense fallback={null}>
                  <PageGuideOverlay />
                </Suspense>
              </OnboardingProvider>
            </TriageProvider>
          </TopicDrawerProvider>
        </BotDockProvider>
      </UnreadProvider>
    </NotificationProvider>
  );
}
