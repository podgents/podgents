import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { AgentAvatar } from "@/components/gent/AgentPresence";
import { PendingReplyItem } from "@/components/topics/PendingReplyItem";
import { buildDirectory } from "@/components/topics/directory";
import { ConclusionDialog, SubtopicDialog } from "@/components/topics/SubtopicDialog";
import { I18nProvider } from "@/lib/i18n";
import { ApiFailure } from "@/lib/errors";
import { hasSample, logReasonKey } from "@/lib/delivery";
import { continueActionKey, failureReasonKey, failureStageKey } from "@/lib/messages";
import { applyWorkStates, describeWork, describeWorkItems, type WorkProgress } from "@/lib/workQueue";
import type { Agent, Machine } from "@/lib/catalog";
import type { Topic, WorkItem } from "@/lib/conversation";
import type { PresenceEntry } from "@/lib/presence";
import { PreferencesProvider } from "@/providers/preferences";
import { typeInto } from "./editor";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    postConclusion: vi.fn(),
  };
});

const AGENT: Agent = {
  id: "agent-1",
  name: "开发助手",
  visibility: "public",
  public: true,
  enabled: true,
  config_version: 1,
  machine_id: "machine-1",
  tool: "claude-code",
  model: "claude-sonnet-5",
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
  created_by: "u1",
  created_at: "2026-11-04T10:00:00Z",
  avatar: "",
  updated_at: "2026-11-04T10:00:00Z",
  runtime: { machine_state: "online", capabilities: [], blockers: [] },
};

const MACHINE_OFFLINE: Machine = {
  id: "machine-1",
  name: "t21-host-macos",
  os: "macOS",
  arch: "arm64",
  daemon_state: "offline",
  tools: [],
  runtime_skills: [],
  registrations: [{ workspace_id: "w1", state: "active" }],
  created_at: "2026-11-04T10:00:00Z",
  version: 1,
};

const MACHINE_ONLINE: Machine = { ...MACHINE_OFFLINE, daemon_state: "online" };

function workItem(overrides: Partial<WorkItem> = {}): WorkItem {
  return {
    id: "work-1",
    workspace_id: "w1",
    topic_id: "topic-1",
    round_id: "round-1",
    agent_id: AGENT.id,
    source_event_key: "message:message-1",
    triggers: ["mention"],
    trigger_message_id: "message-1",
    input_watermark: 4,
    origin_user_id: "u1",
    state: "pending",
    created_at: "2026-11-04T10:00:00Z",
    ...overrides,
  };
}

const TOPIC: Topic = {
  id: "topic-1",
  workspace_id: "w1",
  title: "验证",
  visibility: "public",
  status: "todo",
  mode: "directed",
  owner: { kind: "user", id: "u1", name: "林澈" },
  participants: [
    { kind: "user", id: "u1", name: "林澈", role: "owner" },
    { kind: "agent", id: AGENT.id, name: AGENT.name, role: "member" },
  ],
  subtopics: [],
  watermark: 4,
  pending_work: 1,
  created_by: "u1",
  created_at: "2026-11-04T10:00:00Z",
  updated_at: "2026-11-04T10:00:00Z",
  version: 1,
};

const presence = (state: PresenceEntry["state"]): PresenceEntry => ({
  agentId: AGENT.id,
  state,
  sequence: 9,
  runId: "run-1",
  eventType: "run.succeeded",
});

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

describe("采样按列判定", () => {
  it("只有内存采样时，内存列有效、CPU 列单独缺失；真实 0 仍是有效样本", () => {
    const metrics = { source: "metrics.k8s.io", stale: false, memory_bytes: 2809856 };
    expect(hasSample(metrics, "memory")).toBe(true);
    expect(hasSample(metrics, "cpu")).toBe(false);
    expect(hasSample({ source: "metrics.k8s.io", stale: false, cpu_millicores: 0 }, "cpu")).toBe(true);
    expect(hasSample({ source: "metrics.k8s.io", stale: true, cpu_millicores: 5 }, "cpu")).toBe(false);
    expect(hasSample(undefined, "memory")).toBe(false);
  });
});

describe("日志失败原因", () => {
  it("已知原因本地化，未知原因回退到通用文案", () => {
    expect(logReasonKey("log_unavailable")).toBe("apps.ops.logError.reason.log_unavailable");
    // The legacy permission code and the stable reason code share one message.
    expect(logReasonKey("forbidden")).toBe("apps.ops.logError.reason.log_forbidden");
    expect(logReasonKey("log_forbidden")).toBe("apps.ops.logError.reason.log_forbidden");
    expect(logReasonKey("cluster_unreachable")).toBe("apps.ops.logError.reason.cluster_unreachable");
    expect(logReasonKey("something_new")).toBe("apps.ops.logError.reason.unknown");
    expect(logReasonKey(null)).toBe("apps.ops.logError.reason.unknown");
  });
});

describe("面包屑与失败页文案", () => {
  it("失败阶段与继续入口使用可读动作，未知值安全兜底", () => {
    expect(failureStageKey("tool")).toBe("run.failureStage.tool");
    expect(failureStageKey("future_stage" as string)).toBe("run.failureStage.unknown");
    expect(continueActionKey("retry_run")).toBe("run.continue.retry_run");
    expect(continueActionKey("run.continue.login_tool")).toBe("run.continue.login_tool");
    expect(continueActionKey("future_key")).toBe("run.continue.unknown");
  });

  it("失败原因码本地化，未登记的原因回退到通用说明", () => {
    expect(failureReasonKey("workdir_too_long")).toBe("run.failureReason.workdir_too_long");
    expect(failureReasonKey("tool_timeout")).toBe("run.failureReason.tool_timeout");
    expect(failureReasonKey("brand_new_code")).toBe("run.failureReason.unknown");
    expect(failureReasonKey(undefined)).toBe("run.failureReason.unknown");
  });


});

describe("投递不等于执行", () => {
  it("机器离线且未领取时显示等待与原因，不显示处理中", () => {
    const progress = describeWork(workItem(), undefined, AGENT, MACHINE_OFFLINE);
    expect(progress).toMatchObject({ phase: "waiting", reasonKey: "chat.wait.machine_offline" });

    const directory = buildDirectory(TOPIC, [], [AGENT]);
    // The wait reason is shown on the thinking message, not under the user's trigger message.
    render(
      wrap(
        <PendingReplyItem
          pending={{
            key: "work-1",
            agentId: AGENT.id,
            phase: "waiting",
            reasonKey: progress.reasonKey,
            runs: [],
          }}
          directory={directory}
        />,
      ),
    );
    expect(screen.getByText("开发助手")).toBeInTheDocument();
    expect(screen.getByText(/等待中 · 机器离线/)).toBeInTheDocument();
    expect(screen.queryByText(/处理中/)).toBeNull();
  });

  it("领取后有运行才算处理中；完成与失败分别呈现", () => {
    const running = describeWork(workItem(), {
      id: "run-1",
      topic_id: "topic-1",
      agent_id: AGENT.id,
      work_item_id: "work-1",
      trigger: "mention",
      input_watermark: 4,
      state: "running",
      created_at: "2026-11-04T10:00:00Z",
      updated_at: "2026-11-04T10:00:00Z",
      attempts: [],
    }, AGENT, MACHINE_OFFLINE);
    expect(running.phase).toBe("working");

    expect(describeWork(workItem({ state: "completed", outcome: "replied" }), undefined, AGENT, MACHINE_OFFLINE).phase).toBe("processed");
    expect(describeWork(workItem({ state: "completed", outcome: "failed" }), undefined, AGENT, MACHINE_OFFLINE).phase).toBe("failed");
    expect(describeWork(workItem({ state: "cancelled" }), undefined, AGENT, MACHINE_OFFLINE).phase).toBe("cancelled");
  });

  it("机器在线但没有运行说明排队，而不是假装在执行", () => {
    const progress = describeWork(workItem(), undefined, AGENT, MACHINE_ONLINE);
    expect(progress).toMatchObject({ phase: "waiting", reasonKey: "chat.wait.capacity" });
  });

  it("工具未安装时给出真实阻塞原因", () => {
    const blocked: Agent = {
      ...AGENT,
      runtime: { machine_state: "online", capabilities: [], blockers: [{ field: "tool", reason: "tool_not_installed", detail: "" }] },
    };
    expect(describeWork(workItem(), undefined, blocked, MACHINE_ONLINE).reasonKey).toBe("chat.wait.tool_not_installed");
  });

  it("Agent 停用时说明原因", () => {
    const disabled: Agent = { ...AGENT, enabled: false };
    expect(describeWork(workItem(), undefined, disabled, MACHINE_ONLINE).reasonKey).toBe("chat.wait.agent_disabled");
  });

  it("在用工作项按 run.work_item_id 关联，不按消息猜测", () => {
    const states = describeWorkItems(
      [workItem()],
      [
        {
          id: "run-1",
          topic_id: "topic-1",
          agent_id: AGENT.id,
          work_item_id: "work-1",
          trigger: "mention",
          input_watermark: 4,
          state: "queued",
          created_at: "2026-11-04T10:00:00Z",
          updated_at: "2026-11-04T10:00:00Z",
          attempts: [],
        },
      ],
      [AGENT],
      [MACHINE_ONLINE],
    );
    expect(states[0]?.phase).toBe("waiting");
    expect(states[0]?.reasonKey).toBe("chat.wait.capacity");
  });

  it("待处理工作把上一轮的“说完了”更正为等待中，但不覆盖正在执行", () => {
    const states: WorkProgress[] = [describeWork(workItem(), undefined, AGENT, MACHINE_OFFLINE)];
    const done = applyWorkStates(new Map([[AGENT.id, presence("done")]]), states);
    expect(done.get(AGENT.id)?.state).toBe("waiting");

    const working = applyWorkStates(new Map([[AGENT.id, presence("working")]]), states);
    expect(working.get(AGENT.id)?.state).toBe("working");
  });
});

describe("头像名称", () => {
  it("有真实 Agent 名时 title 用 Agent 名 + 状态", () => {
    const { container } = render(wrap(<AgentAvatar who="forge" state="done" name="测试助手-pi-短路径" />));
    const avatar = container.querySelector(".ava");
    expect(avatar?.getAttribute("title")).toBe("测试助手-pi-短路径 · 已完成");
  });
});

describe("必填与权限文案", () => {
  it("子话题必填项标出，未填时创建不可提交且字段提示必填", async () => {
    render(
      wrap(
        <SubtopicDialog
          open
          config={{ baseUrl: "", token: "t", workspaceId: "w1" }}
          topic={TOPIC}
          agents={[AGENT]}
          members={[]}
          onClose={() => undefined}
          onCreated={() => undefined}
        />,
      ),
    );
    const labels = Array.from(document.querySelectorAll("label")).map((node) => node.textContent?.trim() ?? "");
    expect(labels.filter((text) => text.includes("必填"))).toHaveLength(2);
    expect(labels.find((text) => text.startsWith("标题"))).toBeUndefined();

    fireEvent.click(screen.getByRole("button", { name: "创建子话题" }));
    await waitFor(() => expect(document.querySelectorAll("[data-invalid]")).toHaveLength(2));
  });

  it("回传结论被拒时给出可操作原因，不暴露内部枚举", async () => {
    const conversation = await import("@/lib/conversation");
    vi.mocked(conversation.postConclusion).mockRejectedValueOnce(
      new ApiFailure({
        code: "forbidden",
        message_key: "error.forbidden",
        retryable: false,
        schema_version: "v1",
        details: { reason: "not_participant" },
      }),
    );
    render(
      wrap(
        <ConclusionDialog
          open
          config={{ baseUrl: "", token: "t", workspaceId: "w1" }}
          subtopicId="topic-1"
          onClose={() => undefined}
          onPosted={() => undefined}
        />,
      ),
    );
    typeInto(screen.getByRole("textbox"), "结论");
    fireEvent.click(screen.getByRole("button", { name: "回传结论" }));
    await waitFor(() =>
      expect(screen.getByText("只有子话题成员可以回传结论，请联系负责人把你加入子话题。")).toBeInTheDocument(),
    );
    expect(screen.queryByText(/not_participant/)).toBeNull();
  });
});

