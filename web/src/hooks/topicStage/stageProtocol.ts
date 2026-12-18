import { isVirtualDesktopStageSession, type BotStageFrame } from "@/lib/bot";

export const PREVIEW_STREAM_CFG = { max_fps: 4, max_width: 800, quality: 72 };
export const EXPANDED_STREAM_CFG = { max_fps: 10, max_width: 1280, quality: 82 };

/** Parses a WebSocket stage `frame` message payload into a normalized `BotStageFrame`. */
export function parseStageFrame(msg: Record<string, unknown>): BotStageFrame | null {
  if (typeof msg.data !== "string") return null;
  return {
    seq: typeof msg.seq === "number" ? msg.seq : 0,
    data: msg.data,
    content_type: typeof msg.content_type === "string" ? msg.content_type : "image/jpeg",
    width: typeof msg.width === "number" ? msg.width : 1280,
    height: typeof msg.height === "number" ? msg.height : 720,
    url: typeof msg.url === "string" ? msg.url : undefined,
    title: typeof msg.title === "string" ? msg.title : undefined,
    source: msg.source === "screenshot" ? "screenshot" : "stream",
    captured_at: typeof msg.captured_at === "string" ? msg.captured_at : new Date().toISOString(),
  };
}

/** Checks whether a requested stage session matches the currently connected session. */
export function isMatchingStageSession(
  requestedSession: string | undefined,
  connectedSession: string | null,
  fallbackSession?: string,
): boolean {
  if (!requestedSession) return true;
  if (requestedSession === connectedSession) return true;
  if (fallbackSession && requestedSession === fallbackSession) return true;
  return Boolean(
    connectedSession &&
      isVirtualDesktopStageSession(requestedSession) &&
      isVirtualDesktopStageSession(connectedSession),
  );
}
