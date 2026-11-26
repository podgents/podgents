import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";

import { RunActivity } from "@/components/topics/RunActivity";
import { RunDetail } from "@/components/topics/RunDetail";
import { parseRoute } from "@/lib/router";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import type { Run, RunLogChunk, RunLogPage, Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, listRunLogs: vi.fn(), streamRunLogs: vi.fn() };
});

import { listRunLogs, streamRunLogs } from "@/lib/conversation";

const listRunLogsMock = vi.mocked(listRunLogs);
const streamRunLogsMock = vi.mocked(streamRunLogs);

/** Keeps the stream open by default; the server pushes logs and tests trigger onChunk as needed. */
function holdStream() {
  return new Promise<void>(() => {});
}
const CONFIG = { baseUrl: "http://control.test", workspaceId: "ws-1", token: "token" };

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

const TOPIC = {
  id: "topic-1",
  title: "话题",
  status: "in_progress",
  mode: "directed",
  visibility: "public",
  background: "",
  watermark: 3,
  version: 1,
  created_at: "2026-11-04T10:00:00Z",
  updated_at: "2026-11-04T10:00:00Z",
  participants: [],
  subtopics: [],
} as unknown as Topic;

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

function baseRun(overrides: Partial<Run> = {}): Run {
  return {
    id: "8f1c0e62-3f4f-4f6b-9f2e-4d0a6b7c8d90",
    topic_id: "topic-1",
    agent_id: AGENT.id,
    work_item_id: "work-1",
    trigger: "mention",
    input_watermark: 3,
    state: "running",
    created_at: new Date(Date.now() - 12_000).toISOString(),
    updated_at: new Date().toISOString(),
    attempts: [
      {
        attempt_id: "attempt-1",
        attempt_no: 1,
        state: "running",
        tool: "claude-code",
        model: "claude-sonnet-5",
        started_at: new Date(Date.now() - 10_000).toISOString(),
        created_at: new Date(Date.now() - 10_000).toISOString(),
        tool_calls: [{ id: "call-1", name: "Bash", status: "ok", summary: "go test ./...", duration_ms: 1200 }],
      },
    ],
    ...overrides,
  } as Run;
}

const directory = buildDirectory(TOPIC, [], [AGENT]);
const noop = () => undefined;

describe("会话内执行条目", () => {
  it("只显示过程摘要，不暴露执行 ID 或详情入口", () => {
    const run = baseRun();
    render(wrap(<RunActivity run={run} directory={directory} />));

    // The row starts with the current state; the accessible name includes the agent and tool-call count.
    const open = screen.getByRole("button", { name: /思考中/ });
    expect(open).toHaveTextContent("思考中");
    expect(open).toHaveAccessibleName(/开发助手的运行|开发助手 的运行/);
    expect(open).toHaveAccessibleName(/1 次工具调用/);
    expect(screen.queryByText(/开发助手/)).toBeNull();
    // The run ID is not shown in the conversation UI.
    expect(screen.queryByText(new RegExp(run.id.slice(0, 8)))).toBeNull();
    expect(screen.queryByText(/#[0-9a-f]{4,}/i)).toBeNull();

    expect(open).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("button", { name: "开发助手 的运行" })).toBeNull();
  });

  it("没有停止动作时不画停止键", () => {
    render(wrap(<RunActivity run={baseRun()} directory={directory} />));
    expect(screen.queryByRole("button", { name: "停止这次执行" })).toBeNull();
  });

  it("运行中在条目上显示当前这一步在做什么", async () => {
    listRunLogsMock.mockResolvedValue({
      items: [{ id: 7, stream: "tool", content: "→ Bash: go test ./...", created_at: "2026-11-06T07:00:00Z" }],
      last_id: 7,
      has_more: false,
    });
    render(
      wrap(
        <RunActivity run={baseRun()} directory={directory} config={CONFIG} />,
      ),
    );
    await waitFor(() => expect(screen.getByText("go test ./...")).toBeInTheDocument());
    expect(screen.getByText("Bash")).toBeInTheDocument();
  });

  it("已结束的运行不去订阅日志", () => {
    listRunLogsMock.mockClear();
    render(
      wrap(
        <RunActivity
          run={baseRun({ state: "succeeded" })}
          directory={directory}
          config={CONFIG}
        />,
      ),
    );
    expect(listRunLogsMock).not.toHaveBeenCalled();
  });

  it("已停止的条目不提供停止按钮", () => {
    render(
      wrap(
        <RunActivity
          run={baseRun({ state: "cancelled", cancel_requested_at: new Date().toISOString() })}
          directory={directory}
        />,
      ),
    );
    expect(screen.getByText("已停止")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "停止这次执行" })).toBeNull();
  });
});

describe("运行详情弹窗", () => {
  beforeEach(() => {
    streamRunLogsMock.mockReset();
    streamRunLogsMock.mockImplementation(() => holdStream());
    listRunLogsMock.mockReset();
    const page: RunLogPage = {
      items: [
        { id: 1, stream: "assistant", content: "我先跑一下测试", created_at: "2026-11-06T07:00:00Z" },
        { id: 2, stream: "tool", content: "→ Bash: go test ./...\n  ok  github.com/podgents/podgents/server", created_at: "2026-11-06T07:00:01Z" },
      ],
      last_id: 2,
      has_more: false,
    };
    listRunLogsMock.mockResolvedValue(page);
  });

  it("就地展示完整日志流，过程页不重复展示执行 ID、不再有第二层跳转", async () => {
    const run = baseRun();
    render(
      wrap(<RunDetail run={run} config={CONFIG} agentName={AGENT.name} onBack={noop} onReload={noop} onStop={noop} />),
    );

    await waitFor(() => expect(screen.getByText(/go test \.\/\.\.\./)).toBeInTheDocument());
    expect(screen.getByText(/我先跑一下测试/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Bash\s*go test/ }));
    expect(screen.getByText(/ok\s+github\.com\/podgents\/podgents\/server/)).toBeInTheDocument();
    expect(screen.getAllByText("执行中").length).toBeGreaterThan(0);
    expect(screen.queryByText(new RegExp(run.id.slice(0, 8)))).toBeNull();
    expect(screen.queryByRole("button", { name: /^中止$/ })).toBeNull();
    expect(screen.queryByRole("button", { name: "完整记录" })).toBeNull();
    // Read the whole transcript from the first chunk, then connect the live stream from the last cursor.
    expect(listRunLogsMock).toHaveBeenCalledWith(CONFIG, run.id, expect.objectContaining({ after: 0, limit: 500 }), expect.anything());
    await waitFor(() =>
      expect(streamRunLogsMock).toHaveBeenCalledWith(CONFIG, run.id, expect.objectContaining({ after: 2 })),
    );
  });

  it("打开详情时从第一段开始翻页读完，不只看最新一页", async () => {
    listRunLogsMock.mockImplementation(async (_config, _runId, options) => {
      if (!options?.after) {
        return {
          items: [{ id: 1, stream: "assistant", content: "最早的日志", created_at: "2026-11-06T07:00:00Z" }],
          last_id: 1,
          has_more: true,
        };
      }
      return {
        items: [{ id: 2, stream: "assistant", content: "最新的日志", created_at: "2026-11-06T07:00:01Z" }],
        last_id: 2,
        has_more: false,
      };
    });
    const run = baseRun();
    render(
      wrap(<RunDetail run={run} config={CONFIG} agentName={AGENT.name} onBack={noop} onReload={noop} onStop={noop} />),
    );

    await waitFor(() => expect(screen.getByText("最新的日志")).toBeInTheDocument());
    expect(screen.getByText("最早的日志")).toBeInTheDocument();
    expect(listRunLogsMock).toHaveBeenCalledWith(CONFIG, run.id, expect.objectContaining({ after: 0, limit: 500 }), expect.anything());
    expect(listRunLogsMock).toHaveBeenCalledWith(CONFIG, run.id, expect.objectContaining({ after: 1, limit: 500 }), expect.anything());
  });

  it("新日志片段由服务端推送，不再按节拍轮询", async () => {
    let push: ((chunk: RunLogChunk) => void) | null = null;
    streamRunLogsMock.mockImplementation((_config, _runId, options) => {
      push = options.onChunk;
      return holdStream();
    });
    const run = baseRun();
    render(
      wrap(<RunDetail run={run} config={CONFIG} agentName={AGENT.name} onBack={noop} onReload={noop} onStop={noop} />),
    );
    await waitFor(() => expect(push).not.toBeNull());

    act(() => {
      push?.({ id: 9, stream: "tool", content: "→ Read: engine.go", created_at: "2026-11-06T07:00:02Z" });
    });

    await waitFor(() => expect(screen.getByText("engine.go")).toBeInTheDocument());
    expect(screen.getByText("Read")).toBeInTheDocument();
    // A single connection; no second polling tick.
    expect(streamRunLogsMock).toHaveBeenCalledTimes(1);
    expect(listRunLogsMock).toHaveBeenCalledTimes(1);
  });

  it("日志里的凭据在展示前被脱敏", async () => {
    listRunLogsMock.mockResolvedValue({
      items: [
        {
          id: 1,
          stream: "tool",
          content: "→ Bash: curl -H 'Authorization: Bearer sk-abcdefghijklmnopqrstuvwx' https://api.example.com",
          created_at: "2026-11-06T07:00:00Z",
        },
      ],
      last_id: 1,
      has_more: false,
    });
    render(
      wrap(<RunDetail run={baseRun()} config={CONFIG} agentName={AGENT.name} onBack={noop} onReload={noop} onStop={noop} />),
    );

    await waitFor(() => expect(screen.getByText(/curl -H/)).toBeInTheDocument());
    expect(screen.queryByText(/sk-abcdefghijklmnopqrstuvwx/)).toBeNull();
    expect(screen.getByText(/REDACTED/)).toBeInTheDocument();
  });

  it("步骤很多时先渲染最近的，可以展开更早的部分", async () => {
    const items = Array.from({ length: 700 }, (_, index) => ({
      id: index + 1,
      stream: "assistant" as const,
      content: `第 ${index + 1} 步`,
      created_at: "2026-11-06T07:00:00Z",
    }));
    listRunLogsMock.mockResolvedValue({ items, last_id: 700, has_more: false });
    render(
      wrap(<RunDetail run={baseRun()} config={CONFIG} agentName={AGENT.name} onBack={noop} onReload={noop} onStop={noop} />),
    );

    await waitFor(() => expect(screen.getByText("第 700 步")).toBeInTheDocument());
    expect(screen.queryByText("第 1 步")).toBeNull();
    const expand = screen.getByText(/还有 100 步更早的步骤/);
    fireEvent.click(expand);
    await waitFor(() => expect(screen.getByText("第 1 步")).toBeInTheDocument());
  }, 60_000);

  it("长工具结果默认收起，可以点开", async () => {
    const lines = Array.from({ length: 30 }, (_, index) => `  line ${index + 1}`).join("\n");
    listRunLogsMock.mockResolvedValue({
      items: [
        { id: 1, stream: "tool", content: "→ Bash: seq 30", created_at: "2026-11-06T07:00:00Z" },
        { id: 2, stream: "tool", content: `← Bash（succeeded）\n${lines}`, created_at: "2026-11-06T07:00:01Z" },
      ],
      last_id: 2,
      has_more: false,
    });
    render(
      wrap(<RunDetail run={baseRun()} config={CONFIG} agentName={AGENT.name} onBack={noop} onReload={noop} onStop={noop} />),
    );

    await waitFor(() => expect(screen.getByRole("button", { name: /Bash\s*seq 30/ })).toHaveAttribute("aria-expanded", "false"));
    expect(screen.queryByText(/line 30/)).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: /Bash\s*seq 30/ }));
    expect(screen.getByText(/line 30/)).toBeInTheDocument();
  });

  it("可以按关键词与来源筛选日志", async () => {
    const run = baseRun();
    render(
      wrap(
        <RunDetail run={run} config={CONFIG} agentName={AGENT.name} onBack={noop} onReload={noop} onStop={noop} />,
      ),
    );
    await waitFor(() => expect(screen.getByText(/我先跑一下测试/)).toBeInTheDocument());

    fireEvent.change(screen.getByLabelText("搜索日志"), { target: { value: "go test" } });
    expect(screen.queryByText(/我先跑一下测试/)).toBeNull();
    expect(screen.getByText(/go test \.\/\.\.\./)).toBeInTheDocument();
    expect(screen.getByText("1 条匹配")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("搜索日志"), { target: { value: "不存在的词" } });
    expect(screen.getByText("没有匹配的日志")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("搜索日志"), { target: { value: "" } });
    fireEvent.click(screen.getByRole("radio", { name: "助手" }));
    expect(screen.getByText(/我先跑一下测试/)).toBeInTheDocument();
    expect(screen.queryByText(/go test \.\/\.\.\./)).toBeNull();
  });

  it("下载整段日志时按游标翻页读完，不受已渲染范围限制", async () => {
    const run = baseRun();
    const clicked: string[] = [];
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
      clicked.push(this.download);
    });
    const blobs: string[] = [];
    const createObjectURL = vi.fn((blob: Blob) => {
      blobs.push(blob.type);
      return "blob:run-log";
    });
    const revokeObjectURL = vi.fn();
    Object.assign(URL, { createObjectURL, revokeObjectURL });

    listRunLogsMock.mockImplementation(async (_config, _runId, options) => {
      if (options?.tail) {
        return { items: [{ id: 1, stream: "assistant", content: "第一段", created_at: "x" }], last_id: 1, has_more: true };
      }
      if (!options?.after) {
        return { items: [{ id: 1, stream: "assistant", content: "第一段", created_at: "x" }], last_id: 1, has_more: true };
      }
      return { items: [{ id: 2, stream: "tool", content: "第二段", created_at: "x" }], last_id: 2, has_more: false };
    });

    render(
      wrap(
        <RunDetail run={run} config={CONFIG} agentName={AGENT.name} onBack={noop} onReload={noop} onStop={noop} />,
      ),
    );
    await waitFor(() => expect(screen.getByLabelText("下载日志")).toBeEnabled());
    fireEvent.click(screen.getByLabelText("下载日志"));

    await waitFor(() => expect(clickSpy).toHaveBeenCalledTimes(1));
    expect(clicked[0]).toMatch(/^run-log.*\.txt$/);
    expect(blobs).toEqual(["text/plain;charset=utf-8"]);
    expect(listRunLogsMock).toHaveBeenCalledWith(CONFIG, run.id, expect.objectContaining({ after: 1, limit: 500 }));
    clickSpy.mockRestore();
  });

  it("运行详情保留可分享路由，诊断信息在独立页签", () => {
    expect(parseRoute("#/topics/t1/runs/r1")).toEqual({ name: "run", topicId: "t1", runId: "r1" });
    // The topic route still resolves to the topics page and is not captured by the run route.
    expect(parseRoute("#/topics/t1")).toEqual({ name: "topics", id: "t1" });

    render(
      wrap(
        <RunDetail
          run={baseRun()}
          config={CONFIG}
          agentName={AGENT.name}
          onBack={noop}
          onReload={noop}
          onStop={noop}
        />,
      ),
    );
    expect(screen.queryByRole("dialog")).toBeNull();
    const details = screen.getByRole("tab", { name: "运行信息" });
    expect(details).toHaveAttribute("aria-selected", "false");
    fireEvent.mouseDown(details, { button: 0, ctrlKey: false });
    expect(details).toHaveAttribute("aria-selected", "true");
    expect(screen.getByText("触发来源")).toBeInTheDocument();
  });

  it("已停止的运行显示说明，不提供停止按钮", async () => {
    render(
      wrap(
        <RunDetail
          run={baseRun({ state: "cancelled" })}
          config={CONFIG}
          agentName={AGENT.name}
          onBack={noop}
          onReload={noop}
          onStop={noop}
        />,
      ),
    );
    expect(screen.getAllByText(/已停止/).length).toBeGreaterThan(0);
    expect(screen.queryByRole("button", { name: /^中止$/ })).toBeNull();
  });

  it("失败时显示本地化的失败原因", async () => {
    render(
      wrap(
        <RunDetail
          run={baseRun({ state: "failed", failure_reason: "tool_timeout", retryable: true })}
          config={CONFIG}
          agentName={AGENT.name}
          onBack={noop}
          onReload={noop}
          onStop={noop}
        />,
      ),
    );
    expect(screen.getByText(/执行超时|超时/)).toBeInTheDocument();
  });
});
