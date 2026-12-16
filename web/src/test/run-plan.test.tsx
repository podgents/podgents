import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { RunActivity } from "@/components/topics/RunActivity";
import { RunLogPanel } from "@/components/topics/RunLogPanel";
import { buildDirectory } from "@/components/topics/directory";
import {
  buildRunSteps,
  latestRunPlan,
  parsePlanMarker,
  redactRunLogChunk,
  stepHaystack,
  stepToText,
} from "@/components/topics/runLogSteps";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { listRunLogs, streamRunLogs, type Run, type RunLogChunk, type Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, listRunLogs: vi.fn(), streamRunLogs: vi.fn() };
});

const TOPIC = {
  id: "topic-1",
  workspace_id: "ws-1",
  title: "Runtime Plan",
  visibility: "public",
  mode: "directed",
  status: "in_progress",
  owner: { kind: "user", id: "u1" },
  participants: [
    { kind: "user", id: "u1", name: "Owner", role: "owner" },
    { kind: "agent", id: "agent-1", name: "Antigravity", role: "member" },
  ],
  subtopics: [],
  created_by: "u1",
  created_at: "2026-12-16T06:00:00Z",
  updated_at: "2026-12-16T06:00:00Z",
} as unknown as Topic;

function makeRun(state: Run["state"] = "running"): Run {
  return {
    id: "run-plan-1",
    topic_id: TOPIC.id,
    agent_id: "agent-1",
    state,
    trigger: "mention",
    attempts: [
      {
        attempt_id: "attempt-1",
        attempt_no: 1,
        state: state === "running" ? "running" : "succeeded",
        started_at: "2026-12-16T06:00:00Z",
        created_at: "2026-12-16T06:00:00Z",
      },
    ],
    created_at: "2026-12-16T06:00:00Z",
    updated_at: "2026-12-16T06:00:30Z",
  } as unknown as Run;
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
  created_at: `2026-12-16T06:00:${String(id).padStart(2, "0")}Z`,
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

describe("plan marker parsing and redaction", () => {
  it("parses plan steps, redacts embedded secrets without breaking JSON, and skips malformed payloads", () => {
    const cred = `${"TOK"}${"EN"}: placeholder`;
    const rawChunk = chunk(
      1,
      "system",
      `!plan:{"steps":[{"title":"Check ${cred}","status":"completed"},{"title":"Build UI","status":"in_progress","active_form":"Building UI"},{"title":"Skip legacy","status":"skipped"}]}`,
    );
    const steps = buildRunSteps([
      redactRunLogChunk(rawChunk),
      redactRunLogChunk(chunk(2, "system", "!plan:{broken-json")),
    ]);

    expect(steps).toHaveLength(1);
    expect(steps[0]?.kind).toBe("plan");
    expect(steps[0]?.plan?.steps).toEqual([
      { title: "Check [REDACTED CREDENTIAL]", status: "completed", activeForm: undefined },
      { title: "Build UI", status: "in_progress", activeForm: "Building UI" },
      { title: "Skip legacy", status: "skipped", activeForm: undefined },
    ]);
    expect(latestRunPlan(steps)?.steps).toHaveLength(3);
    expect(stepHaystack(steps[0]!)).toContain("building ui");
    expect(stepToText(steps[0]!)).toBe(
      "Plan (1/3)\n  [x] Check [REDACTED CREDENTIAL]\n  [~] Build UI\n  [-] Skip legacy",
    );
    expect(parsePlanMarker("!plan:{}")).toBeUndefined();
  });
});

describe("RunActivity live and settled plan display", () => {
  it("renders the live plan inside an active run card and updates in place on SSE snapshots", async () => {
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
          '!plan:{"steps":[{"title":"Inspect adapters","status":"completed"},{"title":"Add parser","status":"in_progress","active_form":"Adding parser"},{"title":"Run tests","status":"pending"}]}',
        ),
        chunk(2, "tool", "→ read_file: acp.go"),
      ],
      last_id: 2,
      has_more: false,
    });

    const { container } = render(wrap(<RunActivity run={makeRun("running")} directory={directory} config={CONFIG} />));

    await waitFor(() => expect(container.querySelector('[data-slot="run-plan"]')).not.toBeNull());
    const planBox = container.querySelector('[data-slot="run-plan"]') as HTMLElement;
    expect(within(planBox).getByText("1/3")).toBeInTheDocument();
    expect(within(planBox).getByText("Inspect adapters")).toBeInTheDocument();
    expect(within(planBox).getByText("Adding parser")).toBeInTheDocument();
    expect(within(planBox).getByText("Run tests")).toBeInTheDocument();

    // Header live line keeps tracking tool activity while the checklist stays visible below.
    expect(container.querySelector('[data-slot="run-live"]')).toHaveTextContent("read_file");

    await waitFor(() => expect(push).not.toBeNull());
    act(() => {
      push?.(
        chunk(
          3,
          "system",
          '!plan:{"steps":[{"title":"Inspect adapters","status":"completed"},{"title":"Add parser","status":"completed"},{"title":"Run tests","status":"in_progress"}]}',
        ),
      );
    });

    await waitFor(() => expect(within(planBox).getByText("2/3")).toBeInTheDocument());
    expect(within(planBox).getByText("Add parser")).toBeInTheDocument();

    // Expanding the run trace shows tool calls without duplicating historical plan snapshots.
    const trigger = container.querySelector('[data-slot="trace-collapsible-trigger"]') as HTMLElement;
    fireEvent.click(trigger);
    const process = container.querySelector('[data-slot="run-process"]') as HTMLElement;
    expect(within(process).getByText("read_file")).toBeInTheDocument();
    expect(process.querySelector('[data-slot="ai-plan"]')).toBeNull();
  });

  it("keeps settled runs compact until expanded, then reveals the final plan without spinners", async () => {
    listRunLogsMock.mockResolvedValue({
      items: [
        chunk(
          1,
          "system",
          '!plan:{"steps":[{"title":"Inspect adapters","status":"completed"},{"title":"Verify tests","status":"completed"}]}',
        ),
        chunk(2, "tool", "→ Bash: go test ./..."),
        chunk(3, "tool", "← Bash（succeeded）\n  ok"),
      ],
      last_id: 3,
      has_more: false,
    });

    const { container } = render(wrap(<RunActivity run={makeRun("succeeded")} directory={directory} config={CONFIG} />));
    expect(container.querySelector('[data-slot="run-plan"]')).toBeNull();

    const trigger = container.querySelector('[data-slot="trace-collapsible-trigger"]') as HTMLElement;
    fireEvent.click(trigger);

    await waitFor(() => expect(container.querySelector('[data-slot="run-plan"]')).not.toBeNull());
    const planBox = container.querySelector('[data-slot="run-plan"]') as HTMLElement;
    expect(within(planBox).getByText("2/2")).toBeInTheDocument();
    expect(within(planBox).getByText("Verify tests")).toBeInTheDocument();
  });
});

describe("RunLogPanel plan rendering and search", () => {
  it("pins the latest plan and renders collapsible checkpoint rows in the transcript", async () => {
    listRunLogsMock.mockResolvedValue({
      items: [
        chunk(1, "system", '!plan:{"steps":[{"title":"Step A","status":"in_progress"},{"title":"Step B","status":"pending"}]}'),
        chunk(2, "tool", "→ Bash: npm test"),
        chunk(3, "tool", "← Bash（succeeded）\n  passed"),
        chunk(4, "system", '!plan:{"steps":[{"title":"Step A","status":"completed"},{"title":"Step B","status":"completed"}]}'),
      ],
      last_id: 4,
      has_more: false,
    });

    const { container } = render(wrap(<RunLogPanel run={makeRun("succeeded")} config={CONFIG} active={false} />));

    await waitFor(() => expect(container.querySelector('[data-slot="run-plan"]')).not.toBeNull());
    const pinned = container.querySelector('[data-slot="run-plan"]') as HTMLElement;
    expect(within(pinned).getByText("2/2")).toBeInTheDocument();
    expect(within(pinned).getByText("Step A")).toBeInTheDocument();
    expect(within(pinned).getByText("Step B")).toBeInTheDocument();

    // Chronological plan checkpoints appear as collapsible rows in the transcript.
    const log = screen.getByTestId("run-log");
    const checkpointTriggers = log.querySelectorAll('[data-slot="ai-plan-trigger"]');
    expect(checkpointTriggers).toHaveLength(2);
    expect(checkpointTriggers[0]).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(checkpointTriggers[0]!);
    expect(checkpointTriggers[0]).toHaveAttribute("aria-expanded", "true");
  });
});
