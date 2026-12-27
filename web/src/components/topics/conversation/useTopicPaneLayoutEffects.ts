import { useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from "react";

import type { Topic } from "@/lib/conversation";
import { RUN_NOTIFICATION_TYPES } from "@/lib/notifications";
import type { WorkProgress } from "@/lib/workQueue";
import { useOptionalNotifications } from "@/providers/notifications";
import { useUnread } from "@/providers/unread";

export interface UseTopicPaneLayoutEffectsParams {
  workspaceId?: string;
  topicId: string | null;
  topic: Topic | null;
  pauseRead: boolean;
  conversationFailureCode?: string;
  workStates: WorkProgress[];
  composerRef: RefObject<HTMLDivElement | null>;
  sidePanelOpen: boolean;
  onReloadMachines?: () => void;
  onConversationLoaded?: (topic: Topic) => void;
  onNotFound?: (topicId: string) => void;
  onSidePanelChange?: (open: boolean) => void;
}

/** Coordinates unread/notification clearing, machine reload signals, composer measurement, and pane lifecycle callbacks. */
export function useTopicPaneLayoutEffects({
  workspaceId,
  topicId,
  topic,
  pauseRead,
  conversationFailureCode,
  workStates,
  composerRef,
  sidePanelOpen,
  onReloadMachines,
  onConversationLoaded,
  onNotFound,
  onSidePanelChange,
}: UseTopicPaneLayoutEffectsParams) {
  const { markRead: markTopicRead } = useUnread();
  const markNotificationsForTopic = useOptionalNotifications()?.markLinkRead;
  const clearedTopicRef = useRef<string | null>(null);
  const [composerHeight, setComposerHeight] = useState(0);

  const waitingSignature = useMemo(
    () =>
      workStates
        .filter((state) => state.phase === "waiting")
        .map((state) => `${state.item.id}:${state.reasonKey}`)
        .join("|"),
    [workStates],
  );

  useEffect(() => {
    if (!waitingSignature) return;
    onReloadMachines?.();
  }, [waitingSignature, onReloadMachines]);

  const openTopicId = topic?.id ?? null;
  const openWatermark = topic?.watermark ?? 0;
  useEffect(() => {
    if (!openTopicId) {
      clearedTopicRef.current = null;
      return;
    }
    if (pauseRead || openTopicId !== topicId || topic?.workspace_id !== workspaceId) return;
    markTopicRead(openTopicId, openWatermark);
    if (clearedTopicRef.current === openTopicId) return;
    clearedTopicRef.current = openTopicId;
    void markNotificationsForTopic?.(`topics/${openTopicId}`, RUN_NOTIFICATION_TYPES);
  }, [openTopicId, openWatermark, markTopicRead, markNotificationsForTopic, pauseRead, topicId, topic?.workspace_id, workspaceId]);

  useEffect(() => {
    if (!topic || topic.id !== topicId || topic.workspace_id !== workspaceId) return;
    onConversationLoaded?.(topic);
  }, [topic, topicId, workspaceId, onConversationLoaded]);

  useEffect(() => {
    if (conversationFailureCode !== "not_found" || !topicId) return;
    onNotFound?.(topicId);
  }, [conversationFailureCode, topicId, onNotFound]);

  useLayoutEffect(() => {
    const node = composerRef.current;
    if (!node) return;
    const measure = () => setComposerHeight(Math.ceil(node.getBoundingClientRect().height));
    measure();
    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    return () => observer.disconnect();
  }, [topic?.id, composerRef]);

  useEffect(() => {
    onSidePanelChange?.(sidePanelOpen);
  }, [onSidePanelChange, sidePanelOpen]);

  return { composerHeight };
}
