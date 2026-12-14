import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { DecisionEditorDialog } from "@/components/topics/DecisionEditorDialog";
import { DecisionLedgerDialog } from "@/components/topics/DecisionLedgerDialog";
import { TopicDecisions } from "@/components/topics/TopicDecisions";
import {
  draftDecisionFromMessage,
  extractDecisionReferences,
  parseDecisionReferenceUrl,
} from "@/components/topics/decisionDisplay";
import { buildDirectory } from "@/components/topics/directory";
import type { TopicDecisionsState } from "@/hooks/useTopicDecisions";
import type { Message, TopicDecision } from "@/lib/conversation";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

const createTopicDecisionMock = vi.fn();
const updateTopicDecisionMock = vi.fn();
const deleteTopicDecisionMock = vi.fn();

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    createTopicDecision: (...args: unknown[]) => createTopicDecisionMock(...args),
    updateTopicDecision: (...args: unknown[]) => updateTopicDecisionMock(...args),
    deleteTopicDecision: (...args: unknown[]) => deleteTopicDecisionMock(...args),
  };
});

const CONFIG = { baseUrl: "", workspaceId: "ws-1", token: "tok-1" };
const noop = () => undefined;

const DIRECTORY = buildDirectory(
  null,
  [{ user_id: "u-1", display_name: "林澈", email: "linche@example.dev", role: "admin", app_ids: [] }],
  [{ id: "a-1", name: "架构助手", enabled: true } as never],
);

function makeDecision(overrides: Partial<TopicDecision> = {}): TopicDecision {
  return {
    id: "dec-1",
    workspace_id: "ws-1",
    topic_id: "topic-1",
    title: "采用独立表存储决定簿并保留消息序号出处",
    rationale: "避免污染消息正文，支持回跳定位与私有子话题脱敏",
    status: "active",
    decided_by: { kind: "user", id: "u-1", name: "林澈" },
    decided_at: "2026-12-14T08:00:00Z",
    source_topic_id: "topic-1",
    source_message_id: "msg-14",
    source_sequence: 14,
    source_kind: "message",
    source_excerpt: "拍板：用独立表存决定簿，PR 见 #165",
    references: [
      { url: "https://github.com/podgents/podgents/pull/165", title: "podgents/podgents#165", kind: "pull_request" },
    ],
    created_by: { kind: "user", id: "u-1", name: "林澈" },
    created_at: "2026-12-14T08:00:00Z",
    updated_at: "2026-12-14T08:00:00Z",
    ...overrides,
  };
}

function makeState(overrides: Partial<TopicDecisionsState> = {}): TopicDecisionsState {
  return {
    items: [],
    loading: false,
    failed: false,
    settled: true,
    reload: noop,
    upsert: noop,
    remove: noop,
    scope: "|ws-1|tok-1|topic-1",
    ...overrides,
  };
}

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

describe("decisionDisplay helpers", () => {
  it("extracts links while ignoring fenced and inline code", () => {
    const body = [
      "## 结论：采用方案 B",
      "参考 [实现 PR](https://github.com/podgents/podgents/pull/165) 与 https://github.com/podgents/podgents/issues/88。",
      "```ts",
      "const ignored = 'https://example.com/in-code-block';",
      "```",
      "行内 `https://example.com/inline` 忽略。",
    ].join("\n");

    const refs = extractDecisionReferences(body);
    expect(refs).toHaveLength(2);
    expect(refs[0]).toMatchObject({
      url: "https://github.com/podgents/podgents/pull/165",
      title: "实现 PR",
      kind: "pull_request",
    });
    expect(refs[1]).toMatchObject({
      url: "https://github.com/podgents/podgents/issues/88",
      kind: "issue",
    });
  });

  it("rejects non-http(s) URLs", () => {
    expect(parseDecisionReferenceUrl("javascript:alert(1)")).toBeNull();
    expect(parseDecisionReferenceUrl("not a url")).toBeNull();
    expect(parseDecisionReferenceUrl("https://github.com/podgents/podgents/pull/171")).toMatchObject({
      kind: "pull_request",
      title: "podgents/podgents#171",
    });
  });

  it("builds a prefilled decision draft from a message or subtopic conclusion", () => {
    const msg: Message = {
      id: "msg-9",
      topic_id: "topic-1",
      state: "processed",
      sequence: 9,
      author_kind: "system",
      author_id: "system",
      caused_by: "u-1",
      body_format: "markdown",
      body: "### 子话题结论：灰度周期定为 7 天\n详情见 https://github.com/podgents/podgents/pull/165",
      created_at: "2026-12-14T08:00:00Z",
    };

    const draft = draftDecisionFromMessage(msg, "u-fallback");
    expect(draft.title).toBe("子话题结论：灰度周期定为 7 天");
    expect(draft.sourceMessageId).toBe("msg-9");
    expect(draft.sourceSequence).toBe(9);
    expect(draft.decidedBy).toEqual({ kind: "user", id: "u-1" });
    expect(draft.references).toHaveLength(1);
  });
});

describe("TopicDecisions sidebar section", () => {
  it("renders empty state and record action", () => {
    const onCreate = vi.fn();
    render(wrap(<TopicDecisions state={makeState()} directory={DIRECTORY} onCreate={onCreate} />));
    expect(screen.getByText("暂无决定")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "记录" }));
    expect(onCreate).toHaveBeenCalledTimes(1);
  });

  it("shows provenance jump pill, PR link, and view-all overflow when > 4 items", () => {
    const onJump = vi.fn();
    const onOpenAll = vi.fn();
    const items = Array.from({ length: 5 }, (_, index) =>
      makeDecision({
        id: `dec-${index + 1}`,
        title: `决定条目 ${index + 1}`,
        source_sequence: 10 + index,
      }),
    );

    const { container } = render(
      wrap(
        <TopicDecisions
          state={makeState({ items })}
          directory={DIRECTORY}
          onCreate={noop}
          onOpenAll={onOpenAll}
          onJumpToSource={onJump}
        />,
      ),
    );

    expect(container.querySelectorAll('[data-slot="decision-row"]')).toHaveLength(4);
    fireEvent.click(screen.getByRole("button", { name: "定位原话 #10" }));
    expect(onJump).toHaveBeenCalledWith(expect.objectContaining({ id: "dec-1" }));

    fireEvent.click(screen.getByRole("button", { name: "查看全部" }));
    expect(onOpenAll).toHaveBeenCalledTimes(1);
  });

  it("renders restricted lock marker without jump trigger when provenance is hidden", () => {
    const onJump = vi.fn();
    render(
      wrap(
        <TopicDecisions
          state={makeState({
            items: [
              makeDecision({
                source_topic_id: undefined,
                source_message_id: undefined,
                source_sequence: undefined,
                source_excerpt: undefined,
                source_restricted: true,
              }),
            ],
          })}
          directory={DIRECTORY}
          onJumpToSource={onJump}
        />,
      ),
    );

    expect(document.querySelector('[data-slot="decision-provenance-restricted"]')).not.toBeNull();
    expect(document.querySelector('[data-slot="decision-provenance-jump"]')).toBeNull();
  });
});

describe("DecisionLedgerDialog & DecisionEditorDialog", () => {
  it("groups decisions by status tabs and closes when jumping to provenance", () => {
    const onClose = vi.fn();
    const onJump = vi.fn();
    render(
      wrap(
        <DecisionLedgerDialog
          open
          onClose={onClose}
          state={makeState({
            items: [
              makeDecision({ id: "d-active", title: "生效决定", status: "active", source_sequence: 14 }),
              makeDecision({ id: "d-old", title: "旧方案", status: "superseded", source_sequence: 4 }),
            ],
          })}
          directory={DIRECTORY}
          onCreate={noop}
          onEdit={noop}
          onJumpToSource={onJump}
        />,
      ),
    );

    expect(screen.getByRole("tab", { name: /全部/ })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /已替代/ })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "定位原话 #14" }));
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onJump).toHaveBeenCalledWith(expect.objectContaining({ id: "d-active" }));
  });

  it("creates a decision with provenance and PR link from draft", async () => {
    const saved = makeDecision({ id: "dec-new", title: "统一走独立表" });
    createTopicDecisionMock.mockResolvedValueOnce(saved);
    const onSaved = vi.fn();

    render(
      wrap(
        <DecisionEditorDialog
          open
          config={CONFIG}
          topicId="topic-1"
          topicTitle="存储方案评审"
          currentUserId="u-1"
          people={[{ kind: "user", id: "u-1", name: "林澈" }]}
          decision={null}
          draft={{
            title: "统一走独立表",
            sourceMessageId: "msg-14",
            sourceSequence: 14,
            sourceExcerpt: "拍板：统一走独立表",
            decidedBy: { kind: "user", id: "u-1" },
            references: [
              { url: "https://github.com/podgents/podgents/pull/165", title: "podgents/podgents#165", kind: "pull_request" },
            ],
          }}
          onClose={noop}
          onSaved={onSaved}
          onDeleted={noop}
        />,
      ),
    );

    expect(document.querySelector('[data-slot="decision-editor-provenance"]')).not.toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(createTopicDecisionMock).toHaveBeenCalledTimes(1));
    expect(createTopicDecisionMock).toHaveBeenCalledWith(
      CONFIG,
      "topic-1",
      expect.objectContaining({
        title: "统一走独立表",
        source_message_id: "msg-14",
        decided_by: { kind: "user", id: "u-1" },
      }),
    );
    expect(onSaved).toHaveBeenCalledWith(saved, true, "|ws-1|tok-1|topic-1");
  });

  it("discards stale save responses if topic changes while request is in flight", async () => {
    const deferred: { resolve?: (value: TopicDecision) => void } = {};
    createTopicDecisionMock.mockImplementationOnce(
      () =>
        new Promise<TopicDecision>((resolve) => {
          deferred.resolve = resolve;
        }),
    );
    const onSaved = vi.fn();

    const { rerender } = render(
      wrap(
        <DecisionEditorDialog
          open
          config={CONFIG}
          topicId="topic-1"
          topicTitle="话题 A"
          currentUserId="u-1"
          people={[{ kind: "user", id: "u-1", name: "林澈" }]}
          decision={null}
          draft={{
            title: "旧话题决定",
            sourceMessageId: "msg-1",
            sourceSequence: 1,
            sourceExcerpt: "旧话题原话",
            decidedBy: { kind: "user", id: "u-1" },
            references: [],
          }}
          onClose={noop}
          onSaved={onSaved}
          onDeleted={noop}
        />,
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    // Switch to another topic before the in-flight request resolves.
    rerender(
      wrap(
        <DecisionEditorDialog
          open
          config={CONFIG}
          topicId="topic-2"
          topicTitle="话题 B"
          currentUserId="u-1"
          people={[{ kind: "user", id: "u-1", name: "林澈" }]}
          decision={null}
          draft={null}
          onClose={noop}
          onSaved={onSaved}
          onDeleted={noop}
        />,
      ),
    );

    deferred.resolve?.(makeDecision({ id: "dec-stale", topic_id: "topic-1", title: "旧话题决定" }));
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(onSaved).not.toHaveBeenCalled();
  });

  it("omits read-only source_excerpt when editing rationale on an existing decision", async () => {
    const existing = makeDecision({
      id: "dec-edit-1",
      source_message_id: "msg-private-9",
      source_sequence: 9,
      source_excerpt: "私有子话题原话",
    });
    updateTopicDecisionMock.mockResolvedValueOnce({ ...existing, rationale: "仅更新理由" });
    const onSaved = vi.fn();

    render(
      wrap(
        <DecisionEditorDialog
          open
          config={CONFIG}
          topicId="topic-1"
          topicTitle="存储方案评审"
          currentUserId="u-1"
          people={[{ kind: "user", id: "u-1", name: "林澈" }]}
          decision={existing}
          draft={null}
          onClose={noop}
          onSaved={onSaved}
          onDeleted={noop}
        />,
      ),
    );

    fireEvent.change(screen.getByLabelText("原因"), { target: { value: "仅更新理由" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(updateTopicDecisionMock).toHaveBeenCalledTimes(1));
    const payload = updateTopicDecisionMock.mock.calls[0]?.[3] as Record<string, unknown>;
    expect(payload).not.toHaveProperty("source_excerpt");
    expect(payload).not.toHaveProperty("source_message_id");
    expect(payload.rationale).toBe("仅更新理由");
  });
});
