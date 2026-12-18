import { memo } from "react";

import { BotTakeoverCard } from "@/components/bot/BotTakeoverCard";
import type { BotTakeover } from "@/lib/bot";
import { botBrowserSessionName } from "@/lib/topicStage";

export interface TopicTakeoverCardProps {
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
      defaultSessionName={botBrowserSessionName(takeover.agent_id)}
      busy={busy}
      onTakeScreen={(tk) => void onTakeScreen(tk)}
      onOpenScreen={onOpenScreen}
      onRelease={(tk) => void onRelease(tk)}
      onComplete={(tk, note) => void onComplete(tk, note)}
      onSkip={(tk, note) => void onSkip(tk, note)}
    />
  );
});
