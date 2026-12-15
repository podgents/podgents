import { useMemo, useState } from "react";
import { Plus } from "lucide-react";

import { AppCreateSheet } from "@/components/apps/AppCreateSheet";
import { BuildTargetChip, BuildTargetSheet } from "@/components/apps/BuildTargetSheet";
import { DeployDialog } from "@/components/apps/DeployDialog";
import { targetToneOf, worstTone, type AppHealthTone } from "@/components/apps/shared";
import { AppCard } from "@/components/console/widgets/AppWidget";
import { ModuleCreateCard, ModulePage } from "@/components/shell/ModulePage";
import { AutoLoadMore } from "@/components/ui/auto-load-more";
import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/ui/segmented";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { useApps, useAppsPaged, useAppEnvironmentIndex, useBuildTarget } from "@/hooks/useDelivery";
import { useProjects } from "@/hooks/useCatalog";
import { useClusters, useEnvironments } from "@/hooks/useInfra";
import { useMembers } from "@/hooks/useMembers";
import { useWorkspaceOpsAssignments } from "@/hooks/useOps";
import type { App, AppSource } from "@/lib/delivery";
import type { Environment } from "@/lib/infra";
import { useI18n } from "@/lib/i18n";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";

type SourceFilter = "all" | AppSource;
type HealthFilter = "all" | "ok" | "run" | "attention" | "off";
type Sort = "updated" | "name" | "health" | "version";

const TONE_RANK: Record<AppHealthTone, number> = { err: 0, warn: 1, run: 2, ok: 3, off: 4 };

const byUpdated = (left: App, right: App) => Date.parse(right.updated_at) - Date.parse(left.updated_at);

/** Apps as a delivery fleet: each card shows where it runs and whether that is healthy before any metadata. */
export function AppsPage() {
  const { t, locale } = useI18n();
  const session = useSession();
  const [query, setQuery] = useState("");
  const [sort, setSort] = useState<Sort>("updated");
  const [source, setSource] = useState<SourceFilter>("all");
  const [projectId, setProjectId] = useState("all");
  const [health, setHealth] = useState<HealthFilter>("all");
  const [creating, setCreating] = useState<AppSource | null>(null);
  const [targetOpen, setTargetOpen] = useState(false);
  const [deployTarget, setDeployTarget] = useState<{ app: App; environment: Environment } | null>(null);
  // One build target read shared by the chip and the sheet, so saving updates both.
  const buildTarget = useBuildTarget(session.config);
  /** Client-side search, filters and sorts need every record, not just the current window. */
  const needsFullSet =
    Boolean(query.trim()) || source !== "all" || projectId !== "all" || health !== "all" || sort !== "updated";
  const appsState = useAppsPaged(session.config);
  const fullAppsState = useApps(session.config, needsFullSet);
  const projectsState = useProjects(session.config);
  const archivedProjectsState = useProjects(session.config, true);
  const environmentsState = useEnvironments(session.config);
  const clustersState = useClusters(session.config);
  const environments = environmentsState.data ?? [];
  const clusterNames = useMemo(
    () => new Map((clustersState.data ?? []).map((cluster) => [cluster.id, cluster.name])),
    [clustersState.data],
  );
  const { members } = useMembers(session.config);
  const opsAssignments = useWorkspaceOpsAssignments(session.config);
  const membersById = useMemo(() => new Map(members.map((member) => [member.user_id, member])), [members]);
  const envIndex = useAppEnvironmentIndex(session.config, environments);

  const apps = needsFullSet ? (fullAppsState.data ?? appsState.items) : appsState.items;
  const projects = useMemo(() => {
    const active = projectsState.data ?? [];
    const activeIds = new Set(active.map((project) => project.id));
    const linkedIds = new Set(apps.flatMap((app) => app.project_ids ?? []));
    const archivedLinked = (archivedProjectsState.data ?? []).filter(
      (project) => !activeIds.has(project.id) && (linkedIds.has(project.id) || project.id === projectId),
    );
    return [...active, ...archivedLinked];
  }, [projectsState.data, archivedProjectsState.data, apps, projectId]);
  // Environment health is a second read: until it lands, do not claim that every app is undeployed.
  const envKnown = Boolean(envIndex.data) || environments.length === 0;
  const envFailed = Boolean(envIndex.failure) && !envKnown;

  const environmentRows = useMemo(() => {
    const rows = new Map<string, { environment: Environment; id: string; name: string; tone: AppHealthTone; failed: number }[]>();
    for (const app of apps) {
      const perEnv = envIndex.data?.byApp.get(app.id);
      const list = environments
        .filter((environment) => perEnv?.has(environment.id))
        .map((environment) => {
          const states = perEnv?.get(environment.id)?.states ?? [];
          return {
            environment,
            id: environment.id,
            name: environment.name,
            tone: targetToneOf(states),
            failed: states.filter((state) => state === "failed").length,
          };
        });
      rows.set(app.id, list);
    }
    return rows;
  }, [apps, environments, envIndex.data]);

  const appTones = useMemo(() => {
    const tones = new Map<string, AppHealthTone>();
    for (const app of apps) {
      tones.set(app.id, worstTone((environmentRows.get(app.id) ?? []).map((row) => row.tone)));
    }
    return tones;
  }, [apps, environmentRows]);

  const filtered = apps
    .filter((app) => {
      if (source !== "all" && app.source !== source) return false;
      if (projectId !== "all" && !app.project_ids.includes(projectId)) return false;
      const tone = appTones.get(app.id) ?? "off";
      if (health === "ok" && tone !== "ok") return false;
      if (health === "run" && tone !== "run") return false;
      if (health === "off" && tone !== "off") return false;
      if (health === "attention" && tone !== "err" && tone !== "warn") return false;
      const text = query.trim().toLowerCase();
      if (!text) return true;
      return (
        app.name.toLowerCase().includes(text) ||
        app.description.toLowerCase().includes(text) ||
        (app.git?.repository ?? "").toLowerCase().includes(text) ||
        (app.image?.reference ?? "").toLowerCase().includes(text) ||
        projects.some((project) => app.project_ids.includes(project.id) && project.name.toLowerCase().includes(text))
      );
    })
    .sort((left, right) => {
      if (sort === "name") return left.name.localeCompare(right.name, locale);
      if (sort === "health")
        return (TONE_RANK[appTones.get(left.id) ?? "off"] - TONE_RANK[appTones.get(right.id) ?? "off"]) || byUpdated(left, right);
      if (sort === "version")
        return (Date.parse(right.latest_version?.created_at ?? "") || 0) - (Date.parse(left.latest_version?.created_at ?? "") || 0);
      return byUpdated(left, right);
    });

  // Server-declared totals label the filters even while only the first window is loaded.
  const counts = {
    all: appsState.counts.all ?? apps.length,
    git: appsState.counts.git ?? apps.filter((app) => app.source === "git").length,
    image: appsState.counts.image ?? apps.filter((app) => app.source === "image").length,
  };

  const resetFilters = () => {
    setQuery("");
    setSource("all");
    setProjectId("all");
    setHealth("all");
  };

  return (
    <>
      <ModulePage
        search={{ value: query, onChange: setQuery, placeholder: t("apps.search") }}
        sort={{
          value: sort,
          onChange: (next) => setSort(next as Sort),
          label: t("module.sort.label"),
          options: [
            { value: "updated", label: t("module.sort.updated") },
            { value: "name", label: t("module.sort.name") },
            { value: "health", label: t("module.sort.health") },
            { value: "version", label: t("module.sort.released") },
          ],
        }}
        moduleKey="apps"
        filters={
          <>
            <Segmented<SourceFilter>
              value={source}
              onValueChange={setSource}
              size="sm"
              label={t("apps.filter.source")}
              options={[
                { value: "all", label: `${t("apps.filter.all")} ${counts.all}` },
                { value: "git", label: `${t("apps.filter.git")} ${counts.git}` },
                { value: "image", label: `${t("apps.filter.image")} ${counts.image}` },
              ]}
            />
            <Select value={projectId} onValueChange={setProjectId}>
              <SelectTrigger aria-label={t("apps.filter.project")} className="h-[30px] w-[120px] flex-none text-mini">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="all">{t("apps.filter.allProjects")}</SelectItem>
                  {projects.map((project) => (
                    <SelectItem key={project.id} value={project.id}>
                      {project.archived_at ? `${project.name} (${t("projects.status.archived")})` : project.name}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            <Select value={health} onValueChange={(next) => setHealth(next as HealthFilter)}>
              <SelectTrigger aria-label={t("apps.filter.health")} className="h-[30px] w-[100px] flex-none text-mini">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="all">{t("apps.filter.allHealth")}</SelectItem>
                  <SelectItem value="ok">{t("apps.fleet.healthy")}</SelectItem>
                  <SelectItem value="run">{t("apps.fleet.deploying")}</SelectItem>
                  <SelectItem value="attention">{t("apps.fleet.attention")}</SelectItem>
                  <SelectItem value="off">{t("apps.fleet.idle")}</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </>
        }
        actions={
          <>
            <BuildTargetChip target={buildTarget} onOpen={() => setTargetOpen(true)} />
            <Button variant="primary" onClick={() => setCreating("git")}>
              <Plus className="ic" aria-hidden="true" />
              {t("apps.new")}
            </Button>
          </>
        }
        failure={needsFullSet ? (fullAppsState.failure ?? appsState.failure) : appsState.failure}
        onRetry={() => {
          appsState.reload();
          fullAppsState.reload();
        }}
        loading={needsFullSet ? fullAppsState.loading && apps.length === 0 : appsState.loading}
        total={counts.all}
        visible={needsFullSet && !fullAppsState.data ? counts.all : filtered.length}
        empty={{
          title: t("apps.empty.title"),
          prop: "box",
          expression: "happy",
          action: (
            <Button size="sm" variant="primary" onClick={() => setCreating("git")}>
              <Plus className="ic" aria-hidden="true" />
              {t("apps.new")}
            </Button>
          ),
        }}
        noMatch={{
          title: t("apps.noMatch.title"),
          action: (
            <Button size="sm" onClick={resetFilters}>
              {t("apps.noMatch.clear")}
            </Button>
          ),
        }}
        create={
          !query && source === "all" && projectId === "all" && health === "all" ? (
            <ModuleCreateCard
              title={t("apps.newCard.title")}
              body={t("apps.newCard.body")}
              action={t("apps.new")}
              onClick={() => setCreating("git")}
            />
          ) : undefined
        }
        more={
          <AutoLoadMore
            hasMore={appsState.hasMore && !needsFullSet}
            loading={appsState.loadingMore}
            onLoadMore={appsState.loadMore}
          />
        }
      >
        {filtered.map((app) => {
          const envs = environmentRows.get(app.id) ?? [];
          const canDeploy = session.can("app.release.deploy");
          const owner = membersById.get(app.owner_id);
          return (
            <AppCard
              key={app.id}
              app={app}
              envKnown={envKnown}
              envFailed={envFailed}
              envRows={envs}
              environments={environments}
              canManage={canDeploy}
              owner={owner}
              responsibleAgent={opsAssignments.forObject("app", app.id)}
              onDeploy={(environment) => setDeployTarget({ app, environment })}
            />
          );
        })}
      </ModulePage>

      <AppCreateSheet
        open={creating !== null}
        initialSource={creating ?? "git"}
        onClose={() => setCreating(null)}
        onSaved={(saved) => {
          appsState.reload();
          navigate(`apps/${saved.id}/deploy`);
        }}
      />

      <BuildTargetSheet target={buildTarget} open={targetOpen} onClose={() => setTargetOpen(false)} />

      {deployTarget ? (
        <DeployDialog
          open
          app={deployTarget.app}
          environment={deployTarget.environment}
          clusterNames={clusterNames}
          onClose={() => setDeployTarget(null)}
          onCreated={() => {
            setDeployTarget(null);
            appsState.reload();
            fullAppsState.reload();
            envIndex.reload();
          }}
        />
      ) : null}
    </>
  );
}
