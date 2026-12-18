import { listConnections, type ClientConfig } from "@/lib/api";
import * as del from "@/lib/delivery";
import { listDeploymentTargets, listEnvironmentScopes } from "@/lib/infra";
import { useWsPaged, useWsResource } from "./useAsyncResource";

export interface AppConfigEntry { environmentId: string; config: del.AppEnvConfig | null; }
const activeBuild = (s: string) => s === "queued" || s === "running", activeDeploy = (s: string) => s === "building" || s === "deploying";
const appRes = <T,>(k: string, fn: (c: ClientConfig, ws: string, id: string, s: AbortSignal) => Promise<T>) => (c: ClientConfig, id: string) => useWsResource(c, `app:${id}${k}`, (ws, s) => fn(c, ws, id, s), Boolean(id));
const cfgRes = <T,>(k: string, fn: (c: ClientConfig, ws: string, id: string, env: string, s: AbortSignal) => Promise<T>) => (c: ClientConfig, id: string, env: string | null) => useWsResource(c, `app:${id}:config:${env ?? ""}${k}`, (ws, s) => fn(c, ws, id, env ?? "", s), Boolean(id && env));

export const useApps = (c: ClientConfig, en = true) => useWsResource(c, "apps", (ws, s) => del.listApps(c, ws, s), en);
export const useAppsPaged = (c: ClientConfig) => useWsPaged(c, "apps:paged", (ws, w, s) => del.listAppsPage(c, ws, w, s));
export const useApp = appRes("", del.getApp);
export const useAppVersions = appRes(":versions", del.listAppVersions);
export const useAppEnvironments = appRes(":environments", del.listAppEnvironments);
export const useAppVersionsPaged = (c: ClientConfig, id: string) => useWsPaged(c, `app:${id}:versions:paged`, (ws, w, s) => del.listAppVersionsPage(c, ws, id, w, s), Boolean(id));
export const useAppBuildsPaged = (c: ClientConfig, id: string, origin?: string) => useWsPaged(c, `app:${id}:builds:paged${origin ? `:origin:${origin}` : ""}`, (ws, w, s) => del.listAppBuildsPage(c, ws, id, w, s, origin), Boolean(id));
export const useReleasesPaged = (c: ClientConfig, id: string, envId?: string | null) => useWsPaged(c, `app:${id}:releases:${envId ?? "all"}:paged`, (ws, w, s) => del.listReleasesPage(c, ws, id, envId ? { ...w, environment_id: envId } : w, s), Boolean(id) && (envId === undefined || Boolean(envId)));
export const useAppChangesPaged = (c: ClientConfig, id: string, envId: string | null) => useWsPaged(c, `app:${id}:changes:${envId ?? ""}:paged`, (ws, w, s) => del.listAppEnvChangesPage(c, ws, id, envId ?? "", w, s), Boolean(id && envId));
export const useAppBuilds = (c: ClientConfig, id: string) => useWsResource(c, `app:${id}:builds`, (ws, s) => del.listAppBuilds(c, ws, id, s), { enabled: Boolean(id), pollMs: 4000, pollWhen: (d) => Boolean(d?.some((b) => activeBuild(b.state))) });
export const useAppBuild = (c: ClientConfig, id: string, bid: string | null, lim = 200) => useWsResource(c, `app:${id}:build:${bid ?? ""}:logs:${lim}`, (ws, s) => del.getAppBuild(c, ws, id, bid ?? "", s, lim), { enabled: Boolean(id && bid), pollMs: 3000, pollWhen: (d) => Boolean(d && activeBuild(d.state)) });
export const useBuildTarget = (c: ClientConfig) => useWsResource(c, "app:build-target", (ws, s) => del.getBuildTarget(c, ws, s));
export const useAppConfigEntry = (c: ClientConfig, id: string, envId: string | null) => useWsResource<AppConfigEntry>(c, `app:${id}:config-entry:${envId ?? ""}`, async (ws, s) => ({ environmentId: envId ?? "", config: await del.getAppEnvConfig(c, ws, id, envId ?? "", s) }), { enabled: Boolean(id && envId), notFound: { environmentId: envId ?? "", config: null } });
export const useAppConfig = (c: ClientConfig, id: string, envId: string | null) => useWsResource<del.AppEnvConfig | null>(c, `app:${id}:config:${envId ?? ""}`, (ws, s) => del.getAppEnvConfig(c, ws, id, envId ?? "", s), { enabled: Boolean(id && envId), notFound: null });
export const useConfigVersions = cfgRes(":versions", del.listAppEnvConfigVersions);
export const useConfigVersionPage = cfgRes(":versions:page", (c, ws, id, env, s) => del.listAppEnvConfigVersionsPage(c, ws, id, env, undefined, s));
export const useConfigKeys = cfgRes(":keys", del.listAppConfigKeys);
export const useConfigVersion = (c: ClientConfig, id: string, env: string | null, v: number | null) => useWsResource(c, `app:${id}:config:${env ?? ""}:v${v ?? ""}`, (ws, s) => del.getAppEnvConfigVersion(c, ws, id, env ?? "", v ?? 0, s), Boolean(id && env && v));
export const useConfigDiff = (c: ClientConfig, id: string, env: string | null, from: number | null, to: number | null) => useWsResource(c, `app:${id}:config:${env ?? ""}:diff:${from ?? 0}:${to ?? 0}`, (ws, s) => del.diffAppEnvConfigVersions(c, ws, id, env ?? "", from ?? 0, to ?? 0, s), Boolean(id && env) && from !== null && to !== null && to > 0);
export const useVariableHistory = (c: ClientConfig, id: string, env: string | null, key: string | null) => useWsResource(c, `app:${id}:config:${env ?? ""}:variable:${key ?? ""}`, (ws, s) => del.listConfigVariableHistory(c, ws, id, env ?? "", key ?? "", s), Boolean(id && env && key));
export const useSecretHistory = (c: ClientConfig, id: string, env: string | null, key: string | null) => useWsResource(c, `app:${id}:config:${env ?? ""}:secret:${key ?? ""}`, (ws, s) => del.listConfigSecretHistory(c, ws, id, env ?? "", key ?? "", s), Boolean(id && env && key));
export const useRelease = (c: ClientConfig, id: string, rid: string | null) => useWsResource(c, `app:${id}:release:${rid ?? ""}`, (ws, s) => del.getRelease(c, ws, id, rid ?? "", s), { enabled: Boolean(id && rid), pollMs: 2000, pollWhen: (d) => Boolean(d && (d.state === "created" || d.state === "deploying" || d.health_receipt?.status === "observing")) });
export const useAppInstances = (c: ClientConfig, id: string, env: string | null, f: del.InstanceFilter, en = true) => useWsResource(c, `app:${id}:instances:${env ?? ""}:${f.cluster_id ?? ""}|${f.state ?? ""}|${f.q ?? ""}`, (ws, s) => del.listAppInstances(c, ws, id, env ?? "", f, s), { enabled: Boolean(id && env) && en, pollMs: 15000 });
export const useAppInstanceLogs = (c: ClientConfig, id: string, env: string | null, pod: string | null, q: del.LogQuery, en: boolean) => useWsResource(c, `app:${id}:logs:${env ?? ""}:${pod ?? ""}|${q.cluster_id ?? ""}|${q.keyword ?? ""}|${q.since ?? ""}|${q.tail ?? ""}`, (ws, s) => del.getAppInstanceLogs(c, ws, id, env ?? "", pod ?? "", q, s), Boolean(id && env && pod) && en);
export const useDeliveryConnections = (c: ClientConfig) => useWsResource(c, "app:connections", async (ws, s) => (await listConnections(c, ws, s)).filter((x) => x.kind === "git" || x.kind === "registry"));
export const useAppDeploys = (c: ClientConfig, id: string, env: string | null) => useWsResource(c, `app:${id}:deploys:${env ?? ""}`, (ws, s) => del.listAppDeploys(c, ws, id, env ?? undefined, s), { enabled: Boolean(id && env), pollMs: 3000, pollWhen: (d) => Boolean(d?.some((x) => activeDeploy(x.state))) });
export const useAppDeploy = (c: ClientConfig, id: string, did: string | null) => useWsResource(c, `app:${id}:deploy:${did ?? ""}`, (ws, s) => del.getAppDeploy(c, ws, id, did ?? "", s), { enabled: Boolean(id && did), pollMs: 3000, pollWhen: (d) => Boolean(d && activeDeploy(d.state)) });
export const useAppGitBranches = (c: ClientConfig, id: string, en: boolean) => useWsResource(c, `app:${id}:git:branches`, (ws, s) => del.listAppGitBranches(c, ws, id, s), Boolean(id) && en);
export const useAppGitCommits = (c: ClientConfig, id: string, branch: string | undefined, en: boolean, lim = 20) => useWsResource(c, `app:${id}:git:commits:${branch ?? ""}:${lim}`, (ws, s) => del.listAppGitCommits(c, ws, id, branch, lim, s), Boolean(id && branch) && en);
export const useAppEnvironmentLogs = (c: ClientConfig, id: string, env: string | null, q: del.UnifiedLogQuery, en = true) => useWsResource(c, `app:${id}:env:${env ?? ""}:logs:${JSON.stringify(q)}`, (ws, s) => del.queryAppEnvironmentLogs(c, ws, id, env ?? "", q, s), Boolean(id && env) && en);
export const useEnvironmentServices = (c: ClientConfig, env: string | null, en = true) => useWsResource(c, `env:${env ?? ""}:services`, (ws, s) => del.listEnvironmentServices(c, ws, env ?? "", s), Boolean(env) && en);

export function useAppEnvironmentIndex(c: ClientConfig, envs: { id: string; name: string; cluster_ids?: string[] }[]) {
  const ids = envs.map((e) => e.id).sort();
  return useWsResource(c, `app:env-index:${ids.join(",")}`, async (ws, s) => {
    const [scopes, targets] = await Promise.all([Promise.all(ids.map((id) => listEnvironmentScopes(c, ws, id, s))), Promise.all(ids.map((id) => listDeploymentTargets(c, ws, id, s)))]);
    const byApp = new Map<string, Map<string, { clusterIds: string[]; states: string[] }>>();
    ids.forEach((envId, i) => { for (const sc of scopes[i] ?? []) { const ex = new Set(sc.deltas?.exit ?? []), m = byApp.get(sc.app_id) ?? new Map(); m.set(envId, { clusterIds: (sc.cluster_ids ?? []).filter((id) => !ex.has(id)), states: (targets[i] ?? []).filter((t) => t.app_id === sc.app_id && t.environment_id === envId).map((t) => t.state) }); byApp.set(sc.app_id, m); } });
    return { nameById: new Map(envs.map((e) => [e.id, e.name])), clusterIdsByEnv: new Map(ids.map((id) => [id, envs.find((e) => e.id === id)?.cluster_ids ?? []])), byApp };
  }, ids.length > 0);
}
