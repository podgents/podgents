/**
 * Real-time hooks for Bot configuration, derived status, memory, Open Work todos,
 * delayed follow-ups, wakeup history, bound routines, and Live Stage controls.
 */

export type { BotStreamSource, LiveResourceState } from "./bot/liveResource";
export {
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
  useTopicTakeovers,
} from "./bot/useBotResources";
export {
  useRemoteStage,
  type RemoteStageController,
  type UseRemoteStageOptions,
} from "./bot/useRemoteStage";
export { useLiveStage, type LiveStageController } from "./bot/useLiveStage";
