import { useCallback, useEffect, useMemo, useRef, useState, type MutableRefObject } from "react";

import type { Directory } from "@/components/topics/directory";
import type { TopicStageSurface } from "@/components/topics/TopicStagePanel";
import { useToast } from "@/components/ui/toast";
import { useTopicTakeovers } from "@/hooks/useBot";
import { useStageDisplayMode, useTopicRemoteStage } from "@/hooks/useTopicStage";
import type { ClientConfig } from "@/lib/api";
import type { BotTakeover } from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import type { Run, Topic } from "@/lib/conversation";

type TopicParticipant = Topic["participants"][number];
import type { StageDisplayMode } from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import type { TopicDrawerStageRequest } from "@/providers/topicDrawer";
import type { EventEnvelope } from "@contracts/event-envelope";
import {
  buildStageAgents,
  filterTopicLocalSessions,
  resolveAgentMachine,
  resolveAvailableSurfaces,
  resolveEffectiveStageAgent,
  resolveStageSessionName,
} from "./stageResolvers";
import { useTopicStageModeActions } from "./useTopicStageModeActions";

export interface UseTopicStageControllerParams {
  config: ClientConfig;
  topicId: string | null;
  topic: Topic | null;
  isCreating: boolean;
  stream: { events: EventEnvelope[]; cursor: number };
  currentUserId: string | null;
  agents: Agent[];
  machines: Machine[];
  agentParticipants: TopicParticipant[];
  runs: Run[];
  activeRuns: Run[];
  directory: Directory;
  compactDetail: boolean;
  compactDetailRef: MutableRefObject<boolean>;
  stageRequest: TopicDrawerStageRequest | null;
  onCloseDetailColumn: () => void;
}

/** Manages live topic stage visibility, display modes, surface selection, and remote stage streaming. */
export function useTopicStageController({
  config,
  topicId,
  topic,
  isCreating,
  stream,
  currentUserId,
  agents,
  machines,
  agentParticipants,
  runs,
  activeRuns,
  directory,
  compactDetail,
  compactDetailRef,
  stageRequest,
  onCloseDetailColumn,
}: UseTopicStageControllerParams) {
  const { t } = useI18n();
  const { toast } = useToast();
  const { displayMode: stageDisplayMode, setDisplayMode: setStageDisplayMode, desktopBridge, desktopStatus } =
    useStageDisplayMode();

  const [stageOpen, setStageOpen] = useState(() => Boolean(stageRequest && !compactDetail));
  const [stageExpanded, setStageExpanded] = useState(false);
  const [stageDrawerOpen, setStageDrawerOpen] = useState(false);
  const [selectedStageAgentId, setSelectedStageAgentId] = useState<string | null>(
    () => stageRequest?.agentId ?? null,
  );
  const [stageSurface, setStageSurface] = useState<TopicStageSurface>(() => stageRequest?.surface ?? "browser");
  const [takeoverTarget, setTakeoverTarget] = useState<{ takeoverId: string; sessionName: string } | null>(null);

  const dismissedLocalActivityRef = useRef(0);
  const explicitStageLockRef = useRef<{ pendingTopic: boolean; activityAt: number }>({
    pendingTopic: Boolean(stageRequest),
    activityAt: 0,
  });
  const topicLoadedRef = useRef(Boolean(topic));
  topicLoadedRef.current = Boolean(topic);
  const latestLocalActivityAtRef = useRef(0);

  const resetForTopic = useCallback(() => {
    setStageOpen(false);
    setStageExpanded(false);
    setStageDrawerOpen(false);
    setSelectedStageAgentId(null);
    setStageSurface("browser");
    setTakeoverTarget(null);
    dismissedLocalActivityRef.current = 0;
    explicitStageLockRef.current = { pendingTopic: false, activityAt: 0 };
  }, []);

  // Reset stage state before applying any explicit stageRequest for the newly opened topic.
  useEffect(() => {
    resetForTopic();
  }, [topicId, resetForTopic]);

  // Apply explicit live-stage focus requests after topic resets settle.
  useEffect(() => {
    if (!stageRequest) return;
    explicitStageLockRef.current = {
      pendingTopic: !topicLoadedRef.current,
      activityAt: latestLocalActivityAtRef.current,
    };
    if (stageRequest.agentId) setSelectedStageAgentId(stageRequest.agentId);
    if (stageRequest.surface) setStageSurface(stageRequest.surface);
    if (stageDisplayMode === "embedded") {
      if (compactDetailRef.current) {
        setStageDrawerOpen(true);
      } else {
        onCloseDetailColumn();
        setStageOpen(true);
      }
    }
  }, [stageRequest, stageDisplayMode, topicId, compactDetailRef, onCloseDetailColumn]);

  const machineById = useMemo(() => {
    const map = new Map<string, Machine>();
    for (const m of machines) map.set(m.id, m);
    return map;
  }, [machines]);

  const agentById = useMemo(() => {
    const map = new Map<string, Agent>();
    for (const a of agents) map.set(a.id, a);
    return map;
  }, [agents]);

  const workspacePoolEnabled = useMemo(
    () => machines.some((item) => Boolean(item.virtual_desktop_pool?.enabled)),
    [machines],
  );

  const topicLocalSessions = useMemo(
    () => filterTopicLocalSessions(desktopStatus?.sessions ?? [], topic, agentParticipants, agentById),
    [desktopStatus?.sessions, topic, agentParticipants, agentById],
  );

  const stageAgents = useMemo(
    () =>
      buildStageAgents({
        topic,
        agentParticipants,
        agentById,
        directory,
        runs,
        machineById,
        workspacePoolEnabled,
        currentUserId,
        topicLocalSessions,
      }),
    [topic, agentParticipants, agentById, directory, runs, machineById, workspacePoolEnabled, currentUserId, topicLocalSessions],
  );

  const hasBotParticipant = useMemo(
    () => agentParticipants.some((p) => Boolean(p.is_bot || agentById.get(p.id)?.bot?.enabled)),
    [agentParticipants, agentById],
  );
  const topicTakeoversState = useTopicTakeovers(config, topic?.id ?? "", {
    enabled: Boolean(topic?.id && hasBotParticipant),
    stream,
  });
  const topicTakeovers = topicTakeoversState.data ?? [];
  const takeoverById = useMemo(() => {
    const map = new Map<string, BotTakeover>();
    for (const item of topicTakeovers) map.set(item.id, item);
    return map;
  }, [topicTakeovers]);
  const activeTakeovers = useMemo(
    () => topicTakeovers.filter((item) => item.status === "pending" || item.status === "in_control"),
    [topicTakeovers],
  );

  const effectiveStageAgent = useMemo(
    () =>
      resolveEffectiveStageAgent(
        selectedStageAgentId,
        stageAgents,
        activeTakeovers,
        topicLocalSessions,
        activeRuns,
      ),
    [selectedStageAgentId, stageAgents, activeTakeovers, topicLocalSessions, activeRuns],
  );

  const selectedAgentRecord = effectiveStageAgent ? agentById.get(effectiveStageAgent.id) : undefined;
  const selectedAgentMachine = resolveAgentMachine(selectedAgentRecord, runs, machineById);
  const isLocalDesktopHost = Boolean(
    desktopBridge &&
      selectedAgentMachine?.kind === "desktop" &&
      (!selectedAgentMachine.owner_user_id || selectedAgentMachine.owner_user_id === currentUserId),
  );
  const localDesktopSession = useMemo(
    () =>
      topicLocalSessions.find(
        (item) => item.kind === "desktop" && (!effectiveStageAgent || !item.agentId || item.agentId === effectiveStageAgent.id),
      ) ?? null,
    [topicLocalSessions, effectiveStageAgent],
  );
  const isOtherUsersDesktop = Boolean(
    selectedAgentMachine?.kind === "desktop" &&
      selectedAgentMachine.owner_user_id &&
      selectedAgentMachine.owner_user_id !== currentUserId,
  );
  const availableSurfaces = useMemo(
    () =>
      resolveAvailableSurfaces({
        effectiveStageAgent,
        isOtherUsersDesktop,
        topicLocalSessions,
        selectedAgentMachine,
        localDesktopSession,
      }),
    [effectiveStageAgent, isOtherUsersDesktop, topicLocalSessions, selectedAgentMachine, localDesktopSession],
  );
  const resolvedStageSurface: TopicStageSurface = availableSurfaces.includes(stageSurface)
    ? stageSurface
    : availableSurfaces[0] ?? "browser";

  const hasActiveLocalTopicSession = topicLocalSessions.some((s) => s.active);
  const latestLocalActivityAt = topicLocalSessions.reduce((max, item) => Math.max(max, item.updatedAt ?? 0), 0);
  latestLocalActivityAtRef.current = latestLocalActivityAt;
  const useNativeFloatingStage = Boolean(isLocalDesktopHost && desktopBridge && stageDisplayMode === "window");

  const prevStageModeRef = useRef<StageDisplayMode>(stageDisplayMode);
  useEffect(() => {
    if (prevStageModeRef.current === "window" && stageDisplayMode === "embedded") {
      dismissedLocalActivityRef.current = 0;
    }
    prevStageModeRef.current = stageDisplayMode;
  }, [stageDisplayMode]);

  useEffect(() => {
    if (!useNativeFloatingStage) return;
    setStageOpen(false);
    setStageDrawerOpen(false);
    setStageExpanded(false);
  }, [useNativeFloatingStage]);

  useEffect(() => {
    if (!topic || stageDisplayMode !== "embedded" || !hasActiveLocalTopicSession) return;
    if (explicitStageLockRef.current.pendingTopic) {
      explicitStageLockRef.current = { pendingTopic: false, activityAt: latestLocalActivityAt };
      return;
    }
    if (
      latestLocalActivityAt <= dismissedLocalActivityRef.current ||
      latestLocalActivityAt <= explicitStageLockRef.current.activityAt
    ) {
      return;
    }
    const newest = topicLocalSessions.find((s) => s.active);
    if (!newest) return;
    if (newest.agentId) setSelectedStageAgentId(newest.agentId);
    if (newest.kind === "virtual") setStageSurface("virtual");
    else if (newest.kind === "desktop") setStageSurface("desktop");
    else if (newest.kind === "browser") setStageSurface("browser");
  }, [topic, stageDisplayMode, hasActiveLocalTopicSession, latestLocalActivityAt, topicLocalSessions]);

  const primaryActiveTakeover = useMemo(() => {
    if (takeoverTarget?.takeoverId) {
      const targeted = takeoverById.get(takeoverTarget.takeoverId);
      if (
        targeted &&
        (targeted.status === "pending" || targeted.status === "in_control") &&
        (!effectiveStageAgent || targeted.agent_id === effectiveStageAgent.id)
      ) {
        return targeted;
      }
    }
    const forAgent = effectiveStageAgent
      ? activeTakeovers.filter((item) => item.agent_id === effectiveStageAgent.id)
      : activeTakeovers;
    return forAgent.find((item) => item.status === "in_control") ?? forAgent[0] ?? null;
  }, [activeTakeovers, effectiveStageAgent, takeoverById, takeoverTarget?.takeoverId]);

  const effectiveStageSessionName = useMemo(
    () =>
      resolveStageSessionName({
        topic,
        effectiveStageAgent,
        resolvedStageSurface,
        takeoverTarget,
        primaryActiveTakeover,
        selectedAgentRecord,
        directory,
      }),
    [topic, effectiveStageAgent, resolvedStageSurface, takeoverTarget, primaryActiveTakeover, selectedAgentRecord, directory],
  );

  const showEmbeddedStageColumn =
    !isCreating && Boolean(topic) && stageAgents.length > 0 && stageDisplayMode === "embedded" && stageOpen && !compactDetail;
  const showFloatingStageWindow =
    !isCreating && Boolean(topic) && stageAgents.length > 0 && stageDisplayMode === "window" && stageOpen && !useNativeFloatingStage;
  const showExpandedStageDialog =
    !isCreating && Boolean(topic) && stageAgents.length > 0 && stageExpanded && !useNativeFloatingStage;
  const showEmbeddedStageDrawer = stageDrawerOpen && stageDisplayMode === "embedded";
  const stageViewportVisible =
    showEmbeddedStageColumn || showEmbeddedStageDrawer || showFloatingStageWindow || showExpandedStageDialog;

  const remoteStage = useTopicRemoteStage({
    config,
    topicId: topic?.id ?? null,
    agentId: effectiveStageAgent?.id ?? null,
    sessionName: effectiveStageSessionName,
    takeoverId: primaryActiveTakeover?.id,
    supported: Boolean(topic && effectiveStageAgent && effectiveStageAgent.machineState !== "offline"),
    unsupportedReason:
      effectiveStageAgent?.machineState === "offline" ? "machine_offline" : !effectiveStageAgent ? "machine_missing" : null,
    active: stageViewportVisible,
    expanded: showExpandedStageDialog,
    onControlError: (reason, controllerName) => {
      if (reason === "stage_control_occupied" || reason === "takeover_already_controlled") {
        toast({
          message: controllerName
            ? t("bot.takeover.occupiedToast", { name: controllerName })
            : t("bot.takeover.occupiedGeneric"),
          tone: "error",
        });
        return;
      }
      const key =
        errorReasonKey("conflict", reason) ??
        errorReasonKey("precondition_failed", reason) ??
        errorReasonKey("forbidden", reason);
      toast({ message: t(key ?? "error.conflict"), tone: "error" });
    },
    onControlChanged: () => {
      topicTakeoversState.reload();
    },
  });

  const stageActions = useTopicStageModeActions({
    topic, stageDisplayMode, setStageDisplayMode, desktopBridge, desktopStatus, isLocalDesktopHost,
    useNativeFloatingStage, topicLocalSessions, resolvedStageSurface, compactDetail, compactDetailRef,
    latestLocalActivityAt, latestLocalActivityAtRef, dismissedLocalActivityRef, explicitStageLockRef,
    remoteStage, primaryActiveTakeover, setSelectedStageAgentId, setStageSurface, setTakeoverTarget,
    setStageOpen, setStageExpanded, setStageDrawerOpen, onCloseDetailColumn,
  });

  const stageButtonPressed = useNativeFloatingStage
    ? Boolean(desktopStatus?.visible && desktopStatus.mode !== "collapsed")
    : stageViewportVisible;
  const stageHasPendingTakeover = activeTakeovers.length > 0 && !remoteStage.youAreController;
  const stageHasLiveDot =
    hasActiveLocalTopicSession || remoteStage.youAreController || remoteStage.streamState === "live" || stageHasPendingTakeover;

  return {
    stageDisplayMode,
    desktopBridge,
    useNativeFloatingStage,
    stageAgents,
    effectiveStageAgent,
    availableSurfaces,
    resolvedStageSurface,
    remoteStage,
    hasBotParticipant,
    topicTakeoversState,
    takeoverById,
    activeTakeovers,
    setTakeoverTarget,
    setStageOpen,
    setStageExpanded,
    setStageDrawerOpen,
    showEmbeddedStageColumn,
    showFloatingStageWindow,
    showExpandedStageDialog,
    showEmbeddedStageDrawer,
    stageButtonPressed,
    stageHasPendingTakeover,
    stageHasLiveDot,
    resetForTopic,
    ...stageActions,
  };
}
