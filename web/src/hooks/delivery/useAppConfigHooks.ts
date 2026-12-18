import type { ClientConfig, PageResult } from "@/lib/api";
import {
  diffAppEnvConfigVersions,
  getAppEnvConfig,
  getAppEnvConfigVersion,
  listAppConfigKeys,
  listAppEnvConfigVersions,
  listAppEnvConfigVersionsPage,
  listConfigSecretHistory,
  listConfigVariableHistory,
  type AppEnvConfig,
  type ConfigComparison,
  type ConfigKeys,
  type ConfigVersionSummary,
  type SecretRevision,
  type VariableRevision,
} from "@/lib/delivery";
import { catalogKey, isCatalogReady, useResource } from "../useCatalog";

export interface AppConfigEntry {
  environmentId: string;
  config: AppEnvConfig | null;
}

/** Config read tagged with the environment it belongs to, so a key change cannot expose the previous environment's data. */
export function useAppConfigEntry(config: ClientConfig, appId: string, environmentId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<AppConfigEntry>(
    catalogKey(config, `app:${appId}:config-entry:${environmentId ?? ""}`),
    async (signal) => {
      try {
        return {
          environmentId: environmentId ?? "",
          config: await getAppEnvConfig(config, workspaceId, appId, environmentId ?? "", signal),
        };
      } catch (error) {
        if (error && typeof error === "object" && "code" in error && (error as { code?: string }).code === "not_found") {
          return { environmentId: environmentId ?? "", config: null };
        }
        throw error;
      }
    },
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId),
  );
}

export function useAppConfig(config: ClientConfig, appId: string, environmentId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<AppEnvConfig | null>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}`),
    async (signal) => {
      try {
        return await getAppEnvConfig(config, workspaceId, appId, environmentId ?? "", signal);
      } catch (error) {
        // No config version exists before the first save: the server returns not_found, so show "unconfigured" instead of a failure.
        if (error && typeof error === "object" && "code" in error && (error as { code?: string }).code === "not_found") {
          return null;
        }
        throw error;
      }
    },
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId),
  );
}

export function useConfigVersions(config: ClientConfig, appId: string, environmentId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<ConfigVersionSummary[]>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:versions`),
    (signal) => listAppEnvConfigVersions(config, workspaceId, appId, environmentId ?? "", signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId),
  );
}

export function useConfigVersionPage(config: ClientConfig, appId: string, environmentId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<PageResult<ConfigVersionSummary[]>>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:versions:page`),
    (signal) => listAppEnvConfigVersionsPage(config, workspaceId, appId, environmentId ?? "", undefined, signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId),
  );
}

export function useConfigVersion(
  config: ClientConfig,
  appId: string,
  environmentId: string | null,
  configVersion: number | null,
) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<AppEnvConfig>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:v${configVersion ?? ""}`),
    (signal) =>
      getAppEnvConfigVersion(config, workspaceId, appId, environmentId ?? "", configVersion ?? 0, signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId) && Boolean(configVersion),
  );
}

export function useConfigDiff(
  config: ClientConfig,
  appId: string,
  environmentId: string | null,
  from: number | null,
  to: number | null,
) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<ConfigComparison>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:diff:${from ?? 0}:${to ?? 0}`),
    (signal) => diffAppEnvConfigVersions(config, workspaceId, appId, environmentId ?? "", from ?? 0, to ?? 0, signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId) && from !== null && to !== null && to > 0,
  );
}

export function useConfigKeys(config: ClientConfig, appId: string, environmentId: string | null) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<ConfigKeys>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:keys`),
    (signal) => listAppConfigKeys(config, workspaceId, appId, environmentId ?? "", signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId),
  );
}

export function useVariableHistory(
  config: ClientConfig,
  appId: string,
  environmentId: string | null,
  key: string | null,
) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<VariableRevision[]>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:variable:${key ?? ""}`),
    (signal) => listConfigVariableHistory(config, workspaceId, appId, environmentId ?? "", key ?? "", signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId) && Boolean(key),
  );
}

export function useSecretHistory(
  config: ClientConfig,
  appId: string,
  environmentId: string | null,
  key: string | null,
) {
  const workspaceId = config.workspaceId ?? "";
  return useResource<SecretRevision[]>(
    catalogKey(config, `app:${appId}:config:${environmentId ?? ""}:secret:${key ?? ""}`),
    (signal) => listConfigSecretHistory(config, workspaceId, appId, environmentId ?? "", key ?? "", signal),
    isCatalogReady(config) && Boolean(appId) && Boolean(environmentId) && Boolean(key),
  );
}
