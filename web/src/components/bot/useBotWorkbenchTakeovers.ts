import { useCallback, useMemo, useState } from "react";

import {
  filterActiveTakeovers,
  indexTakeovers,
  selectPrimaryActiveTakeover,
  upsertTakeover,
  type StageTarget,
} from "@/components/bot/botWorkbenchStageModel";
import { useToast } from "@/components/ui/toast";
import type { LiveResourceState } from "@/hooks/useBot";
import type { ClientConfig } from "@/lib/api";
import { completeBotTakeover, releaseBotTakeover, skipBotTakeover, type BotTakeover, type BotView } from "@/lib/bot";
import { useI18n } from "@/lib/i18n";

const EMPTY_TAKEOVERS: BotTakeover[] = [];

export interface UseBotWorkbenchTakeoversOptions {
  config: ClientConfig;
  workspaceId: string;
  agentId: string;
  bot: BotView | null;
  takeoversState: LiveResourceState<BotTakeover[]>;
  stageTarget: StageTarget | null;
  setStageTarget: React.Dispatch<React.SetStateAction<StageTarget | null>>;
  reloadBot: () => void;
  reloadWakeups: () => void;
  syncConversationDelta: () => void;
  localizeFailure: (error: unknown, fallbackKey?: string) => string;
  isController: () => boolean;
  releaseRemoteControl: () => void;
}

/** Manages takeover lookups, pending counts, and release/complete/skip mutations for the workbench. */
export function useBotWorkbenchTakeovers({
  config,
  workspaceId,
  agentId,
  bot,
  takeoversState,
  stageTarget,
  setStageTarget,
  reloadBot,
  reloadWakeups,
  syncConversationDelta,
  localizeFailure,
  isController,
  releaseRemoteControl,
}: UseBotWorkbenchTakeoversOptions) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [takeoverBusyId, setTakeoverBusyId] = useState<string | null>(null);

  const takeovers = takeoversState.data ?? EMPTY_TAKEOVERS;
  const setTakeoversData = takeoversState.setData;
  const reloadTakeovers = takeoversState.reload;

  const takeoverById = useMemo(() => indexTakeovers(takeovers), [takeovers]);
  const activeTakeovers = useMemo(() => filterActiveTakeovers(takeovers), [takeovers]);
  const primaryActiveTakeover = useMemo(
    () => selectPrimaryActiveTakeover(activeTakeovers, takeoverById, stageTarget?.takeoverId),
    [activeTakeovers, stageTarget?.takeoverId, takeoverById],
  );
  const pendingTakeoverCount =
    takeoversState.loading && takeovers.length === 0
      ? (bot?.status.pending_takeover_count ?? 0)
      : activeTakeovers.length;

  const activeStageTarget = useMemo(() => {
    if (!stageTarget) return null;
    if (stageTarget.takeoverId) {
      const targeted = takeoverById.get(stageTarget.takeoverId);
      if (targeted && targeted.status !== "pending" && targeted.status !== "in_control") return null;
    }
    return stageTarget;
  }, [stageTarget, takeoverById]);

  const replaceTakeover = useCallback(
    (updated: BotTakeover) => setTakeoversData((prev) => upsertTakeover(prev, updated)),
    [setTakeoversData],
  );

  const mutateTakeover = useCallback(
    async (
      takeover: BotTakeover,
      toastKey: string,
      task: () => Promise<BotTakeover>,
      refreshActivity: boolean,
    ) => {
      if (!workspaceId) return;
      setTakeoverBusyId(takeover.id);
      try {
        const updated = await task();
        replaceTakeover(updated);
        setStageTarget((prev) => (prev?.takeoverId === takeover.id ? null : prev));
        reloadBot();
        if (refreshActivity) {
          reloadWakeups();
          syncConversationDelta();
        }
        toast({ message: t(toastKey) });
      } catch (error) {
        toast({ message: localizeFailure(error), tone: "error" });
        reloadTakeovers();
      } finally {
        setTakeoverBusyId(null);
      }
    },
    [
      localizeFailure,
      reloadBot,
      reloadTakeovers,
      reloadWakeups,
      replaceTakeover,
      setStageTarget,
      syncConversationDelta,
      t,
      toast,
      workspaceId,
    ],
  );

  const handleReleaseTakeover = useCallback(
    (takeover: BotTakeover) =>
      void mutateTakeover(
        takeover,
        "bot.takeover.releasedToast",
        async () => {
          if (isController()) releaseRemoteControl();
          return releaseBotTakeover(config, workspaceId, agentId, takeover.id);
        },
        false,
      ),
    [agentId, config, isController, mutateTakeover, releaseRemoteControl, workspaceId],
  );

  const handleCompleteTakeover = useCallback(
    (takeover: BotTakeover, note: string) =>
      void mutateTakeover(
        takeover,
        "bot.takeover.completedToast",
        () => completeBotTakeover(config, workspaceId, agentId, takeover.id, note ? { note } : undefined),
        true,
      ),
    [agentId, config, mutateTakeover, workspaceId],
  );

  const handleSkipTakeover = useCallback(
    (takeover: BotTakeover, note: string) =>
      void mutateTakeover(
        takeover,
        "bot.takeover.skippedToast",
        () => skipBotTakeover(config, workspaceId, agentId, takeover.id, note ? { note } : undefined),
        true,
      ),
    [agentId, config, mutateTakeover, workspaceId],
  );

  return {
    takeoverBusyId,
    takeoverById,
    activeTakeovers,
    primaryActiveTakeover,
    pendingTakeoverCount,
    activeStageTarget,
    reloadTakeovers,
    handleReleaseTakeover,
    handleCompleteTakeover,
    handleSkipTakeover,
  };
}
