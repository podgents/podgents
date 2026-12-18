import { lazy, Suspense, useEffect, useState, type ReactNode } from "react";

import { ErrorNotice } from "@/components/ErrorNotice";
import { CommandRegistryProvider } from "@/components/shell/commandRegistry";
import { AppFrame, PagePad } from "@/components/shell/AppShell";
import { navPermission, visibleNav } from "@/components/shell/nav";
import { DesktopPermissionHost } from "@/components/shell/DesktopPermissionHost";
import { DesktopRuntimeSync } from "@/components/shell/DesktopRuntimeSync";
import { DesktopUpdateHost } from "@/components/shell/DesktopUpdateHost";
import { AuthBackdrop } from "@/components/auth/AuthShell";
import { GentLoader } from "@/components/gent/GentLoader";
import { Button } from "@/components/ui/button";
import { StatePanel } from "@/components/ui/state-panel";
import { ToastProvider } from "@/components/ui/toast";
import { useControlPlane, type Plane } from "@/hooks/useControlPlane";
import { I18nProvider, useI18n } from "@/lib/i18n";
import { SUPPORTED_LOCALES } from "@/lib/messages";
import { navigate, replaceHash, useRoute, useWorkspaceSwitchReset, type Route } from "@/lib/router";
import { peekCliPairingIntent } from "@/lib/cliPairing";
import { consumePendingIntegrationBind } from "@/pages/IntegrationBindPage";
import { desktopBridge } from "@/lib/desktop";
import { SessionProvider, useSession } from "@/lib/session";
const HomePage = lazy(() => import("@/pages/HomePage").then((module) => ({ default: module.HomePage })));
const DocsPage = lazy(() => import("@/pages/DocsPage").then((module) => ({ default: module.DocsPage })));
const AgentDetailPage = lazy(() => import("@/pages/AgentDetailPage").then((module) => ({ default: module.AgentDetailPage })));
const BotWorkbenchPage = lazy(() => import("@/pages/BotWorkbenchPage").then((module) => ({ default: module.BotWorkbenchPage })));
const AppDetailPage = lazy(() => import("@/pages/AppDetailPage").then((module) => ({ default: module.AppDetailPage })));
const AppsPage = lazy(() => import("@/pages/AppsPage").then((module) => ({ default: module.AppsPage })));
const AgentsPage = lazy(() => import("@/pages/AgentsPage").then((module) => ({ default: module.AgentsPage })));
const AutomationsPage = lazy(() => import("@/pages/AutomationsPage").then((module) => ({ default: module.AutomationsPage })));
const BaselinePage = lazy(() => import("@/pages/BaselinePage").then((module) => ({ default: module.BaselinePage })));
const CliLoginPage = lazy(() => import("@/pages/CliLoginPage").then((module) => ({ default: module.CliLoginPage })));
const ConsolePage = lazy(() => import("@/pages/ConsolePage").then((module) => ({ default: module.ConsolePage })));
const InfrastructurePage = lazy(() => import("@/pages/InfrastructurePage").then((module) => ({ default: module.InfrastructurePage })));
const MonitoringPage = lazy(() => import("@/pages/MonitoringPage").then((module) => ({ default: module.MonitoringPage })));
const InvitationPage = lazy(() => import("@/pages/InvitationPage").then((module) => ({ default: module.InvitationPage })));
const IntegrationBindPage = lazy(() =>
  import("@/pages/IntegrationBindPage").then((module) => ({ default: module.IntegrationBindPage })),
);
const LoginPage = lazy(() => import("@/pages/LoginPage").then((module) => ({ default: module.LoginPage })));
const NewWorkspacePage = lazy(() => import("@/pages/NewWorkspacePage").then((module) => ({ default: module.NewWorkspacePage })));
const OAuthCallbackPage = lazy(() => import("@/pages/OAuthCallbackPage").then((module) => ({ default: module.OAuthCallbackPage })));
const ProjectDetailPage = lazy(() => import("@/pages/ProjectDetailPage").then((module) => ({ default: module.ProjectDetailPage })));
const ProjectsPage = lazy(() => import("@/pages/ProjectsPage").then((module) => ({ default: module.ProjectsPage })));
const RegisterPage = lazy(() => import("@/pages/RegisterPage").then((module) => ({ default: module.RegisterPage })));
const ResetPasswordPage = lazy(() => import("@/pages/ResetPasswordPage").then((module) => ({ default: module.ResetPasswordPage })));
const ServerContactPage = lazy(() => import("@/pages/ServerContactPage").then((module) => ({ default: module.ServerContactPage })));
const SettingsPage = lazy(() => import("@/pages/SettingsPage").then((module) => ({ default: module.SettingsPage })));
const StatsPage = lazy(() => import("@/pages/StatsPage").then((module) => ({ default: module.StatsPage })));
const WelcomePage = lazy(() => import("@/pages/WelcomePage").then((module) => ({ default: module.WelcomePage })));
const WorkGroupDetailPage = lazy(() => import("@/pages/WorkGroupDetailPage").then((module) => ({ default: module.WorkGroupDetailPage })));
const WorkGroupsPage = lazy(() => import("@/pages/WorkGroupsPage").then((module) => ({ default: module.WorkGroupsPage })));
const ConversationPage = lazy(() => import("@/pages/ConversationPage").then((module) => ({ default: module.ConversationPage })));
const TopicPlazaPage = lazy(() => import("@/pages/TopicPlazaPage").then((module) => ({ default: module.TopicPlazaPage })));
import { PreferencesProvider, usePreferences } from "@/providers/preferences";
import { DEFAULT_DESKTOP_DOWNLOAD_URL } from "@/components/site/SiteChrome";
import { DesktopDownloadProvider } from "@/providers/desktopDownload";
import { OnboardingProvider } from "@/providers/onboarding";
import { PageGuideOverlay } from "@/components/onboarding/PageGuideOverlay";
import { eventStreamStallTimeoutMs } from "@/lib/streamHealth";
import { UnreadProvider } from "@/providers/unread";
import { NotificationProvider } from "@/providers/notifications";
import { BotDockProvider } from "@/providers/botDock";
import { TopicDrawerProvider } from "@/providers/topicDrawer";
import { TriageProvider } from "@/providers/triage";

/**
 * Provider nesting: preferences → i18n → toast → session → router.
 * Locales come from `GET /meta`, falling back to build-time supported locales (zh-CN / en).
 * `SessionProfileSync` applies the account's locale and timezone to the UI.
 */
export function App() {
  const plane = useControlPlane();
  const route = useRoute();
  const locales = plane.meta.meta?.locales ?? SUPPORTED_LOCALES;
  const preferred = typeof navigator === "undefined" ? null : navigator.language;

  return (
    <PreferencesProvider>
      <I18nProvider available={locales} preferred={preferred}>
        <ToastProvider>
          <DesktopDownloadProvider
            baseUrl={plane.baseUrl}
            downloadUrl={
              plane.meta.meta === null ? DEFAULT_DESKTOP_DOWNLOAD_URL : plane.meta.meta.desktop_download_url
            }
          >
            <SessionProvider baseUrl={plane.baseUrl}>
              <CommandRegistryProvider>
                <SessionProfileSync />
                <DesktopRuntimeSync />
                <DesktopUpdateHost />
                <AppRoutes plane={plane} route={route} />
              </CommandRegistryProvider>
            </SessionProvider>
          </DesktopDownloadProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

/** After sign-in, the account's saved locale and timezone win; switching workspaces does not reset them. */
function SessionProfileSync() {
  const session = useSession();
  const { locale, available, setLocale } = useI18n();
  const { timeZone, setTimeZone } = usePreferences();
  const user = session.user;
  const userId = user?.id;
  const userLocale = user?.locale;
  const userTimeZone = user?.timezone;

  useEffect(() => {
    if (!userId) return;
    if (userLocale && userLocale !== locale && available.includes(userLocale)) setLocale(userLocale);
    if (userTimeZone && userTimeZone !== timeZone) setTimeZone(userTimeZone);
    // React only to account field changes; local switches flow back after the preferences page writes them server-side.
  }, [userId, userLocale, userTimeZone]);

  return null;
}

function AppRoutes({ plane, route }: { plane: Plane; route: Route }) {
  const session = useSession();
  const { t } = useI18n();
  const isDesktop = Boolean(desktopBridge());

  useWorkspaceSwitchReset(session.workspace?.id ?? null, route);

  const serverFailed =
    !isDesktop &&
    ((!plane.meta.loading && plane.meta.meta === null && plane.meta.failure !== null) ||
      (session.status === "error" && session.failure?.code === "unavailable"));
  const [contactFallback, setContactFallback] = useState(false);

  useEffect(() => {
    if (serverFailed) {
      setContactFallback(true);
      return;
    }
    if (!plane.meta.loading && session.status !== "booting" && plane.meta.meta !== null && session.status !== "error") {
      setContactFallback(false);
    }
  }, [serverFailed, plane.meta.loading, plane.meta.meta, session.status]);

  // Signed-in users skip public landing and auth pages and enter the workspace directly.
  // Exception: an oauth callback with a CLI pairing intent is sent back to `#/cli-login` by that page.
  useEffect(() => {
    if (session.status !== "authenticated") return;
    if (route.name === "oauth" && peekCliPairingIntent()) return;
    if (route.name === "home") {
      replaceHash("topics");
      return;
    }
    if (route.name === "login" || route.name === "register" || route.name === "oauth") {
      const pendingBind = consumePendingIntegrationBind();
      navigate(pendingBind ?? "topics");
    }
  }, [session.status, route.name]);

  // A section the role cannot read is not rendered: the address falls back to a menu entry it can open.
  const required = requiredPointForRoute(route);
  useEffect(() => {
    if (session.status !== "authenticated" || !required || session.can(required)) return;
    const entries = visibleNav(session.can);
    const fallback = entries.some((item) => item.key === "topics") ? "topics" : entries[0]?.key;
    if (fallback) replaceHash(fallback);
  }, [session.status, session.can, required]);

  // Public product website and documentation render immediately without waiting for session bootstrap.
  // Signed-in users (and the desktop shell) enter the workspace instead of the marketing home page.
  if (route.name === "docs") {
    return <PageBoundary>{<DocsPage plane={plane} slug={route.slug} />}</PageBoundary>;
  }
  if (
    route.name === "home" &&
    !isDesktop &&
    session.status !== "authenticated" &&
    !(session.status === "booting" && session.token)
  ) {
    return <PageBoundary>{<HomePage plane={plane} />}</PageBoundary>;
  }

  if (!isDesktop && (serverFailed || contactFallback)) {
    return (
      <PageBoundary>
        <ServerContactPage
          meta={plane.meta.meta}
          retrying={plane.meta.loading || session.status === "booting"}
          onRetry={() => {
            plane.meta.reload();
            if (session.token) void session.refresh();
          }}
          onSignOut={session.token ? () => void session.signOut() : undefined}
        />
      </PageBoundary>
    );
  }

  // Wait for the control-plane probe on web auth entry routes before showing forms or contact fallback.
  if (
    !isDesktop &&
    plane.meta.meta === null &&
    plane.meta.failure === null &&
    (route.name === "login" || route.name === "register")
  ) {
    return <BootScreen />;
  }

  if (route.name === "reset-password") {
    return <PageBoundary>{<ResetPasswordPage baseUrl={plane.baseUrl} token={route.token} />}</PageBoundary>;
  }

  if (route.name === "oauth") {
    return (
      <PageBoundary>
        <OAuthCallbackPage
          baseUrl={plane.baseUrl}
          provider={route.provider}
          code={route.code}
          state={route.state}
        />
      </PageBoundary>
    );
  }

  if (route.name === "invite") {
    return <PageBoundary>{<InvitationPage token={route.token} />}</PageBoundary>;
  }

  if (route.name === "integration-bind") {
    return <PageBoundary>{<IntegrationBindPage provider={route.provider} token={route.token} />}</PageBoundary>;
  }

  // CLI pairing is its own route: sign in interactively first when anonymous, then stay here to finish pairing.
  if (route.name === "cli-login") {
    return <PageBoundary>{<CliLoginPage plane={plane} route={route} />}</PageBoundary>;
  }

  if (session.status === "booting") return <BootScreen />;

  if (session.status === "error") {
    return (
      <BootScreen
        failure={
          <>
            {session.failure ? <ErrorNotice failure={session.failure} onRetry={() => void session.refresh()} /> : null}
            <Button className="w-full" onClick={() => void session.signOut()}>
              {t("session.signOut")}
            </Button>
          </>
        }
      />
    );
  }

  if (session.status === "anonymous") {
    if (route.name === "register") return <PageBoundary>{<RegisterPage plane={plane} />}</PageBoundary>;
    if (route.name === "new-workspace") return <PageBoundary>{<NewWorkspacePage />}</PageBoundary>;
    return <PageBoundary>{<LoginPage plane={plane} />}</PageBoundary>;
  }

  // Signed in with no workspaces yet: create the first one before onboarding.
  if (session.workspaces.length === 0) return <PageBoundary>{<NewWorkspacePage />}</PageBoundary>;

  // A page the role cannot read stays unmounted while the address falls back to an accessible entry.
  const blocked = Boolean(required && !session.can(required));

  // Topic pages ship their own live list; other pages let the global notifier pull a waterline page (see UnreadProvider).
  const onTopics = route.name === "topics" || route.name === "topic-plaza" || route.name === "run";
  const currentTopicId = route.name === "topics" ? route.id : route.name === "run" ? route.topicId : null;

  return (
    <NotificationProvider
      config={session.config}
      scope={`${session.workspace?.id ?? ""}|${session.user?.id ?? ""}`}
      enabled
    >
      <DesktopPermissionHost enabled />
      <UnreadProvider
        config={session.config}
        scope={`${session.workspace?.id ?? ""}|${session.user?.id ?? ""}`}
        currentTopicId={currentTopicId}
        stallTimeoutMs={eventStreamStallTimeoutMs(plane.meta.meta)}
        enabled={!onTopics}
      >
        <BotDockProvider
          config={session.config}
          scope={`${session.workspace?.id ?? ""}|${session.user?.id ?? ""}`}
          stallTimeoutMs={eventStreamStallTimeoutMs(plane.meta.meta)}
          enabled
        >
          <TopicDrawerProvider scope={`${session.workspace?.id ?? ""}|${session.user?.id ?? ""}`}>
            <TriageProvider
              config={session.config}
              scope={`${session.workspace?.id ?? ""}|${session.user?.id ?? ""}`}
              stallTimeoutMs={eventStreamStallTimeoutMs(plane.meta.meta)}
              enabled
            >
            <OnboardingProvider userId={session.user?.id ?? null} route={route}>
              <AppFrame
                active={navKeyForRoute(route)}
                crumbs={crumbsForRoute(route, session.workspace?.name ?? t("app.name"), t)}
                routeKey={routeKey(route)}
                mobileHeader={
                  route.name !== "topics" &&
                  route.name !== "run" &&
                  route.name !== "topic-plaza" &&
                  route.name !== "bot"
                }
                desktopHeader={route.name !== "console"}
                desktopDownloadUrl={plane.meta.meta?.desktop_download_url}
              >
                {blocked ? <PageLoading /> : <PageBoundary>{renderPage(route, plane)}</PageBoundary>}
              </AppFrame>
              <PageGuideOverlay />
            </OnboardingProvider>
            </TriageProvider>
          </TopicDrawerProvider>
        </BotDockProvider>
      </UnreadProvider>
    </NotificationProvider>
  );
}

/**
 * Pages are code-split: the shell paints immediately and the route's own chunk arrives after it.
 * The fallback fills the page area (or the viewport, before the shell exists) with the same loader the
 * boot screen uses, so a slow chunk reads as loading rather than as a blank page.
 */
function PageBoundary({ children }: { children: ReactNode }) {
  return (
    <Suspense fallback={<PageLoading />}>
      {children}
    </Suspense>
  );
}

function PageLoading() {
  const { t } = useI18n();
  return (
    <div className="grid min-h-[60vh] place-items-center px-5 py-10" data-page-loading="true">
      <StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[440px]" />
    </div>
  );
}

/** Post-login page content: `AppFrame` provides the shell; pages render only their own area. */
function renderPage(route: Route, plane: Plane): ReactNode {
  switch (route.name) {
    case "welcome":
      return <WelcomePage />;
    case "console":
      return <ConsolePage />;
    case "agents":
      return <AgentsPage />;
    case "agent":
      return <AgentDetailPage agentId={route.id} />;
    case "bot":
      return <BotWorkbenchPage agentId={route.id} />;
    case "groups":
      return <WorkGroupsPage />;
    case "group":
      return <WorkGroupDetailPage groupId={route.id} />;
    case "automations":
      return <AutomationsPage id={route.id} groupId={route.groupId} />;
    case "projects":
      return <ProjectsPage />;
    case "apps":
      return <AppsPage />;
    case "app":
      return (
        <AppDetailPage
          appId={route.id}
          tab={route.tab}
          environment={route.environment}
          conflictDeployId={route.conflictDeployId}
        />
      );
    case "project":
      return <ProjectDetailPage projectId={route.id} />;
    case "infra":
      return <InfrastructurePage tab={route.tab} id={route.id ?? null} />;
    case "monitoring":
      return (
        <MonitoringPage
          tab={route.tab}
          initialEventId={route.eventId}
          initialIncidentId={route.incidentId}
          initialMetric={route.metric}
          initialTargetKind={route.targetKind}
          initialTargetId={route.targetId}
          initialFrom={route.from}
          initialTo={route.to}
        />
      );
    case "stats":
      return <StatsPage />;
    case "settings":
      return <SettingsPage section={route.section} />;
    case "new-workspace":
      return <NewWorkspacePage />;
    case "baseline":
      return import.meta.env.DEV ? <BaselinePage plane={plane} /> : <NotFoundPage path="/__baseline" />;
    case "not-found":
      return <NotFoundPage path={route.path} />;
    case "home":
      return <ConversationPage topicId={null} />;
    case "topics":
      return <ConversationPage topicId={route.id} creating={Boolean(route.creating)} forcedLayout={route.layout} />;
    case "topic-plaza":
      return <TopicPlazaPage />;
    case "run":
      return <ConversationPage topicId={route.topicId} runId={route.runId} forcedLayout={route.layout} />;
    default:
      return <NotFoundPage path="/" />;
  }
}

/** Global nav highlight: derived from the route only, not per page. */
function navKeyForRoute(route: Route): string {
  switch (route.name) {
    case "console":
      return "console";
    case "agents":
    case "agent":
    case "bot":
      return "agents";
    case "groups":
    case "group":
      return "groups";
    case "automations":
      return "automations";
    case "projects":
    case "project":
      return "projects";
    case "apps":
    case "app":
      return "apps";
    case "infra":
      return "infra";
    case "monitoring":
      return "monitoring";
    case "stats":
      return "stats";
    case "topic-plaza":
    case "run":
      return "topics";
    case "settings":
      return "settings";
    default:
      return "topics";
  }
}

/** Point required before a page renders; pages outside the product menu carry no guard. */
function requiredPointForRoute(route: Route): string | undefined {
  switch (route.name) {
    case "topics":
    case "topic-plaza":
    case "run":
    case "groups":
    case "group":
    case "automations":
    case "projects":
    case "project":
    case "apps":
    case "app":
    case "infra":
    case "monitoring":
    case "stats":
      return navPermission(navKeyForRoute(route));
    default:
      return undefined;
  }
}

function routeKey(route: Route): string {
  if (route.name === "run") return `topics:${route.topicId}`;
  if (route.name === "topics" && route.creating) return "topics:new";
  return "id" in route && route.id ? `${route.name}:${route.id}` : route.name;
}

/** Top-bar breadcrumb workspace/section segments; pages add entity names via `usePageCrumb`. */
function crumbsForRoute(route: Route, workspaceName: string, t: (key: string) => string): string[] {
  switch (route.name) {
    case "console":
      return [workspaceName, t("nav.console")];
    case "topics":
    case "run":
      return [workspaceName, t("nav.topics")];
    case "topic-plaza":
      return [workspaceName, t("nav.topics"), t("topics.plaza.title")];
    case "agents":
    case "agent":
    case "bot":
      return [workspaceName, t("nav.agents")];
    case "groups":
    case "group":
      return [workspaceName, t("nav.groups")];
    case "automations":
      return [workspaceName, t("nav.automations")];
    case "projects":
    case "project":
      return [workspaceName, t("nav.projects")];
    case "apps":
    case "app":
      return [workspaceName, t("nav.apps")];
    case "infra":
      return [workspaceName, t("nav.infra")];
    case "monitoring":
      return [workspaceName, t("nav.monitoring")];
    case "stats":
      return [workspaceName, t("nav.stats")];
    case "settings":
      return [workspaceName, t("nav.settings"), t(`settings.nav.${route.section}`)];
    default:
      return [workspaceName];
  }
}

function BootScreen({ failure }: { failure?: ReactNode }) {
  const { t } = useI18n();
  return (
    <div className="relative grid h-full place-items-center overflow-hidden bg-bg px-5">
      <AuthBackdrop />
      <div className="relative z-10 flex w-full max-w-[440px] flex-col items-center gap-4">
        <GentLoader size={84} label={failure ? undefined : t("session.booting")} />
        {failure}
      </div>
    </div>
  );
}

function NotFoundPage({ path }: { path: string }) {
  const { t } = useI18n();
  return (
    <PagePad>
      <StatePanel
        kind="notFound"
        title={t("state.notFound.title")}
        body={t("state.notFound.body")}
        action={
          <Button size="sm" variant="primary" onClick={() => navigate("topics")}>
            {t("nav.topics")}
          </Button>
        }
      />
      <p className="mt-3 text-center text-tiny text-ink-4">{path}</p>
    </PagePad>
  );
}
