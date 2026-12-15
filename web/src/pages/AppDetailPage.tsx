import { useEffect, useMemo, useState } from "react";
import {
  Activity,
  ArrowUpRight,
  Bell,
  Container,
  FileText,
  GitBranch,
  Globe,
  Layers,
  Rocket,
  ScrollText,
  Server,
  SlidersHorizontal,
} from "lucide-react";

import { EmbeddedAlertingSection } from "@/components/alerting/EmbeddedAlertingSection";
import { ObjectAlertControls } from "@/components/alerting/ObjectAlertControls";
import { ResponsibleAgentControl } from "@/components/ops/ResponsibleAgentControl";
import { ErrorNotice } from "@/components/ErrorNotice";
import { EmbeddedMonitoringSection } from "@/components/monitoring/EmbeddedMonitoringSection";
import { ConfigModule } from "@/components/apps/ConfigModule";
import { ConflictResolverView } from "@/components/apps/ConflictResolverView";
import { DeployModule } from "@/components/apps/DeployModule";
import { DeploymentModule } from "@/components/apps/DeploymentModule";
import { IngressModule } from "@/components/apps/IngressModule";
import { LogsModule } from "@/components/apps/LogsModule";
import { ProfileModule } from "@/components/apps/ProfileModule";
import {
  AppMark,
  shortSource,
  targetToneOf,
  trunkBranchOf,
  type AppHealthTone,
} from "@/components/apps/shared";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { memberName } from "@/components/settings/shared";
import { PagePad, PageScaffold, usePageCrumb } from "@/components/shell/AppShell";
import { BackLink } from "@/components/shell/ModulePage";
import { Button } from "@/components/ui/button";
import { EntityLink } from "@/components/ui/entity-link";
import { StatusDot } from "@/components/ui/pill";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { StatePanel } from "@/components/ui/state-panel";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useAgents, useProjects } from "@/hooks/useCatalog";
import { useApp, useAppEnvironmentIndex, useAppEnvironments, useReleasesPaged } from "@/hooks/useDelivery";
import { useClusters, useEnvironments } from "@/hooks/useInfra";
import { useMembers } from "@/hooks/useMembers";
import { useVisiblePolling } from "@/hooks/usePolling";
import { useI18n } from "@/lib/i18n";
import { navigate, replaceHash, type AppTab } from "@/lib/router";
import { useSession } from "@/lib/session";
import { useFormat } from "@/lib/useFormat";
import { cn } from "@/lib/cn";

/**
 * Application detail workbench with 1st-level environment isolation.
 * Profile is shared across all environments; config, deploy, logs, and ingress are environment-scoped.
 */
export function AppDetailPage({
  appId,
  tab,
  environment,
  conflictDeployId,
}: {
  appId: string;
  tab: AppTab;
  originRunId?: string;
  environment?: string;
  conflictDeployId?: string;
}) {
  const { t } = useI18n();
  const format = useFormat();
  const session = useSession();

  const appState = useApp(session.config, appId);
  const environmentsState = useEnvironments(session.config);
  const appEnvironmentsState = useAppEnvironments(session.config, appId);
  const clustersState = useClusters(session.config);
  const { members } = useMembers(session.config);
  const agentsState = useAgents(session.config);
  const projectsState = useProjects(session.config);
  const archivedProjectsState = useProjects(session.config, true);
  const projectMap = useMemo(() => {
    const map = new Map<string, { name: string; archived: boolean }>();
    for (const project of archivedProjectsState.data ?? []) {
      map.set(project.id, { name: project.name, archived: true });
    }
    for (const project of projectsState.data ?? []) {
      map.set(project.id, { name: project.name, archived: false });
    }
    return map;
  }, [projectsState.data, archivedProjectsState.data]);

  const app = appState.data?.id === appId ? appState.data : undefined;
  const environments = environmentsState.data ?? [];
  const appEnvironments = appEnvironmentsState.data ?? [];
  const clusters = clustersState.data ?? [];

  usePageCrumb(app ? [app.name] : null);

  const envIndex = useAppEnvironmentIndex(session.config, environments);

  const environmentsForApp = useMemo(() => {
    const known = new Set(appEnvironments.map((item) => item.environment_id));
    const scoped = envIndex.data?.byApp.get(appId);
    const related = environments.filter((item) => known.has(item.id) || scoped?.has(item.id));
    const relatedIds = new Set(related.map((item) => item.id));
    return [...related, ...environments.filter((item) => !relatedIds.has(item.id))];
  }, [environments, appEnvironments, envIndex.data, appId]);

  const [environmentId, setEnvironmentId] = useState<string | null>(environment ?? null);
  const [logTarget, setLogTarget] = useState<{ pod: string; clusterId?: string } | undefined>(undefined);
  const [activeAlertCount, setActiveAlertCount] = useState(0);

  useEffect(() => {
    if (!environment) return;
    if (environmentsForApp.some((item) => item.id === environment)) {
      setEnvironmentId((current) => (current === environment ? current : environment));
    }
  }, [environment, environmentsForApp]);

  useEffect(() => {
    if (environmentId && environmentsForApp.length === 0) return;
    if (environmentId && environmentsForApp.some((item) => item.id === environmentId)) return;
    const latestEnv = [...appEnvironments]
      .filter((item) => Boolean(item.last_release_at))
      .sort((a, b) => Date.parse(b.last_release_at ?? "") - Date.parse(a.last_release_at ?? ""))[0];
    const preferred = environmentsForApp.find((item) => item.id === latestEnv?.environment_id);
    setEnvironmentId(preferred?.id ?? environmentsForApp[0]?.id ?? null);
  }, [environmentsForApp, environmentId, appEnvironments]);

  const releasesState = useReleasesPaged(session.config, appId, environmentId);
  const releases = releasesState.items.filter((release) => release.app_id === appId);

  useVisiblePolling(
    releasesState.reload,
    releases.some((release) => release.state === "created" || release.state === "deploying"),
    4000,
  );

  const selectedEnvironment = environmentsForApp.find((item) => item.id === environmentId) ?? null;

  const envTones = useMemo(() => {
    const tones = new Map<string, AppHealthTone>();
    const perApp = envIndex.data?.byApp.get(appId);
    for (const env of environmentsForApp) {
      const states = perApp?.get(env.id)?.states ?? [];
      tones.set(env.id, targetToneOf(states));
    }
    return tones;
  }, [envIndex.data, appId, environmentsForApp]);

  const actorNames = useMemo(() => {
    const names = new Map<string, string>();
    for (const member of members) names.set(member.user_id, memberName(member));
    for (const agent of agentsState.data ?? []) names.set(agent.id, agent.name);
    return names;
  }, [members, agentsState.data]);

  const clusterNames = useMemo(() => {
    const names = new Map<string, string>();
    for (const cluster of clusters) names.set(cluster.id, cluster.name);
    for (const env of environments) {
      for (const cluster of env.clusters ?? []) {
        if (cluster.cluster_name) names.set(cluster.cluster_id, cluster.cluster_name);
      }
    }
    return names;
  }, [clusters, environments]);

  if (appState.loading && !app) {
    return (
      <PagePad wide>
        <StatePanel kind="loading" title={t("common.loading")} />
      </PagePad>
    );
  }

  if (!app) {
    const failure = appState.failure;
    return (
      <PagePad wide>
        {failure?.code === "not_found" ? (
          <StatePanel
            kind="notFound"
            title={t("apps.notFound.title")}
            body={t("apps.notFound.body")}
            action={
              <Button size="sm" variant="primary" onClick={() => navigate("apps")}>
                {t("apps.back")}
              </Button>
            }
          />
        ) : failure?.code === "app_not_authorized" || failure?.code === "forbidden" ? (
          <StatePanel
            kind="permission"
            title={t("apps.forbidden.title")}
            body={t("apps.forbidden.body")}
            action={
              <Button size="sm" onClick={() => navigate("apps")}>
                {t("apps.back")}
              </Button>
            }
          />
        ) : failure ? (
          <ErrorNotice failure={failure} onRetry={appState.reload} />
        ) : (
          <StatePanel kind="loading" title={t("common.loading")} />
        )}
      </PagePad>
    );
  }

  const canEditProfile =
    app.owner_id === session.user?.id || session.role === "admin" || session.role === "superadmin";
  const canEditConfig = session.can("app.config.save");
  const isEnvScoped = tab !== "profile";
  const trunk = trunkBranchOf(app);
  const sourceLabel = app.source === "git" ? shortSource(app.git?.repository ?? "") : shortSource(app.image?.reference ?? "");
  const hasRunningRelease = releases.some(
    (release) => release.environment_id === environmentId && (release.state === "succeeded" || release.state === "partial"),
  );

  const goToTab = (nextTab: AppTab, nextEnvId: string | null = environmentId) => {
    if (nextTab === "profile") {
      replaceHash(`apps/${app.id}/profile`);
      return;
    }
    if (nextEnvId) {
      replaceHash(`apps/${app.id}/${nextEnvId}/${nextTab}`);
    } else {
      replaceHash(`apps/${app.id}/${nextTab}`);
    }
  };

  const selectEnvironment = (nextEnvId: string) => {
    setEnvironmentId(nextEnvId);
    if (tab !== "profile") {
      replaceHash(`apps/${app.id}/${nextEnvId}/${tab}`);
    }
  };

  const openConflict = (deployId: string) => {
    const envSegment = environmentId ?? environmentsForApp[0]?.id;
    if (envSegment) {
      navigate(`apps/${app.id}/${envSegment}/deploy/conflict/${deployId}`);
    }
  };

  const closeConflict = () => {
    const envSegment = environmentId ?? environmentsForApp[0]?.id;
    if (envSegment) {
      navigate(`apps/${app.id}/${envSegment}/deploy`);
    } else {
      navigate(`apps/${app.id}/deploy`);
    }
  };

  const header = (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <BackLink label={t("apps.back")} onClick={() => navigate("apps")} />
        <span className="text-small text-ink-4">·</span>
        <span className="min-w-0 truncate text-small text-ink-4">{t("apps.updated", { time: format.relative(app.updated_at) })}</span>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-4 rounded-xl border border-line bg-surface px-4 py-3.5 shadow-sm transition-colors">
        <div className="flex min-w-0 items-center gap-3.5">
          <EntityAvatar value={app.avatar} name={app.name} size={44} fallback={<AppMark size={44} />} />
          <div className="min-w-0">
            <div className="flex flex-wrap items-center gap-2">
              <h1 className="m-0 truncate text-h2 font-semibold tracking-tight text-ink">{app.name}</h1>
              {sourceLabel ? (
                <span className="inline-flex max-w-full items-center gap-1.5 rounded-pill border border-line bg-surface-2 px-2.5 py-0.5 text-micro text-ink-2 sm:max-w-[300px]">
                  {app.source === "git" ? (
                    <GitBranch className="h-3 w-3 flex-none text-ink-4" aria-hidden="true" />
                  ) : (
                    <Container className="h-3 w-3 flex-none text-ink-4" aria-hidden="true" />
                  )}
                  <span className="truncate font-mono" title={sourceLabel}>
                    {sourceLabel}
                  </span>
                  {trunk ? (
                    <span className="flex-none rounded-xs bg-surface-3 px-1 font-mono text-[10px] text-ink">
                      {trunk}
                    </span>
                  ) : null}
                </span>
              ) : null}
              {(app.project_ids ?? []).map((pid) => {
                const proj = projectMap.get(pid);
                if (!proj) return null;
                return (
                  <EntityLink
                    key={pid}
                    kind="project"
                    id={pid}
                    name={proj.name}
                    variant="pill"
                    showIcon
                    className={proj.archived ? "border-dashed opacity-65" : undefined}
                  />
                );
              })}
            </div>
          </div>
        </div>

        {/* Right-side header controls: responsible agent + object alert subscription + environment switcher */}
        <div className="flex flex-wrap items-center gap-2">
          <ResponsibleAgentControl
            objectKind="app"
            objectId={app.id}
            objectName={app.name}
            canManage={canEditProfile}
          />
          <ObjectAlertControls
            scopeKind="app"
            scopeId={app.id}
            onOpenAlerts={() => goToTab("alerts")}
            onActiveCountChange={setActiveAlertCount}
          />
          <div
            className={cn(
              "flex items-center gap-2 transition-all duration-150",
              isEnvScoped ? "opacity-100" : "pointer-events-none hidden opacity-0",
            )}
          >
            {environmentsForApp.length > 0 ? (
              <div className="flex w-full items-center gap-1 sm:w-auto">
                <Select value={environmentId ?? ""} onValueChange={selectEnvironment}>
                  <SelectTrigger
                    aria-label={t("apps.env.switch")}
                    className="h-9 min-w-0 flex-1 rounded-lg border-line bg-surface-2/70 font-medium text-ink transition-colors hover:bg-surface-2 sm:w-auto sm:flex-none sm:min-w-[168px]"
                  >
                    <div className="flex items-center gap-2 truncate">
                      <Layers className="h-3.5 w-3.5 flex-none text-ink-4" aria-hidden="true" />
                      <SelectValue placeholder={t("apps.env.select")} />
                    </div>
                  </SelectTrigger>
                  <SelectContent align="end">
                    <SelectGroup>
                      {environmentsForApp.map((env) => {
                        const tone = envTones.get(env.id) ?? "off";
                        return (
                          <SelectItem key={env.id} value={env.id}>
                            <span className="inline-flex items-center gap-2">
                              <StatusDot tone={tone === "off" ? "off" : tone} />
                              <span>{env.name}</span>
                            </span>
                          </SelectItem>
                        );
                      })}
                    </SelectGroup>
                  </SelectContent>
                </Select>
                {selectedEnvironment ? (
                  <EntityLink
                    kind="environment"
                    id={selectedEnvironment.id}
                    name={selectedEnvironment.name}
                    label={t("infra.env.open", { name: selectedEnvironment.name })}
                    variant="plain"
                    className="grid size-9 flex-none place-items-center rounded-lg border border-line bg-surface-2/70 text-ink-3 hover:border-line-2 hover:bg-surface-2 hover:text-ink"
                  >
                    <ArrowUpRight className="h-3.5 w-3.5" aria-hidden="true" />
                  </EntityLink>
                ) : null}
              </div>
            ) : (
              <Button size="sm" variant="ghost" onClick={() => navigate("infra/environments")}>
                <Layers className="ic" aria-hidden="true" />
                {t("apps.env.empty")}
              </Button>
            )}
          </div>
        </div>
      </div>

      <Tabs value={tab} onValueChange={(next) => {
        if (next !== "logs") setLogTarget(undefined);
        goToTab(next as AppTab);
      }}>
        <TabsList>
          <TabsTrigger value="deploy">
            <Rocket className="h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.module.deploy")}
          </TabsTrigger>
          <TabsTrigger value="deployment">
            <Server className="h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.module.deployment")}
          </TabsTrigger>
          <TabsTrigger value="config">
            <SlidersHorizontal className="h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.module.config")}
          </TabsTrigger>
          <TabsTrigger value="logs">
            <ScrollText className="h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.module.logs")}
          </TabsTrigger>
          <TabsTrigger value="ingress">
            <Globe className="h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.module.ingress")}
          </TabsTrigger>
          <TabsTrigger value="monitoring">
            <Activity className="h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.module.monitoring")}
          </TabsTrigger>
          <TabsTrigger value="alerts">
            <Bell className="h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.module.alerts")}
            {activeAlertCount > 0 ? (
              <span className="ml-1 rounded-pill bg-err px-1.5 font-mono text-[10px] font-semibold leading-4 text-white">
                {activeAlertCount}
              </span>
            ) : null}
          </TabsTrigger>
          <span className="my-2.5 w-px flex-none bg-line" aria-hidden="true" />
          <TabsTrigger value="profile">
            <FileText className="h-3.5 w-3.5" aria-hidden="true" />
            {t("apps.module.profile")}
          </TabsTrigger>
        </TabsList>
      </Tabs>
    </div>
  );

  return (
    <PageScaffold wide resetKey={`${app.id}:${tab}:${environmentId ?? "none"}`} header={header}>
      {appState.failure ? <ErrorNotice failure={appState.failure} onRetry={appState.reload} className="mb-4" /> : null}

      <div className="animate-rise motion-reduce:animate-none">
        {tab === "profile" ? (
          <ProfileModule app={app} canEdit={canEditProfile} onSaved={appState.reload} />
        ) : tab === "deployment" ? (
          <DeploymentModule
            app={app}
            environment={selectedEnvironment}
            clusterNames={clusterNames}
            onOpenPodLogs={(podName, clusterId) => {
              setLogTarget({ pod: podName, clusterId });
              goToTab("logs");
            }}
          />
        ) : tab === "config" ? (
          <ConfigModule
            app={app}
            environments={environmentsForApp}
            environment={selectedEnvironment}
            canEdit={canEditConfig}
            actorNames={actorNames}
            hasRunningRelease={hasRunningRelease}
            onSaved={() => {
              appState.reload();
              appEnvironmentsState.reload();
              releasesState.reload();
            }}
          />
        ) : tab === "logs" ? (
          <LogsModule app={app} environment={selectedEnvironment} initialTarget={logTarget} />
        ) : tab === "ingress" ? (
          <IngressModule app={app} environment={selectedEnvironment} />
        ) : tab === "monitoring" ? (
          <EmbeddedMonitoringSection scopeKind="app" scopeId={app.id} scopeName={app.name} />
        ) : tab === "alerts" ? (
          <EmbeddedAlertingSection scopeKind="app" scopeId={app.id} scopeName={app.name} />
        ) : conflictDeployId ? (
          <ConflictResolverView
            app={app}
            deployId={conflictDeployId}
            onBack={closeConflict}
            onResumed={() => {
              releasesState.reload();
              closeConflict();
            }}
          />
        ) : (
          <DeployModule
            app={app}
            environment={selectedEnvironment}
            releases={releases}
            releasesLoading={releasesState.loading}
            actorNames={actorNames}
            clusterNames={clusterNames}
            onReloadReleases={() => {
              releasesState.reload();
              appEnvironmentsState.reload();
              envIndex.reload();
            }}
            onOpenConflict={openConflict}
          />
        )}
      </div>
    </PageScaffold>
  );
}
