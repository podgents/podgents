import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { toast as sonnerToast } from "sonner";

import { ConsolePage } from "@/pages/ConsolePage";
import { TopicDrawer } from "@/components/shell/TopicDrawer";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import {
  addWidgetToZone,
  addZone,
  arrangeZoneWidgets,
  defaultEmptyDesktop,
  isPresetZone,
  moveWidget,
  normalizeConsoleDesktop,
  removeWidgetFromZone,
  removeZone,
  renameZone,
  reorderZone,
  resizeWidgetInZone,
  restoreAllPresetZones,
  seedConsoleDesktop,
  setPresetZoneHidden,
  setZoneAccent,
  snapWidgetSize,
  widgetDimensions,
  zoneColumns,
  ZONE_ROWS,
} from "@/lib/console";
import { resolvePresetZoneWidgets } from "@/lib/consolePresets";
import { parseRoute } from "@/lib/router";
import { PreferencesProvider } from "@/providers/preferences";
import { TopicDrawerProvider } from "@/providers/topicDrawer";

const fixtures = vi.hoisted(() => {
  const now = "2026-11-12T09:00:00Z";
  const topic = (
    id: string,
    title: string,
    status: string,
    owner: { kind: string; id: string; name: string },
    extra: Record<string, unknown> = {},
  ) => ({
    id,
    workspace_id: "w1",
    title,
    visibility: "public",
    status,
    mode: "directed",
    owner,
    participants: [{ kind: owner.kind, id: owner.id, name: owner.name, role: "owner" }],
    subtopics: [],
    watermark: 2,
    pending_work: 0,
    created_by: owner.id,
    created_at: now,
    updated_at: now,
    version: 1,
    running_agents: [],
    last_message: {
      kind: "agent",
      author_id: "a1",
      author_name: "Pi",
      body_format: "markdown",
      excerpt: "已经定位到差异来源",
      attachments: 0,
      sequence: 2,
      created_at: now,
    },
    ...extra,
  });
  return {
    topics: [
      topic("t1", "沙箱对账差异定位", "in_progress", { kind: "user", id: "u1", name: "陈鹏" }, {
        project_id: "p1",
        participants: [
          { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
          { kind: "agent", id: "a1", name: "Pi", role: "member" },
        ],
        running_agents: ["a1"],
        pending_work: 2,
        subtopic_progress: { total: 3, todo: 0, in_progress: 1, awaiting_feedback: 0, done: 2, cancelled: 0 },
      }),
      topic("t2", "他人的公开话题", "awaiting_feedback", { kind: "user", id: "u2", name: "林晓" }),
      topic("t3", "灰度切换清单", "todo", { kind: "agent", id: "a2", name: "Static Reviewer" }),
    ],
    agents: [
      {
        id: "a1",
        name: "Pi",
        visibility: "public",
        public: true,
        enabled: true,
        config_version: 1,
        runtime_kind: "machine",
        machine_id: "m1",
        tool: "pi",
        model: "claude-sonnet-4-5",
        thinking_level: "medium",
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
        created_at: now,
        updated_at: now,
      },
      {
        id: "a2",
        name: "Static Reviewer",
        visibility: "public",
        public: true,
        enabled: true,
        config_version: 1,
        runtime_kind: "official",
        machine_id: "",
        tool: "codex",
        model: "gpt-5",
        thinking_level: "high",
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
        created_at: now,
        updated_at: now,
      },
    ],
    projects: [
      {
        id: "p1",
        name: "结算中心",
        description: "",
        links: [],
        apps: ["app1"],
        avatar: "",
        created_by: "u1",
        created_at: now,
        updated_at: now,
        version: 1,
      },
    ],
    groups: [
      {
        id: "g1",
        name: "发布评审群",
        description: "",
        group_prompt: "",
        members: [
          { id: "a1", name: "Pi", enabled: true, available: true },
          { id: "a2", name: "Static Reviewer", enabled: true, available: true },
        ],
        routing_rules: [],
        avatar: "",
        created_by: "u1",
        created_at: now,
        updated_at: now,
        version: 1,
      },
    ],
    workflows: [
      {
        id: "wf1",
        workspace_id: "w1",
        name: "每日发布巡检",
        description: "检查环境和发布状态",
        icon: "sparkles",
        color: "terra",
        enabled: true,
        trigger: { kind: "schedule", mode: "cron", cron: "0 9 * * *" },
        steps: [{ id: "s1", kind: "agent", agent_id: "a1" }, { id: "s2", kind: "condition", condition: "有异常" }],
        next_run_at: "2026-11-13T01:00:00Z",
        last_run_at: now,
        last_run_status: "succeeded",
        run_count: 12,
        created_by: "u1",
        created_at: now,
        updated_at: now,
        version: 1,
      },
      {
        id: "wf2",
        workspace_id: "w1",
        name: "依赖升级",
        description: "检查依赖并提 PR",
        icon: "code",
        color: "sky",
        enabled: false,
        trigger: { kind: "manual" },
        steps: [{ id: "s3", kind: "agent", agent_id: "a1" }],
        run_count: 1,
        created_by: "u1",
        created_at: now,
        updated_at: now,
        version: 1,
      },
    ],
    apps: [
      {
        id: "app1",
        name: "结算服务",
        description: "统一收银与退款接口",
        owner_id: "u1",
        source: "git",
        service_port: 8080,
        git: { repository: "github.com/podgents-lab/settlement", branch: "main", dockerfile_path: "Dockerfile", context_dir: ".", image_repository: "registry/settlement" },
        project_ids: ["p1"],
        avatar: "",
        created_by: "u1",
        created_at: now,
        updated_at: now,
        version: 1,
        latest_version: { id: "v1", image_digest: "sha256:1", commit_sha: "abc1234", created_at: now },
      },
      {
        id: "app2",
        name: "通知网关",
        description: "邮件、短信与站内通知",
        owner_id: "u2",
        source: "image",
        service_port: 8080,
        image: { reference: "registry/notify:2.4" },
        project_ids: [],
        avatar: "",
        created_by: "u2",
        created_at: now,
        updated_at: now,
        version: 1,
      },
    ],
    environments: [
      { id: "env1", name: "生产", description: "", clusters: [], cluster_ids: ["c1"], app_scope_count: 2, version: 1, created_at: now, updated_at: now },
      { id: "env2", name: "预发", description: "", clusters: [], cluster_ids: ["c2"], app_scope_count: 1, version: 1, created_at: now, updated_at: now },
    ],
    envIndex: {
      byApp: new Map([
        ["app1", new Map([["env1", { clusterIds: ["c1"], states: ["ready"] }]])],
        ["app2", new Map([["env1", { clusterIds: ["c1"], states: ["degraded"] }]])],
      ]),
    },
    clusters: [
      { id: "c1", name: "生产集群", origin: "created", state: "ready", kubernetes_version: "v1.30.4", ingress_class: "nginx", node_count: 3, ready_node_count: 3, environment_ids: ["env1"], version: 1, created_at: now, updated_at: now },
      { id: "c2", name: "预发集群", origin: "adopted", state: "degraded", kubernetes_version: "v1.29.8", ingress_class: "nginx", node_count: 2, ready_node_count: 1, environment_ids: ["env2"], version: 1, created_at: now, updated_at: now },
    ],
    machines: [
      { id: "m1", name: "dev-box", os: "linux", arch: "amd64", daemon_state: "online", daemon_version: "0.4.2", tools: [{ tool: "pi", installed: true, version: "1.2.0" }], runtime_skills: [], registrations: [], created_at: now, last_seen_at: now, version: 1 },
      { id: "m2", name: "ops-02", os: "linux", arch: "amd64", daemon_state: "offline", daemon_version: "0.4.0", tools: [], runtime_skills: [], registrations: [], created_at: now, last_seen_at: "2026-11-11T08:00:00Z", version: 1 },
    ],
    stats: {
      generated_at: now,
      range: { from: "2026-11-05T16:00:00Z", to: now },
      filters: {},
      scope: { runs: "member_visible_topics", delivery: "all_apps" },
      runs: {
        total: 128,
        succeeded: 119,
        failed: 6,
        unknown: 3,
        in_flight: 2,
        waiting: 1,
        terminal: 125,
        success_rate: 95.2,
        wait_ms: { ms: 1800, sample: 100 },
        run_ms: { ms: 184000, sample: 100 },
        no_reply: 4,
        tokens: {
          input_including_cache: 18200000,
          output: 2400000,
          total: 20600000,
          cache_read: 12300000,
          cache_creation: 900000,
          attempts: 128,
          usage_samples: 126,
          completeness: "complete",
        },
        completeness: "complete",
      },
      releases: {
        total: 9,
        succeeded: 8,
        partial: 1,
        failed: 0,
        in_flight: 0,
        terminal: 9,
        rollbacks: 1,
        retries: 2,
        success_rate: 88.9,
        duration_ms: { ms: 96000, sample: 9 },
        completeness: "complete",
      },
      resources: {
        machines_total: 2,
        machines_online: 1,
        instances: { total: 8, healthy: 7, stale: false, completeness: "complete" },
        cpu_cores_used: 5.4,
        memory_bytes_used: 12582912000,
        cpu_unit: "cores",
        memory_unit: "bytes",
        sample_stale: false,
        sample_targets_total: 2,
        sample_targets_sampled: 2,
        completeness: "complete",
      },
      attention: [
        { kind: "run_failed", code: "run_failed", severity: "error", resource_type: "run", resource_id: "r1", occurred_at: now, topic_id: "t1", attempt_count: 2 },
      ],
      completeness: "complete",
    },
    series: {
      range: { from: "2026-11-05T16:00:00Z", to: now },
      filters: {},
      timezone: "Asia/Shanghai",
      bucket: "day",
      buckets: [
        { start: "2026-11-08T16:00:00Z", end: "2026-11-09T16:00:00Z", label: "11/9", runs: 4, succeeded: 4, failed: 0, in_flight: 0, tokens: { input_including_cache: 1000000, output: 200000, total: 1200000, cache_read: 500000, cache_creation: 0, attempts: 4, usage_samples: 4, completeness: "complete" }, completeness: "complete" },
        { start: "2026-11-09T16:00:00Z", end: "2026-11-10T16:00:00Z", label: "11/10", runs: 6, succeeded: 5, failed: 1, in_flight: 0, tokens: { input_including_cache: 3000000, output: 500000, total: 3500000, cache_read: 1500000, cache_creation: 0, attempts: 6, usage_samples: 6, completeness: "complete" }, completeness: "complete" },
      ],
      completeness: "complete",
    },
  };
});

const sessionMock = vi.hoisted(() => ({
  config: { baseUrl: "", workspaceId: "w1", token: "t" },
  user: { id: "u1", display_name: "陈鹏" },
  can: () => true,
}));

const postMessageMock = vi.hoisted(() =>
  vi.fn(async (_config: unknown, topicId: string, body: { body?: string }) => ({
    id: "m-new",
    topic_id: topicId,
    state: "delivered" as const,
    sequence: 3,
    author_kind: "user" as const,
    author_id: "u1",
    body_format: "markdown" as const,
    body: body?.body ?? "",
    created_at: "2026-11-12T09:05:00Z",
  })),
);
const updateTopicMock = vi.hoisted(() => vi.fn(async () => ({})));
const runWorkflowMock = vi.hoisted(() => vi.fn(async () => ({})));
const updateWorkflowMock = vi.hoisted(() => vi.fn(async () => ({})));
const reconnectClusterMock = vi.hoisted(() => vi.fn(async () => ({})));
const probeMachineToolsMock = vi.hoisted(() => vi.fn(async () => ({ requested: true })));

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return { ...actual, useSession: () => sessionMock, useOptionalSession: () => sessionMock };
});

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    getTopic: vi.fn(async (_cfg: unknown, id: string) => fixtures.topics.find((item) => item.id === id) ?? fixtures.topics[0]),
    listMessages: vi.fn(async () => ({ items: [], has_more: false })),
    listTopicWorkItems: vi.fn(async () => []),
    listTopicRuns: vi.fn(async () => []),
    listTopicResources: vi.fn(async () => []),
    listOperations: vi.fn(async () => []),
    postMessage: postMessageMock,
    updateTopic: updateTopicMock,
  };
});

vi.mock("@/lib/workflows", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/workflows")>();
  return { ...actual, runWorkflow: runWorkflowMock, updateWorkflow: updateWorkflowMock };
});

vi.mock("@/lib/infra", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/infra")>();
  return { ...actual, reconnectCluster: reconnectClusterMock };
});

vi.mock("@/lib/catalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/catalog")>();
  return { ...actual, probeMachineTools: probeMachineToolsMock };
});

vi.mock("@/hooks/useConsole", () => ({
  useConsoleTopics: () => ({ data: fixtures.topics, loading: false, failure: null, reload: vi.fn() }),
  useConsoleWorkflows: () => ({ data: fixtures.workflows, loading: false, failure: null, reload: vi.fn() }),
  useConsoleThreads: () => ({
    threads: {
      t1: {
        messages: [
          {
            id: "m1",
            topic_id: "t1",
            state: "processed",
            sequence: 2,
            author_kind: "agent",
            author_id: "a1",
            body_format: "markdown",
            body: "复现完成，差异在汇率快照\n\n下一步修复汇率缓存。",
            created_at: "2026-11-12T09:00:00Z",
          },
        ],
        loading: false,
      },
    },
    refresh: vi.fn(),
  }),
}));

vi.mock("@/hooks/useDelivery", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useDelivery")>();
  return {
    ...actual,
    useApps: () => ({ data: fixtures.apps, loading: false, failure: null, reload: vi.fn() }),
    useAppEnvironmentIndex: () => ({ data: fixtures.envIndex, loading: false, failure: null, reload: vi.fn() }),
  };
});

vi.mock("@/hooks/useInfra", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useInfra")>();
  return {
    ...actual,
    useEnvironments: () => ({ data: fixtures.environments, loading: false, failure: null, reload: vi.fn() }),
    useClusters: () => ({ data: fixtures.clusters, loading: false, failure: null, reload: vi.fn() }),
  };
});

vi.mock("@/hooks/useCatalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useCatalog")>();
  return {
    ...actual,
    useAgents: () => ({ data: fixtures.agents, loading: false, failure: null, reload: vi.fn() }),
    useMachines: () => ({ data: fixtures.machines, loading: false, failure: null, reload: vi.fn() }),
    useProjects: () => ({ data: fixtures.projects, loading: false, failure: null, reload: vi.fn() }),
    useWorkGroups: () => ({ data: fixtures.groups, loading: false, failure: null, reload: vi.fn() }),
  };
});

vi.mock("@/hooks/useAgentActivity", () => ({
  useWorkspaceAgentRuns: () => ({ data: { rows: [{ key: "a1", runs: 42, success_rate: 97.6 }] }, loading: false, failure: null, reload: vi.fn() }),
}));

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({ members: [{ user_id: "u1", display_name: "陈鹏" }], loading: false, failure: null, reload: vi.fn() }),
}));

vi.mock("@/hooks/useStats", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useStats")>();
  return {
    ...actual,
    useStatsOverview: () => ({ data: fixtures.stats, loading: false, failure: null, reload: vi.fn() }),
    useStatsSeries: () => ({ data: fixtures.series, loading: false, failure: null, reload: vi.fn() }),
  };
});

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <TopicDrawerProvider scope="w1|u1">
            {node}
            <TopicDrawer />
          </TopicDrawerProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("控制台桌面与组件引擎", () => {
  beforeEach(() => {
    sonnerToast.dismiss();
    window.localStorage.clear();
    window.location.hash = "";
    postMessageMock.mockClear();
    updateTopicMock.mockClear();
    runWorkflowMock.mockClear();
    updateWorkflowMock.mockClear();
    reconnectClusterMock.mockClear();
    probeMachineToolsMock.mockClear();
  });

  it("纯布局引擎保证预设分区不可编辑、支持隐藏排序且自定义分区互不重叠", () => {
    expect(parseRoute("#/console")).toEqual({ name: "console" });

    const seeded = seedConsoleDesktop({
      focus: "焦点",
      monitoring: "监控",
      infra: "服务与设施",
      overview: "运行概览",
    });

    expect(seeded.zones).toHaveLength(4);
    expect(seeded.zones.every((z) => isPresetZone(z))).toBe(true);

    // Preset zones reject rename, delete, and direct widget mutations.
    expect(renameZone(seeded, "zone_focus", "改名").zones[0]?.name).toBe("焦点");
    expect(removeZone(seeded, "zone_focus").zones).toHaveLength(4);
    expect(addWidgetToZone(seeded, "zone_focus", { kind: "agent", targetId: "a1" }).desktop.zones[0]?.widgets).toHaveLength(0);
    expect(removeWidgetFromZone(seeded, "zone_focus", "any").zones[0]?.widgets).toHaveLength(0);

    // Preset zones can be hidden and restored.
    const hiddenFocus = setPresetZoneHidden(seeded, "focus", true);
    expect(hiddenFocus.zones.find((z) => z.presetId === "focus")?.hidden).toBe(true);
    expect(restoreAllPresetZones(hiddenFocus).zones.every((z) => !z.hidden)).toBe(true);

    // Dynamic Focus resolver produces non-overlapping widgets bounded within ZONE_ROWS.
    const focusWidgets = resolvePresetZoneWidgets(
      "focus",
      {
        topics: fixtures.topics as never,
        apps: fixtures.apps as never,
        workflows: fixtures.workflows as never,
        agents: fixtures.agents as never,
        machines: fixtures.machines as never,
        clusters: fixtures.clusters as never,
        environments: fixtures.environments as never,
        envIndex: fixtures.envIndex as never,
        agentRunsById: new Map(),
        runningTopicsByAgentId: new Map([["a1", [fixtures.topics[0] as never]]]),
        isUnread: () => false,
        currentUserId: "u1",
        locale: "zh-CN",
        canReadMonitoring: true,
      },
      seeded.presets!,
    );
    expect(focusWidgets.length).toBeGreaterThanOrEqual(5);
    for (let i = 0; i < focusWidgets.length; i += 1) {
      const a = focusWidgets[i]!;
      const da = widgetDimensions(a.size);
      expect(a.y + da.h).toBeLessThanOrEqual(ZONE_ROWS);
      for (let j = i + 1; j < focusWidgets.length; j += 1) {
        const b = focusWidgets[j]!;
        const db = widgetDimensions(b.size);
        const overlap = a.x < b.x + db.w && b.x < a.x + da.w && a.y < b.y + db.h && b.y < a.y + da.h;
        expect(overlap).toBe(false);
      }
    }

    // Add a custom zone, place widgets, move horizontally and resize cleanly.
    const added = addZone(seeded, "临时分区", "plum");
    expect(added.desktop.zones).toHaveLength(5);
    const withWidget = addWidgetToZone(added.desktop, added.zoneId, { kind: "topic", targetId: "t1", size: "2x2" });
    const firstWidget = withWidget.desktop.zones.find((z) => z.id === added.zoneId)!.widgets[0]!;
    const moved = moveWidget(withWidget.desktop, firstWidget.id, added.zoneId, added.zoneId, 10, 0);
    const targetZone = moved.zones.find((z) => z.id === added.zoneId)!;
    expect(targetZone.widgets).toHaveLength(1);
    expect(zoneColumns(targetZone)).toBeGreaterThanOrEqual(12);

    // Move across into a preset zone is blocked.
    const blockedCrossMove = moveWidget(moved, firstWidget.id, added.zoneId, "zone_focus", 0, 0);
    expect(blockedCrossMove.zones.find((z) => z.id === added.zoneId)?.widgets).toHaveLength(1);
    expect(blockedCrossMove.zones.find((z) => z.id === "zone_focus")?.widgets).toHaveLength(0);

    // Rename, resize and remove custom zone cleanly.
    const renamed = renameZone(moved, added.zoneId, "专项空间");
    expect(renamed.zones.find((z) => z.id === added.zoneId)?.name).toBe("专项空间");

    const resized = resizeWidgetInZone(renamed, added.zoneId, firstWidget.id, "4x2");
    expect(resized.zones.find((z) => z.id === added.zoneId)?.widgets[0]?.size).toBe("4x2");
    expect(snapWidgetSize("topic", 3.8, 1.9)).toBe("4x2");

    const trimmed = removeZone(resized, added.zoneId);
    expect(trimmed.zones).toHaveLength(4);

    // Zone mutations on an unseeded desktop mark seeded=true so persistence commits.
    const unseeded = defaultEmptyDesktop("焦点");
    expect(unseeded.seeded).toBe(false);
    expect(setZoneAccent(unseeded, "zone_focus", "sky").seeded).toBe(true);
    expect(reorderZone(unseeded, "zone_focus", 1).seeded).toBe(true);
    expect(setPresetZoneHidden(unseeded, "focus", true).seeded).toBe(true);

    // Normalization upgrades legacy v4 zone_focus to a preset zone and preserves pinned widgets in custom zones.
    const restored = normalizeConsoleDesktop(
      {
        version: 4,
        seeded: true,
        zones: [
          {
            id: "zone_focus",
            name: "焦点",
            accent: "brand",
            widgets: [{ id: "old", kind: "topic", targetId: "t1", size: "2x2", x: 0, y: 0 }],
          },
          {
            id: "z1",
            name: "测试区",
            accent: "brand",
            widgets: [
              { id: "w1", kind: "topic", targetId: "t1", size: "2x2", x: 0, y: 0 },
              { id: "bad", kind: "topic", size: "2x2", x: 0, y: 0 },
            ],
          },
        ],
      },
      "焦点",
    );
    expect(restored.zones.find((z) => z.id === "zone_focus")?.presetId).toBe("focus");
    expect(restored.zones.find((z) => z.id === "zone_focus")?.widgets).toHaveLength(0);
    expect(restored.zones.find((z) => z.id === "z1")?.widgets.map((w) => w.id)).toEqual(["w1", "old"]);
    expect(arrangeZoneWidgets(restored.zones.find((z) => z.id === "z1")!.widgets)).toHaveLength(2);
  });

  it("默认渲染焦点、监控、服务与设施、运行概览四个预设分区及其动态卡片", async () => {
    wrap(<ConsolePage />);

    expect(await screen.findByRole("region", { name: "焦点" })).toBeTruthy();
    expect(screen.getByRole("region", { name: "监控" })).toBeTruthy();
    expect(screen.getByRole("region", { name: "服务与设施" })).toBeTruthy();
    expect(screen.getByRole("region", { name: "运行概览" })).toBeTruthy();

    // Focus dynamically renders active topics, prioritized degraded app, automations, agents, infra, and Overview renders stats.
    expect(screen.getAllByText("沙箱对账差异定位").length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText("通知网关").length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText("每日发布巡检").length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText("Pi").length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText("dev-box").length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText("生产集群").length).toBeGreaterThanOrEqual(1);
    expect(screen.getAllByText("95.2%").length).toBeGreaterThanOrEqual(1);
  });

  it("焦点支持筛选、排序、自定义关注数量策略与隐藏恢复", async () => {
    wrap(<ConsolePage />);

    const focusZone = await screen.findByRole("region", { name: "焦点" });

    // Filter to the personal tab: only items involving u1 stay in Focus (t2 owned by u2 and unbound cluster/machine are excluded).
    expect(within(focusZone).getByText("他人的公开话题")).toBeTruthy();
    fireEvent.click(within(focusZone).getByRole("button", { name: "我的" }));
    await waitFor(() => expect(within(focusZone).queryByText("他人的公开话题")).toBeNull());
    expect(within(focusZone).getByText("沙箱对账差异定位")).toBeTruthy();
    expect(within(focusZone).queryByText("生产集群")).toBeNull();
    expect(within(focusZone).getByText("dev-box")).toBeTruthy();

    // Overview preset zone inline widget controls persist and stay synced with header range.
    const overviewZone = screen.getByRole("region", { name: "运行概览" });
    const statsCard = within(overviewZone).getByText("Token 用量").closest("article")!;
    fireEvent.click(within(statsCard).getByRole("button", { name: "今天" }));
    await waitFor(() =>
      expect(within(overviewZone).getAllByRole("button", { name: "今天" })[0]?.getAttribute("aria-pressed")).toBe("true"),
    );
    const topicsBoardCard = within(overviewZone)
      .getByText("沙箱对账差异定位")
      .closest('[data-widget-kind="list_topics"]')! as HTMLElement;
    fireEvent.click(within(topicsBoardCard).getByRole("button", { name: "我的" }));
    await waitFor(() => expect(within(topicsBoardCard).queryByText("他人的公开话题")).toBeNull());

    // Switch back to the all tab and change the Focus policy: limit topics to 1 and disable apps.
    fireEvent.click(within(focusZone).getByRole("button", { name: "全部" }));
    await waitFor(() => expect(within(focusZone).getByText("他人的公开话题")).toBeTruthy());

    fireEvent.click(within(focusZone).getByRole("button", { name: "关注策略" }));
    const policyDialog = await screen.findByRole("dialog");
    fireEvent.click(within(policyDialog).getByRole("button", { name: "话题 -" }));
    fireEvent.click(within(policyDialog).getByRole("button", { name: "话题 -" }));
    fireEvent.click(within(policyDialog).getByRole("switch", { name: "应用" }));
    fireEvent.keyDown(policyDialog, { key: "Escape" });

    await waitFor(() => {
      expect(within(focusZone).queryByText("他人的公开话题")).toBeNull();
      expect(within(focusZone).queryByText("通知网关")).toBeNull();
    });
    expect(within(focusZone).getByText("沙箱对账差异定位")).toBeTruthy();

    // Hide Focus via its zone menu and restore it from the dock Preset Zones popover.
    const focusMenu = within(focusZone).getByRole("button", { name: "焦点分区操作" });
    focusMenu.focus();
    fireEvent.keyDown(focusMenu, { key: "Enter" });
    fireEvent.click(await screen.findByRole("menuitem", { name: "隐藏分区" }));
    await waitFor(() => expect(screen.queryByRole("region", { name: "焦点" })).toBeNull());

    fireEvent.click(screen.getByRole("button", { name: "预设分区" }));
    const presetsDialog = await screen.findByRole("dialog");
    fireEvent.click(within(presetsDialog).getByRole("switch", { name: "焦点" }));
    fireEvent.keyDown(presetsDialog, { key: "Escape" });
    expect(await screen.findByRole("region", { name: "焦点" })).toBeTruthy();
  });

  it("预设分区内的单对象卡片支持直接状态修改、快速回复、运行自动化、重连集群与探测机器", async () => {
    wrap(<ConsolePage />);

    const focusZone = await screen.findByRole("region", { name: "焦点" });

    // Topic status change directly on a single-object Topic widget in Focus.
    const statusTrigger = within(focusZone).getByRole("button", { name: "更改「沙箱对账差异定位」的状态" });
    statusTrigger.focus();
    fireEvent.keyDown(statusTrigger, { key: "Enter" });
    fireEvent.click(await screen.findByRole("menuitem", { name: "已完成" }));
    await waitFor(() =>
      expect(updateTopicMock).toHaveBeenCalledWith(sessionMock.config, "t1", { status: "done" }),
    );

    // Inline quick reply directly inside the Topic widget in Focus.
    const topicCard = within(focusZone).getByText("沙箱对账差异定位").closest("article")!;
    fireEvent.change(within(topicCard).getByRole("textbox", { name: "快速回复" }), {
      target: { value: "已确认汇率缓存" },
    });
    fireEvent.click(within(topicCard).getByRole("button", { name: "发送" }));
    await waitFor(() =>
      expect(postMessageMock).toHaveBeenCalledWith(
        sessionMock.config,
        "t1",
        expect.objectContaining({ body: "已确认汇率缓存", body_format: "markdown" }),
      ),
    );

    // Automation run and enable toggle directly on the Automation widget in Focus.
    fireEvent.click(within(focusZone).getAllByRole("button", { name: "立即运行" })[0]!);
    await waitFor(() => expect(runWorkflowMock).toHaveBeenCalledWith(sessionMock.config, "w1", "wf1"));

    fireEvent.click(within(focusZone).getByRole("switch", { name: "停用「每日发布巡检」" }));
    await waitFor(() =>
      expect(updateWorkflowMock).toHaveBeenCalledWith(
        sessionMock.config,
        "w1",
        "wf1",
        expect.objectContaining({ enabled: false, name: "每日发布巡检" }),
        1,
      ),
    );

    // App deploy menu directly on the App widget in Services & Infra.
    const infraZone = screen.getByRole("region", { name: "服务与设施" });
    const deployTrigger = within(infraZone).getByRole("button", { name: "发布 结算服务" });
    deployTrigger.focus();
    fireEvent.keyDown(deployTrigger, { key: "Enter" });
    expect(await screen.findByRole("menuitem", { name: "生产" })).toBeTruthy();

    // Cluster reconnect and machine tool probe in the Services & Infra preset zone.
    fireEvent.click(within(infraZone).getByRole("button", { name: "重新连接「预发集群」" }));
    await waitFor(() => expect(reconnectClusterMock).toHaveBeenCalledWith(sessionMock.config, "w1", "c2"));

    fireEvent.click(within(infraZone).getByRole("button", { name: "重新探测「dev-box」工具" }));
    await waitFor(() => expect(probeMachineToolsMock).toHaveBeenCalledWith(sessionMock.config, "w1", "m1"));
  });

  it("支持新建自定义分区、从组件库按尺寸添加任意对象以及整理模式改尺寸与移除", async () => {
    wrap(<ConsolePage />);

    const focusZone = await screen.findByRole("region", { name: "焦点" });

    // Create a new custom desktop zone from the floating dock.
    fireEvent.click(screen.getAllByRole("button", { name: "新建分区" })[0]!);
    const newZone = await screen.findByRole("region", { name: "分区 1" });

    // Open the Widget Gallery, search for a specific object and add it as a 4x2 card.
    fireEvent.click(screen.getByRole("button", { name: "添加组件" }));
    const search = await screen.findByPlaceholderText("搜索话题、应用、智能体、机器…");
    fireEvent.change(search, { target: { value: "通知网关" } });
    fireEvent.click(await screen.findByRole("button", { name: "通知网关 4x2" }));
    fireEvent.keyDown(document.activeElement ?? document.body, { key: "Escape" });

    await waitFor(() => expect(within(newZone).getByText("通知网关")).toBeTruthy());

    // Enter arrange mode: preset zones stay locked without remove buttons, custom zone allows resize & remove.
    fireEvent.click(screen.getByRole("button", { name: "整理" }));
    expect(within(focusZone).queryByRole("button", { name: "移除组件" })).toBeNull();
    const card = within(newZone).getByText("通知网关").closest("article")!;
    fireEvent.click(within(card).getByRole("button", { name: "3x2" }));
    expect(card.getAttribute("data-widget-size")).toBe("3x2");
    expect(widgetDimensions("3x2")).toEqual({ w: 3, h: 2 });
    fireEvent.click(within(card).getByRole("button", { name: "2x1" }));
    expect(card.getAttribute("data-widget-size")).toBe("2x1");

    fireEvent.click(within(card).getByRole("button", { name: "移除组件" }));
    await waitFor(() => expect(within(newZone).queryByText("通知网关")).toBeNull());

    // Verify persistence in localStorage under v4 key.
    expect(window.localStorage.getItem("podgents.console.v4:w1:u1")).toContain('"version":4');

    // Also verify addWidgetToZone helper respects default size fallback.
    const added = addWidgetToZone(
      { version: 4, seeded: true, zones: [{ id: "z1", name: "A", accent: "brand", widgets: [] }] },
      "z1",
      { kind: "agent", targetId: "a1" },
    );
    expect(added.desktop.zones[0]?.widgets[0]?.size).toBe("2x1");
  });

  it("在控制台内嵌平铺话题卡片、支持预设卡片一键固定、移除撤销与 Dock 实时脉冲", async () => {
    wrap(<ConsolePage />);

    const focusZone = await screen.findByRole("region", { name: "焦点" });

    // Lead topic in Focus uses the 3x4 tiled TopicCard with clickable project link.
    const leadTopicWidget = within(focusZone).getByText("沙箱对账差异定位").closest("article")!;
    expect(leadTopicWidget.getAttribute("data-widget-size")).toBe("3x4");
    expect(leadTopicWidget.querySelector('[data-embedded="true"]')).toBeTruthy();
    const projectLink = within(leadTopicWidget).getByRole("link", { name: "结算中心" });
    expect(projectLink.getAttribute("href")).toBe("#/projects/p1");

    // Dock surfaces live activity pulse on Focus zone pill.
    const dock = screen.getByRole("navigation", { name: "桌面分区导航" });
    const focusPill = within(dock).getByRole("button", { name: /焦点/ });
    expect(focusPill.getAttribute("data-zone-pulse")).toBe("err");

    // One-click pin from Focus preset zone creates a custom zone and pins the card without duplicates.
    const pinButton = within(leadTopicWidget).getByRole("button", { name: "固定「沙箱对账差异定位」到自定义分区" });
    fireEvent.click(pinButton);
    const customZone = await screen.findByRole("region", { name: "我的分区" });
    expect(within(customZone).getByText("沙箱对账差异定位")).toBeTruthy();
    const pinnedButton = within(leadTopicWidget).getByRole("button", { name: "已在桌面" });
    expect(pinnedButton.getAttribute("aria-pressed")).toBe("true");
    fireEvent.click(pinnedButton);
    expect(within(customZone).getAllByText("沙箱对账差异定位")).toHaveLength(1);

    // Remove pinned card in arrange mode and restore via Undo toast action.
    fireEvent.click(screen.getByRole("button", { name: "整理" }));
    const customCard = within(customZone).getByText("沙箱对账差异定位").closest("article")!;
    fireEvent.click(within(customCard).getByRole("button", { name: "移除组件" }));
    await waitFor(() => expect(within(customZone).queryByText("沙箱对账差异定位")).toBeNull());

    const undoButton = await screen.findByRole("button", { name: "撤销" });
    fireEvent.click(undoButton);
    await waitFor(() => expect(within(customZone).getByText("沙箱对账差异定位")).toBeTruthy());

    // Opening topic detail from a console card uses the unified global TopicDrawer.
    fireEvent.click(within(leadTopicWidget).getByRole("button", { name: "详情" }));
    const drawer = await screen.findByRole("dialog");
    expect(drawer).toHaveAttribute("data-topic-drawer", "");
    expect(drawer).toHaveAttribute("data-expanded", "true");
    expect(await within(drawer).findByRole("heading", { name: "沙箱对账差异定位", level: 1 })).toBeTruthy();
    expect(drawer.querySelector("[data-slot='topic-detail']")).toBeTruthy();
  });
});
