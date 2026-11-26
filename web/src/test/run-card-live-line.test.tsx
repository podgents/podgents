import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { RunActivity } from "@/components/topics/RunActivity";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { listRunLogs, streamRunLogs, type Run, type RunLogChunk, type Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, listRunLogs: vi.fn(), streamRunLogs: vi.fn() };
});

/**
 * Run cards start collapsed and the header line tracks logs live:
 * reasoning/output stay collapsed until opened; the header shows the current line
 * (tool rows: name + summary); "thinking" appears only before logs arrive.
 */

const TOPIC = {
  id: "topic-1",
  workspace_id: "ws-1",
  title: "话题",
  visibility: "public",
  mode: "directed",
  status: "in_progress",
  owner: { kind: "user", id: "u1" },
  participants: [
    { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
    { kind: "agent", id: "agent-1", name: "pi", role: "member" },
  ],
  subtopics: [],
  created_by: "u1",
  created_at: "2026-11-10T06:00:00Z",
  updated_at: "2026-11-10T06:00:00Z",
} as unknown as Topic;

const RUN = {
  id: "run-1",
  topic_id: TOPIC.id,
  agent_id: "agent-1",
  state: "running",
  trigger: "mention",
  attempts: [
    {
      attempt_id: "attempt-1",
      attempt_no: 1,
      state: "running",
      started_at: "2026-11-10T06:00:00Z",
      created_at: "2026-11-10T06:00:00Z",
    },
  ],
  created_at: "2026-11-10T06:00:00Z",
  updated_at: "2026-11-10T06:00:00Z",
} as unknown as Run;

const CONFIG = { baseUrl: "", workspaceId: "ws-1", token: "t" };
const directory = buildDirectory(TOPIC, [], []);
const wrap = (node: React.ReactNode) => (
  <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
    <PreferencesProvider>{node}</PreferencesProvider>
  </I18nProvider>
);
const chunk = (id: number, stream: RunLogChunk["stream"], content: string): RunLogChunk => ({
  id,
  stream,
  content,
  created_at: "2026-11-10T06:00:00Z",
});
const listRunLogsMock = vi.mocked(listRunLogs);
const streamRunLogsMock = vi.mocked(streamRunLogs);

function holdStream() {
  return new Promise<void>(() => undefined);
}

/** Header line: the only thing that changes with logs while collapsed. */
function liveLine(container: HTMLElement): HTMLElement {
  const node = container.querySelector('[data-slot="run-live"]');
  expect(node).not.toBeNull();
  return node as HTMLElement;
}

beforeEach(() => {
  listRunLogsMock.mockReset();
  listRunLogsMock.mockResolvedValue({ items: [], last_id: 0, has_more: false });
  streamRunLogsMock.mockReset();
  streamRunLogsMock.mockImplementation(() => holdStream());
});

describe("运行卡片的头部实时行", () => {
  it("头部写正在写的那一句，换一行就换一句", async () => {
    listRunLogsMock.mockResolvedValue({
      items: [chunk(1, "assistant", "先看组件。\n再看样式。")],
      last_id: 1,
      has_more: false,
    });
    const { container } = render(wrap(<RunActivity run={RUN} directory={directory} config={CONFIG} />));

    // Follow only the latest line; the previous line does not take up space.
    await waitFor(() => expect(liveLine(container)).toHaveTextContent("再看样式。"));
    expect(liveLine(container)).not.toHaveTextContent("先看组件。");
  });

  it("工具行写名字与摘要，新的片段到达时头部跟着换", async () => {
    let push: ((item: RunLogChunk) => void) | null = null;
    streamRunLogsMock.mockImplementation((_config, _runId, options) => {
      push = options.onChunk;
      return holdStream();
    });
    listRunLogsMock.mockResolvedValue({
      items: [chunk(1, "assistant", "先跑一下测试。")],
      last_id: 1,
      has_more: false,
    });
    const { container } = render(wrap(<RunActivity run={RUN} directory={directory} config={CONFIG} />));

    await waitFor(() => expect(liveLine(container)).toHaveTextContent("先跑一下测试。"));
    await waitFor(() => expect(push).not.toBeNull());

    act(() => {
      push?.(chunk(2, "tool", "→ Bash: go test ./..."));
    });

    await waitFor(() => expect(liveLine(container)).toHaveTextContent("go test ./..."));
    expect(liveLine(container).textContent).toContain("Bash");
    // Screen readers announce the same line shown visually.
    expect(screen.getByRole("button", { name: /Bash go test/ })).toBeInTheDocument();
  });

  it("还没读到日志时头部不冒充上一句，写思考中", () => {
    const { container } = render(wrap(<RunActivity run={RUN} directory={directory} />));

    const row = container.querySelector('[data-slot="trace-collapsible-trigger"]');
    expect(row).toHaveTextContent("思考中");
    expect(container.querySelector('[data-slot="run-live"]')).toBeNull();
  });

  it("运行中思考和输出都不展开：头部折叠，点开卡片后两条都还是收起的", async () => {
    listRunLogsMock.mockResolvedValue({
      items: [
        chunk(1, "assistant", "先看组件，再跑测试。"),
        chunk(2, "tool", "→ Bash: go test ./..."),
        chunk(3, "tool", "← Bash（succeeded）\n  ok  podgents/web"),
      ],
      last_id: 3,
      has_more: false,
    });
    const { container } = render(wrap(<RunActivity run={RUN} directory={directory} config={CONFIG} />));

    const card = container.querySelector('[data-slot="trace-collapsible-trigger"]') as HTMLElement;
    await waitFor(() => expect(liveLine(container)).toHaveTextContent("go test ./..."));
    expect(card).toHaveAttribute("aria-expanded", "false");

    fireEvent.click(card);

    // Reasoning: one-line preview; body stays collapsed.
    const reasoning = container.querySelector('[data-slot="ai-reasoning-trigger"]');
    expect(reasoning).not.toBeNull();
    expect(reasoning).toHaveAttribute("aria-expanded", "false");
    expect(container.querySelector('[data-slot="ai-reasoning-content"]')).not.toBeVisible();

    // Output: tool rows stay collapsed too; results appear only after clicking.
    const process = container.querySelector('[data-slot="run-process"]') as HTMLElement;
    const tool = within(process).getByRole("button", { name: /Bash\s*go test/ });
    expect(tool).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByText(/ok\s+podgents\/web/)).toBeNull();
  });
});
