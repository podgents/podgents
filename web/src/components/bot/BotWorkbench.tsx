import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import {
  Activity,
  ArrowLeft,
  BookMarked,
  Bot,
  Check,
  ChevronDown,
  Clock3,
  Lock,
  Maximize2,
  Menu as MenuIcon,
  Monitor,
  PanelRight,
  Pause,
  Play,
  Repeat2,
  SlidersHorizontal,
  X,
  Zap,
} from "lucide-react";

import { ErrorNotice } from "@/components/ErrorNotice";
import type { ConfigSection } from "@/components/agents/AgentConfigSheet";
import { AgentMark } from "@/components/agents/AgentMark";
import { AgentSettingsDrawer } from "@/components/agents/AgentSettingsDrawer";
import { botConfigDraftChanges, type BotConfigDraftSession } from "@/components/agents/BotConfigPane";
import { EntityAvatar } from "@/components/avatars/EntityAvatar";
import { isBotMemoryDraftDirty, type BotMemoryDraftSession } from "@/components/bot/BotMemoryTab";
import type { BotStageSurface } from "@/components/bot/BotDesktopTab";
import { BotFloatingStageWindow } from "@/components/bot/BotFloatingStageWindow";
import { BotPanel, type BotPanelTab } from "@/components/bot/BotPanel";
import { BotStageDialog } from "@/components/bot/BotStageDialog";
import { BotStateBadge } from "@/components/bot/BotStateBadge";
import { BotTakeoverCard } from "@/components/bot/BotTakeoverCard";
import { GentFigure } from "@/components/gent/GentFigure";
import { memberName } from "@/components/settings/shared";
import { PagePad, usePageCrumb } from "@/components/shell/AppShell";
import { AttachmentPreviewDialog } from "@/components/topics/AttachmentPreviewDialog";
import { Composer } from "@/components/topics/Composer";
import { MessageStream } from "@/components/topics/MessageStream";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { SubtopicDialog } from "@/components/topics/SubtopicDialog";
import { buildDirectory } from "@/components/topics/directory";
import { deriveMessageDeliveries, interruptibleActiveRuns } from "@/components/topics/messageDelivery";
import { Button } from "@/components/ui/button";
import { Menu, MenuItem, MenuLabel } from "@/components/ui/menu";
import { StatusDot } from "@/components/ui/pill";
import { Sheet, SheetContent, SheetDescription, SheetHeader, SheetTitle } from "@/components/ui/sheet";
import { SidebarTrigger } from "@/components/ui/sidebar";
import { StatePanel } from "@/components/ui/state-panel";
import { useToast } from "@/components/ui/toast";
import { useBelow } from "@/hooks/use-mobile";
import { useAttachmentDraft } from "@/hooks/useAttachmentDraft";
import {
  useBot,
  useBotFollowups,
  useBotMemory,
  useBotMemoryEntries,
  useBotRoutines,
  useBotTakeovers,
  useBotTodos,
  useBotWakeups,
  useBotWatchers,
  useBotWebhooks,
  useLiveStage,
  useRemoteStage,
} from "@/hooks/useBot";
import { catalogKey, useAgent, useAgents, useMachines } from "@/hooks/useCatalog";
import { useEventStream, useMeta } from "@/hooks/useControlPlane";
import { useConversation } from "@/hooks/useConversation";
import { useMembers } from "@/hooks/useMembers";
import { agentWho } from "@/lib/agentIdentity";
import {
  DEFAULT_QUIET_END,
  DEFAULT_QUIET_START,
  HOST_DESKTOP_STAGE_SESSION,
  VIRTUAL_DESKTOP_STAGE_SESSION,
  botStateTone,
  completeBotTakeover,
  enableBot,
  isHostDesktopStageSession,
  isVirtualDesktopStageSession,
  pauseBot,
  releaseBotTakeover,
  resumeBot,
  skipBotTakeover,
  supportsHostDesktopSurface,
  wakeBot,
  type BotTakeover,
} from "@/lib/bot";
import type { Agent } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import type { DesktopLiveStagePresentation } from "@/lib/desktop";
import {
  cancelRun,
  downloadFile,
  isActiveRun,
  retryRun,
  type Message,
  type MessageAttachment,
  type MessageDeliveryMode,
} from "@/lib/conversation";
import { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import { errorReasonKey } from "@/lib/messages";
import { RUN_NOTIFICATION_TYPES } from "@/lib/notifications";
import { invalidateShared } from "@/lib/resourceCache";
import { navigate, replaceHash } from "@/lib/router";
import { useSession } from "@/lib/session";
import { eventStreamStallTimeoutMs } from "@/lib/streamHealth";
import { isBotRemoteVirtualDesktopMode } from "@/lib/vdesktop";
import { applyWorkStates, describeWorkItems } from "@/lib/workQueue";
import type { BotOpenIntent } from "@/providers/botDock";
import { useOptionalNotifications } from "@/providers/notifications";
import { usePreferences } from "@/providers/preferences";
import { useUnread } from "@/providers/unread";

const STARTER_CHIPS = [
  { key: "briefing", labelKey: "bot.starter.briefing", promptKey: "bot.starter.briefingPrompt", icon: Repeat2 },
  { key: "todo", labelKey: "bot.starter.todo", promptKey: "bot.starter.todoPrompt", icon: Clock3 },
  { key: "memory", labelKey: "bot.starter.memory", promptKey: "bot.starter.memoryPrompt", icon: BookMarked },
  { key: "check", labelKey: "bot.starter.check", promptKey: "bot.starter.checkPrompt", icon: Activity },
] as const;

export interface BotWorkbenchProps {
  agentId: string;
  /** Full route page or compact slide-over side drawer. */
  mode?: "page" | "drawer";
  /** Optional shared workspace SSE stream so drawer mode reuses the dock stream instead of opening another connection. */
  stream?: ReturnType<typeof useEventStream>;
  /** Enabled workspace Bots offered in the inline switcher when running inside the side drawer. */
  bots?: Agent[];
  /** Optional imperative request to focus a specific inspector tab or stage surface in drawer mode. */
  inspectorRequest?: BotOpenIntent | null;
  onSelectBot?: (agentId: string) => void;
  onClose?: () => void;
  onExpandFullPage?: (agentId: string) => void;
  /** Reports when the side-by-side inspector panel is open so a drawer host can adjust its width. */
  onInspectorChange?: (open: boolean) => void;
}

/**
 * Reusable always-on Bot workbench shared by the full route (`#/agents/{id}/bot`)
 * and the global topbar side drawer.
 *
 * Hosts the Bot's persistent home conversation (`MessageStream` + `Composer`) alongside
 * an on-demand inspector for routines, to-dos, memory, and live desktop takeover controls.
 */
export function BotWorkbench({
  agentId,
  mode = "page",
  stream: sharedStream,
  bots,
  inspectorRequest = null,
  onSelectBot,
  onClose,
  onExpandFullPage,
  onInspectorChange,
}: BotWorkbenchProps) {
  const isDrawer = mode === "drawer";
  const { t } = useI18n();
  const session = useSession();
  const { toast } = useToast();
  const { timeZone: profileZone } = usePreferences();
  const workspaceId = session.config.workspaceId ?? "";

  const metaState = useMeta(session.config);
  const ownStream = useEventStream(
    session.config,
    !sharedStream && Boolean(session.config.workspaceId && session.config.token),
    { stallTimeoutMs: eventStreamStallTimeoutMs(metaState.meta) },
  );
  const stream = sharedStream ?? ownStream;

  const agentState = useAgent(session.config, agentId);
  const agentsState = useAgents(session.config);
  const machinesState = useMachines(session.config);
  const { members } = useMembers(session.config);
  const liveStage = useLiveStage();

  const agent =
    agentState.data?.id === agentId
      ? agentState.data
      : agentState.failure
        ? null
        : (bots?.find((item) => item.id === agentId) ?? null);
  const canUseBot = agent ? agent.can_use : true;
  const botState = useBot(session.config, agentId, {
    enabled: !agentState.failure && canUseBot,
    stream,
  });
  const bot = botState.data?.agent_id === agentId ? botState.data : null;
  const botEnabled = Boolean(agent?.can_use && bot?.enabled && bot.home_topic_id);
  const homeTopicId = botEnabled ? (bot?.home_topic_id ?? null) : null;

  const creatorDisplayName = useMemo(() => {
    if (!agent?.created_by) return null;
    const member = members.find((item) => item.user_id === agent.created_by);
    return member ? memberName(member) : null;
  }, [agent?.created_by, members]);

  usePageCrumb(!isDrawer && agent ? [agent.name] : null);

  const compactPanel = useBelow(isDrawer ? 980 : 1100);
  const compactPanelRef = useRef(compactPanel);
  compactPanelRef.current = compactPanel;
  const matchesInspectorRequest = Boolean(
    inspectorRequest && (!inspectorRequest.agentId || inspectorRequest.agentId === agentId),
  );
  const [panelOpen, setPanelOpen] = useState(
    () => !isDrawer || Boolean(matchesInspectorRequest && inspectorRequest?.openInspector && !compactPanel),
  );
  const [drawerOpen, setDrawerOpen] = useState(
    () => Boolean(isDrawer && matchesInspectorRequest && inspectorRequest?.openInspector && compactPanel),
  );
  const [panelTab, setPanelTab] = useState<BotPanelTab>(() =>
    matchesInspectorRequest && inspectorRequest?.panelTab ? inspectorRequest.panelTab : "routines",
  );
  const [stageExpanded, setStageExpanded] = useState(false);
  const [stageFloatingOpen, setStageFloatingOpen] = useState(false);
  const [stageFloatingCollapsed, setStageFloatingCollapsed] = useState(false);
  const [remoteStagePresentation, setRemoteStagePresentation] = useState<DesktopLiveStagePresentation>("embedded");
  const [stageTarget, setStageTarget] = useState<{ sessionName: string; takeoverId?: string } | null>(null);
  const [stageSurface, setStageSurface] = useState<BotStageSurface>(() =>
    matchesInspectorRequest && inspectorRequest?.stageSurface ? inspectorRequest.stageSurface : "browser",
  );
  const [takeoverBusyId, setTakeoverBusyId] = useState<string | null>(null);
  const [configOpen, setConfigOpen] = useState(false);
  const [configSection, setConfigSection] = useState<ConfigSection>("basic");
  const [agentDraftChanges, setAgentDraftChanges] = useState(0);
  const [memoryDraft, setMemoryDraft] = useState<BotMemoryDraftSession | null>(null);
  const [botConfigDraft, setBotConfigDraft] = useState<BotConfigDraftSession | null>(null);
  const [subtopicOpen, setSubtopicOpen] = useState(false);
  const [openRun, setOpenRun] = useState<{ runId: string; topicId: string } | null>(null);
  const [previewAttachment, setPreviewAttachment] = useState<MessageAttachment | null>(null);
  const [previewGallery, setPreviewGallery] = useState<MessageAttachment[] | undefined>(undefined);

  const [enabling, setEnabling] = useState(false);
  const [pauseBusy, setPauseBusy] = useState(false);
  const [waking, setWaking] = useState(false);
  const [sending, setSending] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [stopPending, setStopPending] = useState(false);
  const [retryingRunId, setRetryingRunId] = useState<string | null>(null);
  const [decidingId, setDecidingId] = useState<string | null>(null);
  const [decideError, setDecideError] = useState<string | null>(null);

  const inspectorMounted = !isDrawer || (compactPanel ? drawerOpen : panelOpen);
  const inspectorDataEnabled = botEnabled && inspectorMounted;

  const routinesState = useBotRoutines(session.config, agentId, { enabled: inspectorDataEnabled, stream });
  const watchersState = useBotWatchers(session.config, agentId, { enabled: inspectorDataEnabled, stream });
  const webhooksState = useBotWebhooks(session.config, agentId, { enabled: inspectorDataEnabled, stream });
  const wakeupsState = useBotWakeups(session.config, agentId, { enabled: inspectorDataEnabled, stream });
  const todosState = useBotTodos(session.config, agentId, { enabled: inspectorDataEnabled, stream });
  const followupsState = useBotFollowups(session.config, agentId, { enabled: inspectorDataEnabled, stream });
  const memoryState = useBotMemory(session.config, agentId, { enabled: inspectorDataEnabled, stream });
  const memoryEntriesState = useBotMemoryEntries(session.config, agentId, { enabled: inspectorDataEnabled, stream });
  const takeoversState = useBotTakeovers(session.config, agentId, { enabled: botEnabled, stream });

  const conversation = useConversation(session.config, homeTopicId, stream);
  const attachmentDraft = useAttachmentDraft(session.config);

  const composerRef = useRef<HTMLDivElement | null>(null);
  const [composerHeight, setComposerHeight] = useState(0);

  // Reset transient overlays when switching Bots inside the drawer.
  useEffect(() => {
    setStageExpanded(false);
    setStageFloatingOpen(false);
    setStageFloatingCollapsed(false);
    setRemoteStagePresentation("embedded");
    setStageTarget(null);
    setStageSurface("browser");
    setOpenRun(null);
    setPreviewAttachment(null);
    setPreviewGallery(undefined);
    setSendError(null);
    setDecideError(null);
  }, [agentId]);

  // Apply explicit drawer focus requests (e.g. live-stage pill clicks) after agent switches settle.
  useEffect(() => {
    if (!inspectorRequest) return;
    if (inspectorRequest.agentId && inspectorRequest.agentId !== agentId) return;
    if (inspectorRequest.panelTab) {
      setPanelTab(inspectorRequest.panelTab);
    }
    if (inspectorRequest.stageSurface) {
      setStageTarget(null);
      setStageSurface(inspectorRequest.stageSurface);
    }
    if (inspectorRequest.openInspector) {
      if (compactPanelRef.current) setDrawerOpen(true);
      else setPanelOpen(true);
    }
  }, [agentId, inspectorRequest]);

  const panelVisible = !compactPanel && panelOpen;
  useEffect(() => {
    onInspectorChange?.(panelVisible);
  }, [onInspectorChange, panelVisible]);

  const topic = conversation.topic;
  useLayoutEffect(() => {
    const node = composerRef.current;
    if (!node) return;
    const measure = () => setComposerHeight(Math.ceil(node.getBoundingClientRect().height));
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    return () => observer.disconnect();
  }, [topic?.id]);

  // Keep unread markers and run notifications synchronized for the home topic.
  const { markRead: markTopicRead } = useUnread();
  const markNotificationsForTopic = useOptionalNotifications()?.markLinkRead;
  const openTopicId = topic?.id ?? null;
  const openWatermark = topic?.watermark ?? 0;
  const clearedTopicRef = useRef<string | null>(null);
  useEffect(() => {
    if (!openTopicId) {
      clearedTopicRef.current = null;
      return;
    }
    markTopicRead(openTopicId, openWatermark);
    if (clearedTopicRef.current === openTopicId) return;
    clearedTopicRef.current = openTopicId;
    void markNotificationsForTopic?.(`topics/${openTopicId}`, RUN_NOTIFICATION_TYPES);
  }, [openTopicId, openWatermark, markTopicRead, markNotificationsForTopic]);

  const memoryDirty = isBotMemoryDraftDirty(memoryDraft, agentId);
  const botConfigDirty = botConfigDraftChanges(botConfigDraft, agentId) > 0;
  const hasConfigDrafts = botConfigDirty || agentDraftChanges > 0;
  const hasUnsavedDrafts = memoryDirty || hasConfigDrafts;

  useEffect(() => {
    if (!hasUnsavedDrafts) return;
    const guard = (event: BeforeUnloadEvent) => {
      event.preventDefault();
      event.returnValue = "";
    };
    window.addEventListener("beforeunload", guard);
    return () => window.removeEventListener("beforeunload", guard);
  }, [hasUnsavedDrafts]);

  const currentUserId = session.user?.id ?? null;
  const canManage = Boolean(
    agent && (agent.created_by === currentUserId || session.can("workspace.agent.manage_any")),
  );
  const canManageAutomation = session.can("collab.automation.manage");
  const agents = agentsState.data ?? (agent ? [agent] : []);
  const machines = machinesState.data ?? [];
  const machine = machines.find((item) => item.id === agent?.machine_id);

  const takeovers = takeoversState.data ?? [];
  const takeoverById = useMemo(() => {
    const map = new Map<string, BotTakeover>();
    for (const item of takeovers) map.set(item.id, item);
    return map;
  }, [takeovers]);
  const activeTakeovers = useMemo(
    () => takeovers.filter((item) => item.status === "pending" || item.status === "in_control"),
    [takeovers],
  );
  const primaryActiveTakeover = useMemo(() => {
    if (stageTarget?.takeoverId) {
      const targeted = takeoverById.get(stageTarget.takeoverId);
      if (targeted && (targeted.status === "pending" || targeted.status === "in_control")) {
        return targeted;
      }
    }
    return activeTakeovers.find((item) => item.status === "in_control") ?? activeTakeovers[0] ?? null;
  }, [activeTakeovers, stageTarget?.takeoverId, takeoverById]);
  const pendingTakeoverCount =
    takeoversState.loading && takeovers.length === 0
      ? (bot?.status.pending_takeover_count ?? 0)
      : activeTakeovers.length;

  const isOfficialRuntime = agent?.runtime_kind === "official";
  const botVirtualDesktop = bot?.status.virtual_desktop;
  const remotePoolInstance = botVirtualDesktop?.instance ?? null;
  const isRemotePoolMode = isBotRemoteVirtualDesktopMode(isOfficialRuntime, botVirtualDesktop);
  const runtimeMachineState = machine?.daemon_state ?? agent?.runtime?.machine_state ?? "unknown";
  const isOtherUsersDesktop = Boolean(
    machine?.kind === "desktop" && machine.owner_user_id && machine.owner_user_id !== currentUserId,
  );
  const hasRemoteMachine = Boolean(
    agent && !isOfficialRuntime && (machine?.id || agent.machine_id || agent.runtime_pool?.slots?.length),
  );
  const defaultBrowserSession = bot?.status.browser_session ?? "";
  const activeStageTarget = useMemo(() => {
    if (!stageTarget) return null;
    if (stageTarget.takeoverId) {
      const targeted = takeoverById.get(stageTarget.takeoverId);
      if (targeted && targeted.status !== "pending" && targeted.status !== "in_control") {
        return null;
      }
    }
    return stageTarget;
  }, [stageTarget, takeoverById]);
  const virtualDesktopEnabled = Boolean(machine?.virtual_desktop?.enabled || isRemotePoolMode);
  const hostDesktopSupported = supportsHostDesktopSurface(machine, {
    isOfficial: isOfficialRuntime,
    isOtherUsersDesktop,
  });
  const availableStageSurfaces = useMemo<BotStageSurface[]>(() => {
    if (isOfficialRuntime || (isOtherUsersDesktop && isRemotePoolMode)) {
      return isRemotePoolMode ? ["virtual"] : [];
    }
    const list: BotStageSurface[] = ["browser"];
    if (virtualDesktopEnabled) list.push("virtual");
    if (hostDesktopSupported) list.push("desktop");
    return list;
  }, [isOfficialRuntime, isOtherUsersDesktop, isRemotePoolMode, virtualDesktopEnabled, hostDesktopSupported]);
  const surfaceForSession = (sessionName?: string | null): BotStageSurface | null => {
    if (!sessionName) return null;
    if (isVirtualDesktopStageSession(sessionName)) {
      return availableStageSurfaces.includes("virtual") ? "virtual" : null;
    }
    if (isHostDesktopStageSession(sessionName)) {
      return availableStageSurfaces.includes("desktop") ? "desktop" : null;
    }
    return availableStageSurfaces.includes("browser") ? "browser" : null;
  };
  const resolvedStageSurface: BotStageSurface =
    surfaceForSession(activeStageTarget?.sessionName) ??
    (stageSurface !== "browser" && availableStageSurfaces.includes(stageSurface) ? stageSurface : null) ??
    surfaceForSession(primaryActiveTakeover?.session_name) ??
    availableStageSurfaces[0] ??
    "browser";
  const handleStageSurfaceChange = (surface: BotStageSurface) => {
    setStageSurface(surface);
    setStageTarget(
      surface === "virtual"
        ? { sessionName: remotePoolInstance?.stage_session || VIRTUAL_DESKTOP_STAGE_SESSION }
        : surface === "desktop"
          ? { sessionName: HOST_DESKTOP_STAGE_SESSION }
          : { sessionName: defaultBrowserSession },
    );
  };
  const effectiveStageSession =
    resolvedStageSurface === "virtual"
      ? remotePoolInstance?.stage_session || VIRTUAL_DESKTOP_STAGE_SESSION
      : resolvedStageSurface === "desktop"
        ? HOST_DESKTOP_STAGE_SESSION
        : activeStageTarget?.sessionName &&
            !isVirtualDesktopStageSession(activeStageTarget.sessionName) &&
            !isHostDesktopStageSession(activeStageTarget.sessionName)
          ? activeStageTarget.sessionName
          : primaryActiveTakeover?.session_name &&
              !isVirtualDesktopStageSession(primaryActiveTakeover.session_name) &&
              !isHostDesktopStageSession(primaryActiveTakeover.session_name)
            ? primaryActiveTakeover.session_name
            : defaultBrowserSession;
  const usingRemoteVirtualStage = resolvedStageSurface === "virtual" && isRemotePoolMode;
  const remoteStageSupported = usingRemoteVirtualStage
    ? Boolean(botEnabled && remotePoolInstance?.machine_online)
    : Boolean(botEnabled && hasRemoteMachine && !isOtherUsersDesktop && runtimeMachineState !== "offline");
  const remoteStageUnsupportedReason = usingRemoteVirtualStage
    ? !remotePoolInstance
      ? "vdesktop_not_leased"
      : !remotePoolInstance.machine_online
        ? "machine_offline"
        : null
    : isOfficialRuntime
      ? "official_runtime_host"
      : isOtherUsersDesktop
        ? "desktop_machine_owner_only"
        : runtimeMachineState === "offline"
          ? "machine_offline"
          : !hasRemoteMachine
            ? "machine_missing"
            : null;
  const showStageSurfaces = Boolean(!isOfficialRuntime || isRemotePoolMode);
  const desktopTabShowing = (compactPanel ? drawerOpen : panelOpen) && panelTab === "desktop";
  const floatingViewportVisible = stageFloatingOpen && !stageFloatingCollapsed;
  const remoteStageActive = Boolean(
    botEnabled &&
      showStageSurfaces &&
      (stageExpanded ||
        floatingViewportVisible ||
        (desktopTabShowing && !(remoteStagePresentation === "floating" && stageFloatingOpen))),
  );

  // Refresh Bot status when opening the remote virtual desktop view so leases started or
  // released via CLI appear immediately without waiting for unrelated workspace events.
  const prevRemotePoolViewRef = useRef(false);
  useEffect(() => {
    const viewingRemotePool = Boolean(remoteStageActive && isRemotePoolMode);
    if (viewingRemotePool && !prevRemotePoolViewRef.current) {
      botState.reload();
    }
    prevRemotePoolViewRef.current = viewingRemotePool;
  }, [remoteStageActive, isRemotePoolMode, botState.reload]);

  const handleRemoteStagePresentationChange = useCallback((next: DesktopLiveStagePresentation) => {
    setRemoteStagePresentation(next);
    if (next === "floating") {
      setStageFloatingOpen(true);
      setStageFloatingCollapsed(false);
    } else {
      setStageFloatingOpen(false);
      setStageFloatingCollapsed(false);
      setPanelTab("desktop");
      if (compactPanel) setDrawerOpen(true);
      else setPanelOpen(true);
    }
  }, [compactPanel]);

  const remoteStage = useRemoteStage({
    config: session.config,
    agentId,
    sessionName: effectiveStageSession,
    takeoverId: primaryActiveTakeover?.id,
    supported: remoteStageSupported,
    unsupportedReason: remoteStageUnsupportedReason,
    active: remoteStageActive,
    expanded: stageExpanded,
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
      takeoversState.reload();
      botState.reload();
    },
    onStageError: (reason) => {
      if (reason === "vdesktop_not_leased" || reason === "machine_offline") {
        botState.reload();
      }
    },
    onReconnect: () => {
      if (isRemotePoolMode) {
        botState.reload();
      }
    },
  });

  const directory = useMemo(() => buildDirectory(topic, members, agents), [topic, members, agents]);
  const workStates = useMemo(
    () => describeWorkItems(conversation.workItems, conversation.runs, agents, machines),
    [conversation.workItems, conversation.runs, agents, machines],
  );
  const presence = useMemo(
    () => applyWorkStates(conversation.presence, workStates),
    [conversation.presence, workStates],
  );
  const activeRuns = useMemo(
    () => conversation.runs.filter((run) => isActiveRun(run.state)),
    [conversation.runs],
  );

  const localizeFailure = useCallback(
    (error: unknown, fallbackKey = "error.internal_error") => {
      const failure = error instanceof ApiFailure ? error : null;
      if (!failure) return t(fallbackKey);
      const reason = errorReasonKey(failure.code, failure.details?.reason);
      return t(reason ?? failure.messageKey);
    },
    [t],
  );

  const invalidateAgentCaches = useCallback(() => {
    invalidateShared(catalogKey(session.config, "agents"));
    invalidateShared(catalogKey(session.config, "agents:paged"));
    invalidateShared(catalogKey(session.config, `agent:${agentId}`));
  }, [session.config, agentId]);

  const navigateOut = useCallback(
    (path: string) => {
      if (isDrawer) onClose?.();
      navigate(path);
    },
    [isDrawer, onClose],
  );

  const handleEnable = async () => {
    if (!workspaceId || !bot || enabling || !canManage) return;
    setEnabling(true);
    try {
      const updated = await enableBot(
        session.config,
        workspaceId,
        agentId,
        !bot.configured && profileZone
          ? {
              quiet_hours: {
                enabled: false,
                start: DEFAULT_QUIET_START,
                end: DEFAULT_QUIET_END,
                timezone: profileZone,
              },
            }
          : undefined,
        bot.version,
      );
      botState.setData(updated);
      invalidateAgentCaches();
      agentState.reload();
      toast({ message: t("bot.action.enabledToast") });
    } catch (error) {
      toast({ message: localizeFailure(error), tone: "error" });
    } finally {
      setEnabling(false);
    }
  };

  const handleTogglePause = async () => {
    if (!workspaceId || !bot || pauseBusy || !canManage) return;
    setPauseBusy(true);
    try {
      const updated = bot.autonomy_paused
        ? await resumeBot(session.config, workspaceId, agentId, bot.version)
        : await pauseBot(session.config, workspaceId, agentId, bot.version);
      botState.setData(updated);
      invalidateAgentCaches();
      toast({ message: t(updated.autonomy_paused ? "bot.action.pausedToast" : "bot.action.resumedToast") });
    } catch (error) {
      toast({ message: localizeFailure(error), tone: "error" });
      botState.reload();
    } finally {
      setPauseBusy(false);
    }
  };

  const handleWake = async () => {
    if (!workspaceId || !bot || waking) return;
    setWaking(true);
    try {
      await wakeBot(session.config, workspaceId, agentId);
      toast({ message: t("bot.action.wokeToast") });
      botState.reload();
      wakeupsState.reload();
      invalidateAgentCaches();
      void conversation.actions.sync("delta");
    } catch (error) {
      toast({ message: localizeFailure(error), tone: "error" });
    } finally {
      setWaking(false);
    }
  };

  const handleDesktopButton = () => {
    if (remoteStagePresentation === "floating") {
      setStageFloatingOpen((open) => !open);
      return;
    }
    setPanelTab("desktop");
    if (compactPanel) setDrawerOpen(true);
    else setPanelOpen(true);
  };

  const replaceTakeover = useCallback(
    (updated: BotTakeover) => {
      takeoversState.setData((prev) => {
        if (!prev) return [updated];
        const exists = prev.some((item) => item.id === updated.id);
        return exists ? prev.map((item) => (item.id === updated.id ? updated : item)) : [updated, ...prev];
      });
    },
    [takeoversState],
  );

  const resolveTakeoverSessionName = useCallback(
    (takeover: BotTakeover) => {
      const requested = takeover.session_name?.trim() ?? "";
      if (isHostDesktopStageSession(requested)) {
        return HOST_DESKTOP_STAGE_SESSION;
      }
      if (isRemotePoolMode && (!requested || isVirtualDesktopStageSession(requested))) {
        return remotePoolInstance?.stage_session || VIRTUAL_DESKTOP_STAGE_SESSION;
      }
      return requested || defaultBrowserSession;
    },
    [defaultBrowserSession, isRemotePoolMode, remotePoolInstance?.stage_session],
  );

  const handleOpenTakeoverScreen = useCallback(
    (takeover: BotTakeover) => {
      setStageTarget({ sessionName: resolveTakeoverSessionName(takeover), takeoverId: takeover.id });
      setStageExpanded(true);
    },
    [resolveTakeoverSessionName],
  );

  const handleTakeTakeoverScreen = useCallback(
    async (takeover: BotTakeover) => {
      if (!workspaceId) return;
      const nextSession = resolveTakeoverSessionName(takeover);
      setStageTarget({ sessionName: nextSession, takeoverId: takeover.id });
      setStageExpanded(true);
      if (remoteStageSupported) {
        remoteStage.acquireControl(takeover.id, nextSession);
      }
    },
    [
      remoteStage.acquireControl,
      remoteStageSupported,
      resolveTakeoverSessionName,
      workspaceId,
    ],
  );

  const handleReleaseTakeover = useCallback(
    async (takeover: BotTakeover) => {
      if (!workspaceId) return;
      setTakeoverBusyId(takeover.id);
      try {
        if (remoteStage.youAreController) {
          remoteStage.releaseControl();
        }
        const updated = await releaseBotTakeover(session.config, workspaceId, agentId, takeover.id);
        replaceTakeover(updated);
        setStageTarget((prev) => (prev?.takeoverId === takeover.id ? null : prev));
        botState.reload();
        toast({ message: t("bot.takeover.releasedToast") });
      } catch (error) {
        toast({ message: localizeFailure(error), tone: "error" });
        takeoversState.reload();
      } finally {
        setTakeoverBusyId(null);
      }
    },
    [
      agentId,
      botState,
      localizeFailure,
      remoteStage.releaseControl,
      remoteStage.youAreController,
      replaceTakeover,
      session.config,
      t,
      takeoversState,
      toast,
      workspaceId,
    ],
  );

  const handleCompleteTakeover = useCallback(
    async (takeover: BotTakeover, note: string) => {
      if (!workspaceId) return;
      setTakeoverBusyId(takeover.id);
      try {
        const updated = await completeBotTakeover(
          session.config,
          workspaceId,
          agentId,
          takeover.id,
          note ? { note } : undefined,
        );
        replaceTakeover(updated);
        setStageTarget((prev) => (prev?.takeoverId === takeover.id ? null : prev));
        botState.reload();
        wakeupsState.reload();
        void conversation.actions.sync("delta");
        toast({ message: t("bot.takeover.completedToast") });
      } catch (error) {
        toast({ message: localizeFailure(error), tone: "error" });
        takeoversState.reload();
      } finally {
        setTakeoverBusyId(null);
      }
    },
    [
      agentId,
      botState,
      conversation.actions,
      localizeFailure,
      replaceTakeover,
      session.config,
      t,
      takeoversState,
      toast,
      wakeupsState,
      workspaceId,
    ],
  );

  const handleSkipTakeover = useCallback(
    async (takeover: BotTakeover, note: string) => {
      if (!workspaceId) return;
      setTakeoverBusyId(takeover.id);
      try {
        const updated = await skipBotTakeover(
          session.config,
          workspaceId,
          agentId,
          takeover.id,
          note ? { note } : undefined,
        );
        replaceTakeover(updated);
        setStageTarget((prev) => (prev?.takeoverId === takeover.id ? null : prev));
        botState.reload();
        wakeupsState.reload();
        void conversation.actions.sync("delta");
        toast({ message: t("bot.takeover.skippedToast") });
      } catch (error) {
        toast({ message: localizeFailure(error), tone: "error" });
        takeoversState.reload();
      } finally {
        setTakeoverBusyId(null);
      }
    },
    [
      agentId,
      botState,
      conversation.actions,
      localizeFailure,
      replaceTakeover,
      session.config,
      t,
      takeoversState,
      toast,
      wakeupsState,
      workspaceId,
    ],
  );

  const handleSaveScreenshot = useCallback(async () => {
    try {
      await remoteStage.saveScreenshot(primaryActiveTakeover?.id);
      toast({ message: t("bot.desktop.screenshotSaved") });
    } catch (error) {
      toast({ message: localizeFailure(error), tone: "error" });
    }
  }, [localizeFailure, primaryActiveTakeover?.id, remoteStage, t, toast]);

  const anchoredTakeoverIds = useMemo(() => {
    const ids = new Set<string>();
    for (const message of conversation.messages) {
      const meta = (message.meta ?? {}) as Record<string, unknown>;
      if (meta["type"] === "bot_takeover" && typeof meta["takeover_id"] === "string") {
        ids.add(meta["takeover_id"]);
      }
    }
    return ids;
  }, [conversation.messages]);

  const unanchoredActiveTakeovers = useMemo(
    () => activeTakeovers.filter((item) => !anchoredTakeoverIds.has(item.id)),
    [activeTakeovers, anchoredTakeoverIds],
  );

  const canOpenTakeoverScreen =
    isRemotePoolMode || (!isOfficialRuntime && hasRemoteMachine && !isOtherUsersDesktop);

  const renderTakeoverSystemNote = useCallback(
    (message: { id: string; created_at: string; meta?: Record<string, unknown> }) => {
      const meta = (message.meta ?? {}) as Record<string, unknown>;
      if (meta["type"] !== "bot_takeover") return null;
      const takeoverId = typeof meta["takeover_id"] === "string" ? meta["takeover_id"] : "";
      if (!takeoverId) return null;
      const live = takeoverById.get(takeoverId);
      if (!live) return null;
      const item = live;
      return (
        <div className="mx-4 my-2 desk:mx-6">
          <BotTakeoverCard
            takeover={item}
            currentUserId={currentUserId}
            canManage={canManage}
            canOpenScreen={canOpenTakeoverScreen}
            defaultSessionName={defaultBrowserSession}
            busy={takeoverBusyId === item.id}
            onTakeScreen={(tk) => void handleTakeTakeoverScreen(tk)}
            onOpenScreen={handleOpenTakeoverScreen}
            onRelease={(tk) => void handleReleaseTakeover(tk)}
            onComplete={(tk, note) => void handleCompleteTakeover(tk, note)}
            onSkip={(tk, note) => void handleSkipTakeover(tk, note)}
          />
        </div>
      );
    },
    [
      canManage,
      canOpenTakeoverScreen,
      currentUserId,
      defaultBrowserSession,
      handleCompleteTakeover,
      handleOpenTakeoverScreen,
      handleReleaseTakeover,
      handleSkipTakeover,
      handleTakeTakeoverScreen,
      takeoverBusyId,
      takeoverById,
    ],
  );

  const send = useCallback(
    async (text: string, mentions: string[], deliveryMode?: MessageDeliveryMode) => {
      setSending(true);
      setSendError(null);
      try {
        await conversation.actions.send(text, {
          mentions,
          clientMessageId: `${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 8)}`,
          deliveryMode,
        });
        attachmentDraft.reset();
        if (deliveryMode === "interrupt") {
          void conversation.actions.sync("delta");
        }
        botState.reload();
        invalidateAgentCaches();
        return true;
      } catch (error) {
        setSendError(localizeFailure(error, "chat.sendFailed"));
        return false;
      } finally {
        setSending(false);
      }
    },
    [conversation.actions, attachmentDraft, botState, invalidateAgentCaches, localizeFailure],
  );

  const [withdrawingMessageId, setWithdrawingMessageId] = useState<string | null>(null);
  const [restoreDraftRequest, setRestoreDraftRequest] = useState<{ text: string; seq: number } | null>(null);
  const withdrawUserMessage = useCallback(
    async (message: Message) => {
      if (withdrawingMessageId) return;
      setWithdrawingMessageId(message.id);
      try {
        await conversation.actions.withdraw(message.id);
        if (message.body?.trim()) {
          setRestoreDraftRequest((prev) => ({ text: message.body ?? "", seq: (prev?.seq ?? 0) + 1 }));
        }
        botState.reload();
      } catch (error) {
        toast({ message: localizeFailure(error, "chat.delivery.withdrawFailed") });
        void conversation.actions.sync("delta");
      } finally {
        setWithdrawingMessageId(null);
      }
    },
    [withdrawingMessageId, conversation.actions, botState, toast, localizeFailure],
  );

  const deliveries = useMemo(
    () =>
      deriveMessageDeliveries(
        conversation.messages,
        conversation.workItems,
        conversation.runs,
        agents,
        machines,
        currentUserId,
      ),
    [conversation.messages, conversation.workItems, conversation.runs, agents, machines, currentUserId],
  );

  const canInterruptComposer = useCallback(
    (mentions: string[]) =>
      interruptibleActiveRuns(topic, conversation.runs, agents, machines, mentions, { botHome: true }).length > 0,
    [topic, conversation.runs, agents, machines],
  );

  const stopRuns = async (runIds: string[]) => {
    const targets = runIds.filter((id) => activeRuns.some((run) => run.id === id));
    if (targets.length === 0 || stopPending) return;
    setStopPending(true);
    try {
      const results = await Promise.allSettled(targets.map((id) => cancelRun(session.config, id)));
      await conversation.actions.sync("delta");
      botState.reload();
      invalidateAgentCaches();
      const rejected = results.find((result): result is PromiseRejectedResult => result.status === "rejected");
      if (rejected) {
        toast({ message: localizeFailure(rejected.reason, "chat.stopFailed"), tone: "error" });
      }
    } finally {
      setStopPending(false);
    }
  };

  const retryRunById = async (runId: string) => {
    if (retryingRunId) return;
    setRetryingRunId(runId);
    try {
      await retryRun(session.config, runId);
      await conversation.actions.sync("delta");
      botState.reload();
    } catch (error) {
      toast({ message: localizeFailure(error, "chat.runNote.retryFailed"), tone: "error" });
    } finally {
      setRetryingRunId(null);
    }
  };

  const decide = async (operationId: string, decision: "approved" | "rejected") => {
    const operation = conversation.operations.find((item) => item.id === operationId);
    if (!operation) return;
    setDecidingId(operationId);
    setDecideError(null);
    try {
      await conversation.actions.decide(operation, decision);
      void conversation.actions.sync("delta");
      botState.reload();
      invalidateAgentCaches();
    } catch (error) {
      setDecideError(localizeFailure(error, "elev.decisionFailed"));
      void conversation.actions.refreshOperations();
    } finally {
      setDecidingId(null);
    }
  };

  const download = useCallback(
    async (attachment: MessageAttachment) => {
      try {
        await downloadFile(session.config, attachment.file_id, attachment.name);
      } catch (error) {
        toast({ message: localizeFailure(error, "chat.attachmentDownloadFailed"), tone: "error" });
      }
    },
    [session.config, toast, localizeFailure],
  );

  const openPreview = useCallback((attachment: MessageAttachment, gallery?: MessageAttachment[]) => {
    setPreviewAttachment(attachment);
    setPreviewGallery(gallery);
  }, []);

  const renderFallbackShell = (content: React.ReactNode) => {
    if (!isDrawer) {
      return <PagePad wide>{content}</PagePad>;
    }
    return (
      <div className="flex h-full min-h-0 flex-col bg-surface">
        <header className="flex min-h-[calc(52px+var(--safe-top))] flex-none items-center justify-between gap-2 border-b border-line-soft px-3.5 pt-[var(--safe-top)] desk:h-[52px]">
          <span className="truncate text-body font-semibold text-ink">{agent?.name ?? t("bot.badge")}</span>
          {onClose ? (
            <Button size="icon-sm" variant="ghost" aria-label={t("common.close")} onClick={onClose}>
              <X className="ic" aria-hidden="true" />
            </Button>
          ) : null}
        </header>
        <div className="grid flex-1 place-items-center p-6">{content}</div>
      </div>
    );
  };

  const renderCenteredCardShell = (title: string, card: React.ReactNode) => (
    <div className="flex h-full min-h-0 flex-col bg-bg">
      {isDrawer ? (
        <div className="flex min-h-[calc(52px+var(--safe-top))] flex-none items-center justify-between gap-2 border-b border-line-soft bg-surface px-3.5 pt-[var(--safe-top)] desk:h-[52px]">
          <span className="min-w-0 flex-1 truncate text-body font-semibold text-ink">{title}</span>
          {onClose ? (
            <Button size="icon-sm" variant="ghost" aria-label={t("common.close")} onClick={onClose}>
              <X className="ic" aria-hidden="true" />
            </Button>
          ) : null}
        </div>
      ) : (
        <div className="flex h-12 flex-none items-center gap-2 border-b border-line-soft bg-surface px-3 desk:hidden">
          <SidebarTrigger aria-label={t("nav.workspace")}>
            <MenuIcon className="ic" aria-hidden="true" />
          </SidebarTrigger>
          <span className="min-w-0 flex-1 truncate text-body font-semibold text-ink">{title}</span>
        </div>
      )}
      <div className="grid flex-1 place-items-center p-6">{card}</div>
    </div>
  );

  // Render access denials and missing private bots as calm state panels instead of raw error alerts.
  const renderAccessFailure = (failure: ApiFailure, onRetry: () => void) => {
    if (failure.code === "forbidden") {
      return renderFallbackShell(
        <StatePanel
          kind="permission"
          title={t("bot.workbench.noAccessTitle")}
          body={t("bot.workbench.noAccessBody")}
          action={
            <Button size="sm" variant="default" onClick={() => navigateOut("agents")}>
              {t("agent.back")}
            </Button>
          }
        />,
      );
    }
    if (failure.code === "not_found") {
      return renderFallbackShell(
        <StatePanel
          kind="notFound"
          title={t("bot.workbench.unavailableTitle")}
          body={t("bot.workbench.unavailableBody")}
          action={
            <Button size="sm" variant="default" onClick={() => navigateOut("agents")}>
              {t("agent.back")}
            </Button>
          }
        />,
      );
    }
    return renderFallbackShell(<ErrorNotice failure={failure} onRetry={onRetry} />);
  };

  if (agentState.loading && !agent) {
    return renderFallbackShell(<StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[360px]" />);
  }

  if (agentState.failure && !agent) {
    return renderAccessFailure(agentState.failure, agentState.reload);
  }

  if (agent && !agent.can_use) {
    const isUnifiedBot = Boolean(agent.bot?.enabled && !agent.archived_at);
    const restrictionLabel = !agent.public
      ? creatorDisplayName
        ? t("bot.workbench.privateByCreator", { name: creatorDisplayName })
        : t("bot.workbench.privateOnly")
      : t("bot.workbench.noAccessTitle");
    return (
      <>
        {renderCenteredCardShell(
          agent.name,
          <div className="flex w-full max-w-[360px] flex-col items-center gap-4 rounded-xl border border-line bg-surface p-7 text-center shadow-xs">
            <div className="relative">
              {agent.avatar ? (
                <EntityAvatar
                  value={agent.avatar}
                  name={agent.name}
                  size={68}
                  fallback={<AgentMark agentId={agent.id} name={agent.name} size={68} />}
                />
              ) : (
                <GentFigure who={agentWho(agent.id)} expression="calm" width={72} />
              )}
              <span
                aria-hidden="true"
                className="absolute -bottom-1 -right-1 grid size-6 place-items-center rounded-full border border-line bg-surface text-ink-3 shadow-xs"
              >
                <Lock className="h-3.5 w-3.5" />
              </span>
            </div>
            <div className="flex flex-col items-center gap-1.5">
              <h1 className="m-0 text-heading-sm font-semibold text-ink">{agent.name}</h1>
              <span className="text-small text-ink-3">{restrictionLabel}</span>
            </div>
            <div className="flex flex-wrap items-center justify-center gap-2 pt-1">
              {isUnifiedBot ? (
                <>
                  {canManage ? (
                    <Button variant="default" onClick={() => setConfigOpen(true)}>
                      <SlidersHorizontal className="ic" aria-hidden="true" />
                      {t("agent.studio.configure")}
                    </Button>
                  ) : null}
                  {!isDrawer ? (
                    <Button variant={canManage ? "ghost" : "default"} onClick={() => navigateOut("agents")}>
                      <ArrowLeft className="ic" aria-hidden="true" />
                      {t("agent.back")}
                    </Button>
                  ) : null}
                </>
              ) : (
                <>
                  <Button variant="default" onClick={() => navigateOut(`agents/${agent.id}`)}>
                    <ArrowLeft className="ic" aria-hidden="true" />
                    {t("bot.openAgentDetail")}
                  </Button>
                  {!isDrawer ? (
                    <Button variant="ghost" onClick={() => navigateOut("agents")}>
                      {t("agent.back")}
                    </Button>
                  ) : null}
                </>
              )}
            </div>
          </div>,
        )}
        {canManage && configOpen ? (
          <AgentSettingsDrawer
            agent={agent}
            members={members}
            machines={machines}
            canManage={canManage}
            open={configOpen}
            section={configSection}
            onOpenChange={setConfigOpen}
            onSectionChange={setConfigSection}
            botConfigDraft={botConfigDraft}
            onBotConfigDraftChange={setBotConfigDraft}
            showOpenWorkbench={false}
            showLifecycleActions
            onAgentDraftChangesChange={setAgentDraftChanges}
            onAgentMutated={(updated) => {
              if (updated?.archived_at) {
                setConfigOpen(false);
                if (isDrawer) {
                  onClose?.();
                  navigate(`agents/${agent.id}`);
                } else {
                  replaceHash(`agents/${agent.id}`);
                }
                return;
              }
              agentState.reload();
              invalidateAgentCaches();
            }}
            onBotChanged={(next) => {
              agentState.reload();
              invalidateAgentCaches();
              if (!next.enabled) {
                setConfigOpen(false);
                if (isDrawer) {
                  onClose?.();
                  navigate(`agents/${agent.id}`);
                } else {
                  replaceHash(`agents/${agent.id}`);
                }
              }
            }}
            onDuplicated={(copy) => navigateOut(`agents/${copy.id}`)}
          />
        ) : null}
      </>
    );
  }

  if (botState.loading && !bot) {
    return renderFallbackShell(<StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[360px]" />);
  }

  if (botState.failure && !bot) {
    return renderAccessFailure(botState.failure, botState.reload);
  }

  if (!agent || !bot) {
    return renderFallbackShell(<StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[360px]" />);
  }

  if (!bot.enabled) {
    const unavailable = !agent.enabled || Boolean(agent.archived_at);
    const privateRequired = agent.public;
    return renderCenteredCardShell(
      agent.name,
      <div className="flex w-full max-w-[360px] flex-col items-center gap-4 rounded-xl border border-line bg-surface p-7 text-center shadow-xs">
        {agent.avatar ? (
          <EntityAvatar
            value={agent.avatar}
            name={agent.name}
            size={68}
            fallback={<AgentMark agentId={agent.id} name={agent.name} size={68} />}
          />
        ) : (
          <GentFigure who={agentWho(agent.id)} expression="sleepy" width={72} />
        )}
        <div className="flex flex-col items-center gap-1.5">
          <h1 className="m-0 text-heading-sm font-semibold text-ink">{agent.name}</h1>
          <span className="text-small text-ink-3">{t("bot.workbench.notEnabled")}</span>
          {unavailable ? (
            <span className="text-micro text-warn">{t("bot.config.agentUnavailable")}</span>
          ) : privateRequired ? (
            <span className="text-micro text-warn">{t("bot.config.privateOnly")}</span>
          ) : null}
          {!canManage && !unavailable && !privateRequired ? (
            <span className="text-micro text-ink-4">{t("bot.workbench.readOnlyEnable")}</span>
          ) : null}
        </div>
        <div className="flex flex-wrap items-center justify-center gap-2 pt-1">
          {canManage ? (
            <Button
              variant="primary"
              disabled={enabling || unavailable || privateRequired}
              onClick={() => void handleEnable()}
            >
              <Bot className="ic" aria-hidden="true" />
              {t("bot.action.enable")}
            </Button>
          ) : null}
          <Button variant="default" onClick={() => navigateOut(`agents/${agent.id}`)}>
            <ArrowLeft className="ic" aria-hidden="true" />
            {t("bot.openAgentDetail")}
          </Button>
        </div>
      </div>,
    );
  }

  const panelProps = {
    tab: panelTab,
    onTabChange: setPanelTab,
    config: session.config,
    agent,
    machine,
    bot,
    canManageAutomation,
    canManageBot: canManage,
    routines: routinesState.data ?? [],
    routinesLoading: routinesState.loading,
    routinesFailure: routinesState.failure,
    onReloadRoutines: routinesState.reload,
    watchers: watchersState.data ?? [],
    watchersLoading: watchersState.loading,
    watchersFailure: watchersState.failure,
    onReloadWatchers: watchersState.reload,
    webhooks: webhooksState.data ?? [],
    webhooksLoading: webhooksState.loading,
    webhooksFailure: webhooksState.failure,
    onReloadWebhooks: webhooksState.reload,
    wakeups: wakeupsState.data ?? [],
    wakeupsLoading: wakeupsState.loading,
    wakeupsFailure: wakeupsState.failure,
    onReloadWakeups: wakeupsState.reload,
    todos: todosState.data ?? [],
    todosLoading: todosState.loading,
    todosFailure: todosState.failure,
    onReloadTodos: todosState.reload,
    followups: followupsState.data ?? [],
    followupsLoading: followupsState.loading,
    followupsFailure: followupsState.failure,
    onReloadFollowups: followupsState.reload,
    memory: memoryState.data,
    memoryLoading: memoryState.loading,
    memoryFailure: memoryState.failure,
    memoryEntries: memoryEntriesState.data ?? [],
    memoryEntriesLoading: memoryEntriesState.loading,
    memoryEntriesFailure: memoryEntriesState.failure,
    memoryDraft,
    onMemoryDraftChange: setMemoryDraft,
    onReloadMemory: memoryState.reload,
    onReloadMemoryEntries: memoryEntriesState.reload,
    onMemoryUpdated: (next: typeof memoryState.data) => memoryState.setData(next),
    liveStage,
    remoteStage,
    remoteStagePresentation,
    remoteStageFloatingOpen: stageFloatingOpen,
    remoteStageExpanded: stageExpanded,
    onRemoteStagePresentationChange: handleRemoteStagePresentationChange,
    stageSurfaces: availableStageSurfaces,
    stageSurface: resolvedStageSurface,
    onStageSurfaceChange: availableStageSurfaces.length > 1 ? handleStageSurfaceChange : undefined,
    activeTakeover: primaryActiveTakeover,
    pendingTakeoverCount,
    currentUserId,
    takeoverBusy: Boolean(primaryActiveTakeover && takeoverBusyId === primaryActiveTakeover.id),
    onExpandRemoteStage: () => {
      setStageTarget({
        sessionName: effectiveStageSession || defaultBrowserSession,
        takeoverId: primaryActiveTakeover?.id,
      });
      setStageExpanded(true);
    },
    onSaveScreenshot: () => void handleSaveScreenshot(),
    onCompleteTakeover: (tk: BotTakeover, note: string) => void handleCompleteTakeover(tk, note),
    onSkipTakeover: (tk: BotTakeover, note: string) => void handleSkipTakeover(tk, note),
    onBotMutated: () => {
      botState.reload();
      invalidateAgentCaches();
    },
    onOpenRun: (runId: string, topicId?: string) => {
      const targetTopicId = topicId || homeTopicId;
      if (targetTopicId) setOpenRun({ runId, topicId: targetTopicId });
    },
  };

  const desktopActive =
    stageExpanded || stageFloatingOpen || ((compactPanel ? drawerOpen : panelVisible) && panelTab === "desktop");

  const emptyStarter = (
    <div className={cn("mx-auto flex max-w-[560px] flex-col items-center gap-5 px-4 text-center", isDrawer ? "py-10" : "py-14")}>
      {agent.avatar ? (
        <EntityAvatar
          value={agent.avatar}
          name={agent.name}
          size={60}
          fallback={<AgentMark agentId={agent.id} name={agent.name} size={60} />}
        />
      ) : (
        <GentFigure
          who={agentWho(agent.id)}
          expression={bot.status.state === "working" ? "working" : "idle"}
          width={68}
        />
      )}
      <div className="flex flex-wrap justify-center gap-2">
        {STARTER_CHIPS.map((chip) => {
          const Icon = chip.icon;
          return (
            <button
              key={chip.key}
              type="button"
              disabled={sending}
              onClick={() => void send(t(chip.promptKey), [])}
              className="inline-flex items-center gap-1.5 rounded-pill border border-line bg-surface-2/80 px-3.5 py-2 text-small font-medium text-ink-2 transition-colors duration-150 hover:border-line-2 hover:bg-surface-2 hover:text-ink focus-visible:outline-none focus-visible:shadow-ring disabled:opacity-50"
            >
              <Icon className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
              <span>{t(chip.labelKey)}</span>
            </button>
          );
        })}
      </div>
    </div>
  );

  const canSwitchBots = isDrawer && Boolean(bots && bots.length > 1 && onSelectBot);
  const avatarExpression =
    bot.status.state === "working"
      ? "working"
      : bot.status.state === "needs_you"
        ? "surprised"
        : bot.status.state === "budget_reached"
          ? "worried"
          : "idle";

  return (
    <>
      <div className="relative flex h-full min-h-0 w-full overflow-hidden bg-surface">
        <section className="flex min-h-0 min-w-0 flex-1 flex-col bg-surface" aria-label={agent.name}>
          <header
            className={cn(
              "flex flex-none items-center gap-1.5 border-b border-line-soft bg-surface pt-[var(--safe-top)] sm:gap-2",
              isDrawer
                ? "min-h-[calc(54px+var(--safe-top))] px-3 desk:h-[54px] desk:px-3.5"
                : "min-h-[calc(54px+var(--safe-top))] px-2.5 sm:px-3 desk:h-[54px] desk:px-4",
            )}
          >
            {!isDrawer ? (
              <span className="desk:hidden">
                <SidebarTrigger aria-label={t("nav.workspace")}>
                  <MenuIcon className="ic" aria-hidden="true" />
                </SidebarTrigger>
              </span>
            ) : null}

            {canSwitchBots && bots && onSelectBot ? (
              <Menu
                align="start"
                panelClassName="min-w-[210px]"
                trigger={({ open }) => (
                  <button
                    type="button"
                    aria-label={t("bot.dock.switch")}
                    aria-expanded={open}
                    className="group flex min-w-0 items-center gap-2 rounded-[10px] py-1 pl-0.5 pr-1.5 text-left transition-colors hover:bg-surface-3/80 focus-visible:outline-none focus-visible:shadow-ring"
                  >
                    <EntityAvatar
                      value={agent.avatar}
                      name={agent.name}
                      size={28}
                      showTitle={false}
                      fallback={
                        <AgentMark
                          agentId={agent.id}
                          name={agent.name}
                          size={28}
                          expression={avatarExpression}
                          showTitle={false}
                        />
                      }
                    />
                    <span className="max-w-[136px] truncate text-body font-semibold text-ink">
                      {agent.name}
                    </span>
                    <ChevronDown
                      className={cn("h-3.5 w-3.5 flex-none text-ink-3 transition-transform duration-200", open && "rotate-180")}
                      aria-hidden="true"
                    />
                  </button>
                )}
              >
                {({ close }) => (
                  <>
                    <MenuLabel>{t("bot.dock.switch")}</MenuLabel>
                    {bots.map((candidate) => {
                      const state = candidate.bot?.state ?? "sleeping";
                      const tone = botStateTone(state);
                      const active = candidate.id === agent.id;
                      return (
                        <MenuItem
                          key={candidate.id}
                          active={active}
                          icon={
                            <EntityAvatar
                              value={candidate.avatar}
                              name={candidate.name}
                              size={20}
                              showTitle={false}
                              fallback={
                                <AgentMark
                                  agentId={candidate.id}
                                  name={candidate.name}
                                  size={20}
                                  expression={state === "working" ? "working" : "idle"}
                                  showTitle={false}
                                />
                              }
                            />
                          }
                          trailing={
                            <span className="inline-flex items-center gap-1.5">
                              <StatusDot tone={tone} aria-hidden="true" />
                              {active ? <Check className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" /> : null}
                            </span>
                          }
                          onSelect={() => {
                            onSelectBot(candidate.id);
                            close();
                          }}
                        >
                          {candidate.name}
                        </MenuItem>
                      );
                    })}
                  </>
                )}
              </Menu>
            ) : (
              <div className="flex min-w-0 items-center gap-2 py-1 pr-0.5 sm:gap-2.5 sm:pr-1">
                <EntityAvatar
                  value={agent.avatar}
                  name={agent.name}
                  size={isDrawer ? 28 : 30}
                  fallback={
                    <AgentMark
                      agentId={agent.id}
                      name={agent.name}
                      size={isDrawer ? 28 : 30}
                      expression={avatarExpression}
                    />
                  }
                />
                <span className="min-w-0 truncate text-small font-semibold text-ink sm:text-body">
                  {agent.name}
                </span>
              </div>
            )}

            <BotStateBadge
              state={bot.status.state}
              activeRunStartedAt={bot.status.active_run_started_at}
              nextWakeAt={bot.status.next_wake_at}
              showNextWake={!isDrawer && !compactPanel}
              compact={isDrawer || compactPanel}
              className="min-w-0 flex-none"
            />

            <div className="ml-auto flex flex-none items-center gap-0.5 sm:gap-1">
              {canManage ? (
                <Button
                  size={isDrawer ? "icon" : "sm"}
                  variant="ghost"
                  disabled={pauseBusy}
                  aria-label={t(bot.autonomy_paused ? "bot.action.resume" : "bot.action.pause")}
                  title={t(bot.autonomy_paused ? "bot.action.resume" : "bot.action.pause")}
                  onClick={() => void handleTogglePause()}
                  className={cn(
                    "size-7 gap-1.5 p-0 text-small text-ink-2 hover:text-ink sm:size-8",
                    !isDrawer && "xl:w-auto xl:px-2",
                  )}
                >
                  {bot.autonomy_paused ? (
                    <Play className="h-3.5 w-3.5 text-brand-500" aria-hidden="true" />
                  ) : (
                    <Pause className="h-3.5 w-3.5" aria-hidden="true" />
                  )}
                  {!isDrawer ? (
                    <span className="hidden xl:inline">
                      {t(bot.autonomy_paused ? "bot.action.resume" : "bot.action.pause")}
                    </span>
                  ) : null}
                </Button>
              ) : null}

              <Button
                size={isDrawer ? "icon" : "sm"}
                variant="ghost"
                disabled={waking || bot.status.state === "offline" || !agent.enabled}
                aria-label={t("bot.action.wake")}
                title={t("bot.action.wake")}
                onClick={() => void handleWake()}
                className={cn(
                  "size-7 gap-1.5 p-0 text-small text-ink-2 hover:text-ink sm:size-8",
                  !isDrawer && "sm:w-auto sm:px-2",
                )}
              >
                <Zap className="h-3.5 w-3.5 text-terra" aria-hidden="true" />
                {!isDrawer ? <span className="hidden sm:inline">{t("bot.action.wake")}</span> : null}
              </Button>

              <Button
                size="icon"
                variant="ghost"
                aria-label={t("bot.action.desktop")}
                title={t("bot.action.desktop")}
                aria-pressed={desktopActive}
                onClick={handleDesktopButton}
                className={cn("relative size-7 text-ink-2 hover:text-ink sm:size-8", desktopActive && "bg-surface-3 text-ink")}
              >
                <Monitor className="h-4 w-4" aria-hidden="true" />
                {pendingTakeoverCount > 0 || remoteStage.youAreController ? (
                  <span
                    className={cn(
                      "absolute right-1.5 top-1.5 size-1.5 rounded-full",
                      remoteStage.youAreController ? "bg-brand-500" : "bg-warn",
                    )}
                    aria-hidden="true"
                  />
                ) : null}
              </Button>

              {canManage ? (
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={t("bot.action.config")}
                  title={t("bot.action.config")}
                  onClick={() => {
                    setConfigSection(botConfigDirty && agentDraftChanges === 0 ? "bot" : "basic");
                    setConfigOpen(true);
                  }}
                  className="relative size-7 text-ink-2 hover:text-ink sm:size-8"
                >
                  <SlidersHorizontal className="h-4 w-4" aria-hidden="true" />
                  {hasConfigDrafts ? (
                    <span className="absolute right-1.5 top-1.5 size-1.5 rounded-full bg-terra" aria-hidden="true" />
                  ) : null}
                </Button>
              ) : null}

              <Button
                size="icon"
                variant="ghost"
                aria-label={t("bot.action.panel")}
                title={t("bot.action.panel")}
                aria-pressed={compactPanel ? drawerOpen : panelVisible}
                onClick={() => {
                  if (compactPanel) setDrawerOpen((value) => !value);
                  else setPanelOpen((value) => !value);
                }}
                className={cn(
                  "size-7 text-ink-2 hover:text-ink sm:size-8",
                  (compactPanel ? drawerOpen : panelVisible) && "bg-surface-3 text-ink",
                )}
              >
                <PanelRight className="h-4 w-4" aria-hidden="true" />
              </Button>

              {isDrawer && onExpandFullPage ? (
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={t("bot.dock.expandPage")}
                  title={t("bot.dock.expandPage")}
                  onClick={() => onExpandFullPage(agent.id)}
                  className="hidden size-7 text-ink-2 hover:text-ink desk:inline-flex sm:size-8"
                >
                  <Maximize2 className="h-3.5 w-3.5" aria-hidden="true" />
                </Button>
              ) : null}

              {isDrawer && onClose ? (
                <Button
                  size="icon"
                  variant="ghost"
                  aria-label={t("common.close")}
                  title={t("common.close")}
                  onClick={onClose}
                  className="size-7 text-ink-2 hover:text-ink sm:size-8"
                >
                  <X className="h-4 w-4" aria-hidden="true" />
                </Button>
              ) : null}
            </div>
          </header>

          {stream.status === "reconnecting" ? (
            <div className="flex items-center gap-2 border-b border-warn-line bg-warn-bg px-4 py-1.5 text-tiny text-warn" role="status">
              <span className="sdot warn" aria-hidden="true" />
              {t("chat.stream.reconnecting")}
            </div>
          ) : stream.status === "error" ? (
            <div className="flex items-center gap-2 border-b border-err-line bg-err-bg px-4 py-1.5 text-tiny text-err" role="status">
              <span className="sdot err" aria-hidden="true" />
              {t("chat.stream.offline")}
              <button type="button" className="ml-auto font-semibold underline" onClick={stream.retry}>
                {t("common.refresh")}
              </button>
            </div>
          ) : null}

          {conversation.failure && topic ? (
            <div className="px-4 pt-3">
              <ErrorNotice failure={conversation.failure} onRetry={() => void conversation.actions.sync("full")} />
            </div>
          ) : null}

          {topic ? (
            <div className="chat-stage" style={{ "--composer-h": `${composerHeight}px` } as React.CSSProperties}>
              <MessageStream
                key={topic.id}
                viewportId={isDrawer ? `bot-drawer-stream-${topic.id}` : `bot-stream-${topic.id}`}
                topic={topic}
                config={session.config}
                messages={conversation.messages}
                workStates={workStates}
                runs={conversation.runs}
                operations={conversation.operations}
                directory={directory}
                currentUserId={currentUserId}
                decidingId={decidingId}
                decideFailure={decideError}
                onDecide={(operation, decision) => void decide(operation.id, decision)}
                onStopRun={(run) => void stopRuns([run.id])}
                onRetryRun={(id) => void retryRunById(id)}
                retryingRunId={retryingRunId}
                onOpenRun={(id) => setOpenRun({ runId: id, topicId: topic.id })}
                onOpenSubtopic={(subtopicId) => navigateOut(`topics/${subtopicId}`)}
                onDownload={(attachment) => void download(attachment)}
                onPreviewAttachment={openPreview}
                hasEarlier={conversation.hasEarlier}
                loadingEarlier={conversation.loadingEarlier}
                onLoadEarlier={() => void conversation.actions.loadEarlier()}
                deliveries={deliveries}
                onWithdrawMessage={(message) => void withdrawUserMessage(message)}
                withdrawingMessageId={withdrawingMessageId}
                onInterruptForMessage={(runIds) => void stopRuns(runIds)}
                interruptingRuns={stopPending}
                onSubmitInteraction={async (messageId, blockId, payload) => {
                  await conversation.actions.submitInteraction(messageId, blockId, payload);
                }}
                onQuickReply={async (text, replyTo) => {
                  const mentions =
                    replyTo.author_kind === "agent" &&
                    topic.participants.some((p) => p.kind === "agent" && p.id === replyTo.author_id)
                      ? [replyTo.author_id]
                      : undefined;
                  await conversation.actions.send(text, { mentions });
                }}
                emptyContent={emptyStarter}
                renderSystemNote={renderTakeoverSystemNote}
                afterMessages={
                  unanchoredActiveTakeovers.length > 0 ? (
                    <div className="mx-4 mt-2 flex flex-col gap-2 desk:mx-6" aria-live="polite">
                      {unanchoredActiveTakeovers.map((tk) => (
                        <BotTakeoverCard
                          key={tk.id}
                          takeover={tk}
                          currentUserId={currentUserId}
                          canManage={canManage}
                          canOpenScreen={canOpenTakeoverScreen}
                          defaultSessionName={defaultBrowserSession}
                          busy={takeoverBusyId === tk.id}
                          onTakeScreen={(item) => void handleTakeTakeoverScreen(item)}
                          onOpenScreen={handleOpenTakeoverScreen}
                          onRelease={(item) => void handleReleaseTakeover(item)}
                          onComplete={(item, note) => void handleCompleteTakeover(item, note)}
                          onSkip={(item, note) => void handleSkipTakeover(item, note)}
                        />
                      ))}
                    </div>
                  ) : null
                }
              />
              <div className="chat-composer" ref={composerRef}>
                <Composer
                  directory={directory}
                  presence={presence}
                  sending={sending}
                  failure={sendError}
                  activeRuns={activeRuns.length}
                  onStop={() => void stopRuns(activeRuns.map((run) => run.id))}
                  attachments={attachmentDraft.items}
                  onUpload={attachmentDraft.upload}
                  onRemoveAttachment={attachmentDraft.remove}
                  onPreviewAttachment={openPreview}
                  draftId={topic.id}
                  onRestoreAttachments={attachmentDraft.restore}
                  onAttachExisting={attachmentDraft.attach}
                  config={session.config}
                  topicId={topic.id}
                  onSend={send}
                  canInterrupt={canInterruptComposer}
                  restoreDraftRequest={restoreDraftRequest}
                  onOpenSubtopic={() => setSubtopicOpen(true)}
                  placeholder={t("bot.workbench.composerPlaceholder", { name: agent.name })}
                />
              </div>
            </div>
          ) : conversation.failure ? (
            <div className="grid flex-1 place-items-center px-6">
              {conversation.failure.code === "not_found" || conversation.failure.code === "forbidden" ? (
                <StatePanel
                  kind="permission"
                  title={t("bot.workbench.noAccessTitle")}
                  body={t("bot.workbench.noAccessBody")}
                  action={
                    <Button size="sm" variant="default" onClick={() => navigateOut("agents")}>
                      <ArrowLeft className="ic" aria-hidden="true" />
                      {t("agent.back")}
                    </Button>
                  }
                />
              ) : (
                <ErrorNotice failure={conversation.failure} onRetry={() => void conversation.actions.sync("full")} />
              )}
            </div>
          ) : (
            <div className="grid flex-1 place-items-center px-6">
              <StatePanel kind="loading" title={t("common.loading")} className="w-full max-w-[400px]" />
            </div>
          )}
        </section>

        {!compactPanel ? (
          <aside
            aria-label={t("bot.workbench.tabs")}
            aria-hidden={!panelVisible || undefined}
            className={cn(
              "min-h-0 flex-none overflow-hidden transition-[width,opacity] duration-250 ease-ease",
              panelVisible
                ? isDrawer
                  ? "w-[356px] border-l border-line-soft opacity-100"
                  : "w-[368px] border-l border-line-soft opacity-100"
                : "pointer-events-none w-0 opacity-0",
            )}
          >
            {panelVisible ? (
              <BotPanel {...panelProps} className={isDrawer ? "w-[356px]" : "w-[368px]"} />
            ) : null}
          </aside>
        ) : null}

        {isDrawer && compactPanel && drawerOpen ? (
          <div
            role="region"
            aria-label={t("bot.workbench.tabs")}
            className="absolute inset-0 z-20 flex flex-col bg-surface animate-fade"
          >
            <BotPanel {...panelProps} insetClose />
            <Button
              size="icon-sm"
              variant="ghost"
              aria-label={t("common.close")}
              onClick={() => setDrawerOpen(false)}
              className="absolute right-2.5 top-[calc(0.625rem+var(--safe-top))] z-30 text-ink-3 hover:bg-surface-3 hover:text-ink"
            >
              <X className="ic" aria-hidden="true" />
            </Button>
          </div>
        ) : null}
      </div>

      {!isDrawer && compactPanel ? (
        <Sheet open={drawerOpen} onOpenChange={setDrawerOpen}>
          <SheetContent side="right" className="w-[min(94vw,400px)] gap-0 border-l border-line p-0">
            <SheetHeader className="sr-only">
              <SheetTitle>{t("bot.workbench.tabs")}</SheetTitle>
              <SheetDescription>{agent.name}</SheetDescription>
            </SheetHeader>
            <div className="flex h-full min-h-0 flex-col">
              <BotPanel {...panelProps} insetClose />
            </div>
          </SheetContent>
        </Sheet>
      ) : null}

      <AgentSettingsDrawer
        agent={agent}
        members={members}
        machines={machines}
        canManage={canManage}
        open={configOpen}
        section={configSection}
        onOpenChange={setConfigOpen}
        onSectionChange={setConfigSection}
        botView={bot}
        onReloadBot={botState.reload}
        botConfigDraft={botConfigDraft}
        onBotConfigDraftChange={setBotConfigDraft}
        showOpenWorkbench={false}
        showLifecycleActions
        onAgentDraftChangesChange={setAgentDraftChanges}
        onAgentMutated={(updated) => {
          if (updated?.archived_at) {
            setConfigOpen(false);
            if (isDrawer) {
              onClose?.();
              navigate(`agents/${agent.id}`);
            } else {
              replaceHash(`agents/${agent.id}`);
            }
            return;
          }
          agentState.reload();
          botState.reload();
          invalidateAgentCaches();
        }}
        onBotChanged={(next) => {
          botState.setData(next);
          agentState.reload();
          invalidateAgentCaches();
          if (!next.enabled) {
            setConfigOpen(false);
            if (isDrawer) {
              onClose?.();
              navigate(`agents/${agent.id}`);
            } else {
              replaceHash(`agents/${agent.id}`);
            }
          }
        }}
        onDuplicated={(copy) => navigateOut(`agents/${copy.id}`)}
      />

      {topic ? (
        <SubtopicDialog
          open={subtopicOpen}
          config={session.config}
          topic={topic}
          agents={agents}
          members={members}
          onClose={() => setSubtopicOpen(false)}
          onCreated={(subtopic) => {
            setSubtopicOpen(false);
            toast({ message: t("chat.subtopicCreated") });
            void conversation.actions.sync("delta");
            navigateOut(`topics/${subtopic.id}`);
          }}
        />
      ) : null}

      <AttachmentPreviewDialog
        attachment={previewAttachment}
        gallery={previewGallery}
        config={session.config}
        onClose={() => {
          setPreviewAttachment(null);
          setPreviewGallery(undefined);
        }}
        onDownload={(attachment) => void download(attachment)}
      />

      {openRun && openRun.topicId ? (
        <RunDetailDialog
          key={openRun.runId}
          topicId={openRun.topicId}
          runId={openRun.runId}
          config={session.config}
          participants={openRun.topicId === homeTopicId ? topic?.participants : undefined}
          onClose={() => setOpenRun(null)}
        />
      ) : null}

      {showStageSurfaces ? (
        <>
          <BotFloatingStageWindow
            open={stageFloatingOpen && !stageExpanded}
            agentName={agent.name}
            stage={remoteStage}
            virtualDesktopEnabled={virtualDesktopEnabled}
            stageSurfaces={availableStageSurfaces}
            stageSurface={resolvedStageSurface}
            onStageSurfaceChange={availableStageSurfaces.length > 1 ? handleStageSurfaceChange : undefined}
            activeTakeover={primaryActiveTakeover}
            collapsed={stageFloatingCollapsed}
            onCollapsedChange={setStageFloatingCollapsed}
            onDock={() => handleRemoteStagePresentationChange("embedded")}
            onExpand={() => {
              setStageTarget({
                sessionName: effectiveStageSession || defaultBrowserSession,
                takeoverId: primaryActiveTakeover?.id,
              });
              setStageExpanded(true);
            }}
            onClose={() => {
              setStageFloatingOpen(false);
              setStageFloatingCollapsed(false);
              setRemoteStagePresentation("embedded");
            }}
          />
          <BotStageDialog
            open={stageExpanded}
            onOpenChange={(open) => {
              setStageExpanded(open);
              if (!open) setStageTarget(null);
            }}
            agentName={agent.name}
            stage={remoteStage}
            virtualDesktopEnabled={virtualDesktopEnabled}
            stageSurfaces={availableStageSurfaces}
            stageSurface={resolvedStageSurface}
            onStageSurfaceChange={availableStageSurfaces.length > 1 ? handleStageSurfaceChange : undefined}
            activeTakeover={primaryActiveTakeover}
            currentUserId={currentUserId}
            canManage={canManage}
            takeoverBusy={Boolean(primaryActiveTakeover && takeoverBusyId === primaryActiveTakeover.id)}
            onSaveScreenshot={() => void handleSaveScreenshot()}
            onCompleteTakeover={(tk, note) => void handleCompleteTakeover(tk, note)}
            onSkipTakeover={(tk, note) => void handleSkipTakeover(tk, note)}
          />
        </>
      ) : null}
    </>
  );
}
