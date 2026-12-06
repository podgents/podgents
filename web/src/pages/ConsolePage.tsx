import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ChevronLeft, ChevronRight } from "lucide-react";

import { DeployDialog } from "@/components/apps/DeployDialog";
import { targetToneOf, worstTone } from "@/components/apps/shared";
import { ConsoleDataProvider, type ConsoleDataValue, type NewTopicIntent } from "@/components/console/ConsoleDataContext";
import { ConsoleDesktop } from "@/components/console/ConsoleDesktop";
import { ConsoleDesktopDock, type ZonePulseTone } from "@/components/console/ConsoleDesktopDock";
import { WidgetGallerySheet } from "@/components/console/WidgetGallerySheet";
import { clusterTone, machineTone } from "@/components/console/widgets/InfraWidgets";
import { MonitoringPanelSheet } from "@/components/monitoring/MonitoringPanelSheet";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { useToast } from "@/components/ui/toast";
import { useWorkspaceAgentRuns } from "@/hooks/useAgentActivity";
import { useAgents, useMachines, useProjects, useWorkGroups } from "@/hooks/useCatalog";
import { useConsoleThreads, useConsoleTopics, useConsoleWorkflows } from "@/hooks/useConsole";
import { useEventStream, useMeta } from "@/hooks/useControlPlane";
import { useAppEnvironmentIndex, useApps } from "@/hooks/useDelivery";
import { useClusters, useEnvironments } from "@/hooks/useInfra";
import { useMembers } from "@/hooks/useMembers";
import { useMonitoringLabels } from "@/hooks/useMonitoringPanelQuery";
import { useVisiblePolling } from "@/hooks/usePolling";
import { useStatsOverview, useStatsSeries } from "@/hooks/useStats";
import {
  PRESET_ZONE_DEFAULTS,
  WIDGET_SPECS,
  addWidgetToZone,
  addZone,
  clearConsoleDesktop,
  defaultPresetSettings,
  isPresetZone,
  loadConsoleDesktop,
  patchWidgetOptions,
  removeWidgetFromZone,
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
import { downloadFile, updateTopic, type MessageAttachment, type Topic } from "@/lib/conversation";
import type { App } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Environment } from "@/lib/infra";
import { errorReasonKey } from "@/lib/messages";
import { normalizeMonitoringPanel } from "@/lib/monitoringPanels";
import { navigate } from "@/lib/router";
import { useSession } from "@/lib/session";
import { resolveStatsRange, type StatsRangePreset } from "@/lib/stats";
import { eventStreamStallTimeoutMs } from "@/lib/streamHealth";
import { useFormat } from "@/lib/useFormat";
import { useUnread } from "@/providers/unread";

const NewTopicDialog = lazy(() =>
  import("@/components/topics/NewTopicDialog").then((module) => ({ default: module.NewTopicDialog })),
);
const TopicConversationPane = lazy(() =>
  import("@/components/topics/TopicConversationPane").then((module) => ({ default: module.TopicConversationPane })),
);
const RunDetailDialog = lazy(() =>
  import("@/components/topics/RunDetailDialog").then((module) => ({ default: module.RunDetailDialog })),
);
const SubtopicDialog = lazy(() =>
  import("@/components/topics/SubtopicDialog").then((module) => ({ default: module.SubtopicDialog })),
);
const AttachmentPreviewDialog = lazy(() =>
  import("@/components/topics/AttachmentPreviewDialog").then((module) => ({
    default: module.AttachmentPreviewDialog,
  })),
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
  const [topicSheet, setTopicSheet] = useState<{ id: string; detailOpen: boolean } | null>(null);
  const [runDialog, setRunDialog] = useState<{ topicId: string; runId: string } | null>(null);
  const [subtopicTarget, setSubtopicTarget] = useState<Topic | null>(null);
  const [previewState, setPreviewState] = useState<{
    attachment: MessageAttachment;
    gallery?: MessageAttachment[];
  } | null>(null);
  const [panState, setPanState] = useState({ left: false, right: false });

  const metaState = useMeta(session.config);
  const stream = useEventStream(session.config, Boolean(session.config.workspaceId && session.config.token), {
    stallTimeoutMs: eventStreamStallTimeoutMs(metaState.meta),
  });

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

    const updatePanButtons = () => {
      const maxScroll = element.scrollWidth - element.clientWidth;
      const left = element.scrollLeft > 12;
      const right = maxScroll > 12 && element.scrollLeft < maxScroll - 12;
      setPanState((curr) => (curr.left === left && curr.right === right ? curr : { left, right }));
    };

    const onScroll = () => {
      updatePanButtons();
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

    updatePanButtons();
    const resizeObserver = typeof ResizeObserver !== "undefined" ? new ResizeObserver(updatePanButtons) : null;
    resizeObserver?.observe(element);
    element.addEventListener("wheel", onWheel, { passive: false });
    element.addEventListener("scroll", onScroll, { passive: true });
    return () => {
      resizeObserver?.disconnect();
      element.removeEventListener("wheel", onWheel);
      element.removeEventListener("scroll", onScroll);
    };
  }, [visibleZones.length]);

  const scrollToZone = useCallback((zoneId: string) => {
    setActiveZoneId(zoneId);
    const scroller = scrollRef.current;
    const node = scroller?.querySelector<HTMLElement>(`[data-zone-id="${zoneId}"]`);
    if (node) {
      node.scrollIntoView({ behavior: "smooth", inline: "start", block: "nearest" });
    }
  }, []);

  const stepZone = useCallback(
    (delta: -1 | 1) => {
      if (visibleZones.length <= 1) return;
      const idx = visibleZones.findIndex((z) => z.id === activeZoneId);
      const nextIdx = Math.max(0, Math.min(visibleZones.length - 1, (idx === -1 ? 0 : idx) + delta));
      const next = visibleZones[nextIdx];
      if (next && next.id !== activeZoneId) scrollToZone(next.id);
    },
    [activeZoneId, scrollToZone, visibleZones],
  );

  // Desktop keyboard ergonomics: [ / ] or Alt+Arrows step zones, / opens Widget Gallery.
  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.metaKey || event.ctrlKey) return;
      const target = event.target as HTMLElement | null;
      const editable =
        target &&
        (target.tagName === "INPUT" ||
          target.tagName === "TEXTAREA" ||
          target.tagName === "SELECT" ||
          target.isContentEditable);
      if (editable) return;
      if (target?.closest("[role='dialog'],[role='menu'],[role='listbox']")) return;

      if (event.altKey && event.key === "ArrowLeft") {
        event.preventDefault();
        stepZone(-1);
        return;
      }
      if (event.altKey && event.key === "ArrowRight") {
        event.preventDefault();
        stepZone(1);
        return;
      }
      if (!event.altKey && event.key === "[") {
        event.preventDefault();
        stepZone(-1);
        return;
      }
      if (!event.altKey && event.key === "]") {
        event.preventDefault();
        stepZone(1);
        return;
      }
      if (!event.altKey && event.key === "/") {
        event.preventDefault();
        const firstEditable = visibleZones.find((z) => !isPresetZone(z))?.id ?? "";
        setGalleryZoneId(firstEditable);
        setGalleryOpen(true);
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [stepZone, visibleZones]);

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

  const localizeFailure = useCallback(
    (failure: ApiFailure | null, fallbackKey: string) => {
      if (!failure) return t(fallbackKey);
      const reason = errorReasonKey(failure.code, failure.details?.reason);
      return t(reason ?? failure.messageKey);
    },
    [t],
  );

  const canManageTopic = useCallback(
    (item: Topic) => {
      if (!userId) return false;
      if (item.participants.some((participant) => participant.kind === "user" && participant.id === userId)) {
        return true;
      }
      if (item.owner.kind !== "agent") return false;
      return agents.some((agent) => agent.id === item.owner.id && agent.created_by === userId);
    },
    [userId, agents],
  );

  const setTopicPinned = useCallback(
    async (item: Topic, pinned: boolean) => {
      try {
        await updateTopic(session.config, item.id, { pinned });
        topicsState.reload();
      } catch (error) {
        const failure = error instanceof ApiFailure ? error : null;
        toast({ message: localizeFailure(failure, "error.unknown"), tone: "error" });
      }
    },
    [session.config, topicsState.reload, toast, localizeFailure],
  );

  const setTopicArchived = useCallback(
    async (item: Topic, archived: boolean) => {
      try {
        await updateTopic(session.config, item.id, { archived });
        topicsState.reload();
        if (archived && topicSheet?.id === item.id) setTopicSheet(null);
        toast({ message: t(archived ? "topics.archiveHint" : "topics.restoreHint") });
      } catch (error) {
        const failure = error instanceof ApiFailure ? error : null;
        toast({ message: localizeFailure(failure, "error.unknown"), tone: "error" });
      }
    },
    [session.config, topicsState.reload, topicSheet?.id, toast, t, localizeFailure],
  );

  const downloadAttachment = useCallback(
    (attachment: MessageAttachment) => {
      void downloadFile(session.config, attachment.file_id, attachment.name).catch((error) => {
        const failure = error instanceof ApiFailure ? error : null;
        toast({ message: localizeFailure(failure, "chat.attachmentDownloadFailed"), tone: "error" });
      });
    },
    [session.config, toast, localizeFailure],
  );

  const pinKeyOf = useCallback((widget: Pick<DesktopWidget, "kind" | "targetId" | "options">) => {
    if (widget.kind === "monitoring") {
      const panelId = widget.options?.monitoring?.id ?? widget.options?.monitoring?.title;
      return panelId ? `monitoring:${panelId}` : null;
    }
    return widget.targetId ? `${widget.kind}:${widget.targetId}` : null;
  }, []);

  const customPinnedZoneByKey = useMemo(() => {
    const map = new Map<string, string>();
    for (const zone of desktop.zones) {
      if (isPresetZone(zone) || zone.hidden) continue;
      for (const item of zone.widgets) {
        const key = pinKeyOf(item);
        if (key && !map.has(key)) map.set(key, zone.id);
      }
    }
    return map;
  }, [desktop.zones, pinKeyOf]);

  const isPinnedInCustomZone = useCallback(
    (widget: DesktopWidget) => {
      const key = pinKeyOf(widget);
      return Boolean(key && customPinnedZoneByKey.has(key));
    },
    [customPinnedZoneByKey, pinKeyOf],
  );

  const pinToCustomZone = useCallback(
    (widget: DesktopWidget, label: string) => {
      const key = pinKeyOf(widget);
      const existingZoneId = key ? customPinnedZoneByKey.get(key) : undefined;
      if (existingZoneId) {
        window.requestAnimationFrame(() => scrollToZone(existingZoneId));
        return;
      }

      let resolvedZoneId = "";
      let resolvedZoneName = t("console.zone.customDefault");
      let createdDuplicate = false;

      setDesktop((curr) => {
        if (key) {
          for (const zone of curr.zones) {
            if (isPresetZone(zone) || zone.hidden) continue;
            if (zone.widgets.some((item) => pinKeyOf(item) === key)) {
              resolvedZoneId = zone.id;
              createdDuplicate = true;
              return curr;
            }
          }
        }
        let baseDesktop = curr;
        const existingCustom = baseDesktop.zones.find((z) => !isPresetZone(z) && !z.hidden);
        resolvedZoneId = existingCustom?.id ?? "";
        resolvedZoneName = existingCustom?.name ?? t("console.zone.customDefault");

        if (!resolvedZoneId) {
          const created = addZone(baseDesktop, resolvedZoneName);
          baseDesktop = created.desktop;
          resolvedZoneId = created.zoneId;
        }

        return addWidgetToZone(baseDesktop, resolvedZoneId, {
          kind: widget.kind,
          targetId: widget.targetId,
          size: widget.size,
          options: widget.options,
        }).desktop;
      });

      if (!createdDuplicate) {
        toast({ message: t("console.widget.pinnedTo", { name: label, zone: resolvedZoneName }) });
      }
      if (resolvedZoneId) {
        window.requestAnimationFrame(() => scrollToZone(resolvedZoneId));
      }
    },
    [customPinnedZoneByKey, pinKeyOf, scrollToZone, setDesktop, t, toast],
  );

  const labelForWidget = useCallback(
    (widget: DesktopWidget) => {
      if (widget.kind === "topic" && widget.targetId) return topics.find((item) => item.id === widget.targetId)?.title ?? t(WIDGET_SPECS.topic.labelKey);
      if (widget.kind === "app" && widget.targetId) return apps.find((item) => item.id === widget.targetId)?.name ?? t(WIDGET_SPECS.app.labelKey);
      if (widget.kind === "agent" && widget.targetId) return agents.find((item) => item.id === widget.targetId)?.name ?? t(WIDGET_SPECS.agent.labelKey);
      if (widget.kind === "automation" && widget.targetId) return workflows.find((item) => item.id === widget.targetId)?.name ?? t(WIDGET_SPECS.automation.labelKey);
      if (widget.kind === "machine" && widget.targetId) return machines.find((item) => item.id === widget.targetId)?.name ?? t(WIDGET_SPECS.machine.labelKey);
      if (widget.kind === "cluster" && widget.targetId) return clusters.find((item) => item.id === widget.targetId)?.name ?? t(WIDGET_SPECS.cluster.labelKey);
      if (widget.kind === "environment" && widget.targetId) return environments.find((item) => item.id === widget.targetId)?.name ?? t(WIDGET_SPECS.environment.labelKey);
      if (widget.kind === "project" && widget.targetId) return projects.find((item) => item.id === widget.targetId)?.name ?? t(WIDGET_SPECS.project.labelKey);
      if (widget.kind === "group" && widget.targetId) return groups.find((item) => item.id === widget.targetId)?.name ?? t(WIDGET_SPECS.group.labelKey);
      if (widget.kind === "monitoring") return widget.options?.monitoring?.title || t(WIDGET_SPECS.monitoring.labelKey);
      return t(WIDGET_SPECS[widget.kind].labelKey);
    },
    [agents, apps, clusters, environments, groups, machines, projects, t, topics, workflows],
  );

  const handleRemoveWidget = useCallback(
    (zoneId: string, widget: DesktopWidget) => {
      const name = labelForWidget(widget);
      setDesktop((curr) => removeWidgetFromZone(curr, zoneId, widget.id));
      toast({
        message: t("console.widget.removed", { name }),
        action: {
          label: t("console.widget.undo"),
          onClick: () => {
            setDesktop((curr) =>
              addWidgetToZone(curr, zoneId, {
                kind: widget.kind,
                targetId: widget.targetId,
                size: widget.size,
                options: widget.options,
                x: widget.x,
                y: widget.y,
              }).desktop,
            );
          },
        },
      });
    },
    [labelForWidget, setDesktop, t, toast],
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
      members,
      stream,
      activeTopicSheetId: topicSheet?.id ?? null,
      canManageTopic,
      openTopicSheet: (id, detailOpen = false) => setTopicSheet({ id, detailOpen }),
      openRunDialog: (topicId, runId) => setRunDialog({ topicId, runId }),
      openSubtopicDialog: (topic) => setSubtopicTarget(topic),
      previewAttachment: (attachment, gallery) => setPreviewState({ attachment, gallery }),
      downloadAttachment,
      setTopicPinned,
      setTopicArchived,
      isPinnedInCustomZone,
      pinToCustomZone,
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
    canManageTopic,
    clusters,
    clustersState,
    downloadAttachment,
    envIndex,
    environments,
    environmentsState,
    groups,
    groupsState,
    isPinnedInCustomZone,
    machines,
    machinesState,
    members,
    monitoringRefreshTick,
    monitoringLabelFacets,
    pinToCustomZone,
    projects,
    projectsState,
    refreshAll,
    refreshThreads,
    runningTopicsByAgentId,
    setTopicArchived,
    setTopicPinned,
    statsOverview,
    statsRange,
    statsSeries,
    stream,
    threads,
    topicSheet?.id,
    topics,
    topicsState,
    workflows,
    workflowsState,
  ]);

  // Compute live zone pulse tones so the bottom dock reflects activity at a glance without extra text.
  const zonePulseById = useMemo(() => {
    const map = new Map<string, ZonePulseTone>();
    for (const zone of visibleZones) {
      let hasRun = false;
      let hasErr = false;
      let hasUnread = false;
      for (const widget of zone.widgets) {
        if (widget.kind === "topic" && widget.targetId) {
          const topic = dataValue.topicsById.get(widget.targetId);
          if (topic) {
            if ((topic.running_agents?.length ?? 0) > 0) hasRun = true;
            if (unread.isUnread(topic.id, topic.watermark)) hasUnread = true;
          }
        } else if (widget.kind === "agent" && widget.targetId) {
          if ((runningTopicsByAgentId.get(widget.targetId)?.length ?? 0) > 0) hasRun = true;
        } else if (widget.kind === "app" && widget.targetId) {
          const perEnv = envIndex.data?.byApp.get(widget.targetId);
          if (perEnv && perEnv.size > 0) {
            const tone = worstTone(Array.from(perEnv.values()).map((entry) => targetToneOf(entry.states)));
            if (tone === "err") hasErr = true;
            else if (tone === "run") hasRun = true;
          }
        } else if (widget.kind === "cluster" && widget.targetId) {
          const cluster = dataValue.clustersById.get(widget.targetId);
          if (cluster && clusterTone(cluster) === "err") hasErr = true;
        } else if (widget.kind === "machine" && widget.targetId) {
          const machine = dataValue.machinesById.get(widget.targetId);
          if (machine && machineTone(machine) === "err") hasErr = true;
        } else if (widget.kind === "automation" && widget.targetId) {
          const wf = dataValue.workflowsById.get(widget.targetId);
          if (wf?.last_run_status === "failed") hasErr = true;
          else if (wf?.last_run_status === "running") hasRun = true;
        }
      }
      if (hasErr) map.set(zone.id, "err");
      else if (hasRun) map.set(zone.id, "run");
      else if (hasUnread) map.set(zone.id, "unread");
    }
    return map;
  }, [
    dataValue.clustersById,
    dataValue.machinesById,
    dataValue.topicsById,
    dataValue.workflowsById,
    envIndex.data,
    runningTopicsByAgentId,
    unread,
    visibleZones,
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
            onRemoveWidget={handleRemoveWidget}
          />
        </div>

        {/* Subtle horizontal edge pan controls when the desktop extends past the viewport */}
        {panState.left ? (
          <button
            type="button"
            aria-label={t("console.desktop.prevZone")}
            title={t("console.desktop.prevZone")}
            onClick={() => stepZone(-1)}
            className="console-edge-pan absolute left-3 top-1/2 z-20 hidden size-8 -translate-y-1/2 place-items-center rounded-full opacity-65 backdrop-blur-md hover:opacity-100 focus-visible:opacity-100 focus-visible:outline-none focus-visible:shadow-ring desk:grid"
          >
            <ChevronLeft className="h-4 w-4" aria-hidden="true" />
          </button>
        ) : null}
        {panState.right ? (
          <button
            type="button"
            aria-label={t("console.desktop.nextZone")}
            title={t("console.desktop.nextZone")}
            onClick={() => stepZone(1)}
            className="console-edge-pan absolute right-3 top-1/2 z-20 hidden size-8 -translate-y-1/2 place-items-center rounded-full opacity-65 backdrop-blur-md hover:opacity-100 focus-visible:opacity-100 focus-visible:outline-none focus-visible:shadow-ring desk:grid"
          >
            <ChevronRight className="h-4 w-4" aria-hidden="true" />
          </button>
        ) : null}

        <div className="pointer-events-none absolute inset-x-0 bottom-3 z-30 flex justify-center">
          <ConsoleDesktopDock
            zones={visibleZones}
            presetZones={allPresetZones}
            activeZoneId={activeZoneId}
            zonePulseById={zonePulseById}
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
            onNewTopic={() => setNewTopicIntent({})}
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

      <Sheet open={Boolean(topicSheet)} onOpenChange={(open) => { if (!open) setTopicSheet(null); }}>
        <SheetContent
          side="right"
          showClose={false}
          className="tc-sheet-content flex w-[min(95vw,1120px)] max-w-none flex-col gap-0 overflow-hidden border-l border-line bg-surface p-0"
        >
          <SheetHeader className="sr-only">
            <SheetTitle>
              {dataValue.topicsById.get(topicSheet?.id ?? "")?.title ?? t("chat.detail")}
            </SheetTitle>
            <SheetDescription>{t("topics.rail.description")}</SheetDescription>
          </SheetHeader>
          {topicSheet ? (
            <Suspense fallback={null}>
              <TopicConversationPane
                embedded
                config={session.config}
                topicId={topicSheet.id}
                stream={stream}
                currentUserId={session.user?.id ?? null}
                currentUserName={session.user?.display_name ?? null}
                agents={agents}
                members={members}
                machines={machines}
                groups={groups}
                projects={projects}
                projectName={(id) => dataValue.projectsById.get(id)?.name}
                canManageTopic={canManageTopic}
                defaultDetailOpen={topicSheet.detailOpen}
                onClose={() => setTopicSheet(null)}
                onSelectTopic={(nextId) =>
                  setTopicSheet((curr) => (curr ? { ...curr, id: nextId } : { id: nextId, detailOpen: false }))
                }
                onOpenRun={(tId, rId) => setRunDialog({ topicId: tId, runId: rId })}
                onPreviewAttachment={(attachment, gallery) => setPreviewState({ attachment, gallery })}
                onDownloadAttachment={downloadAttachment}
                onReloadMachines={machinesState.reload}
                onTopicMutated={() => {
                  topicsState.reload();
                  refreshThreads();
                }}
              />
            </Suspense>
          ) : null}
        </SheetContent>
      </Sheet>

      {subtopicTarget ? (
        <Suspense fallback={null}>
          <SubtopicDialog
            open
            config={session.config}
            topic={subtopicTarget}
            agents={agents}
            members={members}
            onClose={() => setSubtopicTarget(null)}
            onCreated={(subtopic) => {
              setSubtopicTarget(null);
              topicsState.reload();
              setTopicSheet({ id: subtopic.id, detailOpen: false });
            }}
          />
        </Suspense>
      ) : null}

      {runDialog ? (
        <Suspense fallback={null}>
          <RunDetailDialog
            key={runDialog.runId}
            topicId={runDialog.topicId}
            runId={runDialog.runId}
            config={session.config}
            onClose={() => setRunDialog(null)}
          />
        </Suspense>
      ) : null}

      {previewState ? (
        <Suspense fallback={null}>
          <AttachmentPreviewDialog
            attachment={previewState.attachment}
            gallery={previewState.gallery}
            config={session.config}
            onClose={() => setPreviewState(null)}
            onDownload={downloadAttachment}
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
