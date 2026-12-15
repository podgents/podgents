import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { AgentPresence } from "@/components/gent/AgentPresence";
import { MessageStream } from "@/components/topics/MessageStream";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Message, Run, Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })),
    streamRunLogs: vi.fn(async () => undefined),
  };
});

const noop = () => undefined;

function topic(mode: Topic["mode"]): Topic {
  return {
    id: "topic",
    workspace_id: "ws",
    title: "自由发言",
    visibility: "public",
    status: "in_progress",
    mode,
    owner: { kind: "user", id: "user" },
    participants: [
      { kind: "user", id: "user", name: "陈鹏", role: "owner" },
      { kind: "agent", id: "agent", name: "pi", role: "member" },
    ],
    subtopics: [],
    watermark: 2,
    pending_work: 0,
    created_by: "user",
    created_at: "2026-11-11T06:00:00Z",
    updated_at: "2026-11-11T06:00:00Z",
    version: 1,
  } as unknown as Topic;
}

const messages: Message[] = [
  {
    id: "m1",
    topic_id: "topic",
    state: "delivered",
    sequence: 1,
    author_kind: "user",
    author_id: "user",
    body_format: "markdown",
    body: "看一下运行卡片",
    created_at: "2026-11-11T06:00:00Z",
  },
  {
    id: "m2",
    topic_id: "topic",
    state: "processed",
    sequence: 2,
    author_kind: "agent",
    author_id: "agent",
    body_format: "markdown",
    body: "已经改完",
    created_at: "2026-11-11T06:01:00Z",
  },
];

function run(id: string, patch: Partial<Run>): Run {
  return {
    id,
    topic_id: "topic",
    agent_id: "agent",
    trigger: "free",
    input_watermark: 1,
    state: "succeeded",
    attempts: [],
    usage: { completeness: "complete" },
    created_at: "2026-11-11T06:00:00Z",
    updated_at: "2026-11-11T06:01:00Z",
    ...patch,
  } as Run;
}

const replied = run("run-replied", { result_outcome: "replied", result_message_id: "m2" });
const silent = run("run-silent", { result_outcome: "no_reply" });
const running = run("run-running", { state: "running", work_item_id: "work-1" });

function renderStream(mode: Topic["mode"], runs: Run[], items = messages) {
  const model = topic(mode);
  const directory = buildDirectory(model, [], []);
  return render(
    <I18nProvider available={["zh-CN", "en"]} preferred="en">
      <PreferencesProvider>
        <MessageStream
          topic={model}
          messages={items}
          workStates={[]}
          runs={runs}
          operations={[]}
          directory={directory}
          currentUserId="user"
          decidingId={null}
          decideFailure={null}
          onDecide={noop}
          onOpenSubtopic={noop}
          onDownload={noop}
          onPreviewAttachment={noop}
          hasEarlier={false}
          loadingEarlier={false}
          onLoadEarlier={noop}
        />
      </PreferencesProvider>
    </I18nProvider>,
  );
}

describe("free mode conversation", () => {
  it("no run cards at all, whether the run is active, replied or silent", () => {
    const { container } = renderStream("free", [running, replied, silent]);

    // Replies are ordinary message cards; progress is the agent avatar in the header.
    expect(screen.getByText("已经改完")).toBeInTheDocument();
    expect(container.querySelector("[data-run]")).toBeNull();
    expect(container.querySelector("[data-pending]")).toBeNull();
    expect(screen.queryByText(/Judged, no reply/i)).toBeNull();
  });

  it("does not measure each history row on scroll or animate the backlog", () => {
    const items = Array.from({ length: 50 }, (_, i) => ({ ...messages[0]!, id: "row" + i, sequence: i + 1 }));
    const { container } = renderStream("free", [], items);
    const viewport = container.querySelector<HTMLElement>('[data-slot="message-scroller-viewport"]')!;
    const rows = viewport.querySelectorAll<HTMLElement>('[data-message-id^="row"]');
    expect(rows).toHaveLength(items.length);
    expect(viewport.querySelectorAll('[data-message-id^="row"].animate-rise')).toHaveLength(1);
    const measure = vi.fn(() => new DOMRect());
    rows.forEach((row) => { row.getBoundingClientRect = measure; });
    fireEvent.scroll(viewport);
    expect(measure).not.toHaveBeenCalled();
  });

  it("directed mode still keeps the run history under its own message", () => {
    const { container } = renderStream("directed", [running, replied, silent]);

    expect(container.querySelector('[data-run="run-replied"]')).not.toBeNull();
    expect(container.querySelector('[data-run="run-running"]')).not.toBeNull();
    expect(container.querySelector('[data-pending="run:run-silent"]')).not.toBeNull();
  });
});

describe("presence chip", () => {
  it("opens the run detail when activated", () => {
    const onActivate = vi.fn();
    render(
      <I18nProvider available={["zh-CN", "en"]} preferred="en">
        <PreferencesProvider>
          <AgentPresence who="atlas" state="idle" name="Atlas" onActivate={onActivate} activateLabel="Open run details" />
        </PreferencesProvider>
      </I18nProvider>,
    );

    fireEvent.click(screen.getByRole("button", { name: /Atlas.*Open run details/i }));
    expect(onActivate).toHaveBeenCalledTimes(1);
  });

  it("is static without an action", () => {
    render(
      <I18nProvider available={["zh-CN", "en"]} preferred="en">
        <PreferencesProvider>
          <AgentPresence who="atlas" state="idle" name="Atlas" />
        </PreferencesProvider>
      </I18nProvider>,
    );

    expect(screen.queryByRole("button")).toBeNull();
    expect(screen.getByText("Atlas")).toBeInTheDocument();
  });
});
