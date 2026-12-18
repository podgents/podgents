export { defaultIsPidAlive, formatBrowserTitle, resolveAgentBrowserRunDir } from "./stage-watcher/fs-utils";
export { readSnapshotRefmapMeta } from "./stage-watcher/refmap";
export { StageWatcher } from "./stage-watcher/watcher";
export type {
  BrowserStageSession,
  DesktopMetadataHint,
  DesktopStageSession,
  StageActionEntry,
  StageSession,
  StageSessionKind,
  StageSessionProvenance,
  StageSnapshot,
  StageVirtualCursor,
  StageWatcherOptions,
  VirtualDesktopStageSession,
} from "./stage-watcher/types";
