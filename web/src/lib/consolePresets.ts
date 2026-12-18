import type { AppHealthTone } from "@/components/apps/shared";
import { targetToneOf, worstTone } from "@/components/apps/shared";
import type { AppEnvironmentIndex } from "@/components/console/ConsoleDataContext";
import { clusterTone, environmentTone, machineTone } from "@/components/console/widgets/InfraWidgets";
import type { Agent, Machine } from "@/lib/catalog";
import { arrangeZoneWidgets, findFirstFreeSlot, widgetDimensions, type DesktopWidget, type FocusZoneSettings, type InfraZoneSettings, type MonitoringZoneSettings, type OverviewZoneSettings, type PresetZoneId, type PresetZoneSettings, type WidgetSize } from "@/lib/console";
import type { Topic } from "@/lib/conversation";
import type { App } from "@/lib/delivery";
import type { Cluster, Environment } from "@/lib/infra";
import type { Locale } from "@/lib/messages";
import { MONITORING_PRESETS, presetToPanelConfig } from "@/lib/monitoringPanels";
import type { StatsBreakdownRow } from "@/lib/stats";
import type { Workflow } from "@/lib/workflows";

export interface PresetResolutionInput {
  topics: Topic[]; apps: App[]; workflows: Workflow[]; agents: Agent[]; machines: Machine[]; clusters: Cluster[]; environments: Environment[];
  envIndex?: AppEnvironmentIndex; agentRunsById: Map<string, StatsBreakdownRow>; runningTopicsByAgentId: Map<string, Topic[]>;
  isUnread: (topicId: string, watermark: number) => boolean; currentUserId: string; locale: Locale; canReadMonitoring: boolean;
}
type WidgetSpec = { id: string; kind: DesktopWidget["kind"]; targetId?: string; size: WidgetSize; options?: DesktopWidget["options"] };

const APP_SCORE: Record<AppHealthTone, number> = { err: 10000, run: 8000, warn: 5000, ok: 1000, off: 200 };
const INFRA_SCORE: Record<AppHealthTone, number> = { err: 10000, warn: 7000, run: 5000, ok: 1000, off: 200 };
const TONE_RANK: Record<AppHealthTone, number> = { err: 4, warn: 3, run: 2, ok: 1, off: 0 };
const TOPIC_RANK: Record<string, number> = { in_progress: 3, awaiting_feedback: 2, todo: 1 };
const WF_SCORE: Record<string, number> = { failed: 10000, running: 8000, waiting: 8000, queued: 6000 };
const CURATED_MON: readonly [string, WidgetSize][] = [
  ["host-cpu-area", "3x2"], ["host-mem-area", "3x2"], ["cluster-cpu-util-gauge", "2x2"], ["cluster-mem-util-gauge", "2x2"],
  ["host-load-stat", "2x1"], ["host-processes-stat", "2x1"], ["app-cpu-line", "3x2"], ["probe-http-latency", "3x2"],
];

const parseTs = (v?: string) => { const ms = v ? Date.parse(v) : NaN; return Number.isFinite(ms) ? ms : 0; };
const appToneOf = (app: App, idx?: AppEnvironmentIndex): AppHealthTone => {
  const m = idx?.byApp.get(app.id);
  return m?.size ? worstTone([...m.values()].map((e) => targetToneOf(e.states))) : "off";
};
function packWidgets(items: WidgetSpec[], minCols = 4, fixedCols?: number): DesktopWidget[] {
  if (!items.length) return [];
  const cells = items.reduce((s, it) => { const d = widgetDimensions(it.size); return s + d.w * d.h; }, 0);
  const cols = fixedCols ?? (cells <= 24 ? Math.max(minCols, 4) : cells <= 36 ? 6 : Math.ceil(cells / 6));
  const list: DesktopWidget[] = [];
  for (const it of items) { const slot = findFirstFreeSlot(list, it.size, 0, 0, cols); list.push({ ...it, x: slot.x, y: slot.y }); }
  return arrangeZoneWidgets(list);
}
const pickTop = <T,>(items: readonly T[], pol: { enabled: boolean; limit: number }, filter: (x: T) => boolean, score: (x: T) => number) =>
  pol.enabled && pol.limit > 0 ? items.filter(filter).sort((a, b) => score(b) - score(a)).slice(0, pol.limit) : [];

export function buildFocusPresetWidgets(input: PresetResolutionInput, { filter, sort, policy }: FocusZoneSettings): DesktopWidget[] {
  const { topics, apps, workflows, agents, machines, clusters, envIndex, agentRunsById, runningTopicsByAgentId, isUnread, currentUserId: uid } = input;
  const isMine = (t: Topic) => Boolean(uid) && (t.created_by === uid || t.owner.id === uid || t.participants.some((p) => p.kind === "user" && p.id === uid));
  const isMyAgent = (a: Agent) => Boolean(uid) && (a.created_by === uid || (runningTopicsByAgentId.get(a.id) ?? []).some(isMine));

  const selTopics = pickTop(topics, policy.topics, (t) => !t.archived_at && (filter === "mine" ? isMine(t) : filter === "active" ? Boolean(t.running_agents?.length || isUnread(t.id, t.watermark) || t.status === "in_progress" || t.status === "awaiting_feedback") : true), (t) => {
    const ts = parseTs(t.updated_at);
    if (sort === "recent") return ts;
    const run = t.running_agents?.length ? 10000 : 0, unread = isUnread(t.id, t.watermark) ? 3000 : 0, aw = t.status === "awaiting_feedback" ? 1200 : 0, st = (TOPIC_RANK[t.status] ?? 0) * 800;
    return sort === "status" ? run + st * 10 + aw + unread + ts / 1e11 : run + unread + ((t.pending_work ?? 0) > 0 ? 2200 : 0) + aw + st + (t.pinned_at ? 1200 : 0) + (isMine(t) ? 400 : 0) + ts / 1e11;
  });
  const selAgents = pickTop(agents, policy.agents, (a) => !a.archived_at && (filter === "mine" ? isMyAgent(a) : filter === "active" ? Boolean(runningTopicsByAgentId.get(a.id)?.length || a.runtime?.blockers?.length || agentRunsById.get(a.id)?.runs) : true), (a) => {
    const ts = parseTs(a.updated_at);
    if (sort === "recent") return ts;
    return (runningTopicsByAgentId.get(a.id)?.length ? 10000 : 0) + (a.runtime?.blockers?.length ? 2500 : 0) + (a.enabled ? 1500 : 0) + (sort === "status" ? 0 : (agentRunsById.get(a.id)?.runs ?? 0) * 10) + ts / 1e11;
  });
  const selApps = pickTop(apps, policy.apps, (app) => filter === "mine" ? Boolean(uid) && (app.owner_id === uid || app.created_by === uid) : filter === "active" ? ["err", "warn", "run"].includes(appToneOf(app, envIndex)) || Boolean(app.latest_version) : true, (app) => {
    const ts = parseTs(app.latest_version?.created_at ?? app.updated_at);
    return sort === "recent" ? ts : APP_SCORE[appToneOf(app, envIndex)] + (sort === "status" ? 0 : uid && app.owner_id === uid ? 400 : 0) + ts / 1e11;
  });
  const selWorkflows = pickTop(workflows, policy.automations, (wf) => !wf.archived_at && (filter === "mine" ? Boolean(uid) && wf.created_by === uid : filter === "active" ? wf.enabled || Boolean(WF_SCORE[wf.last_run_status ?? ""]) : true), (wf) => {
    const ts = parseTs(wf.last_run_at ?? wf.updated_at);
    return sort === "recent" ? ts : (WF_SCORE[wf.last_run_status ?? ""] ?? 0) + (wf.enabled ? 1500 : 0) + ts / 1e11;
  });

  const myMachines = new Set(agents.filter((a) => !a.archived_at && a.machine_id && isMyAgent(a)).map((a) => a.machine_id!));
  const infra: { kind: "cluster" | "machine"; id: string; tone: AppHealthTone; ts: number }[] = [];
  if (policy.infra.enabled && policy.infra.limit > 0) {
    if (filter !== "mine") for (const c of clusters) {
      if (c.state === "detached" || c.state === "destroyed") continue;
      const tone = clusterTone(c);
      if (filter !== "active" || tone !== "off") infra.push({ kind: "cluster", id: c.id, tone, ts: parseTs(c.updated_at) });
    }
    for (const m of machines) {
      if (m.registrations?.some((r) => r.state === "revoked") || (filter === "mine" && (!uid || (m.owner_user_id !== uid && !myMachines.has(m.id))))) continue;
      const tone = machineTone(m);
      if (filter !== "active" || tone === "err" || tone === "warn" || tone === "ok") infra.push({ kind: "machine", id: m.id, tone, ts: parseTs(m.last_seen_at ?? m.created_at) });
    }
  }
  const selInfra = pickTop(infra, policy.infra, () => true, (e) => (sort === "recent" ? e.ts : INFRA_SCORE[e.tone] + e.ts / 1e11));

  return packWidgets([
    ...selTopics.map((t, i): WidgetSpec => ({ id: `preset_focus_topic_${t.id}`, kind: "topic", targetId: t.id, size: i === 0 ? "3x4" : i < 3 ? "3x2" : "2x1" })),
    ...selApps.map((a, i): WidgetSpec => ({ id: `preset_focus_app_${a.id}`, kind: "app", targetId: a.id, size: i === 0 ? "2x2" : "2x1" })),
    ...selWorkflows.map((w): WidgetSpec => ({ id: `preset_focus_wf_${w.id}`, kind: "automation", targetId: w.id, size: "2x1" })),
    ...selAgents.map((a): WidgetSpec => ({ id: `preset_focus_agent_${a.id}`, kind: "agent", targetId: a.id, size: "2x1" })),
    ...selInfra.map((e): WidgetSpec => ({ id: `preset_focus_${e.kind}_${e.id}`, kind: e.kind, targetId: e.id, size: "2x1" })),
  ], 4);
}

export function buildMonitoringPresetWidgets(locale: Locale, canRead: boolean, settings: MonitoringZoneSettings): DesktopWidget[] {
  if (!canRead) return [];
  const toW = (p: (typeof MONITORING_PRESETS)[number], size: WidgetSize): WidgetSpec => ({
    id: `preset_mon_${p.id}`, kind: "monitoring", size, options: { monitoring: presetToPanelConfig(p, locale, { id: `preset_panel_${p.id}`, range: settings.range }) },
  });
  if (settings.category === "all") {
    const byId = new Map(MONITORING_PRESETS.map((p) => [p.id, p]));
    return packWidgets(CURATED_MON.flatMap(([id, size]) => (byId.has(id) ? [toW(byId.get(id)!, size)] : [])), 4, 6);
  }
  return packWidgets(MONITORING_PRESETS.filter((p) => p.category === settings.category).map((p) => toW(p, p.recommendedSizes[0] ?? "3x2")), 4);
}

export function buildInfraPresetWidgets({ apps, clusters, machines, environments, envIndex }: PresetResolutionInput, { filter, sort }: InfraZoneSettings): DesktopWidget[] {
  const clustersById = new Map(clusters.map((c) => [c.id, c]));
  const items: (WidgetSpec & { name: string; tone: AppHealthTone })[] = [];
  const add = (kind: DesktopWidget["kind"], pfx: string, id: string, name: string, size: WidgetSize, tone: AppHealthTone, allowRun: boolean) => {
    if (filter !== "attention" || tone === "err" || tone === "warn" || (allowRun && tone === "run")) items.push({ id: `preset_infra_${pfx}_${id}`, kind, targetId: id, size, name, tone });
  };
  if (filter === "all" || filter === "attention" || filter === "apps") for (const a of apps) add("app", "app", a.id, a.name, "2x2", appToneOf(a, envIndex), true);
  if (filter === "all" || filter === "attention" || filter === "clusters") for (const c of clusters) if (c.state !== "detached" && c.state !== "destroyed") add("cluster", "cluster", c.id, c.name, "2x2", clusterTone(c), true);
  if (filter === "all" || filter === "attention" || filter === "machines") for (const m of machines) if (!m.registrations?.some((r) => r.state === "revoked")) add("machine", "machine", m.id, m.name, "2x1", machineTone(m), false);
  if (filter === "all" || filter === "attention") for (const e of environments) add("environment", "env", e.id, e.name, "2x1", environmentTone(e, clustersById), false);
  items.sort((a, b) => (sort === "name" ? 0 : TONE_RANK[b.tone] - TONE_RANK[a.tone]) || a.name.localeCompare(b.name));
  return packWidgets(items, 4);
}

export const buildOverviewPresetWidgets = (s: OverviewZoneSettings): DesktopWidget[] => packWidgets([
  { id: "preset_overview_stats", kind: "stats", size: "4x4", options: { range: s.range } },
  { id: "preset_overview_topics", kind: "list_topics", size: "6x4", options: { view: "board", filter: s.topicsFilter ?? "all", sort: "recent" } },
  { id: "preset_overview_automations", kind: "list_automations", size: "4x2", options: { filter: s.automationsFilter ?? "all", sort: "next" } },
  { id: "preset_overview_agents", kind: "list_agents", size: "4x2" },
], 6);

export const resolvePresetZoneWidgets = (id: PresetZoneId, input: PresetResolutionInput, s: PresetZoneSettings): DesktopWidget[] =>
  id === "focus" ? buildFocusPresetWidgets(input, s.focus) : id === "monitoring" ? buildMonitoringPresetWidgets(input.locale, input.canReadMonitoring, s.monitoring)
    : id === "infra" ? buildInfraPresetWidgets(input, s.infra) : buildOverviewPresetWidgets(s.overview);
