import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { ToastProvider } from "@/components/ui/toast";
import { RunActivity } from "@/components/topics/RunActivity";
import { RunDetailDialog } from "@/components/topics/RunDetailDialog";
import { buildDirectory } from "@/components/topics/directory";
import { buildRunSteps } from "@/components/topics/runLogSteps";
import { listRunLogs, type Run, type RunLogChunk, type Topic } from "@/lib/conversation";

vi.mock("@/hooks/useRunDetail", () => ({
  useTopicRun: () => ({ run: RUN, loading: false, failure: null, missing: false, reload: vi.fn() }),
}));
vi.mock("@/hooks/useCatalog", () => ({ useAgents: () => ({ data: [{ id: "agent", name: "pi" }] }), useMachines: () => ({ data: [] }) }));
vi.mock("@/lib/conversation", async (original) => ({
  ...(await original<typeof import("@/lib/conversation")>()),
  listRunLogs: vi.fn(),
  streamRunLogs: vi.fn(async () => undefined),
}));

const TOPIC = {
  id: "topic",
  title: "话题",
  mode: "directed",
  status: "in_progress",
  visibility: "public",
  owner: { kind: "user", id: "user" },
  participants: [
    { kind: "user", id: "user", name: "陈鹏", role: "owner" },
    { kind: "agent", id: "agent", name: "pi", role: "member" },
  ],
  subtopics: [],
  created_by: "user",
} as unknown as Topic;
const RUN = {
  id: "run",
  topic_id: "topic",
  agent_id: "agent",
  state: "succeeded",
  trigger: "mention",
  attempts: [],
  created_at: "2026-11-10T06:00:00Z",
  updated_at: "2026-11-10T06:00:03Z",
  usage: {},
} as unknown as Run;
const directory = buildDirectory(TOPIC, [], []);
const config = { baseUrl: "", workspaceId: "ws", token: "t" };
const noop = () => undefined;
const wrap = (node: React.ReactNode) => (
  <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
    <PreferencesProvider>
      <ToastProvider>{node}</ToastProvider>
    </PreferencesProvider>
  </I18nProvider>
);
const chunk = (id: number, stream: RunLogChunk["stream"], content: string, at: string): RunLogChunk => ({
  id,
  stream,
  content,
  created_at: at,
});
const listRunLogsMock = vi.mocked(listRunLogs);

// Body contains newlines: collapsed rows show a one-line preview; expanded rows keep line breaks.
const OUTPUT = `[{"id":"268c35e5","name":"shadcn"}]\n第二行正文`;

beforeEach(() => {
  listRunLogsMock.mockReset();
  listRunLogsMock.mockResolvedValue({
    items: [
      chunk(1, "tool", "→ Bash: curl -s /api/v1/skills", "2026-11-10T06:00:02Z"),
      chunk(2, "tool", "← Bash（succeeded）\n  {\"items\":[]}", "2026-11-10T06:00:03Z"),
      chunk(3, "assistant", OUTPUT, "2026-11-10T06:00:05Z"),
    ],
    last_id: 3,
    has_more: false,
  });
});

describe("运行过程与运行详情的内容行", () => {
  it("思考行把思考内容压成一行预览，长文仍然要展开才读", async () => {
    const { container } = render(wrap(<RunActivity run={RUN} directory={directory} config={config} />));

    // Finished runs are collapsed by default; expand the trace first.
    fireEvent.click(container.querySelector('[data-slot="trace-collapsible-trigger"]') as HTMLElement);
    await waitFor(() => expect(container.querySelector('[data-slot="ai-reasoning-trigger"]')).not.toBeNull());

    const row = container.querySelector('[data-slot="ai-reasoning-trigger"]') as HTMLElement;
    const preview = row.querySelector('[data-slot="process-preview"]');
    // Newlines collapse to spaces: reasoning occupies one line and CSS truncates overflow.
    expect(preview?.textContent).toBe("[{\"id\":\"268c35e5\",\"name\":\"shadcn\"}] 第二行正文");
    expect(preview?.getAttribute("class")).toContain("truncate");
    expect(preview?.getAttribute("title")).toBe("[{\"id\":\"268c35e5\",\"name\":\"shadcn\"}] 第二行正文");
    expect(container.querySelector('[data-slot="ai-reasoning-content"]')).not.toBeVisible();

    fireEvent.click(row);
    const body = container.querySelector('[data-slot="ai-reasoning-content"]');
    expect(body).toBeVisible();
    expect(body?.textContent).toContain("第二行正文");
  });

  it("运行详情里的输出内容折成一行，配图标与预览，展开读全文", async () => {
    render(wrap(<RunDetailDialog topicId="topic" runId="run" config={{ ...config, token: "test" }} onClose={noop} />));

    const dialog = screen.getByRole("dialog", { name: "pi 的运行" });
    const output = await within(dialog).findByRole("button", { name: /输出/ });
    const preview = output.querySelector('[data-slot="process-preview"]');
    expect(preview?.textContent).toBe("[{\"id\":\"268c35e5\",\"name\":\"shadcn\"}] 第二行正文");
    expect(preview?.getAttribute("class")).toContain("truncate");
    // Leading icon matches the reasoning row.
    expect(output.querySelector("svg.lucide-message-square-text")).not.toBeNull();
    expect(dialog.querySelector('[data-slot="ai-reasoning-content"]')).not.toBeVisible();

    fireEvent.click(output);
    const body = dialog.querySelector('[data-slot="ai-reasoning-content"]');
    expect(body).toBeVisible();
    // Expanded output preserves line breaks instead of the one-line preview.
    expect(body?.querySelector(".whitespace-pre-wrap")?.textContent).toBe(OUTPUT);
  });

  it("工具行的行尾元信息靠右：摘要吃掉剩余宽度，时间与行首同基线", async () => {
    render(wrap(<RunDetailDialog topicId="topic" runId="run" config={{ ...config, token: "test" }} onClose={noop} />));

    const dialog = screen.getByRole("dialog", { name: "pi 的运行" });
    const tool = await within(dialog).findByRole("button", { name: /Bash/ });
    const summary = [...tool.querySelectorAll("span")].find(
      (node) => node.getAttribute("title") === "curl -s /api/v1/skills",
    );
    expect(summary?.getAttribute("class")).toContain("flex-1");

    // Time column aligns with the leading text baseline; vertical centering keeps it stable when expanded.
    const row = tool.closest("[data-step]") as HTMLElement;
    expect(row.getAttribute("class")).toContain("items-baseline");
    const clock = row.querySelector(":scope > span");
    expect(clock?.getAttribute("class")).not.toContain("pt-1");
  });

  it("长结果被切成多段时，续段挂回同一条工具步骤，不另起一段说明", () => {
    // Real transcript: the 4000-byte limit splits one result into two chunks; the second has no ← prefix.
    const steps = buildRunSteps([
      chunk(1, "tool", "→ Bash: git log", "2026-11-10T06:00:00Z"),
      chunk(2, "tool", "← Bash（succeeded）\n  7b46315 feat: add run content rows\n  227de0e Merge", "2026-11-10T06:00:01Z"),
      chunk(3, "tool", "  2026-11-09 17:51:06 +0800 main chore: polish run details\n  2026-11-09 1…", "2026-11-10T06:00:01Z"),
      chunk(4, "tool", "→ Bash: echo done", "2026-11-10T06:00:02Z"),
    ]);

    expect(steps).toHaveLength(2);
    expect(steps[0]).toMatchObject({ kind: "tool", status: "succeeded" });
    // Continuation has transcript indentation stripped and is appended to the result, visible on expand instead of becoming an always-expanded note.
    expect(steps[0]?.result).toBe("7b46315 feat: add run content rows\n227de0e Merge\n2026-11-09 17:51:06 +0800 main chore: polish run details\n2026-11-09 1…");
    expect(steps.some((step) => step.kind === "note")).toBe(false);
  });
});

