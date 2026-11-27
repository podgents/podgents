import { describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import type { ReactNode } from "react";

import { AgentCard } from "@/components/console/widgets/AgentWidget";
import { ClusterCard, EnvironmentCard, MachineCard } from "@/components/console/widgets/InfraWidgets";
import { ProjectWidget, WorkGroupWidget } from "@/components/console/widgets/OrgWidgets";
import { TopicWidget } from "@/components/console/widgets/TopicWidget";
import { NodeTable } from "@/components/infra/NodeTable";
import { ModulePage } from "@/components/shell/ModulePage";
import { QuotaOverviewCard } from "@/components/stats/QuotaOverviewCard";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import type { Agent, Machine, Project, WorkGroup } from "@/lib/catalog";
import type { Topic } from "@/lib/conversation";
import type { Cluster, ClusterNode, Environment } from "@/lib/infra";
import { PreferencesProvider } from "@/providers/preferences";
import { TopicRailHarness } from "@/test/support/TopicRailHarness";

vi.mock("@/components/console/ConsoleDataContext", () => ({
  useConsoleData: () => ({
    topics: [],
    appsById: new Map(),
    runningTopicsByAgentId: new Map(),
    threads: {},
    topicsState: { reload: vi.fn() },
    refreshThreads: vi.fn(),
    openNewTopic: vi.fn(),
  }),
}));

function wrap(node: ReactNode) {
  return render(
    <SessionProvider baseUrl="">
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>{node}</ToastProvider>
        </I18nProvider>
      </PreferencesProvider>
    </SessionProvider>,
  );
}

describe("Card and list numeric labels", () => {
  it("AgentCard omits 7d run/success numbers and labels active runs", () => {
    const agent = {
      id: "a1",
      name: "Gemini Hydrogen",
      visibility: "private",
      public: false,
      enabled: true,
      config_version: 1,
      machine_id: "m1",
      tool: "antigravity",
      model: "gemini-4-hydrogen-high",
      thinking_level: "",
      fast_mode: false,
      launch_args: [],
      role_prompt: "",
      work_dir: "",
      my_permission_points: [],
      grantable_permission_points: [],
      can_use: true,
      skills: [],
      runtime_skills: [],
      mcp_servers: [],
      variables: [],
      avatar: "",
      created_by: "u1",
      created_at: "2026-11-27T00:00:00Z",
      updated_at: "2026-11-27T00:00:00Z",
      runtime: { machine_state: "online", capabilities: [], blockers: [] },
      runtime_pool: {
        slots: [
          { machine_id: "m1", tool: "antigravity" },
          { machine_id: "m2", tool: "antigravity" },
        ],
      },
    } as unknown as Agent;

    wrap(
      <AgentCard
        agent={agent}
        creator="chenpeman"
        machineName="MacBook-Air.local"
        machineState="online"
        week={{
          key: "a1",
          name: "Gemini Hydrogen",
          runs: 8,
          succeeded: 8,
          failed: 0,
          unknown: 0,
          in_flight: 1,
          terminal: 8,
          success_rate: 100,
          tokens: { input_including_cache: 0, output: 0, total: 0, cache_read: 0, cache_creation: 0, attempts: 0, usage_samples: 0, completeness: "complete" },
          releases: 0,
          rollbacks: 0,
        }}
        onStartTopic={vi.fn()}
      />,
    );

    expect(screen.queryByText("100%")).toBeNull();
    expect(screen.queryByText("8")).toBeNull();
    expect(screen.getByText("1 个在跑")).toBeInTheDocument();
    expect(screen.getByText("+1 备选")).toBeInTheDocument();
  });

  it("NodeTable list mode includes Pods unit next to pod count", () => {
    window.localStorage.setItem("podgents.module.view.infra-nodes", "list");
    const cluster = {
      id: "c1",
      name: "prod",
      origin: "adopted",
      state: "ready",
      kubernetes_version: "v1.30.4",
      node_count: 1,
      ready_node_count: 1,
      environment_ids: [],
      version: 1,
      created_at: "2026-11-27T00:00:00Z",
      updated_at: "2026-11-27T00:00:00Z",
    } as unknown as Cluster;
    const node = {
      id: "n1",
      cluster_id: "c1",
      name: "node-1",
      role: "worker",
      state: "ready",
      ready: true,
      schedulable: true,
      pods: 14,
      cpu_millicores: 4000,
      memory_bytes: 16 * 1024 * 1024 * 1024,
      last_observed_at: "2026-11-27T00:00:00Z",
    } as unknown as ClusterNode;

    wrap(
      <ModulePage loading={false} total={1} visible={1} moduleKey="infra-nodes" empty={{ title: "empty" }}>
        <NodeTable nodes={[node]} clusters={[cluster]} onChanged={vi.fn()} />
      </ModulePage>,
    );

    expect(screen.getByText("14 Pod")).toBeInTheDocument();
  });

  it("TopicRail, Infra cards, Org 1x1 widgets and QuotaOverviewCard display clear labels", () => {
    const topic = {
      id: "t1",
      workspace_id: "w1",
      title: "部署排查",
      visibility: "public",
      status: "in_progress",
      mode: "free",
      owner: { kind: "user", id: "u1", name: "chenpeman" },
      participants: [{ kind: "user", id: "u1", name: "chenpeman", role: "owner" }],
      subtopics: [],
      subtopic_progress: { total: 3, todo: 1, in_progress: 1, awaiting_feedback: 0, done: 1, cancelled: 0 },
      watermark: 1,
      pending_work: 2,
      created_by: "u1",
      created_at: "2026-11-27T00:00:00Z",
      updated_at: "2026-11-27T00:00:00Z",
      version: 1,
    } as unknown as Topic;

    const machine = {
      id: "m1",
      name: "dev-box",
      os: "linux",
      arch: "amd64",
      daemon_state: "online",
      tools: [],
      registrations: [{ workspace_id: "w1", state: "active" }],
    } as unknown as Machine;

    const cluster = {
      id: "c1",
      name: "prod",
      origin: "adopted",
      state: "ready",
      node_count: 3,
      ready_node_count: 3,
      environment_ids: [],
      version: 1,
      created_at: "2026-11-27T00:00:00Z",
      updated_at: "2026-11-27T00:00:00Z",
    } as unknown as Cluster;

    const env = {
      id: "e1",
      name: "production",
      cluster_ids: [],
      app_scope_count: 5,
    } as unknown as Environment;

    const project = {
      id: "p1",
      name: "核心交易",
      apps: [],
      topics: [{ id: "pt1", title: "对账", status: "todo", created_at: "2026-11-27T00:00:00Z" }],
    } as unknown as Project;

    const group = {
      id: "g1",
      name: "SRE 组",
      members: [{ id: "a1", name: "Pi", available: true }],
    } as unknown as WorkGroup;

    wrap(
      <div>
        <TopicRailHarness
          topics={[topic]}
          selectedId={null}
          loading={false}
          currentUserId="u1"
          projectName={() => undefined}
          onSelect={vi.fn()}
          onNew={vi.fn()}
          hasMore={false}
          loadingMore={false}
          onLoadMore={vi.fn()}
        />
        <TopicWidget topic={topic} size="2x2" />
        <MachineCard
          machine={machine}
          machineNodes={[{ id: "n1" } as ClusterNode, { id: "n2" } as ClusterNode]}
          onOpenTool={vi.fn()}
        />
        <ClusterCard cluster={cluster} environmentNames={new Map()} />
        <EnvironmentCard environment={env} clusters={[]} onDeploy={vi.fn()} />
        <ProjectWidget project={project} size="1x1" />
        <WorkGroupWidget group={group} size="1x1" />
        <QuotaOverviewCard
          quotas={{
            summary: { total: 4, healthy: 3, warning: 1, exhausted: 0, unavailable: 0, unconfigured: 0 },
            machine_quotas: [],
          }}
        />
      </div>,
    );

    expect(screen.getByText("2 个待处理")).toBeInTheDocument();
    expect(screen.getByText("2 个节点")).toBeInTheDocument();
    expect(screen.getByText("5 个应用")).toBeInTheDocument();
    expect(screen.getByText("充足")).toBeInTheDocument();
    expect(screen.getByText("余量偏低")).toBeInTheDocument();
  });
});
