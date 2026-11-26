import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { Composer } from "@/components/topics/Composer";
import { MessageStream } from "@/components/topics/MessageStream";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { editorText, typeInto } from "./editor";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import type { Message, Run, Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    listRunLogs: vi.fn(async () => ({ items: [], last_id: 0, has_more: false })),
    streamRunLogs: vi.fn(async () => undefined),
  };
});

/**
 * The message stream does not register history messages as scroll anchors.
 * The composer hides reply-mode hints; the top-right button only expands the input.
 */

const ME = "u1";

const AGENT = {
  id: "agent-1",
  name: "pi",
} as unknown as Agent;

const TOPIC = {
  id: "topic-1",
  workspace_id: "ws-1",
  title: "滚动与输入区",
  visibility: "public",
  mode: "free",
  status: "in_progress",
  owner: { kind: "user", id: ME },
  participants: [
    { kind: "user", id: ME, name: "陈鹏", role: "owner" },
    { kind: "agent", id: "agent-1", name: "pi", role: "member" },
  ],
  subtopics: [],
  watermark: 4,
  pending_work: 0,
  created_by: ME,
  created_at: "2026-11-05T06:00:00Z",
  updated_at: "2026-11-05T06:00:00Z",
  version: 3,
} as unknown as Topic;

const directory = buildDirectory(TOPIC, [], [AGENT]);

function message(sequence: number, author: "user" | "agent", body: string): Message {
  return {
    id: `m-${sequence}`,
    topic_id: TOPIC.id,
    state: "delivered",
    sequence,
    author_kind: author,
    author_id: author === "user" ? ME : "agent-1",
    body_format: "markdown",
    body,
    created_at: new Date(1757000000000 + sequence * 60000).toISOString(),
  };
}

const RUN = {
  id: "run-1",
  topic_id: TOPIC.id,
  agent_id: "agent-1",
  trigger: "free",
  input_watermark: 4,
  state: "running",
} as unknown as Run;

function renderStream(messages: Message[], runs: Run[]) {
  return render(
    <PreferencesProvider>
      <I18nProvider>
        <MessageStream
          topic={TOPIC}
          messages={messages}
          workStates={[]}
          runs={runs}
          operations={[]}
          directory={directory}
          currentUserId={ME}
          decidingId={null}
          decideFailure={null}
          onDecide={() => undefined}
          onOpenSubtopic={() => undefined}
          onDownload={() => undefined}
          onPreviewAttachment={() => undefined}
          hasEarlier={false}
          loadingEarlier={false}
          onLoadEarlier={() => undefined}
        />
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("会话流的滚动锚点", () => {
  it("历史消息与被替换的思考中条目都不登记锚点", () => {
    const history = [message(1, "user", "我的提问"), message(2, "agent", "回答")];
    const view = renderStream(history, [RUN]);
    // First render registers no anchors; unregistered anchors are treated as new and scroll to top.
    expect(document.querySelectorAll('[data-scroll-anchor="true"]')).toHaveLength(0);

    view.rerender(
      <PreferencesProvider>
        <I18nProvider>
          <MessageStream
            topic={TOPIC}
            messages={[...history, message(3, "agent", "Agent 的回复")]}
            workStates={[]}
            runs={[]}
            operations={[]}
            directory={directory}
            currentUserId={ME}
            decidingId={null}
            decideFailure={null}
            onDecide={() => undefined}
            onOpenSubtopic={() => undefined}
            onDownload={() => undefined}
            onPreviewAttachment={() => undefined}
            hasEarlier={false}
            loadingEarlier={false}
            onLoadEarlier={() => undefined}
          />
        </I18nProvider>
      </PreferencesProvider>,
    );

    // Replacing the thinking item with a reply keeps no anchors, so scroll position is unchanged.
    expect(screen.queryByText("我的提问")).toBeInTheDocument();
    expect(document.querySelectorAll('[data-scroll-anchor="true"]')).toHaveLength(0);
  });
});

describe("输入区", () => {
  function renderComposer(onSend: () => void = () => undefined) {
    window.localStorage.setItem("podgents.locale", "zh-CN");
    return render(
      <PreferencesProvider>
        <I18nProvider>
          <Composer
            directory={directory}
            presence={new Map()}
            sending={false}
            failure={null}
            attachments={[]}
          onUpload={async () => undefined}
          onRemoveAttachment={() => undefined}
            onSend={onSend}
            onOpenSubtopic={() => undefined}
          />
        </I18nProvider>
      </PreferencesProvider>,
    );
  }

  it("Enter 换行，⌘Enter 发送", () => {
    const onSend = vi.fn();
    renderComposer(onSend);
    const editor = screen.getByRole("textbox");
    typeInto(editor, "第一行");

    fireEvent.keyDown(editor, { key: "Enter", code: "Enter" });
    typeInto(editor, "第二行");
    expect(editorText(editor)).toBe("第一行\n第二行");
    expect(onSend).not.toHaveBeenCalled();

    // `Mod` is Ctrl outside macOS, which is what jsdom reports.
    fireEvent.keyDown(editor, { key: "Enter", code: "Enter", ctrlKey: true });
    expect(onSend).toHaveBeenCalledWith("第一行\n第二行", []);
  });

  it("不再显示发言模式说明", () => {
    renderComposer();
    expect(screen.queryByText(/自主判断是否回应/)).toBeNull();
    expect(screen.queryByText(/只回应被 @ 的 Agent/)).toBeNull();
  });

  it("快捷键提示只在占位文案里，卡片下方不再单独一行", () => {
    const { container } = renderComposer();
    const editor = screen.getByRole("textbox");
    expect(editorText(editor)).toBe("");
    expect(editor.querySelector(".cm-placeholder")?.textContent).toContain("⌘Enter 发送 · Enter 换行");
    // The input's accessible name stays short and omits keyboard shortcuts.
    expect(editor.getAttribute("aria-label")).toBe("发送消息，@ 提及成员或智能体…");
    expect(container.querySelector("kbd")).toBeNull();
  });

  it("右上角的小按钮加高输入框，再点收回", () => {
    const { container } = renderComposer();
    const surface = () => container.querySelector('[data-slot="composer-editor"]') as HTMLElement;
    const toggle = screen.getByRole("button", { name: "加高输入框" });
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    expect(surface().className).toContain("min-h-[60px]");

    fireEvent.click(toggle);
    expect(screen.getByRole("button", { name: "收回输入框" })).toHaveAttribute("aria-pressed", "true");
    expect(surface().className).toContain("min-h-[180px]");

    fireEvent.click(screen.getByRole("button", { name: "收回输入框" }));
    expect(surface().className).toContain("min-h-[60px]");
  });
});

