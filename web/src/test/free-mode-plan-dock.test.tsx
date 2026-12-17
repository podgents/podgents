import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { FreeModePlanDock, selectFreeModePlanRuns } from "@/components/topics/FreeModePlanDock";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { listRunLogs, streamRunLogs, type Run, type RunLogChunk, type Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, listRunLogs: vi.fn(), streamRunLogs: vi.fn() };
});

const TOPIC = {
  id: "topic-free",
  workspace_id: "ws-1",
  title: "Free discussion",
  visibility: "public",
  mode: "free",
  status: "in_progress",
  owner: { kind: "user", id: "u1" },
  participants: [
    { kind: "user", id: "u1", name: "Owner", role: "owner" },
    { kind: "agent", id: "a1", name: "Gemini Neon", role: "member" },
    { kind: "agent", id: "a2", name: "Static Reviewer", role: "member" },
  ],
  subtopics: [],
  created_by: "u1",
  created_at: "2026-12-17T06:00:00Z",
  updated_at: "2026-12-17T06:00:00Z",
} as unknown as Topic;

function makeRun(id: string, patch: Partial<Run>): Run {
  return {
    id,
    topic_id: TOPIC.id,
    agent_id: "a1",
    state: "succeeded",
    trigger: "free",
    attempts: [],
    created_at: "2026-12-17T06:00:00Z",
    updated_at: "2026-12-17T06:00:30Z",
    ...patch,
  } as Run;
}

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
  created_at: `2026-12-17T06:00:${String(id).padStart(2, "0")}Z`,
});

const listRunLogsMock = vi.mocked(listRunLogs);
const streamRunLogsMock = vi.mocked(streamRunLogs);

function holdStream() {
  return new Promise<void>(() => undefined);
}

beforeEach(() => {
  listRunLogsMock.mockReset();
  listRunLogsMock.mockResolvedValue({ items: [], last_id: 0, has_more: false });
  streamRunLogsMock.mockReset();
  streamRunLogsMock.mockImplementation(() => holdStream());
});

describe("selectFreeModePlanRuns", () => {
  it("prefers active runs and skips newer no_reply runs when falling back to settled history", () => {
    const replied = makeRun("r1", {
      state: "succeeded",
      result_outcome: "replied",
      created_at: "2026-12-17T06:01:00Z",
    });
    const silent = makeRun("r2", {
      agent_id: "a2",
      state: "succeeded",
      result_outcome: "no_reply",
      created_at: "2026-12-17T06:02:00Z",
    });
    const active = makeRun("r3", {
      state: "running",
      created_at: "2026-12-17T06:03:00Z",
    });

    expect(selectFreeModePlanRuns([replied, silent, active], true).map((r) => r.id)).toEqual(["r3"]);
    expect(selectFreeModePlanRuns([replied, silent], true).map((r) => r.id)).toEqual(["r1"]);
    expect(selectFreeModePlanRuns([replied, silent], false)).toEqual([]);
  });
});

describe("FreeModePlanDock", () => {
  it("shows live plan expanded in full mode, updates over SSE, and opens run detail on click", async () => {
    let push: ((item: RunLogChunk) => void) | null = null;
    streamRunLogsMock.mockImplementation((_config, _runId, options) => {
      push = options.onChunk;
      return holdStream();
    });
    listRunLogsMock.mockResolvedValue({
      items: [
        chunk(
          1,
          "system",
          '!plan:{"steps":[{"title":"Inspect free mode","status":"completed"},{"title":"Add outer plan dock","status":"in_progress","active_form":"Adding outer plan dock"},{"title":"Verify visuals","status":"pending"}]}',
        ),
      ],
      last_id: 1,
      has_more: false,
    });
    const onOpenRun = vi.fn();
    const activeRun = makeRun("run-live", { state: "running" });

    const { container } = render(
      wrap(<FreeModePlanDock runs={[activeRun]} directory={directory} config={CONFIG} onOpenRun={onOpenRun} />),
    );

    await waitFor(() => expect(container.querySelector('[data-slot="run-plan"]')).not.toBeNull());
    const dock = container.querySelector('[data-slot="free-mode-plan-dock"]') as HTMLElement;
    expect(within(dock).getByText("Gemini Neon")).toBeInTheDocument();
    expect(within(dock).getByText("1/3")).toBeInTheDocument();
    expect(within(dock).getByText("Adding outer plan dock")).toBeInTheDocument();

    fireEvent.click(within(dock).getByRole("button", { name: "查看运行详情" }));
    expect(onOpenRun).toHaveBeenCalledWith("run-live");

    await waitFor(() => expect(push).not.toBeNull());
    act(() => {
      push?.(
        chunk(
          2,
          "system",
          '!plan:{"steps":[{"title":"Inspect free mode","status":"completed"},{"title":"Add outer plan dock","status":"completed"},{"title":"Verify visuals","status":"in_progress"}]}',
        ),
      );
    });

    await waitFor(() => expect(within(dock).getByText("2/3")).toBeInTheDocument());
  });

  it("renders nothing inside the dock when an active run emits no plan", async () => {
    listRunLogsMock.mockResolvedValue({
      items: [chunk(1, "tool", "→ read_file: MessageStream.tsx")],
      last_id: 1,
      has_more: false,
    });

    const { container } = render(
      wrap(<FreeModePlanDock runs={[makeRun("run-no-plan", { state: "running" })]} directory={directory} config={CONFIG} />),
    );

    await waitFor(() => expect(listRunLogsMock).toHaveBeenCalled());
    const dock = container.querySelector('[data-slot="free-mode-plan-dock"]') as HTMLElement;
    expect(dock.childElementCount).toBe(0);
  });

  it("renders latest settled plan collapsed in full mode and skips settled runs in compact mode", async () => {
    listRunLogsMock.mockResolvedValue({
      items: [
        chunk(
          1,
          "system",
          '!plan:{"steps":[{"title":"Inspect free mode","status":"completed"},{"title":"Verify visuals","status":"completed"}]}',
        ),
      ],
      last_id: 1,
      has_more: false,
    });
    const settled = makeRun("run-done", { state: "succeeded", result_outcome: "replied" });

    const { container: fullContainer } = render(
      wrap(<FreeModePlanDock runs={[settled]} directory={directory} config={CONFIG} />),
    );

    await waitFor(() => expect(fullContainer.querySelector('[data-slot="run-plan"]')).not.toBeNull());
    const trigger = fullContainer.querySelector('[data-slot="run-plan-trigger"]') as HTMLElement;
    expect(trigger).toHaveAttribute("aria-expanded", "false");
    expect(within(trigger).getByText("2/2")).toBeInTheDocument();

    fireEvent.click(trigger);
    expect(trigger).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("Inspect free mode")).toBeInTheDocument();

    listRunLogsMock.mockClear();
    const { container: compactContainer } = render(
      wrap(<FreeModePlanDock compact runs={[settled]} directory={directory} config={CONFIG} />),
    );
    expect(compactContainer.querySelector('[data-slot="free-mode-plan-dock"]')).toBeNull();
    expect(listRunLogsMock).not.toHaveBeenCalled();
  });
});
