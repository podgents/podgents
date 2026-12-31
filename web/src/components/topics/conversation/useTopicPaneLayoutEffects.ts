import { useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from "react";

import type { Topic } from "@/lib/conversation";
import { RUN_NOTIFICATION_TYPES } from "@/lib/notifications";
import type { WorkProgress } from "@/lib/workQueue";
import { useOptionalNotifications } from "@/providers/notifications";

const floatingComposerClearances = new Map<symbol, number>();

function syncFloatingComposerVar() {
  if (typeof document === "undefined") return;
  let maxClearance = 0;
  for (const clearance of floatingComposerClearances.values()) {
    if (clearance > maxClearance) maxClearance = clearance;
  }
  if (maxClearance > 0) {
    document.documentElement.style.setProperty("--floating-composer-h", `${maxClearance}px`);
  } else {
    document.documentElement.style.removeProperty("--floating-composer-h");
  }
}

/** Measures a floating composer container and exposes its viewport bottom clearance for global overlays. */
export function useFloatingComposerHeight(composerRef: RefObject<HTMLDivElement | null>, key?: string | null): number {
  const [composerHeight, setComposerHeight] = useState(0);

  useLayoutEffect(() => {
    const node = composerRef.current;
    if (!node) {
      setComposerHeight(0);
      return;
    }
    const token = Symbol();
    const measure = () => {
      const rect = node.getBoundingClientRect();
      const height = Math.ceil(rect.height);
      const clearance =
        height > 0 && typeof window !== "undefined" && window.innerHeight > 0 && rect.top >= 0 && rect.top < window.innerHeight
          ? Math.max(height, Math.ceil(window.innerHeight - rect.top))
          : height;
      setComposerHeight(height);
      floatingComposerClearances.set(token, clearance);
      syncFloatingComposerVar();
    };
    measure();
    const observer = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
    observer?.observe(node);
    return () => {
      observer?.disconnect();
      floatingComposerClearances.delete(token);
      syncFloatingComposerVar();
    };
  }, [key, composerRef]);

  return composerHeight;
}

export interface UseTopicPaneLayoutEffectsParams {
  workspaceId?: string;
  topicId: string | null;
  topic: Topic | null;
  conversationFailureCode?: string;
  workStates: WorkProgress[];
  composerRef: RefObject<HTMLDivElement | null>;
  sidePanelOpen: boolean;
  onReloadMachines?: () => void;
  onConversationLoaded?: (topic: Topic) => void;
  onNotFound?: (topicId: string) => void;
  onSidePanelChange?: (open: boolean) => void;
}

/** Coordinates foreground notification clearing, machine reload signals, composer measurement, and pane lifecycle callbacks. */
export function useTopicPaneLayoutEffects({
  workspaceId,
  topicId,
  topic,
  conversationFailureCode,
  workStates,
  composerRef,
  sidePanelOpen,
  onReloadMachines,
  onConversationLoaded,
  onNotFound,
  onSidePanelChange,
}: UseTopicPaneLayoutEffectsParams) {
  const markNotificationsForTopic = useOptionalNotifications()?.markLinkRead;
  const clearedTopicRef = useRef<string | null>(null);
  const composerHeight = useFloatingComposerHeight(composerRef, topic?.id);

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
  useEffect(() => {
    if (!openTopicId) {
      clearedTopicRef.current = null;
      return;
    }
    if (openTopicId !== topicId || topic?.workspace_id !== workspaceId) return;
    const clearIfVisible = () => {
      if (typeof document !== "undefined" && document.visibilityState !== "visible") return;
      if (clearedTopicRef.current === openTopicId) return;
      clearedTopicRef.current = openTopicId;
      void markNotificationsForTopic?.(`topics/${openTopicId}`, RUN_NOTIFICATION_TYPES);
    };
    clearIfVisible();
    document.addEventListener("visibilitychange", clearIfVisible);
    return () => document.removeEventListener("visibilitychange", clearIfVisible);
  }, [openTopicId, topicId, topic?.workspace_id, workspaceId, markNotificationsForTopic]);

  useEffect(() => {
    if (!topic || topic.id !== topicId || topic.workspace_id !== workspaceId) return;
    onConversationLoaded?.(topic);
  }, [topic, topicId, workspaceId, onConversationLoaded]);

  useEffect(() => {
    if (conversationFailureCode !== "not_found" || !topicId) return;
    onNotFound?.(topicId);
  }, [conversationFailureCode, topicId, onNotFound]);

  useEffect(() => {
    onSidePanelChange?.(sidePanelOpen);
  }, [onSidePanelChange, sidePanelOpen]);

  return { composerHeight };
}
