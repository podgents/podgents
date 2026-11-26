import { afterEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";

import {
  DEFAULT_TOOL_STALL_MS,
  RunActivity,
  TOOL_STALL_STORAGE_KEY,
  resolveToolStallThresholdMs,
} from "@/components/topics/RunActivity";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import type { Agent } from "@/lib/catalog";
import { listRunLogs, streamRunLogs, type Run, type RunLogChunk, type Topic } from "@/lib/conversation";
import { PreferencesProvider } from "@/providers/preferences";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    listRunLogs: vi.fn(),
    streamRunLogs: vi.fn(async () => undefined),
  };
});

const TOPIC = {
  id: "topic-1",
  workspace_id: "ws-1",
  title: "Stall check",
  visibility: "public",
  mode: "free",
  status: "in_progress",
  owner: { kind: "user", id: "u1" },
  participants: [
    { kind: "user", id: "u1", name: "User", role: "owner" },
    { kind: "agent", id: "agent-1", name: "Gemini", role: "member" },
  ],
  subtopics: [],
  watermark: 1,
  pending_work: 1,
  version: 1,
} as unknown as Topic;

const AGENT = { id: "agent-1", name: "Gemini" } as unknown as Agent;
const directory = buildDirectory(TOPIC, [], [AGENT]);
const CONFIG = { baseUrl: "", workspaceId: "ws-1", token: "tok" };

function runningRun(overrides: Partial<Run> = {}): Run {
  return {
    id: "run-1",
    topic_id: "topic-1",
    agent_id: "agent-1",
    trigger: "mention",
    input_watermark: 1,
    state: "running",
    created_at: new Date(Date.now() - 20 * 60_000).toISOString(),
    updated_at: new Date().toISOString(),
    attempts: [],
    ...overrides,
  } as Run;
}

function wrap(node: React.ReactNode) {
  window.localStorage.setItem("podgents.locale", "zh-CN");
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        {node}
      </I18nProvider>
    </PreferencesProvider>
  );
}

afterEach(() => {
  window.localStorage.removeItem(TOOL_STALL_STORAGE_KEY);
  vi.clearAllMocks();
});

describe("tool stall warning in RunActivity", () => {
  it("resolves configurable threshold from override, storage, or 10-minute default", () => {
    expect(resolveToolStallThresholdMs()).toBe(DEFAULT_TOOL_STALL_MS);
    expect(resolveToolStallThresholdMs(120_000)).toBe(120_000);
    window.localStorage.setItem(TOOL_STALL_STORAGE_KEY, "5");
    expect(resolveToolStallThresholdMs()).toBe(5 * 60_000);
  });

  it("shows stall warning when collapsed and expanded without mutating state, and supports keep waiting / cancel", async () => {
    const staleAt = new Date(Date.now() - 12 * 60_000).toISOString();
    const chunks: RunLogChunk[] = [
      { id: 1, attempt_id: "a1", stream: "tool", content: "→ run_command: node visual-verify.mjs", created_at: staleAt },
    ];
    vi.mocked(listRunLogs).mockResolvedValue({ items: chunks, last_id: 1, has_more: false });
    const onStop = vi.fn();

    render(wrap(<RunActivity run={runningRun()} directory={directory} config={CONFIG} onStop={onStop} />));

    await waitFor(() => {
      expect(screen.getByText(/该命令已 12 分钟无输出/)).toBeInTheDocument();
    });

    // Expanding moves the warning inline onto the stalled tool step without duplicating it.
    fireEvent.click(screen.getByRole("button", { name: /run_command/ }));
    expect(screen.getAllByText(/该命令已 12 分钟无输出/)).toHaveLength(1);

    fireEvent.click(screen.getByRole("button", { name: "取消运行" }));
    expect(onStop).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: "继续等待" }));
    expect(screen.queryByText(/该命令已 12 分钟无输出/)).toBeNull();
  });

  it("does not flag a normal 40-minute step that keeps emitting output or already closed", async () => {
    const startAt = new Date(Date.now() - 40 * 60_000).toISOString();
    const freshAt = new Date(Date.now() - 2 * 60_000).toISOString();
    const chunks: RunLogChunk[] = [
      { id: 1, attempt_id: "a1", stream: "tool", content: "→ Bash: npm run build", created_at: startAt },
      { id: 2, attempt_id: "a1", stream: "tool", content: "  compiling chunk 42", created_at: freshAt },
    ];
    vi.mocked(listRunLogs).mockResolvedValue({ items: chunks, last_id: 2, has_more: false });

    render(wrap(<RunActivity run={runningRun()} directory={directory} config={CONFIG} onStop={vi.fn()} />));

    await waitFor(() => {
      expect(listRunLogs).toHaveBeenCalled();
    });
    expect(screen.queryByText(/无输出/)).toBeNull();
  });

  it("surfaces tool_idle signal immediately without waiting 10 minutes and clears once the tool closes", async () => {
    const justNow = new Date(Date.now() - 5_000).toISOString();
    const initialChunks: RunLogChunk[] = [
      { id: 1, attempt_id: "a1", stream: "tool", content: "→ run_command: node visual-verify.mjs", created_at: justNow },
      { id: 2, attempt_id: "a1", stream: "system", content: "!tool_idle:24h0m0s", created_at: justNow },
    ];
    vi.mocked(listRunLogs).mockResolvedValue({ items: initialChunks, last_id: 2, has_more: false });
    const onStop = vi.fn();

    const { rerender } = render(
      wrap(<RunActivity run={runningRun()} directory={directory} config={CONFIG} onStop={onStop} />),
    );

    await waitFor(() => {
      expect(screen.getByText(/该命令进入空闲等待，最长 24h0m0s/)).toBeInTheDocument();
    });

    // Expanding shows the idle wait notice inline on the open tool step without rendering raw marker text.
    fireEvent.click(screen.getByRole("button", { name: /run_command/ }));
    expect(screen.getAllByText(/该命令进入空闲等待，最长 24h0m0s/)).toHaveLength(1);
    expect(screen.queryByText(/!tool_idle/)).toBeNull();

    // Clicking keep waiting snoozes the notice; clicking cancel before snooze would trigger onStop.
    fireEvent.click(screen.getByRole("button", { name: "取消运行" }));
    expect(onStop).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole("button", { name: "继续等待" }));
    expect(screen.queryByText(/该命令进入空闲等待/)).toBeNull();

    // Once the run finishes, no idle warning remains.
    rerender(wrap(<RunActivity run={runningRun({ state: "succeeded" })} directory={directory} config={CONFIG} onStop={onStop} />));
    expect(screen.queryByText(/该命令进入空闲等待/)).toBeNull();
  });

  it("clears tool_idle warning as soon as new output resumes after idle", async () => {
    const justNow = new Date(Date.now() - 5_000).toISOString();
    let pushChunk: ((chunk: RunLogChunk) => void) | undefined;
    vi.mocked(listRunLogs).mockResolvedValue({
      items: [
        { id: 1, attempt_id: "a1", stream: "tool", content: "→ run_command: node visual-verify.mjs", created_at: justNow },
        { id: 2, attempt_id: "a1", stream: "system", content: "!tool_idle:24h0m0s", created_at: justNow },
      ],
      last_id: 2,
      has_more: false,
    });
    vi.mocked(streamRunLogs).mockImplementationOnce((_config, _runId, options) => {
      pushChunk = options.onChunk;
      return new Promise(() => undefined);
    });

    render(wrap(<RunActivity run={runningRun()} directory={directory} config={CONFIG} onStop={vi.fn()} />));

    await waitFor(() => {
      expect(screen.getByText(/该命令进入空闲等待，最长 24h0m0s/)).toBeInTheDocument();
      expect(pushChunk).toBeDefined();
    });

    act(() => {
      pushChunk?.({ id: 3, attempt_id: "a1", stream: "tool", content: "  resumed work", created_at: new Date().toISOString() });
    });

    await waitFor(() => {
      expect(screen.queryByText(/该命令进入空闲等待/)).toBeNull();
    });
  });

  it("clears standalone idle note warning once subsequent assistant output arrives", async () => {
    const justNow = new Date(Date.now() - 5_000).toISOString();
    let pushChunk: ((chunk: RunLogChunk) => void) | undefined;
    vi.mocked(listRunLogs).mockResolvedValue({
      items: [{ id: 1, attempt_id: "a1", stream: "system", content: "!tool_idle:24h0m0s", created_at: justNow }],
      last_id: 1,
      has_more: false,
    });
    vi.mocked(streamRunLogs).mockImplementationOnce((_config, _runId, options) => {
      pushChunk = options.onChunk;
      return new Promise(() => undefined);
    });

    render(wrap(<RunActivity run={runningRun()} directory={directory} config={CONFIG} onStop={vi.fn()} />));

    await waitFor(() => {
      expect(screen.getByText(/该命令进入空闲等待，最长 24h0m0s/)).toBeInTheDocument();
      expect(pushChunk).toBeDefined();
    });

    act(() => {
      pushChunk?.({ id: 2, attempt_id: "a1", stream: "assistant", content: "continuing response", created_at: new Date().toISOString() });
    });

    await waitFor(() => {
      expect(screen.queryByText(/该命令进入空闲等待/)).toBeNull();
    });
  });

  it("does not flag result-only tool steps whose opening call was truncated", async () => {
    const staleAt = new Date(Date.now() - 20 * 60_000).toISOString();
    vi.mocked(listRunLogs).mockResolvedValue({
      items: [{ id: 1, attempt_id: "a1", stream: "tool", content: "← Bash（succeeded）\n  done", created_at: staleAt }],
      last_id: 1,
      has_more: false,
    });

    render(wrap(<RunActivity run={runningRun()} directory={directory} config={CONFIG} onStop={vi.fn()} />));

    await waitFor(() => {
      expect(listRunLogs).toHaveBeenCalled();
    });
    expect(screen.queryByText(/无输出/)).toBeNull();
  });
});
