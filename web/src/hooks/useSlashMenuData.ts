import { useEffect, useMemo, useState } from "react";

import type { ClientConfig } from "@/lib/api";
import {
  listMcpConnections,
  listRuntimeMCPServers,
  listRuntimeSkills,
  listSkills,
  type Agent,
  type RuntimeMCPServer,
  type RuntimeSkill,
  type Skill,
} from "@/lib/catalog";
import { listTopicResources, type TopicResource } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import type { Connection } from "@/lib/identity";
import { listRepositories, type WorkspaceRepository } from "@/lib/repositories";
import { peekShared, readShared } from "@/lib/resourceCache";
import { buildSlashItems, collectAgentRuntimeTargets, type SlashItem } from "@/lib/slashMenu";

const EMPTY_CONFIG: ClientConfig = { baseUrl: "", workspaceId: "", token: "" };
/** Reuse slash menu catalog and runtime probe results for 30s so repeated `/` triggers stay instant. */
const SLASH_CACHE_REUSE_MS = 30_000;

function sharedKey(config: ClientConfig, suffix: string): string {
  return `${config.baseUrl}|${config.workspaceId ?? ""}|${config.token ? "t" : ""}|${suffix}`;
}

export interface UseSlashMenuDataOptions {
  config?: ClientConfig;
  /** Only load remote catalogs and runtime probes once the menu is opened. */
  enabled: boolean;
  /** Participating or selected agents whose bound and runtime extensions should appear. */
  agents: readonly Agent[];
  /** Current topic id for lazily loading shared topic files when `topicResources` is omitted. */
  topicId?: string;
  /** Already-loaded topic resources (reused directly without issuing a duplicate request). */
  topicResources?: readonly TopicResource[];
  canUpload?: boolean;
  canOpenSubtopic?: boolean;
}

export interface SlashMenuDataState {
  items: SlashItem[];
  loading: boolean;
}

/**
 * Lazily aggregates skills, MCP servers, topic files, repositories, and actions for the `/` composer menu.
 *
 * Reads directly through the shared resource cache using the same keys as catalog hooks,
 * so fetches stay idle until `enabled` turns true and reuse any cached data immediately.
 */
export function useSlashMenuData({
  config,
  enabled,
  agents,
  topicId,
  topicResources,
  canUpload = true,
  canOpenSubtopic = false,
}: UseSlashMenuDataOptions): SlashMenuDataState {
  const { t } = useI18n();
  const effectiveConfig = config ?? EMPTY_CONFIG;
  const workspaceId = effectiveConfig.workspaceId ?? "";
  const ready = Boolean(enabled && workspaceId && effectiveConfig.token);

  const [workspaceSkills, setWorkspaceSkills] = useState<Skill[]>([]);
  const [workspaceMcp, setWorkspaceMcp] = useState<Connection[]>([]);
  const [repositories, setRepositories] = useState<WorkspaceRepository[]>([]);
  const [runtimeSkills, setRuntimeSkills] = useState<Map<string, RuntimeSkill[]>>(() => new Map());
  const [runtimeMcp, setRuntimeMcp] = useState<Map<string, RuntimeMCPServer[]>>(() => new Map());
  const [catalogLoading, setCatalogLoading] = useState(false);

  const needWorkspaceMcp = agents.length === 0;
  const machineIds = useMemo(() => {
    const targets = collectAgentRuntimeTargets(agents);
    return [...new Set(targets.map((target) => target.machineId))].sort();
  }, [agents]);
  const machineKey = machineIds.join(",");

  useEffect(() => {
    if (!ready) {
      setCatalogLoading(false);
      return;
    }

    let cancelled = false;
    const handles: Array<{ release: () => void }> = [];
    const pending: Array<Promise<void>> = [];

    const loadShared = <T,>(
      suffix: string,
      loader: (signal: AbortSignal) => Promise<T>,
      apply: (value: T) => void,
    ) => {
      const key = sharedKey(effectiveConfig, suffix);
      const cached = peekShared<T>(key, { reuseMs: SLASH_CACHE_REUSE_MS });
      if (cached) {
        apply(cached.value);
        return;
      }
      const handle = readShared(key, loader, { reuseMs: SLASH_CACHE_REUSE_MS });
      handles.push(handle);
      pending.push(
        handle.promise
          .then((value) => {
            if (!cancelled) apply(value);
          })
          .catch(() => undefined),
      );
    };

    loadShared(
      "skills",
      (signal) => listSkills(effectiveConfig, workspaceId, signal),
      (list) => setWorkspaceSkills(list),
    );

    if (needWorkspaceMcp) {
      loadShared(
        "mcp",
        (signal) => listMcpConnections(effectiveConfig, workspaceId, signal),
        (list) => setWorkspaceMcp(list),
      );
    }

    loadShared(
      "repositories",
      (signal) => listRepositories(effectiveConfig, workspaceId, signal),
      (list) => setRepositories(list),
    );

    for (const machineId of machineIds) {
      loadShared(
        `runtime-skills:${machineId}`,
        (signal) => listRuntimeSkills(effectiveConfig, workspaceId, machineId, signal),
        (list) =>
          setRuntimeSkills((prev) => {
            const copy = new Map(prev);
            copy.set(machineId, list);
            return copy;
          }),
      );
      loadShared(
        `runtime-mcp:${machineId}`,
        (signal) => listRuntimeMCPServers(effectiveConfig, workspaceId, machineId, signal),
        (list) =>
          setRuntimeMcp((prev) => {
            const copy = new Map(prev);
            copy.set(machineId, list);
            return copy;
          }),
      );
    }

    if (pending.length === 0) {
      setCatalogLoading(false);
    } else {
      setCatalogLoading(true);
      void Promise.all(pending).finally(() => {
        if (!cancelled) setCatalogLoading(false);
      });
    }

    return () => {
      cancelled = true;
      for (const handle of handles) handle.release();
    };
  }, [ready, effectiveConfig.baseUrl, workspaceId, effectiveConfig.token, needWorkspaceMcp, machineKey]);

  // Lazily read topic files when the caller did not pass preloaded topicResources (e.g. BotWorkbench, TopicCard).
  const [fetchedResources, setFetchedResources] = useState<{ topicId: string; items: TopicResource[] }>({
    topicId: "",
    items: [],
  });
  const [resourcesLoading, setResourcesLoading] = useState(false);

  useEffect(() => {
    if (!ready || !topicId || topicResources !== undefined) {
      setResourcesLoading(false);
      return;
    }
    const controller = new AbortController();
    setResourcesLoading(true);
    listTopicResources(effectiveConfig, topicId, controller.signal)
      .then((items) => {
        if (!controller.signal.aborted) setFetchedResources({ topicId, items });
      })
      .catch(() => undefined)
      .finally(() => {
        if (!controller.signal.aborted) setResourcesLoading(false);
      });
    return () => controller.abort();
  }, [ready, effectiveConfig.baseUrl, workspaceId, effectiveConfig.token, topicId, topicResources]);

  const effectiveTopicResources =
    topicResources ?? (topicId && fetchedResources.topicId === topicId ? fetchedResources.items : []);

  const items = useMemo(
    () =>
      buildSlashItems({
        agents,
        workspaceSkills,
        workspaceMcp,
        runtimeSkillsByMachine: runtimeSkills,
        runtimeMcpByMachine: runtimeMcp,
        topicResources: effectiveTopicResources,
        repositories,
        uploadLabel: t("chat.slash.uploadFile"),
        subtopicLabel: t("chat.slash.subtopic"),
        canUpload,
        canOpenSubtopic,
      }),
    [
      agents,
      workspaceSkills,
      workspaceMcp,
      runtimeSkills,
      runtimeMcp,
      effectiveTopicResources,
      repositories,
      t,
      canUpload,
      canOpenSubtopic,
    ],
  );

  return { items, loading: Boolean(ready && (catalogLoading || resourcesLoading)) };
}
