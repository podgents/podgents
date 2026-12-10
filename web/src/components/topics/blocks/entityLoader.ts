import { useEffect, useState } from "react";

import { listMembers, type ClientConfig } from "@/lib/api";
import { listAgents, listMachines, listProjects, listWorkGroups, type Agent, type Machine, type Project, type WorkGroup } from "@/lib/catalog";
import { getTopic, type Topic } from "@/lib/conversation";
import { listApps, type App } from "@/lib/delivery";
import type { Member } from "@/lib/identity";
import { listClusters, listEnvironments, type Cluster, type Environment } from "@/lib/infra";
import type { EntityCardKind, FormEntityKind } from "@/lib/richBlocks";
import { listWorkflows, type Workflow } from "@/lib/workflows";

export type LoadableEntityKind = EntityCardKind | FormEntityKind;

export interface EntityOptionItem {
  id: string;
  label: string;
  subtitle?: string;
}

interface CacheEntry<T> {
  value?: T;
  promise?: Promise<T>;
  fetchedAt: number;
}

const CACHE_TTL_MS = 30_000;
const collectionCache = new Map<string, CacheEntry<unknown[]>>();
const topicCache = new Map<string, CacheEntry<Topic | null>>();

function scopeKey(config: ClientConfig, kind: string): string {
  return `${config.baseUrl}|${config.workspaceId ?? ""}|${kind}`;
}

async function loadCollection<T>(
  config: ClientConfig,
  kind: string,
  fetcher: () => Promise<T[]>,
): Promise<T[]> {
  const key = scopeKey(config, kind);
  const cached = collectionCache.get(key);
  const now = Date.now();
  if (cached?.value && now - cached.fetchedAt < CACHE_TTL_MS) {
    return cached.value as T[];
  }
  if (cached?.promise) {
    return cached.promise as Promise<T[]>;
  }
  const promise = fetcher()
    .then((items) => {
      collectionCache.set(key, { value: items as unknown[], fetchedAt: Date.now() });
      return items;
    })
    .catch(() => {
      collectionCache.delete(key);
      return [] as T[];
    });
  collectionCache.set(key, { promise: promise as Promise<unknown[]>, fetchedAt: now });
  return promise;
}

export async function fetchEntityCollection(config: ClientConfig, kind: LoadableEntityKind): Promise<unknown[]> {
  const ws = config.workspaceId ?? "";
  if (!ws || !config.token) return [];
  switch (kind) {
    case "app":
      return loadCollection<App>(config, "app", () => listApps(config, ws));
    case "agent":
      return loadCollection<Agent>(config, "agent", () => listAgents(config, ws));
    case "automation":
      return loadCollection<Workflow>(config, "automation", () => listWorkflows(config, ws));
    case "machine":
      return loadCollection<Machine>(config, "machine", () => listMachines(config, ws));
    case "cluster":
      return loadCollection<Cluster>(config, "cluster", () => listClusters(config, ws));
    case "environment":
      return loadCollection<Environment>(config, "environment", () => listEnvironments(config, ws));
    case "project":
      return loadCollection<Project>(config, "project", () => listProjects(config, ws));
    case "group":
      return loadCollection<WorkGroup>(config, "group", () => listWorkGroups(config, ws));
    case "member":
      return loadCollection<Member>(config, "member", () => listMembers(config, ws));
    default:
      return [];
  }
}

export async function fetchTopicById(config: ClientConfig, topicId: string): Promise<Topic | null> {
  if (!config.workspaceId || !config.token || !topicId) return null;
  const key = scopeKey(config, `topic:${topicId}`);
  const cached = topicCache.get(key);
  const now = Date.now();
  if (cached && cached.value !== undefined && now - cached.fetchedAt < CACHE_TTL_MS) {
    return cached.value;
  }
  if (cached?.promise) return cached.promise;
  const promise = getTopic(config, topicId)
    .then((item) => {
      topicCache.set(key, { value: item, fetchedAt: Date.now() });
      return item;
    })
    .catch(() => {
      topicCache.delete(key);
      return null;
    });
  topicCache.set(key, { promise, fetchedAt: now });
  return promise;
}

/** Loads an entity option list for interactive form entity selectors. */
export function useEntityOptions(
  config: ClientConfig | undefined,
  kind: FormEntityKind | undefined,
): { items: EntityOptionItem[]; loading: boolean } {
  const [items, setItems] = useState<EntityOptionItem[]>([]);
  const [loading, setLoading] = useState(Boolean(config?.workspaceId && config?.token && kind));

  useEffect(() => {
    if (!config?.workspaceId || !config?.token || !kind) {
      setItems([]);
      setLoading(false);
      return;
    }
    let alive = true;
    setLoading(true);
    void fetchEntityCollection(config, kind).then((raw) => {
      if (!alive) return;
      const mapped = mapCollectionToOptions(kind, raw);
      setItems(mapped);
      setLoading(false);
    });
    return () => {
      alive = false;
    };
  }, [config?.baseUrl, config?.workspaceId, config?.token, kind]);

  return { items, loading };
}

function mapCollectionToOptions(kind: FormEntityKind, raw: unknown[]): EntityOptionItem[] {
  switch (kind) {
    case "app":
      return (raw as App[]).map((a) => ({ id: a.id, label: a.name, subtitle: a.description }));
    case "environment":
      return (raw as Environment[]).map((e) => ({ id: e.id, label: e.name, subtitle: e.namespace || e.description }));
    case "cluster":
      return (raw as Cluster[]).map((c) => ({ id: c.id, label: c.name, subtitle: c.kubernetes_version || c.state }));
    case "machine":
      return (raw as Machine[]).map((m) => ({ id: m.id, label: m.name, subtitle: `${m.os}/${m.arch}` }));
    case "agent":
      return (raw as Agent[])
        .filter((a) => !a.archived_at)
        .map((a) => ({ id: a.id, label: a.name, subtitle: a.model || a.tool }));
    case "project":
      return (raw as Project[])
        .filter((p) => !p.archived_at)
        .map((p) => ({ id: p.id, label: p.name, subtitle: p.description }));
    case "group":
      return (raw as WorkGroup[])
        .filter((g) => !g.archived_at)
        .map((g) => ({ id: g.id, label: g.name, subtitle: g.description }));
    case "member":
      return (raw as Member[]).map((m) => ({
        id: m.user_id,
        label: m.display_name || m.email || m.user_id.slice(0, 8),
        subtitle: m.role,
      }));
  }
}
