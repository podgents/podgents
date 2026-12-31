import type { Directory } from "@/components/topics/directory";
import type { TopicStageAgentOption, TopicStageSurface } from "@/components/topics/TopicStagePanel";
import {
  HOST_DESKTOP_STAGE_SESSION,
  VIRTUAL_DESKTOP_STAGE_SESSION,
  isHostDesktopStageSession,
  isVirtualDesktopStageSession,
  supportsHostDesktopSurface,
  type BotTakeover,
} from "@/lib/bot";
import type { Agent, Machine } from "@/lib/catalog";
import { isActiveRun, type Run, type Topic } from "@/lib/conversation";
import type { DesktopLiveStageSessionSummary } from "@/lib/desktop";

type TopicParticipant = Topic["participants"][number];
import {
  botBrowserSessionName,
  defaultTopicBrowserSessionName,
  isProjectTopicKind,
  topicBrowserSessionName,
} from "@/lib/topicStage";

/** Resolves the most relevant host machine for a topic agent from active runs, bindings, or pool slots. */
export function resolveAgentMachine(
  agentObj: Agent | undefined,
  runs: Run[],
  machineById: Map<string, Machine>,
): Machine | undefined {
  if (!agentObj) return undefined;
  const runForAgent =
    runs.find((r) => r.agent_id === agentObj.id && isActiveRun(r.state) && r.machine_id) ??
    runs.find((r) => r.agent_id === agentObj.id && r.machine_id);
  if (runForAgent?.machine_id) {
    const m = machineById.get(runForAgent.machine_id);
    if (m) return m;
  }
  if (agentObj.machine_id) {
    const m = machineById.get(agentObj.machine_id);
    if (m) return m;
  }
  for (const slot of agentObj.runtime_pool?.slots ?? []) {
    if (slot.enabled && slot.machine_id && slot.runtime_kind !== "official") {
      const m = machineById.get(slot.machine_id);
      if (m) return m;
    }
  }
  return undefined;
}

/** Filters local desktop bridge sessions belonging to the current topic or its bot browser sessions. */
export function filterTopicLocalSessions(
  allSessions: DesktopLiveStageSessionSummary[],
  topic: Topic | null,
  agentParticipants: TopicParticipant[],
  agentById: Map<string, Agent>,
): DesktopLiveStageSessionSummary[] {
  if (!topic) return [];
  const isolateProjectBrowser = isProjectTopicKind(topic.kind);
  return allSessions.filter((item) => {
    if (
      isolateProjectBrowser &&
      item.kind === "browser" &&
      item.sessionName &&
      agentParticipants.some((p) => botBrowserSessionName(p.id) === item.sessionName)
    ) {
      return false;
    }
    if (item.topicId === topic.id) return true;
    if (item.kind === "browser" && item.sessionName) {
      return agentParticipants.some((p) => {
        if (topicBrowserSessionName(topic.id, p.id) === item.sessionName) return true;
        if (isolateProjectBrowser) return false;
        const isBot = Boolean(p.is_bot || agentById.get(p.id)?.bot?.enabled);
        return isBot && botBrowserSessionName(p.id) === item.sessionName;
      });
    }
    return false;
  });
}

/** Builds stage-capable agent options for the live stage selector. */
export function buildStageAgents(params: {
  topic: Topic | null;
  agentParticipants: TopicParticipant[];
  agentById: Map<string, Agent>;
  directory: Directory;
  runs: Run[];
  machineById: Map<string, Machine>;
  workspacePoolEnabled: boolean;
  currentUserId: string | null;
  topicLocalSessions: DesktopLiveStageSessionSummary[];
}): TopicStageAgentOption[] {
  const {
    topic,
    agentParticipants,
    agentById,
    directory,
    runs,
    machineById,
    workspacePoolEnabled,
    currentUserId,
    topicLocalSessions,
  } = params;
  if (!topic) return [];
  const list: TopicStageAgentOption[] = [];
  for (const participant of agentParticipants) {
    const agentObj = agentById.get(participant.id);
    const entry = directory.get("agent", participant.id);
    const machine = resolveAgentMachine(agentObj, runs, machineById);
    const isBot = Boolean(participant.is_bot || agentObj?.bot?.enabled);
    const canRemoteVDesktop = isBot && workspacePoolEnabled;
    const hasOnlyOfficialSlots =
      Boolean(agentObj?.runtime_pool?.slots?.length) &&
      !agentObj!.runtime_pool!.slots.some((slot) => slot.enabled && slot.runtime_kind !== "official");
    const isOfficial = agentObj?.runtime_kind === "official" || (hasOnlyOfficialSlots && !machine);
    const isOtherUsersDesktop = Boolean(
      machine?.kind === "desktop" && machine.owner_user_id && machine.owner_user_id !== currentUserId,
    );
    if ((isOfficial && !canRemoteVDesktop) || (!canRemoteVDesktop && isOtherUsersDesktop)) continue;
    if (!agentObj && !topicLocalSessions.some((s) => s.agentId === participant.id)) continue;
    const hasLocalActive = topicLocalSessions.some((s) => s.active && (!s.agentId || s.agentId === participant.id));
    const hasRunActive = runs.some((r) => r.agent_id === participant.id && isActiveRun(r.state));
    const poolOnly = (isOfficial || isOtherUsersDesktop) && canRemoteVDesktop;
    list.push({
      id: participant.id,
      name: entry.name,
      avatar: entry.avatar,
      active: hasLocalActive || hasRunActive,
      virtualDesktopEnabled: Boolean(machine?.virtual_desktop?.enabled || canRemoteVDesktop),
      officialBotPoolOnly: poolOnly,
      machineName: machine?.name,
      machineState: poolOnly ? "online" : (machine?.daemon_state ?? agentObj?.runtime?.machine_state ?? "unknown"),
    });
  }
  return list;
}

/** Picks the active stage agent based on explicit selection, takeovers, local sessions, or active runs. */
export function resolveEffectiveStageAgent(
  selectedStageAgentId: string | null,
  stageAgents: TopicStageAgentOption[],
  activeTakeovers: BotTakeover[],
  topicLocalSessions: DesktopLiveStageSessionSummary[],
  activeRuns: Run[],
): TopicStageAgentOption | null {
  if (selectedStageAgentId) {
    const explicit = stageAgents.find((item) => item.id === selectedStageAgentId);
    if (explicit) return explicit;
  }
  const activeTakeoverAgentId =
    activeTakeovers.find((item) => item.status === "in_control")?.agent_id ?? activeTakeovers[0]?.agent_id;
  if (activeTakeoverAgentId) {
    const found = stageAgents.find((item) => item.id === activeTakeoverAgentId);
    if (found) return found;
  }
  const localSessionAgentId = topicLocalSessions.find((s) => s.active && s.agentId)?.agentId;
  if (localSessionAgentId) {
    const found = stageAgents.find((item) => item.id === localSessionAgentId);
    if (found) return found;
  }
  const activeRunAgentId = activeRuns[0]?.agent_id;
  if (activeRunAgentId) {
    const found = stageAgents.find((item) => item.id === activeRunAgentId);
    if (found) return found;
  }
  return stageAgents[0] ?? null;
}

/** Derives the supported live stage surfaces for the selected agent and host machine. */
export function resolveAvailableSurfaces(params: {
  effectiveStageAgent: TopicStageAgentOption | null;
  isOtherUsersDesktop: boolean;
  topicLocalSessions: DesktopLiveStageSessionSummary[];
  selectedAgentMachine: Machine | undefined;
  localDesktopSession: DesktopLiveStageSessionSummary | null;
}): TopicStageSurface[] {
  const { effectiveStageAgent, isOtherUsersDesktop, topicLocalSessions, selectedAgentMachine, localDesktopSession } =
    params;
  if (effectiveStageAgent?.officialBotPoolOnly || isOtherUsersDesktop) return ["virtual"];
  const list: TopicStageSurface[] = ["browser"];
  if (effectiveStageAgent?.virtualDesktopEnabled || topicLocalSessions.some((s) => s.kind === "virtual")) {
    list.push("virtual");
  }
  if (
    supportsHostDesktopSurface(selectedAgentMachine, {
      isOfficial: effectiveStageAgent?.officialBotPoolOnly,
      isOtherUsersDesktop,
      hasLocalDesktopSession: Boolean(localDesktopSession),
    })
  ) {
    list.push("desktop");
  }
  return list;
}

/** Resolves the session identifier to attach to the remote stage stream. */
export function resolveStageSessionName(params: {
  topic: Topic | null;
  effectiveStageAgent: TopicStageAgentOption | null;
  resolvedStageSurface: TopicStageSurface;
  takeoverTarget: { takeoverId: string; sessionName: string } | null;
  primaryActiveTakeover: BotTakeover | null;
  selectedAgentRecord: Agent | undefined;
  directory: Directory;
}): string {
  const {
    topic,
    effectiveStageAgent,
    resolvedStageSurface,
    takeoverTarget,
    primaryActiveTakeover,
    selectedAgentRecord,
    directory,
  } = params;
  if (!topic || !effectiveStageAgent) return "";
  if (resolvedStageSurface === "virtual") return VIRTUAL_DESKTOP_STAGE_SESSION;
  if (resolvedStageSurface === "desktop") return HOST_DESKTOP_STAGE_SESSION;
  if (
    takeoverTarget?.sessionName &&
    !isVirtualDesktopStageSession(takeoverTarget.sessionName) &&
    !isHostDesktopStageSession(takeoverTarget.sessionName) &&
    primaryActiveTakeover?.id === takeoverTarget.takeoverId
  ) {
    return takeoverTarget.sessionName;
  }
  const isBot = Boolean(selectedAgentRecord?.bot?.enabled || directory.get("agent", effectiveStageAgent.id).isBot);
  return defaultTopicBrowserSessionName(topic, effectiveStageAgent.id, isBot);
}
