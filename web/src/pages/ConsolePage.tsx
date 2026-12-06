import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";

import { DeployDialog } from "@/components/apps/DeployDialog";
import { ConsoleDataProvider, type ConsoleDataValue, type NewTopicIntent } from "@/components/console/ConsoleDataContext";
import { ConsoleDesktop } from "@/components/console/ConsoleDesktop";
import { ConsoleDesktopDock } from "@/components/console/ConsoleDesktopDock";
import { WidgetGallerySheet } from "@/components/console/WidgetGallerySheet";
import { MonitoringPanelSheet } from "@/components/monitoring/MonitoringPanelSheet";
import { useMonitoringLabels } from "@/hooks/useMonitoringPanelQuery";
import { useToast } from "@/components/ui/toast";
import { useWorkspaceAgentRuns } from "@/hooks/useAgentActivity";
import { useAgents, useMachines, useProjects, useWorkGroups } from "@/hooks/useCatalog";
import { useConsoleThreads, useConsoleTopics, useConsoleWorkflows } from "@/hooks/useConsole";
import { useAppEnvironmentIndex, useApps } from "@/hooks/useDelivery";
import { useClusters, useEnvironments } from "@/hooks/useInfra";
import { useMembers } from "@/hooks/useMembers";
import { useVisiblePolling } from "@/hooks/usePolling";
import { useStatsOverview, useStatsSeries } from "@/hooks/useStats";
import {
  PRESET_ZONE_DEFAULTS,
  addWidgetToZone,
  addZone,
  clearConsoleDesktop,
  defaultPresetSettings,
  isPresetZone,
  loadConsoleDesktop,
  patchWidgetOptions,
  removeZone,
  renameZone,
  reorderZone,
  resizeWidgetInZone,
  restoreAllPresetZones,
  saveConsoleDesktop,
  seedConsoleDesktop,
  setPresetZoneHidden,
  setZoneAccent,
  updatePresetSettings,
  type ConsoleDesktop as ConsoleDesktopModel,
  type DesktopWidget,
  type DesktopZone,
  type PresetZoneId,
  type SeedLabels,
  type WidgetKind,
  type WidgetOptions,
  type WidgetSize,
  type ZoneAccent,
} from "@/lib/console";
import {
  buildMonitoringPresetWidgets,
  resolvePresetZoneWidgets,
  type PresetResolutionInput,
} from "@/lib/consolePresets";
import type { Topic } from "@/lib/conversation";
import type { App } from "@/lib/delivery";
import { useI18n } from "@/lib/i18n";
import type { Environment } from "@/lib/infra";
import { normalizeMonitoringPanel } from "@/lib/monitoringPanels";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { resolveStatsRange, type StatsRangePreset } from "@/lib/stats";
import { useFormat } from "@/lib/useFormat";
import { useUnread } from "@/providers/unread";

const NewTopicDialog = lazy(() =>
  import("@/components/topics/NewTopicDialog").then((module) => ({ default: module.NewTopicDialog })),
);

/**
 * Console: an infinitely extending desktop combining non-editable dynamic preset zones
 * (Focus, Monitoring, Services & Infra, Overview) and user-managed custom zones.
 */
export function ConsolePage() {
  const { t, locale } = useI18n();
  const session = useSession();
  const format = useFormat();
  const { toast } = useToast();
  const unread = useUnread();

  const workspaceId = session.config.workspaceId ?? "";
  const userId = session.user?.id ?? "";
  const canReadMonitoring = session.can("infra.read");
  const scrollRef = useRef<HTMLDivElement | null>(null);

  const seedLabels = useMemo<SeedLabels>(
    () => ({
      focus: t("console.zone.focus"),
      monitoring: t("console.zone.monitoring"),
      infra: t("console.zone.infra"),
      overview: t("console.zone.overview"),
      migrated: t("console.zone.customDefault"),
    }),
    [t],
  );

  const [desktop, setDesktop] = useConsoleDesktopState(workspaceId, userId, seedLabels);
  const [editing, setEditing] = useState(false);
  const [galleryOpen, setGalleryOpen] = useState(false);
  const [galleryZoneId, setGalleryZoneId] = useState<string>("");
  const [activeZoneId, setActiveZoneId] = useState<string>(() => desktop.zones[0]?.id ?? "zone_focus");
  const [statsRange, setStatsRange] = useState<StatsRangePreset>(
    () => desktop.presets?.overview.range ?? "7d",
  );
  const [statsAnchor, setStatsAnchor] = useState(() => Date.now());
  const [monitoringRefreshTick, setMonitoringRefreshTick] = useState(0);
  const [configuringMonitoring, setConfiguringMonitoring] = useState<{
    zoneId: string;
    widget: DesktopWidget;
  } | null>(null);
  const [deployTarget, setDeployTarget] = useState<{ app: App; environment: Environment } | null>(null);
  const [newTopicIntent, setNewTopicIntent] = useState<NewTopicIntent | null>(null);

  const topicsState = useConsoleTopics(session.config);
  const workflowsState = useConsoleWorkflows(session.config);
  const appsState = useApps(session.config);
  const agentsState = useAgents(session.config);
  const projectsState = useProjects(session.config);
  const groupsState = useWorkGroups(session.config);
  const environmentsState = useEnvironments(session.config);
  const envIndex = useAppEnvironmentIndex(session.config, environmentsState.data ?? []);
  const machinesState = useMachines(session.config);
  const clustersState = useClusters(session.config);
  const agentRunsState = useWorkspaceAgentRuns(session.config);
  const { members } = useMembers(session.config);
  const monitoringLabelFacets = useMonitoringLabels(
    session.config,
    workspaceId,
    canReadMonitoring,
    monitoringRefreshTick,
  );

  const resolvedStatsRange = useMemo(
    () => resolveStatsRange(statsRange, format.timeZone, new Date(statsAnchor)),
    [statsRange, format.timeZone, statsAnchor],
  );
  const statsInput = useMemo(
    () => ({ range: resolvedStatsRange, filters: {}, timeZone: format.timeZone }),
    [resolvedStatsRange, format.timeZone],
  );
  const statsOverview = useStatsOverview(session.config, statsInput);
  const statsSeries = useStatsSeries(session.config, statsInput, resolvedStatsRange.bucket);

  const topics = topicsState.data ?? [];
  const workflows = workflowsState.data ?? [];
  const apps = appsState.data ?? [];
  const agents = agentsState.data ?? [];
  const projects = projectsState.data ?? [];
  const groups = groupsState.data ?? [];
  const environments = environmentsState.data ?? [];
  const machines = machinesState.data ?? [];
  const clusters = clustersState.data ?? [];

  useEffect(() => {
    unread.observe(topics);
  }, [topics, unread.observe]);

  useEffect(() => {
    if (desktop.seeded) return;
    const seeded = seedConsoleDesktop(seedLabels);
    setDesktop(() => seeded);
    setActiveZoneId(seeded.zones[0]?.id ?? "zone_focus");
  }, [desktop.seeded, seedLabels, setDesktop]);

  const presetSettings = desktop.presets ?? defaultPresetSettings();

  const agentRunsById = useMemo(
    () => new Map((agentRunsState.data?.rows ?? []).map((row) => [row.key, row])),
    [agentRunsState.data],
  );

  const runningTopicsByAgentId = useMemo(() => {
    const map = new Map<string, Topic[]>();
    for (const topic of topics) {
      for (const agentId of topic.running_agents ?? []) {
        const list = map.get(agentId) ?? [];
        list.push(topic);
        map.set(agentId, list);
      }
    }
    return map;
  }, [topics]);

  const presetResolutionInput = useMemo<PresetResolutionInput>(
    () => ({
      topics,
      apps,
      workflows,
      agents,
      machines,
      clusters,
      environments,
      envIndex: envIndex.data ?? undefined,
      agentRunsById,
      runningTopicsByAgentId,
      isUnread: unread.isUnread,
      currentUserId: userId,
      locale,
      canReadMonitoring,
    }),
    [
      topics,
      apps,
      workflows,
      agents,
      machines,
      clusters,
      environments,
      envIndex.data,
      agentRunsById,
      runningTopicsByAgentId,
      unread.isUnread,
      userId,
      locale,
      canReadMonitoring,
    ],
  );

  const allPresetZones = useMemo<DesktopZone[]>(() => {
    return desktop.zones
      .filter((zone) => isPresetZone(zone) && (canReadMonitoring || zone.presetId !== "monitoring"))
      .map((zone) => {
        const label =
          zone.presetId === "focus"
            ? seedLabels.focus
            : zone.presetId === "monitoring"
              ? (seedLabels.monitoring ?? PRESET_ZONE_DEFAULTS.monitoring.defaultName)
              : zone.presetId === "infra"
                ? seedLabels.infra
                : (seedLabels.overview ?? PRESET_ZONE_DEFAULTS.overview.defaultName);
        return { ...zone, name: label };
      });
  }, [desktop.zones, canReadMonitoring, seedLabels]);

  const monitoringPresetWidgets = useMemo(
    () => buildMonitoringPresetWidgets(locale, canReadMonitoring, presetSettings.monitoring),
    [locale, canReadMonitoring, presetSettings.monitoring],
  );

  const visibleZones = useMemo<DesktopZone[]>(() => {
    return desktop.zones
      .filter((zone) => {
        if (zone.hidden) return false;
        if (zone.presetId === "monitoring" && !canReadMonitoring) return false;
        return true;
      })
      .map((zone) => {
        if (!zone.presetId) return zone;
        const label =
          zone.presetId === "focus"
            ? seedLabels.focus
            : zone.presetId === "monitoring"
              ? (seedLabels.monitoring ?? PRESET_ZONE_DEFAULTS.monitoring.defaultName)
              : zone.presetId === "infra"
                ? seedLabels.infra
                : (seedLabels.overview ?? PRESET_ZONE_DEFAULTS.overview.defaultName);
        return {
          ...zone,
          name: label,
          widgets:
            zone.presetId === "monitoring"
              ? monitoringPresetWidgets
              : resolvePresetZoneWidgets(zone.presetId, presetResolutionInput, presetSettings),
        };
      });
  }, [desktop.zones, canReadMonitoring, seedLabels, monitoringPresetWidgets, presetResolutionInput, presetSettings]);

  const hasEditableZones = useMemo(
    () => visibleZones.some((zone) => !isPresetZone(zone)),
    [visibleZones],
  );

  // Keep activeZoneId pointing at a visible zone; exit arrange mode if no editable zones remain.
  useEffect(() => {
    if (!visibleZones.some((zone) => zone.id === activeZoneId) && visibleZones[0]) {
      setActiveZoneId(visibleZones[0].id);
    }
    if (!hasEditableZones && editing) {
      setEditing(false);
    }
  }, [visibleZones, activeZoneId, hasEditableZones, editing]);

  // Exit arrange mode with Escape.
  useEffect(() => {
    if (!editing) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key === "Escape") setEditing(false);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [editing]);

  // Fetch conversation tails for topics displayed in visible preset or custom zones.
  const topicsForThreads = useMemo(() => {
    const ids = new Set<string>();
    let hasTopicList = false;
    for (const zone of visibleZones) {
      for (const widget of zone.widgets) {
        if (widget.kind === "topic" && widget.targetId) ids.add(widget.targetId);
        if (widget.kind === "list_topics") hasTopicList = true;
      }
    }
    const list: Topic[] = [];
    const added = new Set<string>();
    for (const topic of topics) {
      if (ids.has(topic.id)) {
        list.push(topic);
        added.add(topic.id);
      }
    }
    if (hasTopicList) {
      for (const topic of topics) {
        if (list.length >= 10) break;
        if (!topic.archived_at && !added.has(topic.id)) {
          list.push(topic);
          added.add(topic.id);
        }
      }
    }
    return list;
  }, [visibleZones, topics]);

  const { threads, refresh: refreshThreads } = useConsoleThreads(session.config, topicsForThreads);

  const refreshAll = useCallback(() => {
    topicsState.reload();
    workflowsState.reload();
    appsState.reload();
    agentsState.reload();
    projectsState.reload();
    groupsState.reload();
    environmentsState.reload();
    envIndex.reload();
    machinesState.reload();
    clustersState.reload();
    agentRunsState.reload();
    refreshThreads();
    setStatsAnchor(Date.now());
    setMonitoringRefreshTick((tick) => tick + 1);
  }, [
    topicsState.reload,
    workflowsState.reload,
    appsState.reload,
    agentsState.reload,
    projectsState.reload,
    groupsState.reload,
    environmentsState.reload,
    envIndex.reload,
    machinesState.reload,
    clustersState.reload,
    agentRunsState.reload,
    refreshThreads,
  ]);

  useVisiblePolling(refreshAll, true, 60_000);

  const refreshing =
    topicsState.loading ||
    workflowsState.loading ||
    appsState.loading ||
    agentsState.loading ||
    environmentsState.loading ||
    machinesState.loading ||
    clustersState.loading ||
    statsOverview.loading;

  // Vertical wheel pans the horizontal desktop unless the pointer is inside a scrollable widget.
  useEffect(() => {
    const element = scrollRef.current;
    if (!element) return;
    const scrollableInside = (target: HTMLElement | null, root: HTMLElement) => {
      let node: HTMLElement | null = target;
      while (node && node !== root) {
        const style = window.getComputedStyle(node);
        const scrollable =
          (style.overflowY === "auto" || style.overflowY === "scroll") && node.scrollHeight > node.clientHeight + 1;
        if (scrollable) return node;
        node = node.parentElement;
      }
      return null;
    };

    const onWheel = (event: WheelEvent) => {
      const target = event.target as HTMLElement | null;
      if (target?.closest("[data-radix-popper-content-wrapper],[role='dialog'],[role='menu'],[role='listbox']")) return;
      const widget = target?.closest<HTMLElement>("[data-widget-id]");
      const horizontal = event.shiftKey || Math.abs(event.deltaX) > Math.abs(event.deltaY);
      if (widget && !horizontal) {
        const scroller = scrollableInside(target, widget);
        if (scroller) {
          const canScroll =
            event.deltaY > 0
              ? scroller.scrollTop + scroller.clientHeight < scroller.scrollHeight - 1
              : scroller.scrollTop > 0;
          if (canScroll) return;
        }
      }
      if (!horizontal && element.scrollHeight > element.clientHeight + 2) {
        const canScrollVertically =
          event.deltaY > 0
            ? element.scrollTop + element.clientHeight < element.scrollHeight - 1
            : element.scrollTop > 0;
        if (canScrollVertically) return;
      }
      if (element.scrollWidth <= element.clientWidth) return;
      const delta = horizontal ? event.deltaX : event.deltaY;
      if (!delta) return;
      event.preventDefault();
      element.scrollLeft += delta;
    };

    const onScroll = () => {
      const containerRect = element.getBoundingClientRect();
      const centerX = containerRect.left + containerRect.width * 0.35;
      const zoneNodes = element.querySelectorAll<HTMLElement>("[data-zone-id]");
      let bestId = "";
      let bestDist = Number.POSITIVE_INFINITY;
      zoneNodes.forEach((node) => {
        const rect = node.getBoundingClientRect();
        const mid = rect.left + rect.width / 2;
        const dist = Math.abs(mid - centerX);
        if (dist < bestDist) {
          bestDist = dist;
          bestId = node.dataset.zoneId ?? "";
        }
      });
      if (bestId) setActiveZoneId(bestId);
    };

    element.addEventListener("wheel", onWheel, { passive: false });
    element.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      element.removeEventListener("wheel", onWheel);
      element.removeEventListener("scroll", onScroll);
    };
  }, []);

  const scrollToZone = useCallback((zoneId: string) => {
    setActiveZoneId(zoneId);
    const scroller = scrollRef.current;
    const node = scroller?.querySelector<HTMLElement>(`[data-zone-id="${zoneId}"]`);
    if (node) {
      node.scrollIntoView({ behavior: "smooth", inline: "start", block: "nearest" });
    }
  }, []);

  const handleAddZone = useCallback(() => {
    const nextIndex = desktop.zones.filter((zone) => !isPresetZone(zone)).length + 1;
    const result = addZone(desktop, t("console.zone.defaultName", { index: nextIndex }));
    setDesktop(() => result.desktop);
    setActiveZoneId(result.zoneId);
    window.requestAnimationFrame(() => scrollToZone(result.zoneId));
  }, [desktop, scrollToZone, setDesktop, t]);

  const handleAddWidget = useCallback(
    (
      zoneId: string,
      kind: WidgetKind,
      targetId: string | undefined,
      size: WidgetSize,
      name: string,
      options?: WidgetOptions,
      openConfigurator?: boolean,
    ) => {
      let baseDesktop = desktop;
      const candidate = baseDesktop.zones.find((z) => z.id === zoneId && !isPresetZone(z) && !z.hidden) ??
        baseDesktop.zones.find((z) => !isPresetZone(z) && !z.hidden);
      let resolvedZoneId = candidate?.id;

      // Preset zones are non-editable, so adding from the gallery creates a custom zone automatically if none exist.
      if (!resolvedZoneId) {
        const created = addZone(baseDesktop, t("console.zone.customDefault"));
        baseDesktop = created.desktop;
        resolvedZoneId = created.zoneId;
      }

      const result = addWidgetToZone(baseDesktop, resolvedZoneId, { kind, targetId, size, options });
      setDesktop(() => result.desktop);
      setGalleryZoneId(resolvedZoneId);
      toast({ message: t("console.widget.added", { name }) });
      window.requestAnimationFrame(() => scrollToZone(resolvedZoneId));
      if (openConfigurator) {
        const addedZone = result.desktop.zones.find((z) => z.id === resolvedZoneId);
        const addedWidget = addedZone?.widgets.find((w) => w.id === result.widgetId);
        if (addedZone && addedWidget) {
          setGalleryOpen(false);
          setConfiguringMonitoring({ zoneId: addedZone.id, widget: addedWidget });
        }
      }
    },
    [desktop, scrollToZone, setDesktop, t, toast],
  );

  const handleReset = useCallback(() => {
    clearConsoleDesktop(workspaceId, userId);
    const seeded = seedConsoleDesktop(seedLabels);
    setDesktop(() => seeded);
    setStatsRange(defaultPresetSettings().overview.range);
    setEditing(false);
    setActiveZoneId(seeded.zones[0]?.id ?? "zone_focus");
    toast({ message: t("console.desktop.resetDone") });
  }, [seedLabels, setDesktop, t, toast, userId, workspaceId]);

  const handleTogglePresetZone = useCallback(
    (presetId: PresetZoneId, hidden: boolean) => {
      setDesktop((curr) => setPresetZoneHidden(curr, presetId, hidden));
      if (!hidden) {
        const targetId = PRESET_ZONE_DEFAULTS[presetId].id;
        window.requestAnimationFrame(() => scrollToZone(targetId));
      }
    },
    [scrollToZone, setDesktop],
  );

  const dataValue = useMemo<ConsoleDataValue>(() => {
    const topicsById = new Map(topics.map((item) => [item.id, item]));
    const appsById = new Map(apps.map((item) => [item.id, item]));
    const workflowsById = new Map(workflows.map((item) => [item.id, item]));
    const agentsById = new Map(agents.map((item) => [item.id, item]));
    const machinesById = new Map(machines.map((item) => [item.id, item]));
    const clustersById = new Map(clusters.map((item) => [item.id, item]));
    const environmentsById = new Map(environments.map((item) => [item.id, item]));
    const projectsById = new Map(projects.map((item) => [item.id, item]));
    const groupsById = new Map(groups.map((item) => [item.id, item]));

    return {
      topics,
      topicsState,
      topicsById,
      apps,
      appsState,
      appsById,
      workflows,
      workflowsState,
      workflowsById,
      agents,
      agentsState,
      agentsById,
      machines,
      machinesState,
      machinesById,
      clusters,
      clustersState,
      clustersById,
      environments,
      environmentsState,
      environmentsById,
      projects,
      projectsState,
      projectsById,
      groups,
      groupsState,
      groupsById,
      envIndex,
      threads,
      refreshThreads,
      agentRunsById,
      runningTopicsByAgentId,
      statsRange,
      setStatsRange,
      statsOverview,
      statsSeries,
      monitoringRefreshTick,
      monitoringLabelFacets,
      openDeploy: (app, environment) => setDeployTarget({ app, environment }),
      openNewTopic: (intent) => setNewTopicIntent(intent ?? {}),
      refreshAll,
    };
  }, [
    agentRunsById,
    agents,
    agentsState,
    apps,
    appsState,
    clusters,
    clustersState,
    envIndex,
    environments,
    environmentsState,
    groups,
    groupsState,
    machines,
    machinesState,
    monitoringRefreshTick,
    monitoringLabelFacets,
    projects,
    projectsState,
    refreshAll,
    refreshThreads,
    runningTopicsByAgentId,
    statsOverview,
    statsRange,
    statsSeries,
    threads,
    topics,
    topicsState,
    workflows,
    workflowsState,
  ]);

  const clusterNames = useMemo(() => new Map(clusters.map((cluster) => [cluster.id, cluster.name])), [clusters]);

  return (
    <ConsoleDataProvider value={dataValue}>
      <div className="console-desktop-canvas relative flex h-full min-h-0 flex-col" data-guide="console-canvas">
        <div
          id="console-desktop"
          ref={scrollRef}
          data-console-scroll=""
          className="console-scroll min-h-0 flex-1 overflow-x-auto overflow-y-auto"
        >
          <ConsoleDesktop
            desktop={desktop}
            visibleZones={visibleZones}
            presetSettings={presetSettings}
            editing={editing}
            activeZoneId={activeZoneId}
            scrollerRef={scrollRef}
            onChange={(next) => setDesktop(() => next)}
            onOpenGalleryForZone={(zoneId) => {
              setGalleryZoneId(zoneId);
              setGalleryOpen(true);
            }}
            onAddZone={handleAddZone}
            onRenameZone={(zoneId, name) => setDesktop((curr) => renameZone(curr, zoneId, name))}
            onSetZoneAccent={(zoneId, accent: ZoneAccent) => setDesktop((curr) => setZoneAccent(curr, zoneId, accent))}
            onReorderZone={(zoneId, dir) => setDesktop((curr) => reorderZone(curr, zoneId, dir))}
            onRemoveZone={(zoneId) => setDesktop((curr) => removeZone(curr, zoneId))}
            onHidePresetZone={(presetId) => handleTogglePresetZone(presetId, true)}
            onRestorePresets={() => setDesktop((curr) => restoreAllPresetZones(curr))}
            onUpdatePresetSettings={(updater) => setDesktop((curr) => updatePresetSettings(curr, updater))}
            onOverviewRangeChange={(range) => setStatsRange(range)}
            onConfigureMonitoring={(zoneId, widget) => setConfiguringMonitoring({ zoneId, widget })}
          />
        </div>

        <div className="pointer-events-none absolute inset-x-0 bottom-[calc(0.75rem+var(--safe-bottom))] z-30 flex justify-center px-2.5">
          <ConsoleDesktopDock
            zones={visibleZones}
            presetZones={allPresetZones}
            activeZoneId={activeZoneId}
            editing={editing}
            refreshing={refreshing}
            hasEditableZones={hasEditableZones}
            onSelectZone={scrollToZone}
            onAddZone={handleAddZone}
            onTogglePresetZone={handleTogglePresetZone}
            onOpenGallery={() => {
              const firstEditable = visibleZones.find((z) => !isPresetZone(z))?.id ?? "";
              setGalleryZoneId(firstEditable);
              setGalleryOpen(true);
            }}
            onToggleEdit={() => setEditing((value) => !value)}
            onRefresh={refreshAll}
            onReset={handleReset}
          />
        </div>
      </div>

      <WidgetGallerySheet
        open={galleryOpen}
        desktop={desktop}
        targetZoneId={galleryZoneId}
        onSelectZone={setGalleryZoneId}
        onAdd={handleAddWidget}
        onClose={() => setGalleryOpen(false)}
      />

      <MonitoringPanelSheet
        open={configuringMonitoring !== null}
        mode="console"
        initialPanel={
          configuringMonitoring
            ? normalizeMonitoringPanel(configuringMonitoring.widget.options?.monitoring)
            : null
        }
        initialSize={configuringMonitoring?.widget.size}
        targets={{
          machines: machines.map((m) => ({ id: m.id, name: m.name })),
          clusters: clusters.map((c) => ({ id: c.id, name: c.name })),
          apps: apps.map((a) => ({ id: a.id, name: a.name })),
        }}
        onClose={() => setConfiguringMonitoring(null)}
        onSave={(panel, nextSize) => {
          if (!configuringMonitoring) return;
          setDesktop((curr) => {
            let next = patchWidgetOptions(curr, configuringMonitoring.zoneId, configuringMonitoring.widget.id, {
              monitoring: panel,
            });
            if (nextSize && nextSize !== configuringMonitoring.widget.size) {
              next = resizeWidgetInZone(next, configuringMonitoring.zoneId, configuringMonitoring.widget.id, nextSize);
            }
            return next;
          });
          setConfiguringMonitoring(null);
        }}
      />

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
            envIndex.reload();
          }}
        />
      ) : null}

      {newTopicIntent ? (
        <Suspense fallback={null}>
          <NewTopicDialog
            open
            config={session.config}
            currentUserId={session.user?.id ?? null}
            agents={agents}
            members={members}
            groups={groups}
            projects={projects}
            initialProjectId={newTopicIntent.projectId}
            initialAgentId={newTopicIntent.agentId}
            initialGroupId={newTopicIntent.groupId}
            onClose={() => setNewTopicIntent(null)}
            onCreated={(created) => {
              setNewTopicIntent(null);
              toast({ message: t("topic.new.created") });
              navigate(`topics/${created.id}`);
            }}
          />
        </Suspense>
      ) : null}
    </ConsoleDataProvider>
  );
}

/** Persists the desktop per (workspace, user) pair on this device. */
function useConsoleDesktopState(workspaceId: string, userId: string, seedLabels: SeedLabels) {
  const key = `${workspaceId}:${userId}`;
  const [state, setState] = useState(() => ({
    key,
    desktop: loadConsoleDesktop(workspaceId, userId, seedLabels),
  }));

  if (state.key !== key) {
    setState({ key, desktop: loadConsoleDesktop(workspaceId, userId, seedLabels) });
  }

  useEffect(() => {
    saveConsoleDesktop(workspaceId, userId, state.desktop);
  }, [workspaceId, userId, state.desktop]);

  const update = useCallback((producer: (current: ConsoleDesktopModel) => ConsoleDesktopModel) => {
    setState((current) => ({ ...current, desktop: producer(current.desktop) }));
  }, []);

  return [state.desktop, update] as const;
}
