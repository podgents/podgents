import type { AppHealthTone } from "@/components/apps/shared";
import { targetToneOf, worstTone } from "@/components/apps/shared";
import type { AppEnvironmentIndex } from "@/components/console/ConsoleDataContext";
import { clusterTone, environmentTone, machineTone } from "@/components/console/widgets/InfraWidgets";
import type { Agent, Machine } from "@/lib/catalog";
import {
  arrangeZoneWidgets,
  findFirstFreeSlot,
  widgetDimensions,
  type DesktopWidget,
  type FocusZoneSettings,
  type InfraZoneSettings,
  type MonitoringZoneSettings,
  type OverviewZoneSettings,
  type PresetZoneId,
  type PresetZoneSettings,
  type WidgetSize,
} from "@/lib/console";
import type { Topic } from "@/lib/conversation";
import type { App } from "@/lib/delivery";
import type { Cluster, Environment } from "@/lib/infra";
import type { Locale } from "@/lib/messages";
import { MONITORING_PRESETS, presetToPanelConfig } from "@/lib/monitoringPanels";
import type { StatsBreakdownRow } from "@/lib/stats";
import type { Workflow } from "@/lib/workflows";

export interface PresetResolutionInput {
  topics: Topic[];
  apps: App[];
  workflows: Workflow[];
  agents: Agent[];
  machines: Machine[];
  clusters: Cluster[];
  environments: Environment[];
  envIndex?: AppEnvironmentIndex;
  agentRunsById: Map<string, StatsBreakdownRow>;
  runningTopicsByAgentId: Map<string, Topic[]>;
  isUnread: (topicId: string, watermark: number) => boolean;
  currentUserId: string;
  locale: Locale;
  canReadMonitoring: boolean;
}

const APP_TONE_SCORE: Record<AppHealthTone, number> = {
  err: 10000,
  run: 8000,
  warn: 5000,
  ok: 1000,
  off: 200,
};

function parseTs(value?: string): number {
  if (!value) return 0;
  const ms = Date.parse(value);
  return Number.isFinite(ms) ? ms : 0;
}

function topicStatusRank(status: string): number {
  switch (status) {
    case "in_progress":
      return 3;
    case "awaiting_feedback":
      return 2;
    case "todo":
      return 1;
    default:
      return 0;
  }
}

function packWidgets(
  items: { id: string; kind: DesktopWidget["kind"]; targetId?: string; size: WidgetSize; options?: DesktopWidget["options"] }[],
  minCols = 4,
): DesktopWidget[] {
  if (items.length === 0) return [];
  const totalCells = items.reduce((acc, item) => {
    const dim = widgetDimensions(item.size);
    return acc + dim.w * dim.h;
  }, 0);
  const preferredCols = totalCells <= 24 ? Math.max(minCols, 4) : totalCells <= 36 ? 6 : Math.ceil(totalCells / 6);

  const list: DesktopWidget[] = [];
  for (const item of items) {
    const slot = findFirstFreeSlot(list, item.size, 0, 0, preferredCols);
    list.push({
      id: item.id,
      kind: item.kind,
      targetId: item.targetId,
      size: item.size,
      x: slot.x,
      y: slot.y,
      options: item.options,
    });
  }
  return arrangeZoneWidgets(list);
}

/**
 * Dynamically selects and arranges active workspace items for the Focus preset zone
 * based on user filter, sort mode, and per-category quantity policy.
 */
export function buildFocusPresetWidgets(
  input: PresetResolutionInput,
  settings: FocusZoneSettings,
): DesktopWidget[] {
  const {
    topics,
    apps,
    workflows,
    agents,
    machines,
    clusters,
    envIndex,
    agentRunsById,
    runningTopicsByAgentId,
    isUnread,
    currentUserId,
  } = input;

  const isMyTopic = (topic: Topic) =>
    Boolean(currentUserId) &&
    (topic.created_by === currentUserId ||
      topic.owner.id === currentUserId ||
      topic.participants.some((p) => p.kind === "user" && p.id === currentUserId));

  const appToneOf = (app: App): AppHealthTone => {
    const perEnv = envIndex?.byApp.get(app.id);
    if (!perEnv || perEnv.size === 0) return "off";
    const tones: AppHealthTone[] = [];
    for (const entry of perEnv.values()) {
      tones.push(targetToneOf(entry.states));
    }
    return worstTone(tones);
  };

  // 1. Topics
  let selectedTopics: Topic[] = [];
  if (settings.policy.topics.enabled && settings.policy.topics.limit > 0) {
    const activeTopics = topics.filter((topic) => !topic.archived_at);
    const filteredTopics = activeTopics.filter((topic) => {
      if (settings.filter === "mine") return isMyTopic(topic);
      if (settings.filter === "active") {
        return (
          (topic.running_agents?.length ?? 0) > 0 ||
          isUnread(topic.id, topic.watermark) ||
          topic.status === "in_progress" ||
          topic.status === "awaiting_feedback"
        );
      }
      return true;
    });

    const scoreTopic = (topic: Topic): number => {
      const running = (topic.running_agents?.length ?? 0) > 0 ? 10000 : 0;
      const unreadBonus = isUnread(topic.id, topic.watermark) ? 3000 : 0;
      const pendingBonus = (topic.pending_work ?? 0) > 0 ? 2200 : 0;
      const awaitingBonus = topic.status === "awaiting_feedback" ? 1200 : 0;
      const statusBonus = topicStatusRank(topic.status) * 800;
      const pinnedBonus = topic.pinned_at ? 1200 : 0;
      const mineBonus = isMyTopic(topic) ? 400 : 0;
      const recency = parseTs(topic.updated_at) / 1e11;
      if (settings.sort === "recent") return parseTs(topic.updated_at);
      if (settings.sort === "status") return running + statusBonus * 10 + awaitingBonus + unreadBonus + recency;
      return running + unreadBonus + pendingBonus + awaitingBonus + statusBonus + pinnedBonus + mineBonus + recency;
    };

    selectedTopics = [...filteredTopics]
      .sort((a, b) => scoreTopic(b) - scoreTopic(a))
      .slice(0, settings.policy.topics.limit);
  }

  // 2. Agents
  let selectedAgents: Agent[] = [];
  if (settings.policy.agents.enabled && settings.policy.agents.limit > 0) {
    const activeAgents = agents.filter((agent) => !agent.archived_at);
    const filteredAgents = activeAgents.filter((agent) => {
      if (settings.filter === "mine") {
        return (
          Boolean(currentUserId) &&
          (agent.created_by === currentUserId ||
            (runningTopicsByAgentId.get(agent.id) ?? []).some((topic) => isMyTopic(topic)))
        );
      }
      if (settings.filter === "active") {
        return (
          (runningTopicsByAgentId.get(agent.id)?.length ?? 0) > 0 ||
          (agent.runtime?.blockers?.length ?? 0) > 0 ||
          (agentRunsById.get(agent.id)?.runs ?? 0) > 0
        );
      }
      return true;
    });

    const scoreAgent = (agent: Agent): number => {
      const running = (runningTopicsByAgentId.get(agent.id)?.length ?? 0) > 0 ? 10000 : 0;
      const blockers = (agent.runtime?.blockers?.length ?? 0) > 0 ? 2500 : 0;
      const enabled = agent.enabled ? 1500 : 0;
      const runs = (agentRunsById.get(agent.id)?.runs ?? 0) * 10;
      const recency = parseTs(agent.updated_at) / 1e11;
      if (settings.sort === "recent") return parseTs(agent.updated_at);
      if (settings.sort === "status") return running + blockers + enabled + recency;
      return running + blockers + enabled + runs + recency;
    };

    selectedAgents = [...filteredAgents]
      .sort((a, b) => scoreAgent(b) - scoreAgent(a))
      .slice(0, settings.policy.agents.limit);
  }

  // 3. Apps
  let selectedApps: App[] = [];
  if (settings.policy.apps.enabled && settings.policy.apps.limit > 0) {
    const filteredApps = apps.filter((app) => {
      if (settings.filter === "mine") {
        return Boolean(currentUserId) && (app.owner_id === currentUserId || app.created_by === currentUserId);
      }
      if (settings.filter === "active") {
        const tone = appToneOf(app);
        return tone === "err" || tone === "warn" || tone === "run" || Boolean(app.latest_version);
      }
      return true;
    });

    const scoreApp = (app: App): number => {
      const tone = appToneOf(app);
      const toneScore = APP_TONE_SCORE[tone];
      const mineBonus = currentUserId && app.owner_id === currentUserId ? 400 : 0;
      const ts = parseTs(app.latest_version?.created_at ?? app.updated_at);
      if (settings.sort === "recent") return ts;
      if (settings.sort === "status") return toneScore + ts / 1e11;
      return toneScore + mineBonus + ts / 1e11;
    };

    selectedApps = [...filteredApps]
      .sort((a, b) => scoreApp(b) - scoreApp(a))
      .slice(0, settings.policy.apps.limit);
  }

  // 4. Automations
  let selectedWorkflows: Workflow[] = [];
  if (settings.policy.automations.enabled && settings.policy.automations.limit > 0) {
    const activeWorkflows = workflows.filter((wf) => !wf.archived_at);
    const filteredWorkflows = activeWorkflows.filter((wf) => {
      if (settings.filter === "mine") return Boolean(currentUserId) && wf.created_by === currentUserId;
      if (settings.filter === "active") {
        return (
          wf.enabled ||
          wf.last_run_status === "failed" ||
          wf.last_run_status === "running" ||
          wf.last_run_status === "waiting" ||
          wf.last_run_status === "queued"
        );
      }
      return true;
    });

    const scoreWorkflow = (wf: Workflow): number => {
      const runScore =
        wf.last_run_status === "failed"
          ? 10000
          : wf.last_run_status === "running" || wf.last_run_status === "waiting"
            ? 8000
            : wf.last_run_status === "queued"
              ? 6000
              : 0;
      const enabledScore = wf.enabled ? 1500 : 0;
      const ts = parseTs(wf.last_run_at ?? wf.updated_at);
      if (settings.sort === "recent") return ts;
      if (settings.sort === "status") return runScore + enabledScore + ts / 1e11;
      return runScore + enabledScore + ts / 1e11;
    };

    selectedWorkflows = [...filteredWorkflows]
      .sort((a, b) => scoreWorkflow(b) - scoreWorkflow(a))
      .slice(0, settings.policy.automations.limit);
  }

  // 5. Infrastructure (clusters + machines)
  type InfraEntry =
    | { kind: "cluster"; id: string; tone: AppHealthTone; ts: number }
    | { kind: "machine"; id: string; tone: AppHealthTone; ts: number };
  let selectedInfra: InfraEntry[] = [];
  if (settings.policy.infra.enabled && settings.policy.infra.limit > 0) {
    const myAgentMachineIds = new Set(
      agents
        .filter(
          (agent) =>
            !agent.archived_at &&
            Boolean(currentUserId) &&
            agent.machine_id &&
            (agent.created_by === currentUserId ||
              (runningTopicsByAgentId.get(agent.id) ?? []).some((topic) => isMyTopic(topic))),
        )
        .map((agent) => agent.machine_id!),
    );
    const entries: InfraEntry[] = [];
    for (const cluster of clusters) {
      if (cluster.state === "detached" || cluster.state === "destroyed") continue;
      if (settings.filter === "mine") continue;
      const tone = clusterTone(cluster);
      if (settings.filter === "active" && tone !== "err" && tone !== "warn" && tone !== "run" && tone !== "ok") continue;
      entries.push({ kind: "cluster", id: cluster.id, tone, ts: parseTs(cluster.updated_at) });
    }
    for (const machine of machines) {
      if (machine.registrations?.some((r) => r.state === "revoked")) continue;
      if (
        settings.filter === "mine" &&
        (!currentUserId || (machine.owner_user_id !== currentUserId && !myAgentMachineIds.has(machine.id)))
      ) {
        continue;
      }
      const tone = machineTone(machine);
      if (settings.filter === "active" && tone !== "err" && tone !== "warn" && tone !== "ok") continue;
      entries.push({ kind: "machine", id: machine.id, tone, ts: parseTs(machine.last_seen_at ?? machine.created_at) });
    }

    const scoreInfra = (entry: InfraEntry): number => {
      const toneScore =
        entry.tone === "err" ? 10000 : entry.tone === "warn" ? 7000 : entry.tone === "run" ? 5000 : entry.tone === "ok" ? 1000 : 200;
      if (settings.sort === "recent") return entry.ts;
      return toneScore + entry.ts / 1e11;
    };

    selectedInfra = entries.sort((a, b) => scoreInfra(b) - scoreInfra(a)).slice(0, settings.policy.infra.limit);
  }

  // Assemble bento cards in balanced priority order.
  const widgets: {
    id: string;
    kind: DesktopWidget["kind"];
    targetId?: string;
    size: WidgetSize;
  }[] = [];

  selectedTopics.forEach((topic, idx) => {
    widgets.push({
      id: `preset_focus_topic_${topic.id}`,
      kind: "topic",
      targetId: topic.id,
      size: idx === 0 ? "3x4" : idx < 3 ? "3x2" : "2x1",
    });
  });

  selectedApps.forEach((app, idx) => {
    widgets.push({
      id: `preset_focus_app_${app.id}`,
      kind: "app",
      targetId: app.id,
      size: idx === 0 ? "2x2" : "2x1",
    });
  });

  selectedWorkflows.forEach((wf) => {
    widgets.push({
      id: `preset_focus_wf_${wf.id}`,
      kind: "automation",
      targetId: wf.id,
      size: "2x1",
    });
  });

  selectedAgents.forEach((agent) => {
    widgets.push({
      id: `preset_focus_agent_${agent.id}`,
      kind: "agent",
      targetId: agent.id,
      size: "2x1",
    });
  });

  selectedInfra.forEach((entry) => {
    widgets.push({
      id: `preset_focus_${entry.kind}_${entry.id}`,
      kind: entry.kind,
      targetId: entry.id,
      size: "2x1",
    });
  });

  return packWidgets(widgets, 4);
}

const MONITORING_ALL_CURATED_IDS: readonly { id: string; size: WidgetSize }[] = [
  { id: "host-cpu-area", size: "3x2" },
  { id: "host-mem-area", size: "3x2" },
  { id: "cluster-cpu-util-gauge", size: "2x2" },
  { id: "cluster-mem-util-gauge", size: "2x2" },
  { id: "host-load-stat", size: "2x1" },
  { id: "host-processes-stat", size: "2x1" },
  { id: "app-cpu-line", size: "3x2" },
  { id: "probe-http-latency", size: "3x2" },
];

/** Builds dynamic telemetry cards for the Monitoring preset zone. */
export function buildMonitoringPresetWidgets(
  locale: Locale,
  canReadMonitoring: boolean,
  settings: MonitoringZoneSettings,
): DesktopWidget[] {
  if (!canReadMonitoring) return [];

  if (settings.category === "all") {
    const items = MONITORING_ALL_CURATED_IDS.map((entry) => {
      const preset = MONITORING_PRESETS.find((p) => p.id === entry.id);
      if (!preset) return null;
      return {
        id: `preset_mon_${preset.id}`,
        kind: "monitoring" as const,
        size: entry.size,
        options: {
          monitoring: presetToPanelConfig(preset, locale, {
            id: `preset_panel_${preset.id}`,
            range: settings.range,
          }),
        },
      };
    }).filter((item): item is NonNullable<typeof item> => item !== null);
    // Use 6 columns so the 8 curated panels tile cleanly into a 6x6 grid with no gaps.
    const list: DesktopWidget[] = [];
    for (const item of items) {
      const slot = findFirstFreeSlot(list, item.size, 0, 0, 6);
      list.push({ id: item.id, kind: item.kind, size: item.size, x: slot.x, y: slot.y, options: item.options });
    }
    return arrangeZoneWidgets(list);
  }

  const matching = MONITORING_PRESETS.filter((preset) => preset.category === settings.category);
  const items = matching.map((preset) => ({
    id: `preset_mon_${preset.id}`,
    kind: "monitoring" as const,
    size: preset.recommendedSizes[0] ?? "3x2",
    options: {
      monitoring: presetToPanelConfig(preset, locale, {
        id: `preset_panel_${preset.id}`,
        range: settings.range,
      }),
    },
  }));
  return packWidgets(items, 4);
}

/** Builds live health & topology cards for the Services & Infra preset zone. */
export function buildInfraPresetWidgets(
  input: PresetResolutionInput,
  settings: InfraZoneSettings,
): DesktopWidget[] {
  const { apps, clusters, machines, environments, envIndex } = input;

  const appToneOf = (app: App): AppHealthTone => {
    const perEnv = envIndex?.byApp.get(app.id);
    if (!perEnv || perEnv.size === 0) return "off";
    const tones: AppHealthTone[] = [];
    for (const entry of perEnv.values()) {
      tones.push(targetToneOf(entry.states));
    }
    return worstTone(tones);
  };

  const clustersById = new Map(clusters.map((c) => [c.id, c]));

  type InfraWidgetCandidate = {
    id: string;
    kind: DesktopWidget["kind"];
    targetId: string;
    size: WidgetSize;
    name: string;
    tone: AppHealthTone;
  };

  const candidates: InfraWidgetCandidate[] = [];

  if (settings.filter === "all" || settings.filter === "attention" || settings.filter === "apps") {
    for (const app of apps) {
      const tone = appToneOf(app);
      if (settings.filter === "attention" && tone !== "err" && tone !== "warn" && tone !== "run") continue;
      candidates.push({ id: `preset_infra_app_${app.id}`, kind: "app", targetId: app.id, size: "2x2", name: app.name, tone });
    }
  }

  if (settings.filter === "all" || settings.filter === "attention" || settings.filter === "clusters") {
    for (const cluster of clusters) {
      if (cluster.state === "detached" || cluster.state === "destroyed") continue;
      const tone = clusterTone(cluster);
      if (settings.filter === "attention" && tone !== "err" && tone !== "warn" && tone !== "run") continue;
      candidates.push({
        id: `preset_infra_cluster_${cluster.id}`,
        kind: "cluster",
        targetId: cluster.id,
        size: "2x2",
        name: cluster.name,
        tone,
      });
    }
  }

  if (settings.filter === "all" || settings.filter === "attention" || settings.filter === "machines") {
    for (const machine of machines) {
      if (machine.registrations?.some((r) => r.state === "revoked")) continue;
      const tone = machineTone(machine);
      if (settings.filter === "attention" && tone !== "err" && tone !== "warn") continue;
      candidates.push({
        id: `preset_infra_machine_${machine.id}`,
        kind: "machine",
        targetId: machine.id,
        size: "2x1",
        name: machine.name,
        tone,
      });
    }
  }

  if (settings.filter === "all" || settings.filter === "attention") {
    for (const env of environments) {
      const tone = environmentTone(env, clustersById);
      if (settings.filter === "attention" && tone !== "err" && tone !== "warn") continue;
      candidates.push({
        id: `preset_infra_env_${env.id}`,
        kind: "environment",
        targetId: env.id,
        size: "2x1",
        name: env.name,
        tone,
      });
    }
  }

  const toneRank: Record<AppHealthTone, number> = { err: 4, warn: 3, run: 2, ok: 1, off: 0 };
  candidates.sort((a, b) => {
    if (settings.sort === "name") return a.name.localeCompare(b.name);
    const diff = toneRank[b.tone] - toneRank[a.tone];
    return diff !== 0 ? diff : a.name.localeCompare(b.name);
  });

  return packWidgets(candidates, 4);
}

/** Builds workspace statistics and board widgets for the Overview preset zone. */
export function buildOverviewPresetWidgets(settings: OverviewZoneSettings): DesktopWidget[] {
  return packWidgets(
    [
      {
        id: "preset_overview_stats",
        kind: "stats",
        size: "4x4",
        options: { range: settings.range },
      },
      {
        id: "preset_overview_topics",
        kind: "list_topics",
        size: "6x4",
        options: { view: "board", filter: settings.topicsFilter ?? "all", sort: "recent" },
      },
      {
        id: "preset_overview_automations",
        kind: "list_automations",
        size: "4x2",
        options: { filter: settings.automationsFilter ?? "all", sort: "next" },
      },
      {
        id: "preset_overview_agents",
        kind: "list_agents",
        size: "4x2",
      },
    ],
    6,
  );
}

/** Resolves the live widget list for any preset zone. */
export function resolvePresetZoneWidgets(
  presetId: PresetZoneId,
  input: PresetResolutionInput,
  settings: PresetZoneSettings,
): DesktopWidget[] {
  switch (presetId) {
    case "focus":
      return buildFocusPresetWidgets(input, settings.focus);
    case "monitoring":
      return buildMonitoringPresetWidgets(input.locale, input.canReadMonitoring, settings.monitoring);
    case "infra":
      return buildInfraPresetWidgets(input, settings.infra);
    case "overview":
      return buildOverviewPresetWidgets(settings.overview);
  }
}
