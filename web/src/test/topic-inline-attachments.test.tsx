import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";

import { Composer } from "@/components/topics/Composer";
import { MessageItem } from "@/components/topics/MessageItem";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import { fetchFileBlob, type Message, type MessageAttachment, type Topic } from "@/lib/conversation";
import { editorOf } from "./editor";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, fetchFileBlob: vi.fn(async () => new Blob(["png"], { type: "image/png" })) };
});

/**
 * Body attachment references: `![name](attachment:<id>)` renders an inline image and
 * `[name](attachment:<id>)` renders a file chip; referenced attachments are not listed after the body.
 */

const ME = "u1";
const AGENT = { id: "agent-1", name: "Pi", visibility: "public", public: true, enabled: true, created_by: ME } as unknown as Agent;
const TOPIC = {
  id: "topic-1",
  workspace_id: "ws-1",
  title: "附件",
  visibility: "public",
  mode: "directed",
  status: "in_progress",
  owner: { kind: "user", id: ME },
  participants: [{ kind: "user", id: ME, name: "陈鹏", role: "owner" }],
  subtopics: [],
  watermark: 1,
  pending_work: 0,
  created_by: ME,
  created_at: "2026-11-10T09:00:00Z",
  updated_at: "2026-11-10T09:00:00Z",
  version: 1,
} as unknown as Topic;
const directory = buildDirectory(TOPIC, [], [AGENT]);
const CONFIG = { baseUrl: "", workspaceId: "ws-1", token: "t" };
const noop = () => undefined;

function attachment(overrides: Partial<MessageAttachment> = {}): MessageAttachment {
  return {
    file_id: "file-1",
    name: "截图.png",
    content_type: "image/png",
    size_bytes: 2048,
    status: "attached",
    ...overrides,
  } as MessageAttachment;
}

function message(body: string, attachments: MessageAttachment[]): Message {
  return {
    id: "m-1",
    topic_id: "topic-1",
    state: "delivered",
    sequence: 1,
    author_kind: "agent",
    author_id: AGENT.id,
    body_format: "markdown",
    body,
    attachments,
    created_at: "2026-11-10T09:00:00Z",
  } as unknown as Message;
}

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN"]} preferred="zh-CN">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

beforeEach(() => {
  Object.assign(URL, {
    createObjectURL: vi.fn(() => "blob:preview"),
    revokeObjectURL: vi.fn(),
  });
});

describe("正文里的附件", () => {
  it("图片写在正文里的位置就地渲染，不再追加一份附件组", async () => {
    const onPreview = vi.fn();
    const { container } = render(
      wrap(
        <MessageItem
          message={message("看这张：\n\n![截图.png](attachment:file-1)\n\n结论如上。", [attachment()])}
          directory={directory}
          currentUserId={ME}
          runs={[]}
          config={CONFIG}
          onDownload={noop}
          onPreviewAttachment={onPreview}
        />,
      ),
    );

    const card = container.querySelector('[data-slot="message-card"]') as HTMLElement;
    const image = card.querySelector('[data-slot="md-attachment-image"]');
    expect(image).not.toBeNull();
    // In the middle of the body, not in the trailing attachment group.
    expect(card.querySelector('[data-slot="attachment-group"]')).toBeNull();
    expect(card.textContent).toContain("看这张：");
    expect(card.textContent).toContain("结论如上。");
    await waitFor(() => expect(card.querySelector("img")).not.toBeNull());

    fireEvent.click(image as HTMLElement);
    expect(onPreview).toHaveBeenCalledWith(expect.objectContaining({ file_id: "file-1" }), expect.any(Array));
  });

  it("会话刷新时不重建正文里的图片，也不重复取文件", async () => {
    const fetchMock = vi.mocked(fetchFileBlob);
    fetchMock.mockClear();
    const body = "![截图.png](attachment:file-1)";
    const view = render(
      wrap(
        <MessageItem
          message={message(body, [attachment()])}
          directory={directory}
          currentUserId={ME}
          runs={[]}
          config={CONFIG}
          onDownload={noop}
          onPreviewAttachment={noop}
        />,
      ),
    );
    await waitFor(() => expect(view.container.querySelector("img")).not.toBeNull());
    const first = view.container.querySelector("img");

    const previewAfterRefresh = vi.fn();
    // A new snapshot on every event sync: same message, new callback and array identities.
    await act(async () => {
      view.rerender(
        wrap(
          <MessageItem
            message={message(body, [attachment()])}
            directory={directory}
            currentUserId={ME}
            runs={[]}
            config={{ ...CONFIG }}
            onDownload={() => undefined}
            onPreviewAttachment={previewAfterRefresh}
          />,
        ),
      );
    });

    expect(view.container.querySelector("img")).toBe(first);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    fireEvent.click(first!);
    expect(previewAfterRefresh).toHaveBeenCalledOnce();
  });

  it("非图片文件在原位是一枚可点的文件条", () => {
    const onDownload = vi.fn();
    render(
      wrap(
        <MessageItem
          message={message("产物见 [构建产物.zip](attachment:file-2)。", [attachment({ file_id: "file-2", name: "构建产物.zip", content_type: "application/zip" })])}
          directory={directory}
          currentUserId={ME}
          runs={[]}
          config={CONFIG}
          onDownload={onDownload}
        />,
      ),
    );

    const chip = screen.getByRole("button", { name: "下载 构建产物.zip" });
    expect(chip.textContent).toContain("ZIP");
    fireEvent.click(chip);
    expect(onDownload).toHaveBeenCalledWith(expect.objectContaining({ file_id: "file-2" }));
  });

  it("引用的文件不可用时写明，不显示破图", () => {
    const { container } = render(
      wrap(
        <MessageItem
          message={message("缺失：![](attachment:file-9)", [])}
          directory={directory}
          currentUserId={ME}
          runs={[]}
          config={CONFIG}
          onDownload={noop}
        />,
      ),
    );

    expect(container.querySelector('[data-slot="md-attachment-image"]')).toBeNull();
    expect(screen.getByRole("button", { name: "文件已不可用" })).toBeDisabled();
  });

  it("没有被引用的附件仍列在正文之后（例如只发了附件）", () => {
    const { container } = render(
      wrap(
        <MessageItem
          message={{ ...message("", [attachment()]), body_format: "attachment_only" } as Message}
          directory={directory}
          currentUserId={ME}
          runs={[]}
          config={CONFIG}
          onDownload={noop}
        />,
      ),
    );

    expect(container.querySelector('[data-slot="attachment-group"]')).not.toBeNull();
  });
});

describe("输入区的附件", () => {
  it("附件在输入区就是图片/文件组件，发送时按文档顺序写入正文", () => {
    const onSend = vi.fn();
    render(
      wrap(
        <Composer
          directory={directory}
          presence={new Map()}
          sending={false}
          failure={null}
          attachments={[
            { id: "file-shot", name: "shot.png", size: 2048, contentType: "image/png", status: "ready", previewUrl: "blob:local" },
            { id: "file-zip", name: "build.zip", size: 4096, contentType: "application/zip", status: "ready" },
          ]}
          onUpload={async () => undefined}
          onRemoveAttachment={noop}
          onSend={onSend}
          onOpenSubtopic={noop}
        />,
      ),
    );

    // The editor shows thumbnails and file chips, not markdown text.
    const editor = screen.getByRole("textbox");
    expect(editor.querySelector('img[alt="shot.png"]')).not.toBeNull();
    expect(editor.textContent).toContain("build.zip");
    expect(editor.textContent).not.toContain("attachment:");

    // Type before the attachments; the body keeps that order.
    act(() => {
      editorOf(editor).dispatch({ changes: { from: 0, insert: "看下这张截图" }, selection: { anchor: 5 } });
    });
    fireEvent.click(screen.getByRole("button", { name: "发送" }));

    expect(onSend).toHaveBeenCalledWith(
      "看下这张截图![shot.png](attachment:file-shot)[build.zip](attachment:file-zip)",
      [],
    );
  });

  it("上传中显示占位，上传中不能发送", () => {
    render(
      wrap(
        <Composer
          directory={directory}
          presence={new Map()}
          sending={false}
          failure={null}
          attachments={[
            { id: "draft-1", name: "shot.png", size: 2048, contentType: "image/png", status: "uploading", previewUrl: "blob:local" },
          ]}
          onUpload={async () => undefined}
          onRemoveAttachment={noop}
          onSend={noop}
          onOpenSubtopic={noop}
        />,
      ),
    );

    const chip = screen.getByRole("textbox").querySelector("[data-draft-id]");
    expect(chip?.getAttribute("data-state")).toBe("uploading");
    expect(chip?.getAttribute("aria-busy")).toBe("true");
    expect(screen.getByRole("button", { name: "发送" })).toBeDisabled();
  });

  it("只有附件没有文字也能发", () => {
    const onSend = vi.fn();
    render(
      wrap(
        <Composer
          directory={directory}
          presence={new Map()}
          sending={false}
          failure={null}
          attachments={[{ id: "file-zip", name: "build.zip", size: 4096, contentType: "application/zip", status: "ready" }]}
          onUpload={async () => undefined}
          onRemoveAttachment={noop}
          onSend={onSend}
          onOpenSubtopic={noop}
        />,
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: "发送" }));
    expect(onSend).toHaveBeenCalledWith("[build.zip](attachment:file-zip)", []);
  });
});
