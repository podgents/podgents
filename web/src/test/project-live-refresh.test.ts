import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, renderHook } from "@testing-library/react";
import type { EventEnvelope } from "@contracts/event-envelope";

import { useProjectDetails } from "@/hooks/useProjectDetails";
import { useProjectTasks, type ProjectEventStreamLike } from "@/hooks/useProjectTasks";
import type { Project, ProjectTask } from "@/lib/catalog";
import { TEST_NOW } from "@/test/fixtures";

const mocks = vi.hoisted(() => ({
  listProjectTasks: vi.fn(),
  getProject: vi.fn(),
  listProjects: vi.fn(),
}));

vi.mock("@/lib/projects", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/projects")>()),
  listProjectTasks: (...args: unknown[]) => mocks.listProjectTasks(...args),
}));

vi.mock("@/lib/catalog", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/catalog")>()),
  getProject: (...args: unknown[]) => mocks.getProject(...args),
  listProjects: (...args: unknown[]) => mocks.listProjects(...args),
}));

const CFG = { baseUrl: "", workspaceId: "ws-1", token: "tok" };

const TASK_1: ProjectTask = {
  id: "t-1",
  project_id: "p-1",
  seq: 1,
  key: "PAY-1",
  title: "Initial task",
  spec: "",
  status: "todo",
  priority: "medium",
  position: 0,
  topic_id: "task-topic-1",
  depends_on: [],
  blocked_by_count: 0,
  ready: true,
  created_at: TEST_NOW,
  updated_at: TEST_NOW,
  version: 1,
};

const PROJECT_1: Project = {
  id: "p-1",
  name: "Payments",
  description: "",
  links: [],
  apps: [],
  topics: [],
  avatar: "",
  created_by: "u-1",
  created_at: TEST_NOW,
  updated_at: TEST_NOW,
  version: 1,
};

function makeEvent(sequence: number, type: string, subject: Record<string, string>): EventEnvelope {
  return { sequence, type, subject } as unknown as EventEnvelope;
}

describe("Project workbench live auto-refresh hooks", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    mocks.listProjectTasks.mockReset();
    mocks.getProject.mockReset();
    mocks.listProjects.mockReset();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("reloads useProjectTasks on project.task.updated and run events even when unrelated SSE events follow immediately", async () => {
    mocks.listProjectTasks
      .mockResolvedValueOnce([TASK_1])
      .mockResolvedValueOnce([{ ...TASK_1, status: "in_progress", version: 2 }])
      .mockResolvedValueOnce([{ ...TASK_1, status: "done", version: 3 }]);

    const initial: ProjectEventStreamLike = { events: [], cursor: 10, resetCount: 0 };
    const { result, rerender } = renderHook(
      ({ stream }: { stream: ProjectEventStreamLike }) => useProjectTasks(CFG, "p-1", { enabled: true, stream }),
      { initialProps: { stream: initial } },
    );

    await act(async () => {
      await Promise.resolve();
    });
    expect(mocks.listProjectTasks).toHaveBeenCalledTimes(1);
    expect(result.current.tasks[0]?.status).toBe("todo");

    // Lead creates/updates a task and immediately streams a chat message within the 200ms debounce window.
    const taskEvent = makeEvent(11, "project.task.updated", { project_id: "p-1", task_id: "t-1" });
    const chatEvent = makeEvent(12, "message.created", { topic_id: "lead-topic-1" });
    rerender({ stream: { events: [taskEvent], cursor: 11, resetCount: 0 } });
    rerender({ stream: { events: [taskEvent, chatEvent], cursor: 12, resetCount: 0 } });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(mocks.listProjectTasks).toHaveBeenCalledTimes(2);
    expect(result.current.tasks[0]?.status).toBe("in_progress");

    // Task execution topic emits run.succeeded followed by an unrelated event and SSE reconnect reset.
    const runEvent = makeEvent(13, "run.succeeded", { topic_id: "task-topic-1" });
    const otherEvent = makeEvent(14, "presence.updated", { topic_id: "other-topic" });
    rerender({ stream: { events: [taskEvent, chatEvent, runEvent], cursor: 13, resetCount: 0 } });
    rerender({ stream: { events: [taskEvent, chatEvent, runEvent, otherEvent], cursor: 14, resetCount: 0 } });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(250);
    });
    expect(mocks.listProjectTasks).toHaveBeenCalledTimes(3);
    expect(result.current.tasks[0]?.status).toBe("done");
  });

  it("reloads useProjectDetails on project.task.updated even when unrelated SSE events arrive inside the debounce window", async () => {
    mocks.getProject
      .mockResolvedValueOnce(PROJECT_1)
      .mockResolvedValueOnce({ ...PROJECT_1, version: 2 });
    mocks.listProjects.mockResolvedValue([PROJECT_1]);

    const initial: ProjectEventStreamLike = { events: [], cursor: 5, resetCount: 0 };
    const { result, rerender } = renderHook(
      ({ stream }: { stream: ProjectEventStreamLike }) => useProjectDetails(CFG, "p-1", stream),
      { initialProps: { stream: initial } },
    );

    await act(async () => {
      await Promise.resolve();
    });
    expect(mocks.getProject).toHaveBeenCalledTimes(1);
    expect(result.current.project?.version).toBe(1);

    const taskEvent = makeEvent(6, "project.task.updated", { project_id: "p-1", task_id: "t-1" });
    const noiseEvent = makeEvent(7, "message.created", { topic_id: "lead-topic-1" });
    rerender({ stream: { events: [taskEvent], cursor: 6, resetCount: 0 } });
    rerender({ stream: { events: [taskEvent, noiseEvent], cursor: 7, resetCount: 0 } });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(300);
    });
    expect(mocks.getProject).toHaveBeenCalledTimes(2);
    expect(result.current.project?.version).toBe(2);
  });
});
