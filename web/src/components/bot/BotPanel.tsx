import { memo, useCallback, useMemo } from "react";
import { BotActivityTab } from "@/components/bot/BotActivityTab";
import { BotDesktopTab, type BotStageSurface } from "@/components/bot/BotDesktopTab";
import { BotMemoryTab, isBotMemoryDraftDirty, type BotMemoryDraftSession } from "@/components/bot/BotMemoryTab";
import { BotRoutinesTab } from "@/components/bot/BotRoutinesTab";
import { BotTodosTab } from "@/components/bot/BotTodosTab";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import type { LiveStageController, RemoteStageController } from "@/hooks/useBot";
import type { ClientConfig } from "@/lib/api";
import type {
  BotMemory,
  BotMemoryEntry,
  BotTakeover,
  BotTodo,
  BotView,
  BotWakeup,
  BotWatcher,
  BotWebhook,
} from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import type { DesktopLiveStagePresentation } from "@/lib/desktop";
import type { ApiFailure } from "@/lib/errors";
import { useI18n } from "@/lib/i18n";
import type { Workflow } from "@/lib/workflows";

export type BotPanelTab = "routines" | "todos" | "memory" | "desktop" | "activity";

export interface BotPanelProps {
  tab: BotPanelTab;
  onTabChange: (tab: BotPanelTab) => void;
  config: ClientConfig;
  agent: Agent;
  machine?: Machine;
  bot: BotView;
  canManageAutomation: boolean;
  canManageBot?: boolean;
  routines: Workflow[];
  routinesLoading: boolean;
  routinesFailure: ApiFailure | null;
  onReloadRoutines: () => void;
  watchers?: BotWatcher[];
  watchersLoading?: boolean;
  watchersFailure?: ApiFailure | null;
  onReloadWatchers?: () => void;
  webhooks?: BotWebhook[];
  webhooksLoading?: boolean;
  webhooksFailure?: ApiFailure | null;
  onReloadWebhooks?: () => void;
  wakeups: BotWakeup[];
  wakeupsLoading: boolean;
  wakeupsFailure: ApiFailure | null;
  onReloadWakeups: () => void;
  todos: BotTodo[];
  todosLoading: boolean;
  todosFailure: ApiFailure | null;
  onReloadTodos: () => void;
  followups: BotWakeup[];
  followupsLoading: boolean;
  followupsFailure: ApiFailure | null;
  onReloadFollowups: () => void;
  memory: BotMemory | null;
  memoryLoading: boolean;
  memoryFailure: ApiFailure | null;
  memoryEntries?: BotMemoryEntry[];
  memoryEntriesLoading?: boolean;
  memoryEntriesFailure?: ApiFailure | null;
  memoryDraft?: BotMemoryDraftSession | null;
  onMemoryDraftChange?: (next: BotMemoryDraftSession | null) => void;
  onReloadMemory: () => void;
  onReloadMemoryEntries?: () => void;
  onMemoryUpdated: (next: BotMemory) => void;
  liveStage: LiveStageController;
  remoteStage?: RemoteStageController;
  remoteStagePresentation?: DesktopLiveStagePresentation;
  remoteStageFloatingOpen?: boolean;
  remoteStageExpanded?: boolean;
  onRemoteStagePresentationChange?: (presentation: DesktopLiveStagePresentation) => void;
  stageSurfaces?: BotStageSurface[];
  stageSurface?: BotStageSurface;
  onStageSurfaceChange?: (surface: BotStageSurface) => void;
  activeTakeover?: BotTakeover | null;
  pendingTakeoverCount?: number;
  currentUserId?: string | null;
  takeoverBusy?: boolean;
  onExpandRemoteStage?: () => void;
  onSaveScreenshot?: () => void;
  onCompleteTakeover?: (takeover: BotTakeover, note: string) => void;
  onSkipTakeover?: (takeover: BotTakeover, note: string) => void;
  onBotMutated: () => void;
  onOpenRun?: (runId: string, topicId?: string) => void;
  /** Reserve right padding in the tab strip when rendered inside a Sheet with an overlay close button. */
  insetClose?: boolean;
  className?: string;
}

/**
 * Collapsible right-hand Bot inspector hosting compact tabs for Routines, To-dos, Memory, Desktop, and Activity.
 * Numeric counts appear on a tab only when greater than zero.
 */
export const BotPanel = memo(function BotPanel({
  tab,
  onTabChange,
  config,
  agent,
  machine,
  bot,
  canManageAutomation,
  canManageBot = false,
  routines,
  routinesLoading,
  routinesFailure,
  onReloadRoutines,
  watchers = [],
  watchersLoading = false,
  watchersFailure = null,
  onReloadWatchers,
  webhooks = [],
  webhooksLoading = false,
  webhooksFailure = null,
  onReloadWebhooks,
  wakeups,
  wakeupsLoading,
  wakeupsFailure,
  onReloadWakeups,
  todos,
  todosLoading,
  todosFailure,
  onReloadTodos,
  followups,
  followupsLoading,
  followupsFailure,
  onReloadFollowups,
  memory,
  memoryLoading,
  memoryFailure,
  memoryEntries = [],
  memoryEntriesLoading = false,
  memoryEntriesFailure = null,
  memoryDraft,
  onMemoryDraftChange,
  onReloadMemory,
  onReloadMemoryEntries,
  onMemoryUpdated,
  liveStage,
  remoteStage,
  remoteStagePresentation = "embedded",
  remoteStageFloatingOpen = false,
  remoteStageExpanded = false,
  onRemoteStagePresentationChange,
  stageSurfaces,
  stageSurface,
  onStageSurfaceChange,
  activeTakeover = null,
  pendingTakeoverCount = 0,
  currentUserId = null,
  takeoverBusy = false,
  onExpandRemoteStage,
  onSaveScreenshot,
  onCompleteTakeover,
  onSkipTakeover,
  onBotMutated,
  onOpenRun,
  insetClose = false,
  className,
}: BotPanelProps) {
  const { t } = useI18n();
  const todoTabCount = useMemo(() => {
    const openTodoCount = todos.filter((item) => item.status === "open").length;
    return todosLoading && todos.length === 0
      ? bot.status.open_todo_count + bot.status.pending_followup_count
      : openTodoCount +
          (followupsLoading && followups.length === 0 ? bot.status.pending_followup_count : followups.length);
  }, [bot.status.open_todo_count, bot.status.pending_followup_count, followups, followupsLoading, todos, todosLoading]);

  const routineTabCount = useMemo(
    () =>
      (routinesLoading && routines.length === 0 ? bot.status.routine_count : routines.length) +
      (watchersLoading && watchers.length === 0 ? (bot.status.watcher_count ?? 0) : watchers.length) +
      (webhooksLoading && webhooks.length === 0 ? (bot.status.webhook_count ?? 0) : webhooks.length),
    [
      bot.status.routine_count,
      bot.status.watcher_count,
      bot.status.webhook_count,
      routines.length,
      routinesLoading,
      watchers.length,
      watchersLoading,
      webhooks.length,
      webhooksLoading,
    ],
  );

  const desktopTabCount = liveStage.supported ? (liveStage.status?.sessionCount ?? 0) : pendingTakeoverCount;
  const desktopAlert = Boolean(
    pendingTakeoverCount > 0 || remoteStage?.youAreController || remoteStage?.controller,
  );
  const memoryDirty = isBotMemoryDraftDirty(memoryDraft ?? null, agent.id);
  const memoryTabCount = useMemo(() => {
    const activeMemoryEntryCount = memoryEntries.filter((item) => item.status === "active").length;
    return memoryEntriesLoading && memoryEntries.length === 0
      ? (bot.status.memory_entry_count ?? 0)
      : activeMemoryEntryCount;
  }, [bot.status.memory_entry_count, memoryEntries, memoryEntriesLoading]);

  const handleTabChange = useCallback((value: string) => onTabChange(value as BotPanelTab), [onTabChange]);
  const handleMemoryUpdated = useCallback(
    (next: BotMemory) => {
      onMemoryUpdated(next);
      onBotMutated();
    },
    [onBotMutated, onMemoryUpdated],
  );
  const handleActivityOpenRun = useCallback(
    (run: { id: string; topic_id?: string }) => onOpenRun?.(run.id, run.topic_id),
    [onOpenRun],
  );

  return (
    <Tabs
      value={tab}
      onValueChange={handleTabChange}
      className={cn("flex h-full min-h-0 flex-col bg-surface-2/60", className)}
    >
      <TabsList
        aria-label={t("bot.workbench.tabs")}
        className={cn(
          "flex-none gap-0.5 border-b border-line-soft bg-surface px-2",
          insetClose
            ? "min-h-[54px] items-stretch pr-12 pt-[var(--safe-top)]"
            : "h-[54px] items-stretch",
        )}
      >
        <TabHeader value="routines" label={t("bot.workbench.tab.routines")} count={routineTabCount} />
        <TabHeader value="todos" label={t("bot.workbench.tab.todos")} count={todoTabCount} />
        <TabHeader value="memory" label={t("bot.workbench.tab.memory")} count={memoryTabCount} dirty={memoryDirty} />
        <TabHeader
          value="desktop"
          label={t("bot.workbench.tab.desktop")}
          count={desktopTabCount}
          dirty={desktopTabCount === 0 && desktopAlert}
        />
        <TabHeader
          value="activity"
          label={t("bot.workbench.tab.activity")}
          count={0}
          dirty={Boolean(bot.status.active_run_id)}
        />
      </TabsList>

      <div className="min-h-0 flex-1 overflow-y-auto overscroll-contain p-3.5 pb-[calc(1rem+var(--safe-bottom))]">
        <TabsContent value="routines" className="m-0">
          <BotRoutinesTab
            config={config}
            agent={agent}
            homeTopicId={bot.home_topic_id}
            canManageAutomation={canManageAutomation}
            canManageBot={canManageBot}
            routines={routines}
            routinesLoading={routinesLoading}
            routinesFailure={routinesFailure}
            onReloadRoutines={onReloadRoutines}
            watchers={watchers}
            watchersLoading={watchersLoading}
            watchersFailure={watchersFailure}
            onReloadWatchers={onReloadWatchers}
            webhooks={webhooks}
            webhooksLoading={webhooksLoading}
            webhooksFailure={webhooksFailure}
            onReloadWebhooks={onReloadWebhooks}
            wakeups={wakeups}
            wakeupsLoading={wakeupsLoading}
            wakeupsFailure={wakeupsFailure}
            onReloadWakeups={onReloadWakeups}
            onMutated={onBotMutated}
            onOpenRun={onOpenRun}
          />
        </TabsContent>

        <TabsContent value="todos" className="m-0">
          <BotTodosTab
            config={config}
            agentId={agent.id}
            todos={todos}
            todosLoading={todosLoading}
            todosFailure={todosFailure}
            onReloadTodos={onReloadTodos}
            followups={followups}
            followupsLoading={followupsLoading}
            followupsFailure={followupsFailure}
            onReloadFollowups={onReloadFollowups}
            onMutated={onBotMutated}
          />
        </TabsContent>

        <TabsContent value="memory" className="m-0">
          <BotMemoryTab
            config={config}
            agentId={agent.id}
            memory={memory}
            loading={memoryLoading}
            failure={memoryFailure}
            entries={memoryEntries}
            entriesLoading={memoryEntriesLoading}
            entriesFailure={memoryEntriesFailure}
            draftSession={memoryDraft}
            onDraftSessionChange={onMemoryDraftChange}
            onReload={onReloadMemory}
            onReloadEntries={onReloadMemoryEntries}
            onUpdated={handleMemoryUpdated}
            onMutated={onBotMutated}
          />
        </TabsContent>

        <TabsContent value="desktop" className="m-0">
          <BotDesktopTab
            agent={agent}
            machine={machine}
            status={bot.status}
            liveStage={liveStage}
            remoteStage={remoteStage}
            remoteStagePresentation={remoteStagePresentation}
            remoteStageFloatingOpen={remoteStageFloatingOpen}
            remoteStageExpanded={remoteStageExpanded}
            onRemoteStagePresentationChange={onRemoteStagePresentationChange}
            stageSurfaces={stageSurfaces}
            stageSurface={stageSurface}
            onStageSurfaceChange={onStageSurfaceChange}
            activeTakeover={activeTakeover}
            currentUserId={currentUserId}
            canManage={canManageBot}
            takeoverBusy={takeoverBusy}
            onExpandRemoteStage={onExpandRemoteStage}
            onSaveScreenshot={onSaveScreenshot}
            onCompleteTakeover={onCompleteTakeover}
            onSkipTakeover={onSkipTakeover}
            onOpenRun={onOpenRun}
            config={config}
            onBotMutated={onBotMutated}
          />
        </TabsContent>

        <TabsContent value="activity" className="m-0">
          <BotActivityTab
            config={config}
            agentId={agent.id}
            onOpenRun={handleActivityOpenRun}
            onMutated={onBotMutated}
          />
        </TabsContent>
      </div>
    </Tabs>
  );
});

function TabHeader({ value, label, count, dirty = false }: { value: BotPanelTab; label: string; count: number; dirty?: boolean }) {
  return (
    <TabsTrigger value={value} className="min-w-0 flex-1 justify-center gap-1 whitespace-nowrap px-1.5 py-2.5 text-small">
      <span>{label}</span>
      {count > 0 ? (
        <span className="rounded-pill bg-surface-3 px-1.5 py-0.2 font-mono text-[10px] leading-4 text-ink-2 tabular-nums">
          {count}
        </span>
      ) : null}
      {dirty ? <span className="size-1.5 rounded-full bg-terra" aria-hidden="true" /> : null}
    </TabsTrigger>
  );
}
