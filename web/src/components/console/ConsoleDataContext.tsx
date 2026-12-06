import { createContext, useContext } from "react";

import type { ResourceState } from "@/hooks/useCatalog";
import type { ConsoleThread } from "@/hooks/useConsole";
import type { Agent, Machine, Project, WorkGroup } from "@/lib/catalog";
import type { DesktopWidget } from "@/lib/console";
import type { MessageAttachment, Topic } from "@/lib/conversation";
import type { App } from "@/lib/delivery";
import type { Member } from "@/lib/identity";
import type { Cluster, Environment } from "@/lib/infra";
import type { MetricLabelFacet } from "@/lib/monitoring";
import type { StatsBreakdownRow, StatsOverview, StatsRangePreset, StatsSeries } from "@/lib/stats";
import type { Workflow } from "@/lib/workflows";
import type { EventEnvelope } from "@contracts/event-envelope";

export interface ConsoleEventStream {
  events: EventEnvelope[];
  cursor: number;
  status: string;
  attempts: number;
  resetReason: string | null;
  retry: () => void;
}

export interface AppEnvironmentIndex {
  byApp: Map<string, Map<string, { states: string[] }>>;
}

export interface NewTopicIntent {
  projectId?: string;
  agentId?: string;
  groupId?: string;
}

export interface ConsoleDataValue {
  topics: Topic[];
  topicsState: ResourceState<Topic[]>;
  topicsById: Map<string, Topic>;
  apps: App[];
  appsState: ResourceState<App[]>;
  appsById: Map<string, App>;
  workflows: Workflow[];
  workflowsState: ResourceState<Workflow[]>;
  workflowsById: Map<string, Workflow>;
  agents: Agent[];
  agentsState: ResourceState<Agent[]>;
  agentsById: Map<string, Agent>;
  machines: Machine[];
  machinesState: ResourceState<Machine[]>;
  machinesById: Map<string, Machine>;
  clusters: Cluster[];
  clustersState: ResourceState<Cluster[]>;
  clustersById: Map<string, Cluster>;
  environments: Environment[];
  environmentsState: ResourceState<Environment[]>;
  environmentsById: Map<string, Environment>;
  projects: Project[];
  projectsState: ResourceState<Project[]>;
  projectsById: Map<string, Project>;
  groups: WorkGroup[];
  groupsState: ResourceState<WorkGroup[]>;
  groupsById: Map<string, WorkGroup>;
  envIndex: ResourceState<AppEnvironmentIndex>;
  threads: Record<string, ConsoleThread>;
  refreshThreads: () => void;
  agentRunsById: Map<string, StatsBreakdownRow>;
  runningTopicsByAgentId: Map<string, Topic[]>;
  statsRange: StatsRangePreset;
  setStatsRange: (next: StatsRangePreset) => void;
  statsOverview: ResourceState<StatsOverview>;
  statsSeries: ResourceState<StatsSeries>;
  monitoringRefreshTick: number;
  monitoringLabelFacets?: MetricLabelFacet[];
  members: Member[];
  stream: ConsoleEventStream;
  activeTopicSheetId: string | null;
  canManageTopic: (topic: Topic) => boolean;
  openTopicSheet: (topicId: string, detailOpen?: boolean) => void;
  openRunDialog: (topicId: string, runId: string) => void;
  openSubtopicDialog: (topic: Topic) => void;
  previewAttachment: (attachment: MessageAttachment, gallery?: MessageAttachment[]) => void;
  downloadAttachment: (attachment: MessageAttachment) => void;
  setTopicPinned: (topic: Topic, pinned: boolean) => Promise<void>;
  setTopicArchived: (topic: Topic, archived: boolean) => Promise<void>;
  isPinnedInCustomZone: (widget: DesktopWidget) => boolean;
  pinToCustomZone: (widget: DesktopWidget, label: string) => void;
  openDeploy: (app: App, environment: Environment) => void;
  openNewTopic: (intent?: NewTopicIntent) => void;
  refreshAll: () => void;
}

const ConsoleDataContext = createContext<ConsoleDataValue | null>(null);

export const ConsoleDataProvider = ConsoleDataContext.Provider;

export function useConsoleData(): ConsoleDataValue {
  const value = useContext(ConsoleDataContext);
  if (!value) throw new Error("useConsoleData must be used inside ConsoleDataProvider");
  return value;
}
