import { memo } from "react";

import { BotTakeoverCard } from "@/components/bot/BotTakeoverCard";
import type { BotTakeover } from "@/lib/bot";
import type { Topic } from "@/lib/conversation";
import { defaultTopicBrowserSessionName } from "@/lib/topicStage";

export interface TopicTakeoverCardProps {
  topic: Pick<Topic, "id" | "kind"> | null;
  takeover: BotTakeover;
  currentUserId: string | null;
  canManage: boolean;
  canOpenScreen: boolean;
  busy: boolean;
  onTakeScreen: (takeover: BotTakeover) => Promise<void>;
  onOpenScreen: (takeover: BotTakeover) => void;
  onRelease: (takeover: BotTakeover) => Promise<void>;
  onComplete: (takeover: BotTakeover, note: string) => Promise<void>;
  onSkip: (takeover: BotTakeover, note: string) => Promise<void>;
}

/** Shared BotTakeoverCard wrapper used for both anchored system notes and unanchored tail notices. */
export const TopicTakeoverCardItem = memo(function TopicTakeoverCardItem({
  topic,
  takeover,
  currentUserId,
  canManage,
  canOpenScreen,
  busy,
  onTakeScreen,
  onOpenScreen,
  onRelease,
  onComplete,
  onSkip,
}: TopicTakeoverCardProps) {
  return (
    <BotTakeoverCard
      takeover={takeover}
      currentUserId={currentUserId}
      canManage={canManage}
      canOpenScreen={canOpenScreen}
      defaultSessionName={defaultTopicBrowserSessionName(topic, takeover.agent_id, true)}
      busy={busy}
      onTakeScreen={(tk) => void onTakeScreen(tk)}
      onOpenScreen={onOpenScreen}
      onRelease={(tk) => void onRelease(tk)}
      onComplete={(tk, note) => void onComplete(tk, note)}
      onSkip={(tk, note) => void onSkip(tk, note)}
    />
  );
});
