import { useEffect, useMemo, useState } from "react";
import type { ClientConfig } from "@/lib/api";
import * as catalog from "@/lib/catalog";
import { listTopicResources, type TopicResource } from "@/lib/conversation";
import { useI18n } from "@/lib/i18n";
import type { Connection } from "@/lib/identity";
import { listRepositories, type WorkspaceRepository } from "@/lib/repositories";
import { peekShared, readShared } from "@/lib/resourceCache";
import { buildSlashItems, collectAgentRuntimeTargets, type SlashItem } from "@/lib/slashMenu";
import { catalogKey, useScopedFetch } from "./useAsyncResource";

const EMPTY: ClientConfig = { baseUrl: "", workspaceId: "", token: "" }, REUSE_MS = 30_000;
export interface UseSlashMenuDataOptions { config?: ClientConfig; enabled: boolean; agents: readonly catalog.Agent[]; topicId?: string; topicResources?: readonly TopicResource[]; canUpload?: boolean; canOpenSubtopic?: boolean; }
export interface SlashMenuDataState { items: SlashItem[]; loading: boolean; }

export function useSlashMenuData({ config, enabled, agents, topicId, topicResources, canUpload = true, canOpenSubtopic = false }: UseSlashMenuDataOptions): SlashMenuDataState {
  const { t } = useI18n(), cfg = config ?? EMPTY, ws = cfg.workspaceId ?? "", ready = Boolean(enabled && ws && cfg.token);
  const [data, setData] = useState({ skills: [] as catalog.Skill[], mcp: [] as Connection[], repos: [] as WorkspaceRepository[], rtSkills: new Map<string, catalog.RuntimeSkill[]>(), rtMcp: new Map<string, catalog.RuntimeMCPServer[]>(), loading: false });
  const needMcp = agents.length === 0, machineIds = useMemo(() => [...new Set(collectAgentRuntimeTargets(agents).map((x) => x.machineId))].sort(), [agents]), machineKey = machineIds.join(",");

  useEffect(() => {
    if (!ready) { setData((p) => (p.loading ? { ...p, loading: false } : p)); return; }
    let off = false; const handles: Array<{ release: () => void }> = [], pending: Array<Promise<void>> = [];
    const load = <T,>(suffix: string, fn: (s: AbortSignal) => Promise<T>, apply: (v: T) => void) => {
      const key = catalogKey(cfg, suffix), cached = peekShared<T>(key, { reuseMs: REUSE_MS });
      if (cached) { apply(cached.value); return; }
      const h = readShared(key, fn, { reuseMs: REUSE_MS }); handles.push(h); pending.push(h.promise.then((v) => { if (!off) apply(v); }).catch(() => undefined));
    };
    load("skills", (s) => catalog.listSkills(cfg, ws, s), (skills) => setData((p) => ({ ...p, skills })));
    if (needMcp) load("mcp", (s) => catalog.listMcpConnections(cfg, ws, s), (mcp) => setData((p) => ({ ...p, mcp })));
    load("repositories", (s) => listRepositories(cfg, ws, s), (repos) => setData((p) => ({ ...p, repos })));
    for (const id of machineIds) {
      load(`runtime-skills:${id}`, (s) => catalog.listRuntimeSkills(cfg, ws, id, s), (list) => setData((p) => ({ ...p, rtSkills: new Map(p.rtSkills).set(id, list) })));
      load(`runtime-mcp:${id}`, (s) => catalog.listRuntimeMCPServers(cfg, ws, id, s), (list) => setData((p) => ({ ...p, rtMcp: new Map(p.rtMcp).set(id, list) })));
    }
    if (!pending.length) setData((p) => ({ ...p, loading: false }));
    else { setData((p) => ({ ...p, loading: true })); void Promise.all(pending).finally(() => !off && setData((p) => ({ ...p, loading: false }))); }
    return () => { off = true; handles.forEach((h) => h.release()); };
  }, [ready, cfg.baseUrl, ws, cfg.token, needMcp, machineKey]);

  const resFetch = useScopedFetch<TopicResource[]>(catalogKey(cfg, `slash:res:${topicId ?? ""}`), Boolean(ready && topicId && topicResources === undefined), (s) => listTopicResources(cfg, topicId!, s), { resetOnDisable: true });
  const effectiveResources = topicResources ?? resFetch.data ?? [];
  const items = useMemo(() => buildSlashItems({ agents, workspaceSkills: data.skills, workspaceMcp: data.mcp, runtimeSkillsByMachine: data.rtSkills, runtimeMcpByMachine: data.rtMcp, topicResources: effectiveResources, repositories: data.repos, uploadLabel: t("chat.slash.uploadFile"), subtopicLabel: t("chat.slash.subtopic"), canUpload, canOpenSubtopic }), [agents, data.skills, data.mcp, data.rtSkills, data.rtMcp, effectiveResources, data.repos, t, canUpload, canOpenSubtopic]);
  return { items, loading: Boolean(ready && (data.loading || resFetch.loading)) };
}
