import { useCallback, useMemo, useState } from "react";

import type { BotStageSurface } from "@/components/bot/BotDesktopTab";
import { isBotMemoryDraftDirty, type BotMemoryDraftSession } from "@/components/bot/BotMemoryTab";
import type { BotPanelProps, BotPanelTab } from "@/components/bot/BotPanel";
import type { useBotWorkbenchStage } from "@/components/bot/useBotWorkbenchStage";
import {
  useBotFollowups,
  useBotMemory,
  useBotMemoryEntries,
  useBotRoutines,
  useBotTodos,
  useBotWakeups,
  useBotWatchers,
  useBotWebhooks,
  type BotStreamSource,
  type LiveStageController,
} from "@/hooks/useBot";
import type { ClientConfig } from "@/lib/api";
import type {
  BotMemory,
  BotMemoryEntry,
  BotTodo,
  BotView,
  BotWakeup,
  BotWatcher,
  BotWebhook,
} from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import type { Workflow } from "@/lib/workflows";

const EMPTY_ROUTINES: Workflow[] = [];
const EMPTY_WATCHERS: BotWatcher[] = [];
const EMPTY_WEBHOOKS: BotWebhook[] = [];
const EMPTY_WAKEUPS: BotWakeup[] = [];
const EMPTY_TODOS: BotTodo[] = [];
const EMPTY_FOLLOWUPS: BotWakeup[] = [];
const EMPTY_MEMORY_ENTRIES: BotMemoryEntry[] = [];

export interface UseBotWorkbenchInspectorOptions {
  config: ClientConfig;
  agentId: string;
  agent: Agent | null;
  machine: Machine | undefined;
  bot: BotView | null;
  enabled: boolean;
  stream: BotStreamSource;
  panelTab: BotPanelTab;
  onTabChange: (tab: BotPanelTab) => void;
  canManageAutomation: boolean;
  canManageBot: boolean;
  currentUserId: string | null;
  liveStage: LiveStageController;
  stage: ReturnType<typeof useBotWorkbenchStage>;
  onBotMutated: () => void;
  onOpenRun: (runId: string, topicId?: string) => void;
}

/** Subscribes to inspector-only Bot resources on demand and builds memoized props for `BotPanel`. */
export function useBotWorkbenchInspector({
  config,
  agentId,
  agent,
  machine,
  bot,
  enabled,
  stream,
  panelTab,
  onTabChange,
  canManageAutomation,
  canManageBot,
  currentUserId,
  liveStage,
  stage,
  onBotMutated,
  onOpenRun,
}: UseBotWorkbenchInspectorOptions) {
  const [memoryDraft, setMemoryDraft] = useState<BotMemoryDraftSession | null>(null);

  const routinesState = useBotRoutines(config, agentId, { enabled, stream });
  const watchersState = useBotWatchers(config, agentId, { enabled, stream });
  const webhooksState = useBotWebhooks(config, agentId, { enabled, stream });
  const wakeupsState = useBotWakeups(config, agentId, { enabled, stream });
  const todosState = useBotTodos(config, agentId, { enabled, stream });
  const followupsState = useBotFollowups(config, agentId, { enabled, stream });
  const memoryState = useBotMemory(config, agentId, { enabled, stream });
  const memoryEntriesState = useBotMemoryEntries(config, agentId, { enabled, stream });

  const handleMemoryUpdated = useCallback((next: BotMemory) => memoryState.setData(next), [memoryState.setData]);
  const memoryDirty = isBotMemoryDraftDirty(memoryDraft, agentId);

  const panelProps = useMemo<BotPanelProps | null>(() => {
    if (!agent || !bot) return null;
    return {
      tab: panelTab,
      onTabChange,
      config,
      agent,
      machine,
      bot,
      canManageAutomation,
      canManageBot,
      routines: routinesState.data ?? EMPTY_ROUTINES,
      routinesLoading: routinesState.loading,
      routinesFailure: routinesState.failure,
      onReloadRoutines: routinesState.reload,
      watchers: watchersState.data ?? EMPTY_WATCHERS,
      watchersLoading: watchersState.loading,
      watchersFailure: watchersState.failure,
      onReloadWatchers: watchersState.reload,
      webhooks: webhooksState.data ?? EMPTY_WEBHOOKS,
      webhooksLoading: webhooksState.loading,
      webhooksFailure: webhooksState.failure,
      onReloadWebhooks: webhooksState.reload,
      wakeups: wakeupsState.data ?? EMPTY_WAKEUPS,
      wakeupsLoading: wakeupsState.loading,
      wakeupsFailure: wakeupsState.failure,
      onReloadWakeups: wakeupsState.reload,
      todos: todosState.data ?? EMPTY_TODOS,
      todosLoading: todosState.loading,
      todosFailure: todosState.failure,
      onReloadTodos: todosState.reload,
      followups: followupsState.data ?? EMPTY_FOLLOWUPS,
      followupsLoading: followupsState.loading,
      followupsFailure: followupsState.failure,
      onReloadFollowups: followupsState.reload,
      memory: memoryState.data,
      memoryLoading: memoryState.loading,
      memoryFailure: memoryState.failure,
      memoryEntries: memoryEntriesState.data ?? EMPTY_MEMORY_ENTRIES,
      memoryEntriesLoading: memoryEntriesState.loading,
      memoryEntriesFailure: memoryEntriesState.failure,
      memoryDraft,
      onMemoryDraftChange: setMemoryDraft,
      onReloadMemory: memoryState.reload,
      onReloadMemoryEntries: memoryEntriesState.reload,
      onMemoryUpdated: handleMemoryUpdated,
      liveStage,
      remoteStage: stage.remoteStage,
      remoteStagePresentation: stage.remoteStagePresentation,
      remoteStageFloatingOpen: stage.stageFloatingOpen,
      remoteStageExpanded: stage.stageExpanded,
      onRemoteStagePresentationChange: stage.handleRemoteStagePresentationChange,
      stageSurfaces: stage.availableStageSurfaces as BotStageSurface[],
      stageSurface: stage.resolvedStageSurface,
      onStageSurfaceChange: stage.stageSurfaceChangeHandler,
      activeTakeover: stage.primaryActiveTakeover,
      pendingTakeoverCount: stage.pendingTakeoverCount,
      currentUserId,
      takeoverBusy: stage.primaryTakeoverBusy,
      onExpandRemoteStage: stage.handleExpandRemoteStage,
      onSaveScreenshot: stage.handleSaveScreenshotClick,
      onCompleteTakeover: stage.handleCompleteTakeover,
      onSkipTakeover: stage.handleSkipTakeover,
      onBotMutated,
      onOpenRun,
    };
  }, [
    agent, bot, canManageAutomation, canManageBot, config, currentUserId,
    followupsState, handleMemoryUpdated, liveStage, machine, memoryDraft,
    memoryEntriesState, memoryState, onBotMutated, onOpenRun, onTabChange, panelTab,
    routinesState, stage.availableStageSurfaces, stage.handleCompleteTakeover,
    stage.handleExpandRemoteStage, stage.handleRemoteStagePresentationChange,
    stage.handleSaveScreenshotClick, stage.handleSkipTakeover, stage.pendingTakeoverCount,
    stage.primaryActiveTakeover, stage.primaryTakeoverBusy, stage.remoteStage,
    stage.remoteStagePresentation, stage.resolvedStageSurface, stage.stageExpanded,
    stage.stageFloatingOpen, stage.stageSurfaceChangeHandler, todosState,
    wakeupsState, watchersState, webhooksState,
  ]);

  return {
    memoryDirty,
    panelProps,
    reloadWakeups: wakeupsState.reload,
  };
}
