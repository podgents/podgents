import { useCallback, useMemo, useState } from "react";

import type { TopicStageAgentOption } from "@/components/topics/TopicStagePanel";
import { useToast } from "@/components/ui/toast";
import type { useTopicTakeovers } from "@/hooks/useBot";
import type { useConversation } from "@/hooks/useConversation";
import type { useTopicRemoteStage } from "@/hooks/useTopicStage";
import type { ClientConfig } from "@/lib/api";
import {
  completeBotTakeover,
  isVirtualDesktopStageSession,
  releaseBotTakeover,
  skipBotTakeover,
  startBotTakeover,
  type BotTakeover,
} from "@/lib/bot";
import type { Message, Topic } from "@/lib/conversation";
import type { DesktopLiveStageBridge } from "@/lib/desktop";
import { useI18n } from "@/lib/i18n";
import { defaultTopicBrowserSessionName } from "@/lib/topicStage";
import { localizeTopicFailure } from "../topicMutations";

export interface UseTopicTakeoverActionsParams {
  config: ClientConfig;
  topic: Topic | null;
  messages: Message[];
  conversationActions: ReturnType<typeof useConversation>["actions"];
  topicTakeoversState: ReturnType<typeof useTopicTakeovers>;
  activeTakeovers: BotTakeover[];
  stageAgents: TopicStageAgentOption[];
  useNativeFloatingStage: boolean;
  desktopBridge: DesktopLiveStageBridge | null;
  remoteStage: ReturnType<typeof useTopicRemoteStage>;
  setTakeoverTarget: React.Dispatch<React.SetStateAction<{ takeoverId: string; sessionName: string } | null>>;
  openTakeoverInTopicStage: (takeover: BotTakeover) => string;
  onTopicMutated?: () => void;
}

/** Handles Bot takeover screen control, release, completion, skip, and unanchored card tracking. */
export function useTopicTakeoverActions({
  config,
  topic,
  messages,
  conversationActions,
  topicTakeoversState,
  activeTakeovers,
  stageAgents,
  useNativeFloatingStage,
  desktopBridge,
  remoteStage,
  setTakeoverTarget,
  openTakeoverInTopicStage,
  onTopicMutated,
}: UseTopicTakeoverActionsParams) {
  const { t } = useI18n();
  const { toast } = useToast();
  const [takeoverBusyId, setTakeoverBusyId] = useState<string | null>(null);
  const workspaceId = config.workspaceId ?? "";

  const resetForTopic = useCallback(() => {
    setTakeoverBusyId(null);
  }, []);

  const replaceTopicTakeover = useCallback(
    (updated: BotTakeover) => {
      topicTakeoversState.setData((prev) => {
        if (!prev) return [updated];
        const exists = prev.some((item) => item.id === updated.id);
        return exists ? prev.map((item) => (item.id === updated.id ? updated : item)) : [updated, ...prev];
      });
    },
    [topicTakeoversState],
  );

  const canOpenTakeoverScreen = useCallback(
    (takeover: BotTakeover) => stageAgents.some((item) => item.id === takeover.agent_id),
    [stageAgents],
  );

  const handleOpenTakeoverScreen = useCallback(
    (takeover: BotTakeover) => {
      openTakeoverInTopicStage(takeover);
    },
    [openTakeoverInTopicStage],
  );

  const handleTakeTakeoverScreen = useCallback(
    async (takeover: BotTakeover) => {
      if (!workspaceId) return;
      const requested = takeover.session_name?.trim() || defaultTopicBrowserSessionName(topic, takeover.agent_id, true);
      const useLocalNative = useNativeFloatingStage && Boolean(desktopBridge) && !isVirtualDesktopStageSession(requested);
      if (useLocalNative && desktopBridge) {
        setTakeoverBusyId(takeover.id);
        try {
          const updated = await startBotTakeover(config, workspaceId, takeover.agent_id, takeover.id);
          replaceTopicTakeover(updated);
          await desktopBridge.open("expanded");
        } catch (error) {
          toast({ message: localizeTopicFailure(error, t, "error.conflict"), tone: "error" });
          topicTakeoversState.reload();
        } finally {
          setTakeoverBusyId(null);
        }
        return;
      }
      const nextSession = openTakeoverInTopicStage(takeover);
      const targetStageAgent = stageAgents.find((item) => item.id === takeover.agent_id);
      if (targetStageAgent && targetStageAgent.machineState !== "offline") {
        remoteStage.acquireControl(takeover.id, nextSession, takeover.agent_id);
      }
    },
    [
      workspaceId,
      topic,
      useNativeFloatingStage,
      desktopBridge,
      config,
      replaceTopicTakeover,
      toast,
      t,
      topicTakeoversState,
      openTakeoverInTopicStage,
      stageAgents,
      remoteStage.acquireControl,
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
        const updated = await releaseBotTakeover(config, workspaceId, takeover.agent_id, takeover.id);
        replaceTopicTakeover(updated);
        setTakeoverTarget((prev) => (prev?.takeoverId === takeover.id ? null : prev));
        toast({ message: t("bot.takeover.releasedToast") });
      } catch (error) {
        toast({ message: localizeTopicFailure(error, t, "error.conflict"), tone: "error" });
        topicTakeoversState.reload();
      } finally {
        setTakeoverBusyId(null);
      }
    },
    [
      workspaceId,
      remoteStage.youAreController,
      remoteStage.releaseControl,
      config,
      replaceTopicTakeover,
      setTakeoverTarget,
      toast,
      t,
      topicTakeoversState,
    ],
  );

  const handleCompleteTakeover = useCallback(
    async (takeover: BotTakeover, note: string) => {
      if (!workspaceId) return;
      setTakeoverBusyId(takeover.id);
      try {
        const updated = await completeBotTakeover(
          config,
          workspaceId,
          takeover.agent_id,
          takeover.id,
          note ? { note } : undefined,
        );
        replaceTopicTakeover(updated);
        setTakeoverTarget((prev) => (prev?.takeoverId === takeover.id ? null : prev));
        void conversationActions.sync("delta");
        onTopicMutated?.();
        toast({ message: t("bot.takeover.completedToast") });
      } catch (error) {
        toast({ message: localizeTopicFailure(error, t, "error.conflict"), tone: "error" });
        topicTakeoversState.reload();
      } finally {
        setTakeoverBusyId(null);
      }
    },
    [workspaceId, config, replaceTopicTakeover, setTakeoverTarget, conversationActions, onTopicMutated, toast, t, topicTakeoversState],
  );

  const handleSkipTakeover = useCallback(
    async (takeover: BotTakeover, note: string) => {
      if (!workspaceId) return;
      setTakeoverBusyId(takeover.id);
      try {
        const updated = await skipBotTakeover(
          config,
          workspaceId,
          takeover.agent_id,
          takeover.id,
          note ? { note } : undefined,
        );
        replaceTopicTakeover(updated);
        setTakeoverTarget((prev) => (prev?.takeoverId === takeover.id ? null : prev));
        void conversationActions.sync("delta");
        onTopicMutated?.();
        toast({ message: t("bot.takeover.skippedToast") });
      } catch (error) {
        toast({ message: localizeTopicFailure(error, t, "error.conflict"), tone: "error" });
        topicTakeoversState.reload();
      } finally {
        setTakeoverBusyId(null);
      }
    },
    [workspaceId, config, replaceTopicTakeover, setTakeoverTarget, conversationActions, onTopicMutated, toast, t, topicTakeoversState],
  );

  const anchoredTakeoverIds = useMemo(() => {
    const ids = new Set<string>();
    for (const message of messages) {
      const meta = (message.meta ?? {}) as Record<string, unknown>;
      if (meta["type"] === "bot_takeover" && typeof meta["takeover_id"] === "string") {
        ids.add(meta["takeover_id"]);
      }
    }
    return ids;
  }, [messages]);

  const unanchoredActiveTakeovers = useMemo(
    () => activeTakeovers.filter((item) => !anchoredTakeoverIds.has(item.id)),
    [activeTakeovers, anchoredTakeoverIds],
  );

  return {
    takeoverBusyId,
    canOpenTakeoverScreen,
    unanchoredActiveTakeovers,
    resetForTopic,
    handleOpenTakeoverScreen,
    handleTakeTakeoverScreen,
    handleReleaseTakeover,
    handleCompleteTakeover,
    handleSkipTakeover,
  };
}
