import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { ToastProvider } from "@/components/ui/toast";
import { MessageItem } from "@/components/topics/MessageItem";
import { MessageStream } from "@/components/topics/MessageStream";
import { RunActivity } from "@/components/topics/RunActivity";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { buildDirectory } from "@/components/topics/directory";
import { listRunLogs, type Message, type Run, type RunLogChunk, type Topic } from "@/lib/conversation";

vi.mock("@/hooks/useRunDetail", () => ({ useTopicRun: () => ({ run: RUN, loading: false, failure: null, missing: false, reload: vi.fn() }) }));
vi.mock("@/hooks/useCatalog", () => ({ useAgents: () => ({ data: [{ id: "agent", name: "pi" }] }), useMachines: () => ({ data: [] }) }));
vi.mock("@/lib/conversation", async (original) => ({ ...await original<typeof import("@/lib/conversation")>(),
  listRunLogs: vi.fn(async () => ({ items: [{ id: 1, stream: "assistant", content: "正在核对消息样式", created_at: "2026-11-09T04:00:00Z" }], last_id: 1, has_more: false })),
  streamRunLogs: vi.fn(async () => undefined),
}));
const TOPIC = { id: "topic", title: "话题聊天页", mode: "directed", status: "in_progress", visibility: "public", owner: { kind: "user", id: "user" }, participants: [{ kind: "user", id: "user", name: "陈鹏", role: "owner" }, { kind: "agent", id: "agent", name: "pi", role: "member" }], subtopics: [], created_by: "user" } as unknown as Topic;
const RUN = { id: "run", topic_id: "topic", agent_id: "agent", state: "succeeded", trigger: "mention", attempts: [], created_at: "2026-11-09T04:00:00Z", updated_at: "2026-11-09T04:00:03Z", usage: {} } as unknown as Run;
const listRunLogsMock = vi.mocked(listRunLogs);
const directory = buildDirectory(TOPIC, [], []);
const noop = () => undefined;
const wrap = (node: React.ReactNode) => <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN"><PreferencesProvider><ToastProvider>{node}</ToastProvider></PreferencesProvider></I18nProvider>;
const message = (id: string, kind: "user" | "agent"): Message => ({ id, author_kind: kind, author_id: kind, body: "消息内容", body_format: "markdown", round_id: id, created_at: "2026-11-09T04:00:00Z" } as Message);

const chunk = (id: number, stream: RunLogChunk["stream"], content: string, at: string): RunLogChunk => ({
  id,
  stream,
  content,
  created_at: at,
});

beforeEach(() => {
  listRunLogsMock.mockReset();
  listRunLogsMock.mockResolvedValue({
    items: [chunk(1, "assistant", "正在核对消息样式", "2026-11-09T04:00:00Z")],
    last_id: 1,
    has_more: false,
  });
});

describe("话题聊天页", () => {
  it("双方都用卡片承载正文：自己的靠右、不带头像", () => {
    const { container } = render(wrap(<>{[message("m1", "user"), message("m2", "agent")].map((item) => <MessageItem key={item.id} message={item} directory={directory} currentUserId="user" runs={[]} onDownload={noop} />)}</>));
    const rows = [...container.querySelectorAll('[data-slot="message"]')];
    expect(rows.map((node) => node.getAttribute("data-align"))).toEqual(["end", "start"]);
    const cards = [...container.querySelectorAll('[data-slot="message-card"]')];
    expect(cards.map((node) => node.getAttribute("data-variant"))).toEqual(["mine", "agent"]);
    // No avatar on the user's side; keep it on the other side.
    expect(rows[0]?.querySelector('[data-slot="message-avatar"]')).toBeNull();
    expect(rows[1]?.querySelector('[data-slot="message-avatar"]')).not.toBeNull();
    for (const node of rows) expect(node.className).not.toContain("hover:bg");
  });
  it.each(["directed", "free"] as const)("%s 模式没有轮次分隔、结束提示或静默块", (mode) => {
    const { container } = render(wrap(<MessageStream topic={{ ...TOPIC, mode }} messages={[message("r1", "user"), message("r2", "agent")]} workStates={[]} runs={[]} operations={[]} directory={directory} currentUserId="user" decidingId={null} decideFailure={null} onDecide={noop} onOpenSubtopic={noop} onDownload={noop} onPreviewAttachment={noop} hasEarlier={false} loadingEarlier={false} onLoadEarlier={noop} />));
    expect(container.querySelector('[data-round], [data-round-ended], .silence')).toBeNull();
    expect(container.textContent).not.toMatch(/第.*轮|静默|结束本轮/);
  });
  it("运行时也只折叠，点开才铺过程", () => {
    const { container } = render(wrap(<RunActivity run={{ ...RUN, state: "running" }} directory={directory} />));
    const trigger = container.querySelector('[data-slot="trace-collapsible-trigger"]') as HTMLElement;
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute("aria-expanded", "true");
    expect(screen.queryByText("运行详情")).toBeNull();
  });
  it("结束后同样收起，可以再点开", () => {
    render(wrap(<RunActivity run={RUN} directory={directory} />));
    const trigger = screen.getByRole("button", { name: /成功/ });
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("button", { name: "pi 的运行" })).toBeNull();
    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute("aria-expanded", "true");
    expect(screen.queryByText("运行详情")).toBeNull();
  });
  it("详情使用有名称的 Dialog，过程与运行信息通过页签切换", async () => {
    const onClose = vi.fn();
    render(wrap(<RunDetailDialog topicId="topic" runId="run" config={{ baseUrl: "", workspaceId: "ws", token: "test" }} onClose={onClose} />));
    const dialog = screen.getByRole("dialog", { name: "pi 的运行" });
    expect(await within(dialog).findByText("正在核对消息样式")).toBeInTheDocument();
    const details = within(dialog).getByRole("tab", { name: "运行信息" });
    expect(details).toHaveAttribute("aria-selected", "false");
    fireEvent.mouseDown(details, { button: 0, ctrlKey: false });
    expect(details).toHaveAttribute("aria-selected", "true");
    expect(within(dialog).getByText("触发来源")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "关闭" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("过程按 AI Elements 的思考与工具行展开，不包含详情入口", async () => {
    listRunLogsMock.mockResolvedValue({
      items: [
        chunk(1, "assistant", "先看组件，再跑测试。\n再确认样式。", "2026-11-09T04:00:00Z"),
        chunk(2, "tool", "→ Bash: go test ./...", "2026-11-09T04:00:05Z"),
        chunk(3, "tool", "← Bash（succeeded）\n  Test Files 43 passed", "2026-11-09T04:00:20Z"),
      ],
      last_id: 3,
      has_more: false,
    });
    const { container } = render(wrap(<RunActivity run={{ ...RUN, state: "running" }} directory={directory} config={{ baseUrl: "", workspaceId: "ws", token: "t" }} />));

    // Collapsed by default: header shows the current step; expanding reveals the steps.
    await waitFor(() => expect(screen.getByText("go test ./...")).toBeInTheDocument());
    expect(screen.getByText("Bash")).toBeInTheDocument();
    const card = container.querySelector('[data-slot="trace-collapsible-trigger"]') as HTMLElement;
    expect(card).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(card);
    const process = container.querySelector('[data-slot="run-process"]') as HTMLElement;

    // Reasoning section: collapsed view is a one-line preview; expand to read the full text.
    const reasoning = process.querySelector('[data-slot="ai-reasoning-trigger"]');
    expect(reasoning).not.toBeNull();
    expect(reasoning?.querySelector('[data-slot="process-preview"]')?.textContent).toBe("先看组件，再跑测试。 再确认样式。");
    expect(container.querySelector('[data-slot="ai-reasoning-content"]')).not.toBeVisible();
    fireEvent.click(reasoning as HTMLElement);
    expect(container.querySelector('[data-slot="ai-reasoning-content"]')).toBeVisible();
    expect(container.querySelector('[data-slot="ai-reasoning-content"]')?.textContent).toContain("再确认样式。");

    // Tool row: click to reveal output.
    expect(screen.queryByText(/Test Files 43 passed/)).toBeNull();
    fireEvent.click(within(process).getByRole("button", { name: /Bash\s*go test/ }));
    expect(screen.getByText(/Test Files 43 passed/)).toBeInTheDocument();

    expect(screen.queryByText("运行详情")).toBeNull();
    for (const arrow of container.querySelectorAll('[data-slot="process-chevron"]')) {
      expect(arrow.classList.contains("lucide-chevron-right")).toBe(true);
      expect(arrow.getAttribute("class")).toContain("rotate-90");
      expect(arrow.getAttribute("class")).not.toContain("ic ");
    }
  });

  it("没有输出的工具是普通行，不显示空折叠入口", async () => {
    listRunLogsMock.mockResolvedValue({ items: [chunk(1, "tool", "→ Bash: npm test", "2026-11-09T04:00:00Z")], last_id: 1, has_more: false });
    const { container } = render(wrap(<RunActivity run={{ ...RUN, state: "running" }} directory={directory} config={{ baseUrl: "", workspaceId: "ws", token: "t" }} />));
    fireEvent.click(container.querySelector('[data-slot="trace-collapsible-trigger"]') as HTMLElement);
    const process = container.querySelector('[data-slot="run-process"]') as HTMLElement;
    await waitFor(() => expect(within(process).getByText("npm test")).toBeInTheDocument());
    expect(container.querySelector('[data-slot="ai-tool-line"]')).toBeInTheDocument();
    expect(container.querySelector('[data-slot="ai-tool-trigger"]')).toBeNull();
  });

  it("不超过 20 步时过程全部铺开，不显示更早入口", async () => {
    const items = Array.from({ length: 12 }, (_, index) => chunk(index + 1, "tool", `→ Read: file-${index}.ts`, "2026-11-09T04:00:00Z"));
    listRunLogsMock.mockResolvedValue({ items, last_id: 12, has_more: false });
    const { container } = render(wrap(<RunActivity run={{ ...RUN, state: "running" }} directory={directory} config={{ baseUrl: "", workspaceId: "ws", token: "t" }} />));
    fireEvent.click(container.querySelector('[data-slot="trace-collapsible-trigger"]') as HTMLElement);
    const process = container.querySelector('[data-slot="run-process"]') as HTMLElement;
    await waitFor(() => expect(within(process).getByText("file-0.ts")).toBeInTheDocument());
    expect(within(process).getByText("file-11.ts")).toBeInTheDocument();
    expect(within(process).queryByText(/还有 \d+ 步/)).toBeNull();
    expect(process.querySelectorAll("button")).toHaveLength(0);
    expect(screen.queryByRole("button", { name: "pi 的运行" })).toBeNull();
  });

  it("过程上限 20 步，更早的从顶部入口打开运行详情", async () => {
    const items = Array.from({ length: 25 }, (_, index) =>
      chunk(index + 1, "tool", `→ Read: file-${index}.ts`, "2026-11-09T04:00:00Z"),
    );
    listRunLogsMock.mockResolvedValue({ items, last_id: 25, has_more: false });
    const open = vi.fn();
    const { container } = render(
      wrap(
        <RunActivity
          run={{ ...RUN, state: "running" }}
          directory={directory}
          config={{ baseUrl: "", workspaceId: "ws", token: "t" }}
          onOpenRun={open}
        />,
      ),
    );
    fireEvent.click(container.querySelector('[data-slot="trace-collapsible-trigger"]') as HTMLElement);
    const process = container.querySelector('[data-slot="run-process"]') as HTMLElement;

    await waitFor(() => expect(within(process).getByText("file-24.ts")).toBeInTheDocument());
    expect(within(process).queryByText("file-4.ts")).toBeNull();
    expect(within(process).getByText("file-5.ts")).toBeInTheDocument();

    const entry = screen.getByRole("button", { name: /更早的 5 步/ });
    expect(entry.textContent).toContain("更早的 5 步");
    fireEvent.click(entry);
    expect(open).toHaveBeenCalledTimes(1);
  });

  it("运行详情以转录为主体，工具收起且保留时间偏移", async () => {
    listRunLogsMock.mockResolvedValue({
      items: [
        chunk(1, "assistant", "核对组件。", "2026-11-09T04:00:02Z"),
        chunk(2, "tool", "→ Read: engine.go", "2026-11-09T04:00:04Z"),
        chunk(3, "tool", "← Read（succeeded）\n  已读", "2026-11-09T04:00:06Z"),
      ],
      last_id: 3,
      has_more: false,
    });
    render(wrap(<RunDetailDialog topicId="topic" runId="run" config={{ baseUrl: "", workspaceId: "ws", token: "test" }} onClose={noop} />));

    const dialog = screen.getByRole("dialog", { name: "pi 的运行" });
    expect(within(dialog).getByText("成功")).toBeInTheDocument();
    await waitFor(() => expect(within(dialog).getByText("engine.go")).toBeInTheDocument());
    expect(dialog.querySelector('[data-slot="run-timeline"]')).toBeNull();
    expect(within(dialog).queryByText("已读")).toBeNull();
    fireEvent.click(within(dialog).getByRole("button", { name: /Read.*engine.go/ }));
    expect(within(dialog).getByText("已读")).toBeInTheDocument();
    const rows = await within(dialog).findAllByText(/^\+\d\d:\d\d$/);
    expect(rows.length).toBeGreaterThan(0);
    expect(within(dialog).getByText("engine.go")).toBeInTheDocument();
  });
});

