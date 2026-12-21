import { supportsAgentCursor } from "../agent-cursor";
import type { ForegroundStageState } from "../foreground-gate";
import type { StagePresentation } from "../lib/store";
import type { StageSession, StageSessionKind, StageSnapshot } from "../stage-watcher";
import type { DesktopLiveStageStatus, StageMode, StageSessionSummary } from "./types";

export interface StageStatusInput {
  enabled: boolean;
  mode: StageMode;
  presentation: StagePresentation;
  platform: NodeJS.Platform;
  snapshot: StageSnapshot;
  selectedSession: StageSession | null;
  foreground: ForegroundStageState | null;
  desktopCursorOverlay: boolean;
  foregroundApprovalRequired: boolean;
}

/** Projects watcher and foreground state into the public shell status payload. */
export function buildDesktopLiveStageStatus(input: StageStatusInput): DesktopLiveStageStatus {
  const activeSessions = input.snapshot.sessions.filter((item) => item.active);
  const selectedActive = input.selectedSession?.active ? input.selectedSession : (activeSessions[0] ?? null);
  const sessions: StageSessionSummary[] = input.snapshot.sessions.map((item) => ({
    id: item.id,
    kind: item.kind,
    title: item.title,
    ...(item.kind === "browser" ? { sessionName: item.sessionName, url: item.url } : {}),
    ...(item.kind === "desktop"
      ? {
          appName: item.appName,
          windowTitle: item.windowTitle,
          lastCommand: item.lastCommand,
          status: item.status,
          recentActions: item.recentActions.map((entry) => entry.command),
        }
      : {}),
    ...(item.topicId ? { topicId: item.topicId } : {}),
    ...(item.topicTitle ? { topicTitle: item.topicTitle } : {}),
    ...(item.agentId ? { agentId: item.agentId } : {}),
    ...(item.agentName ? { agentName: item.agentName } : {}),
    active: item.active,
    updatedAt: item.updatedAt,
  }));

  const fgActive =
    input.foreground?.kind === "pending" || input.foreground?.kind === "active" ? input.foreground : null;
  const activeTitle = fgActive ? fgActive.appName : selectedActive?.title;
  const activeKind: StageSessionKind | undefined = selectedActive?.kind ?? (fgActive ? "desktop" : undefined);
  const activeTopicId = fgActive?.topicId || selectedActive?.topicId;
  const activeTopicTitle = fgActive?.topicTitle || selectedActive?.topicTitle;
  const activeAgentId = fgActive?.agentId || selectedActive?.agentId;
  const activeAgentName = fgActive?.agentName || selectedActive?.agentName;

  return {
    enabled: input.enabled,
    visible: input.mode !== "hidden",
    mode: input.mode,
    presentation: input.presentation,
    sessionCount: activeSessions.length,
    ...(activeTitle ? { activeSessionTitle: activeTitle } : {}),
    ...(activeKind ? { activeSessionKind: activeKind } : {}),
    ...(activeTopicId ? { activeSessionTopicId: activeTopicId } : {}),
    ...(activeTopicTitle ? { activeSessionTopicTitle: activeTopicTitle } : {}),
    ...(activeAgentId ? { activeSessionAgentId: activeAgentId } : {}),
    ...(activeAgentName ? { activeSessionAgentName: activeAgentName } : {}),
    foregroundPending: input.foreground?.kind === "pending",
    foregroundActive: input.foreground?.kind === "active",
    foreground: input.foreground,
    sessions,
    desktopCursorOverlay: input.desktopCursorOverlay,
    supportsDesktopCursorOverlay: supportsAgentCursor(input.platform),
    foregroundApprovalRequired: input.foregroundApprovalRequired,
  };
}

/** Chooses the session ID that should remain selected after a snapshot update. */
export function resolveSelectedSessionId(currentSelectedId: string | null, snapshot: StageSnapshot): string | null {
  const currentSelected = currentSelectedId
    ? snapshot.sessions.find((item) => item.id === currentSelectedId)
    : undefined;
  if (!currentSelected || (!currentSelected.active && snapshot.hasActiveSessions)) {
    return snapshot.sessions.find((item) => item.active)?.id ?? snapshot.sessions[0]?.id ?? null;
  }
  return currentSelectedId;
}

export type ForegroundStageAction =
  | { kind: "open_mini"; markOpenedForForeground: boolean }
  | { kind: "refresh_render"; scheduleAutoHide: boolean }
  | { kind: "push_render" }
  | { kind: "hide" }
  | { kind: "noop" };

/** Computes how the floating stage window should react to a foreground gate state change. */
export function decideForegroundStageAction(params: {
  next: ForegroundStageState | null;
  presentation: StagePresentation;
  mode: StageMode;
  enabled: boolean;
  openedForForeground: boolean;
  hasActiveSessions: boolean;
  interacting: boolean;
}): { clearAutoHide: boolean; nextOpenedForForeground: boolean; action: ForegroundStageAction } {
  const { next, presentation, mode, enabled, openedForForeground, hasActiveSessions, interacting } = params;

  if (next?.kind === "pending") {
    if (presentation === "floating") {
      if (mode === "hidden") {
        return {
          clearAutoHide: true,
          nextOpenedForForeground: !enabled,
          action: { kind: "open_mini", markOpenedForForeground: !enabled },
        };
      }
      if (mode === "collapsed") {
        return {
          clearAutoHide: true,
          nextOpenedForForeground: openedForForeground,
          action: { kind: "open_mini", markOpenedForForeground: openedForForeground },
        };
      }
      return {
        clearAutoHide: true,
        nextOpenedForForeground: openedForForeground,
        action: { kind: "refresh_render", scheduleAutoHide: false },
      };
    }
    return {
      clearAutoHide: true,
      nextOpenedForForeground: openedForForeground,
      action: mode !== "hidden" ? { kind: "refresh_render", scheduleAutoHide: false } : { kind: "noop" },
    };
  }

  if (next?.kind === "active") {
    if (presentation === "floating" && mode === "hidden" && (enabled || openedForForeground)) {
      return {
        clearAutoHide: true,
        nextOpenedForForeground: openedForForeground,
        action: { kind: "open_mini", markOpenedForForeground: openedForForeground },
      };
    }
    return {
      clearAutoHide: true,
      nextOpenedForForeground: openedForForeground,
      action: mode !== "hidden" ? { kind: "refresh_render", scheduleAutoHide: false } : { kind: "noop" },
    };
  }

  if (next?.kind === "notice") {
    return {
      clearAutoHide: false,
      nextOpenedForForeground: openedForForeground,
      action: mode !== "hidden" ? { kind: "push_render" } : { kind: "noop" },
    };
  }

  if (openedForForeground && !enabled && !hasActiveSessions && mode === "mini" && !interacting) {
    return { clearAutoHide: false, nextOpenedForForeground: false, action: { kind: "hide" } };
  }

  return {
    clearAutoHide: false,
    nextOpenedForForeground: false,
    action: mode !== "hidden" ? { kind: "refresh_render", scheduleAutoHide: !hasActiveSessions } : { kind: "noop" },
  };
}
