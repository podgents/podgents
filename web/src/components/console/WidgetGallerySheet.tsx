import { useMemo, useState, type ReactNode } from "react";
import {
  Activity,
  AreaChart,
  BarChart3,
  Bot,
  Boxes,
  Check,
  Gauge,
  HardDrive,
  Hash,
  Layers,
  LineChart,
  ListOrdered,
  MessageSquare,
  Network,
  Package,
  Search,
  Server,
  SlidersHorizontal,
  Sparkles,
} from "lucide-react";

import { AgentMark } from "@/components/agents/AgentMark";
import { AppMark, targetToneOf, worstTone } from "@/components/apps/shared";
import { WorkflowMark } from "@/components/automations/AutomationMark";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { useConsoleData } from "@/components/console/ConsoleDataContext";
import { SizeGlyph } from "@/components/console/WidgetShell";
import { clusterTone, environmentTone, machineTone } from "@/components/console/widgets/InfraWidgets";
import { ProjectAppMonogram } from "@/components/projects/ProjectAppMonogram";
import { TopicStatusIcon } from "@/components/projects/TopicStatusIcon";
import { Input } from "@/components/ui/input";
import { StatusDot } from "@/components/ui/pill";
import { Select, SelectContent, SelectGroup, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Sheet, SheetContent, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { cn } from "@/lib/cn";
import {
  WIDGET_SPECS,
  type ConsoleDesktop,
  type WidgetCategory,
  type WidgetKind,
  type WidgetOptions,
  type WidgetSize,
} from "@/lib/console";
import { useI18n } from "@/lib/i18n";
import {
  MONITORING_PRESETS,
  createDefaultCustomPanel,
  presetToPanelConfig,
  type MonitoringVizType,
} from "@/lib/monitoringPanels";
import { useSession } from "@/lib/session";

type GalleryFilter = "all" | WidgetCategory;

const CATEGORIES: GalleryFilter[] = [
  "all",
  "topics",
  "apps",
  "automations",
  "agents",
  "org",
  "infra",
  "monitoring",
  "collections",
];

function vizIcon(viz: MonitoringVizType) {
  switch (viz) {
    case "area":
      return <AreaChart className="h-4 w-4" />;
    case "bar":
      return <BarChart3 className="h-4 w-4" />;
    case "gauge":
      return <Gauge className="h-4 w-4" />;
    case "stat":
      return <Hash className="h-4 w-4" />;
    case "table":
      return <ListOrdered className="h-4 w-4" />;
    default:
      return <LineChart className="h-4 w-4" />;
  }
}

interface GalleryEntry {
  key: string;
  kind: WidgetKind;
  category: WidgetCategory;
  targetId?: string;
  options?: WidgetOptions;
  openConfigurator?: boolean;
  name: string;
  icon: ReactNode;
  tone?: "ok" | "warn" | "err" | "run" | "off";
  priority?: number;
  searchText: string;
}

/**
 * Right-side iOS-inspired widget gallery drawer.
 * Lets users search across every individual workspace object, monitoring presets,
 * and collection cards, pick any supported card size, and place it into the chosen desktop zone in one click.
 */
export function WidgetGallerySheet({
  open,
  desktop,
  targetZoneId,
  onSelectZone,
  onAdd,
  onClose,
}: {
  open: boolean;
  desktop: ConsoleDesktop;
  targetZoneId: string;
  onSelectZone: (zoneId: string) => void;
  onAdd: (
    zoneId: string,
    kind: WidgetKind,
    targetId: string | undefined,
    size: WidgetSize,
    name: string,
    options?: WidgetOptions,
    openConfigurator?: boolean,
  ) => void;
  onClose: () => void;
}) {
  const { t, locale } = useI18n();
  const session = useSession();
  const canReadMonitoring = session.can("infra.read");
  const data = useConsoleData();
  const [query, setQuery] = useState("");
  const [category, setCategory] = useState<GalleryFilter>("all");

  const editableZones = useMemo(
    () => desktop.zones.filter((zone) => !zone.presetId && !zone.hidden),
    [desktop.zones],
  );

  const pinnedKeys = useMemo(() => {
    const set = new Set<string>();
    for (const zone of editableZones) {
      for (const widget of zone.widgets) {
        set.add(widget.targetId ? `${widget.kind}:${widget.targetId}` : widget.kind);
      }
    }
    return set;
  }, [editableZones]);

  const entries = useMemo<GalleryEntry[]>(() => {
    const list: GalleryEntry[] = [];

    // Single-object topics
    for (const topic of data.topics) {
      if (topic.archived_at) continue;
      const running = (topic.running_agents?.length ?? 0) > 0;
      const priority = running
        ? 100
        : topic.status === "awaiting_feedback"
          ? 85
          : topic.status === "in_progress"
            ? 70
            : 0;
      list.push({
        key: `topic:${topic.id}`,
        kind: "topic",
        category: "topics",
        targetId: topic.id,
        name: topic.title,
        icon: (
          <span className="grid size-8 place-items-center rounded-xl bg-surface-3">
            <TopicStatusIcon status={topic.status} />
          </span>
        ),
        tone: running ? "run" : undefined,
        priority,
        searchText: `${topic.title} ${t("console.kind.topic")}`,
      });
    }

    // Single-object apps
    for (const app of data.apps) {
      const perEnv = data.envIndex.data?.byApp.get(app.id);
      const tones = data.environments
        .filter((env) => perEnv?.has(env.id))
        .map((env) => targetToneOf(perEnv?.get(env.id)?.states ?? []));
      const tone = data.envIndex.data ? worstTone(tones) : undefined;
      const priority = tone === "err" ? 95 : tone === "warn" ? 75 : tone === "run" ? 65 : 0;
      list.push({
        key: `app:${app.id}`,
        kind: "app",
        category: "apps",
        targetId: app.id,
        name: app.name,
        icon: <EntityAvatar value={app.avatar} name={app.name} size={32} fallback={<AppMark size={32} />} />,
        tone: tone === "off" ? "off" : tone,
        priority,
        searchText: `${app.name} ${t("console.kind.app")}`,
      });
    }

    // Single-object automations
    for (const workflow of data.workflows) {
      if (workflow.archived_at) continue;
      list.push({
        key: `automation:${workflow.id}`,
        kind: "automation",
        category: "automations",
        targetId: workflow.id,
        name: workflow.name,
        icon: <WorkflowMark icon={workflow.icon} color={workflow.color} size={32} />,
        tone: workflow.enabled ? "ok" : "off",
        searchText: `${workflow.name} ${t("console.kind.automation")}`,
      });
    }

    // Single-object agents
    for (const agent of data.agents) {
      if (agent.archived_at) continue;
      const running = (data.runningTopicsByAgentId.get(agent.id)?.length ?? 0) > 0;
      list.push({
        key: `agent:${agent.id}`,
        kind: "agent",
        category: "agents",
        targetId: agent.id,
        name: agent.name,
        icon: (
          <EntityAvatar
            value={agent.avatar}
            name={agent.name}
            size={32}
            fallback={<AgentMark agentId={agent.id} name={agent.name} size={32} expression={running ? "working" : "idle"} />}
          />
        ),
        tone: running ? "run" : agent.enabled ? "ok" : "off",
        priority: running ? 90 : 0,
        searchText: `${agent.name} ${agent.model} ${agent.tool} ${t("console.kind.agent")}`,
      });
    }

    // Single-object projects and work groups
    for (const project of data.projects) {
      if (project.archived_at) continue;
      list.push({
        key: `project:${project.id}`,
        kind: "project",
        category: "org",
        targetId: project.id,
        name: project.name,
        icon: (
          <EntityAvatar
            value={project.avatar}
            name={project.name}
            size={32}
            fallback={<ProjectAppMonogram id={project.id} name={project.name} size={32} />}
          />
        ),
        searchText: `${project.name} ${t("console.kind.project")}`,
      });
    }

    for (const group of data.groups) {
      if (group.archived_at) continue;
      list.push({
        key: `group:${group.id}`,
        kind: "group",
        category: "org",
        targetId: group.id,
        name: group.name,
        icon: (
          <EntityAvatar
            value={group.avatar}
            name={group.name}
            size={32}
            fallback={
              <span className="grid h-full w-full place-items-center bg-surface-3 text-ink-2">
                <Boxes className="h-4 w-4" />
              </span>
            }
          />
        ),
        searchText: `${group.name} ${t("console.kind.group")}`,
      });
    }

    // Single-object infrastructure resources
    for (const machine of data.machines) {
      if (machine.registrations?.some((r) => r.state === "revoked")) continue;
      list.push({
        key: `machine:${machine.id}`,
        kind: "machine",
        category: "infra",
        targetId: machine.id,
        name: machine.name,
        icon: (
          <span className="grid size-8 place-items-center rounded-xl bg-surface-3 text-ink-2">
            <HardDrive className="h-4 w-4" />
          </span>
        ),
        tone: machineTone(machine),
        searchText: `${machine.name} ${machine.os} ${machine.arch} ${t("console.kind.machine")}`,
      });
    }

    for (const cluster of data.clusters) {
      if (cluster.state === "detached" || cluster.state === "destroyed") continue;
      list.push({
        key: `cluster:${cluster.id}`,
        kind: "cluster",
        category: "infra",
        targetId: cluster.id,
        name: cluster.name,
        icon: (
          <span className="grid size-8 place-items-center rounded-xl bg-surface-3 text-ink-2">
            <Network className="h-4 w-4" />
          </span>
        ),
        tone: clusterTone(cluster),
        searchText: `${cluster.name} ${t("console.kind.cluster")}`,
      });
    }

    for (const environment of data.environments) {
      list.push({
        key: `environment:${environment.id}`,
        kind: "environment",
        category: "infra",
        targetId: environment.id,
        name: environment.name,
        icon: (
          <span className="grid size-8 place-items-center rounded-xl bg-surface-3 text-ink-2">
            <Layers className="h-4 w-4" />
          </span>
        ),
        tone: environmentTone(environment, data.clustersById),
        searchText: `${environment.name} ${t("console.kind.environment")}`,
      });
    }

    // Monitoring custom panel + rich system presets
    if (canReadMonitoring) {
      const customName = t("monitoring.panel.custom");
      list.push({
        key: "monitoring:custom",
        kind: "monitoring",
        category: "monitoring",
        name: customName,
        options: { monitoring: createDefaultCustomPanel(locale) },
        openConfigurator: true,
        icon: (
          <span className="grid size-8 place-items-center rounded-xl bg-sage-100 text-brand-500">
            <SlidersHorizontal className="h-4 w-4" />
          </span>
        ),
        searchText: `${customName} ${t("console.kind.monitoring")}`,
      });
      for (const preset of MONITORING_PRESETS) {
        const presetTitle = preset.title[locale] ?? preset.title.en;
        list.push({
          key: `monitoring:${preset.id}`,
          kind: "monitoring",
          category: "monitoring",
          name: presetTitle,
          options: { monitoring: presetToPanelConfig(preset, locale) },
          icon: (
            <span className="grid size-8 place-items-center rounded-xl bg-surface-3 text-brand-500">
              {vizIcon(preset.panel.viz)}
            </span>
          ),
          searchText: `${presetTitle} ${preset.panel.metric} ${preset.panel.viz} ${t("console.kind.monitoring")}`,
        });
      }
    }

    // Stats and larger collection cards
    const collectionDefs: { kind: WidgetKind; icon: ReactNode }[] = [
      { kind: "stats", icon: <Activity className="h-4 w-4" /> },
      { kind: "list_topics", icon: <MessageSquare className="h-4 w-4" /> },
      { kind: "list_apps", icon: <Package className="h-4 w-4" /> },
      { kind: "list_automations", icon: <Sparkles className="h-4 w-4" /> },
      { kind: "list_infra", icon: <Server className="h-4 w-4" /> },
      { kind: "list_agents", icon: <Bot className="h-4 w-4" /> },
    ];
    for (const def of collectionDefs) {
      const name = t(WIDGET_SPECS[def.kind].labelKey);
      list.push({
        key: def.kind,
        kind: def.kind,
        category: "collections",
        name,
        icon: <span className="grid size-8 place-items-center rounded-xl bg-sage-100 text-brand-500">{def.icon}</span>,
        searchText: name,
      });
    }

    return list;
  }, [
    data.agents,
    data.apps,
    data.clusters,
    data.clustersById,
    data.envIndex.data,
    data.environments,
    data.groups,
    data.machines,
    data.projects,
    data.runningTopicsByAgentId,
    data.topics,
    data.workflows,
    canReadMonitoring,
    locale,
    t,
  ]);

  const normalizedQuery = query.trim().toLowerCase();
  const visibleEntries = entries.filter((entry) => {
    if (category !== "all" && entry.category !== category) return false;
    if (!normalizedQuery) return true;
    return entry.searchText.toLowerCase().includes(normalizedQuery);
  });

  const recommendedEntries = useMemo(() => {
    if (category !== "all" || normalizedQuery) return [];
    return entries
      .filter((entry) => (entry.priority ?? 0) > 0 && !pinnedKeys.has(entry.key))
      .sort((a, b) => (b.priority ?? 0) - (a.priority ?? 0))
      .slice(0, 3);
  }, [category, entries, normalizedQuery, pinnedKeys]);

  const recommendedKeySet = useMemo(
    () => new Set(recommendedEntries.map((entry) => entry.key)),
    [recommendedEntries],
  );

  const mainEntries =
    recommendedEntries.length > 0
      ? visibleEntries.filter((entry) => !recommendedKeySet.has(entry.key))
      : visibleEntries;

  const activeZoneId = editableZones.some((z) => z.id === targetZoneId)
    ? targetZoneId
    : editableZones[0]?.id ?? "";

  const renderEntry = (entry: GalleryEntry) => {
    const spec = WIDGET_SPECS[entry.kind];
    const pinned = pinnedKeys.has(entry.key);
    return (
      <div
        key={entry.key}
        className="flex flex-col gap-2 rounded-xl border border-line-soft bg-surface p-2.5 transition-colors duration-150 hover:border-sage-300"
      >
        <div className="flex min-w-0 items-center gap-2.5">
          <button
            type="button"
            onClick={() =>
              onAdd(
                activeZoneId,
                entry.kind,
                entry.targetId,
                spec.defaultSize,
                entry.name,
                entry.options,
                entry.openConfigurator,
              )
            }
            className="flex min-w-0 flex-1 items-center gap-2.5 rounded-lg text-left transition-colors duration-150 hover:text-brand-soft focus-visible:outline-none focus-visible:shadow-ring"
          >
            <span className="flex-none">{entry.icon}</span>
            <div className="min-w-0 flex-1">
              <div className="flex min-w-0 items-center gap-1.5">
                <b className="min-w-0 truncate text-body font-semibold text-ink">{entry.name}</b>
                {entry.tone ? <StatusDot tone={entry.tone} /> : null}
              </div>
            </div>
          </button>
          {pinned ? (
            <span
              title={t("console.widget.pinned")}
              className="inline-flex flex-none items-center gap-1 rounded-pill bg-sage-100 px-1.5 py-0.5 text-[10px] font-medium text-brand-500"
            >
              <Check className="h-2.5 w-2.5" aria-hidden="true" />
            </span>
          ) : null}
        </div>

        <div className="flex flex-wrap items-center gap-1 pl-0 desk:pl-[42px]">
          {spec.allowedSizes.map((size) => {
            const isDefault = size === spec.defaultSize;
            return (
              <button
                key={size}
                type="button"
                aria-label={`${entry.name} ${size}`}
                onClick={() =>
                  onAdd(
                    activeZoneId,
                    entry.kind,
                    entry.targetId,
                    size,
                    entry.name,
                    entry.options,
                    entry.openConfigurator,
                  )
                }
                className={cn(
                  "inline-flex items-center gap-1 rounded-md border px-2 py-0.5 font-mono text-[11px] transition-colors duration-150 hover:border-brand hover:bg-brand-solid hover:text-on-brand active:scale-95",
                  isDefault
                    ? "border-brand-400/50 bg-sage-100/70 text-brand-soft"
                    : "border-line bg-surface-2 text-ink-2",
                )}
              >
                <SizeGlyph size={size} />
                {size}
              </button>
            );
          })}
        </div>
      </div>
    );
  };

  return (
    <Sheet open={open} onOpenChange={(next) => (!next ? onClose() : undefined)}>
      <SheetContent side="right" className="flex w-full flex-col gap-0 p-0 desk:w-[min(92vw,440px)]">
        <SheetHeader className="flex-none border-b border-line px-4 pb-3.5 pt-[calc(1rem+var(--safe-top))] desk:px-5 desk:pt-4">
          <div className="flex flex-wrap items-center gap-2 pr-9 desk:flex-nowrap desk:gap-3 desk:pr-8">
            <SheetTitle className="min-w-0 flex-1 truncate text-title">{t("console.gallery.title")}</SheetTitle>
            {editableZones.length > 1 ? (
              <Select value={activeZoneId} onValueChange={onSelectZone}>
                <SelectTrigger className="h-7 w-[124px] text-micro desk:w-[132px]" aria-label={t("console.gallery.targetZone")}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {editableZones.map((zone) => (
                      <SelectItem key={zone.id} value={zone.id}>
                        {zone.name}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            ) : editableZones.length === 1 ? (
              <span className="truncate rounded-pill bg-surface-3 px-2.5 py-1 text-micro font-medium text-ink-2">
                {editableZones[0]!.name}
              </span>
            ) : (
              <span className="truncate rounded-pill bg-surface-3 px-2.5 py-1 text-micro font-medium text-ink-3">
                + {t("console.zone.customDefault")}
              </span>
            )}
          </div>

          <div className="relative mt-2.5">
            <Search className="pointer-events-none absolute left-2.5 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-ink-4" aria-hidden="true" />
            <Input
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder={t("console.gallery.search")}
              className="h-8 pl-8 text-small"
            />
          </div>

          <div className="strip-scroll -mx-4 mt-2.5 flex flex-nowrap gap-1 overflow-x-auto px-4 desk:mx-0 desk:flex-wrap desk:overflow-visible desk:px-0">
            {CATEGORIES.map((cat) => {
              const active = category === cat;
              return (
                <button
                  key={cat}
                  type="button"
                  onClick={() => setCategory(cat)}
                  className={cn(
                    "h-7 flex-none whitespace-nowrap rounded-pill border px-2.5 text-micro font-medium transition-colors duration-150 desk:h-6",
                    active
                      ? "border-brand bg-brand-solid text-on-brand"
                      : "border-line bg-surface text-ink-2 hover:border-line-2 hover:text-ink",
                  )}
                >
                  {t(`console.gallery.cat.${cat}`)}
                </button>
              );
            })}
          </div>
        </SheetHeader>

        <div className="console-board-scroll flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto px-4 pb-[calc(1rem+var(--safe-bottom))] pt-3.5">
          {visibleEntries.length === 0 ? (
            <div className="grid flex-1 place-items-center py-12 text-small text-ink-4">
              {t("console.gallery.empty")}
            </div>
          ) : (
            <>
              {recommendedEntries.length > 0 ? (
                <div className="mb-1 flex flex-col gap-2">
                  <div className="flex items-center gap-1.5 px-1 text-[11px] font-semibold text-ink-3">
                    <Sparkles className="h-3 w-3 text-brand-500" aria-hidden="true" />
                    <span>{t("console.gallery.recommended")}</span>
                  </div>
                  {recommendedEntries.map(renderEntry)}
                </div>
              ) : null}
              {mainEntries.map(renderEntry)}
            </>
          )}
        </div>
      </SheetContent>
    </Sheet>
  );
}
