import type { BotStageSurface } from "@/components/bot/BotDesktopTab";
import {
  HOST_DESKTOP_STAGE_SESSION,
  VIRTUAL_DESKTOP_STAGE_SESSION,
  isHostDesktopStageSession,
  isVirtualDesktopStageSession,
  supportsHostDesktopSurface,
  type BotTakeover,
  type BotView,
} from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import { errorReasonKey } from "@/lib/messages";
import { isBotRemoteVirtualDesktopMode } from "@/lib/vdesktop";

export interface StageTarget {
  sessionName: string;
  takeoverId?: string;
}

export function indexTakeovers(takeovers: BotTakeover[]): Map<string, BotTakeover> {
  const map = new Map<string, BotTakeover>();
  for (const item of takeovers) map.set(item.id, item);
  return map;
}

export function filterActiveTakeovers(takeovers: BotTakeover[]): BotTakeover[] {
  return takeovers.filter((item) => item.status === "pending" || item.status === "in_control");
}

export function selectPrimaryActiveTakeover(
  activeTakeovers: BotTakeover[],
  takeoverById: Map<string, BotTakeover>,
  targetTakeoverId?: string,
): BotTakeover | null {
  if (targetTakeoverId) {
    const targeted = takeoverById.get(targetTakeoverId);
    if (targeted && (targeted.status === "pending" || targeted.status === "in_control")) {
      return targeted;
    }
  }
  return activeTakeovers.find((item) => item.status === "in_control") ?? activeTakeovers[0] ?? null;
}

export function stageControlErrorMessageKey(reason: string): string {
  return (
    errorReasonKey("conflict", reason) ??
    errorReasonKey("precondition_failed", reason) ??
    errorReasonKey("forbidden", reason) ??
    "error.conflict"
  );
}

export function upsertTakeover(prev: BotTakeover[] | null, updated: BotTakeover): BotTakeover[] {
  if (!prev) return [updated];
  const exists = prev.some((item) => item.id === updated.id);
  return exists ? prev.map((item) => (item.id === updated.id ? updated : item)) : [updated, ...prev];
}

export interface WorkbenchStageModelInput {
  agent: Agent | null;
  machine: Machine | undefined;
  bot: BotView | null;
  botEnabled: boolean;
  currentUserId: string | null;
  stageSurface: BotStageSurface;
  activeStageTarget: StageTarget | null;
  primaryActiveTakeover: BotTakeover | null;
}

/** Resolves the target stage session name for a takeover card across host, pool, and browser surfaces. */
export function resolveTakeoverSession(
  takeover: BotTakeover,
  defaultBrowserSession: string,
  isRemotePoolMode: boolean,
  remotePoolStageSession?: string | null,
): string {
  const requested = takeover.session_name?.trim() ?? "";
  if (isHostDesktopStageSession(requested)) return HOST_DESKTOP_STAGE_SESSION;
  if (isRemotePoolMode && (!requested || isVirtualDesktopStageSession(requested))) {
    return remotePoolStageSession || VIRTUAL_DESKTOP_STAGE_SESSION;
  }
  return requested || defaultBrowserSession;
}

/** Computes available stage surfaces, active session routing, and support/error status for a Bot host. */
export function deriveWorkbenchStageModel({
  agent,
  machine,
  bot,
  botEnabled,
  currentUserId,
  stageSurface,
  activeStageTarget,
  primaryActiveTakeover,
}: WorkbenchStageModelInput) {
  const isOfficialRuntime = agent?.runtime_kind === "official";
  const botVirtualDesktop = bot?.status.virtual_desktop;
  const remotePoolInstance = botVirtualDesktop?.instance ?? null;
  const isRemotePoolMode = isBotRemoteVirtualDesktopMode(isOfficialRuntime, botVirtualDesktop);
  const runtimeMachineState = machine?.daemon_state ?? agent?.runtime?.machine_state ?? "unknown";
  const isOtherUsersDesktop = Boolean(
    machine?.kind === "desktop" && machine.owner_user_id && machine.owner_user_id !== currentUserId,
  );
  const hasRemoteMachine = Boolean(
    agent && !isOfficialRuntime && (machine?.id || agent.machine_id || agent.runtime_pool?.slots?.length),
  );
  const defaultBrowserSession = bot?.status.browser_session ?? "";
  const virtualDesktopEnabled = Boolean(machine?.virtual_desktop?.enabled || isRemotePoolMode);
  const hostDesktopSupported = supportsHostDesktopSurface(machine, {
    isOfficial: isOfficialRuntime,
    isOtherUsersDesktop,
  });

  const availableStageSurfaces: BotStageSurface[] = (() => {
    if (isOfficialRuntime || (isOtherUsersDesktop && isRemotePoolMode)) {
      return isRemotePoolMode ? ["virtual"] : [];
    }
    const list: BotStageSurface[] = ["browser"];
    if (virtualDesktopEnabled) list.push("virtual");
    if (hostDesktopSupported) list.push("desktop");
    return list;
  })();

  const surfaceForSession = (sessionName?: string | null): BotStageSurface | null => {
    if (!sessionName) return null;
    if (isVirtualDesktopStageSession(sessionName)) {
      return availableStageSurfaces.includes("virtual") ? "virtual" : null;
    }
    if (isHostDesktopStageSession(sessionName)) {
      return availableStageSurfaces.includes("desktop") ? "desktop" : null;
    }
    return availableStageSurfaces.includes("browser") ? "browser" : null;
  };

  const resolvedStageSurface: BotStageSurface =
    surfaceForSession(activeStageTarget?.sessionName) ??
    (stageSurface !== "browser" && availableStageSurfaces.includes(stageSurface) ? stageSurface : null) ??
    surfaceForSession(primaryActiveTakeover?.session_name) ??
    availableStageSurfaces[0] ??
    "browser";

  const effectiveStageSession =
    resolvedStageSurface === "virtual"
      ? remotePoolInstance?.stage_session || VIRTUAL_DESKTOP_STAGE_SESSION
      : resolvedStageSurface === "desktop"
        ? HOST_DESKTOP_STAGE_SESSION
        : activeStageTarget?.sessionName &&
            !isVirtualDesktopStageSession(activeStageTarget.sessionName) &&
            !isHostDesktopStageSession(activeStageTarget.sessionName)
          ? activeStageTarget.sessionName
          : primaryActiveTakeover?.session_name &&
              !isVirtualDesktopStageSession(primaryActiveTakeover.session_name) &&
              !isHostDesktopStageSession(primaryActiveTakeover.session_name)
            ? primaryActiveTakeover.session_name
            : defaultBrowserSession;

  const usingRemoteVirtualStage = resolvedStageSurface === "virtual" && isRemotePoolMode;
  const remoteStageSupported = usingRemoteVirtualStage
    ? Boolean(botEnabled && remotePoolInstance?.machine_online)
    : Boolean(botEnabled && hasRemoteMachine && !isOtherUsersDesktop && runtimeMachineState !== "offline");

  const remoteStageUnsupportedReason = usingRemoteVirtualStage
    ? !remotePoolInstance
      ? "vdesktop_not_leased"
      : !remotePoolInstance.machine_online
        ? "machine_offline"
        : null
    : isOfficialRuntime
      ? "official_runtime_host"
      : isOtherUsersDesktop
        ? "desktop_machine_owner_only"
        : runtimeMachineState === "offline"
          ? "machine_offline"
          : !hasRemoteMachine
            ? "machine_missing"
            : null;

  const showStageSurfaces = Boolean(!isOfficialRuntime || isRemotePoolMode);
  const canOpenTakeoverScreen =
    isRemotePoolMode || (!isOfficialRuntime && hasRemoteMachine && !isOtherUsersDesktop);

  return {
    remotePoolStageSession: remotePoolInstance?.stage_session,
    isRemotePoolMode,
    defaultBrowserSession,
    virtualDesktopEnabled,
    availableStageSurfaces,
    resolvedStageSurface,
    effectiveStageSession,
    remoteStageSupported,
    remoteStageUnsupportedReason,
    showStageSurfaces,
    canOpenTakeoverScreen,
  };
}
