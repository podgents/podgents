import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { Composer } from "@/components/topics/Composer";
import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { ToastProvider } from "@/components/ui/toast";
import { editorText, typeInto } from "./editor";
import { buildDirectory } from "@/components/topics/directory";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent } from "@/lib/catalog";
import type { DraftAttachment } from "@/hooks/useAttachmentDraft";
import type { Topic } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    createTopic: vi.fn(async () => ({ id: "topic-9" })),
    fetchFileBlob: vi.fn(async () => new Blob(["png"], { type: "image/png" })),
  };
});

/**
 * Local composer drafts: text survives navigation, refresh, and failed sends.
 * The draft key is the topic itself; attachments are referenced inline as `attachment:<id>`, and server files restore them to the composer.
 */

const TOPIC = {
  id: "topic-1",
  workspace_id: "ws-1",
  title: "草稿",
  visibility: "public",
  mode: "directed",
  status: "in_progress",
  owner: { kind: "user", id: "u1" },
  participants: [
    { kind: "user", id: "u1", name: "陈鹏", role: "owner" },
    { kind: "agent", id: "agent-1", name: "pi", role: "member" },
  ],
  subtopics: [],
  watermark: 1,
  pending_work: 0,
  created_by: "u1",
  created_at: "2026-11-10T09:00:00Z",
  updated_at: "2026-11-10T09:00:00Z",
  version: 1,
} as unknown as Topic;

const AGENT = { id: "agent-1", name: "pi" } as unknown as Agent;
const directory = buildDirectory(TOPIC, [], [AGENT]);

function wrap(node: React.ReactNode) {
  window.localStorage.setItem("podgents.locale", "zh-CN");
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

interface ComposerOptions {
  draftId?: string;
  onSend?: (text: string, mentions: string[]) => void | Promise<boolean>;
  attachments?: DraftAttachment[];
  onRestoreAttachments?: (items: DraftAttachment[]) => void;
}

function composerElement({ draftId = "topic-1", onSend = async () => true, attachments = [], onRestoreAttachments }: ComposerOptions = {}) {
  return (
    <Composer
      directory={directory}
      presence={new Map()}
      sending={false}
      failure={null}
      attachments={attachments}
      onUpload={async () => undefined}
      onRemoveAttachment={() => undefined}
      draftId={draftId}
      onRestoreAttachments={onRestoreAttachments}
      onSend={onSend}
      onOpenSubtopic={() => undefined}
    />
  );
}

function composer(options: ComposerOptions = {}) {
  return wrap(composerElement(options));
}

/** Type into the editor through its document view. */
const type = typeInto;

describe("输入区的本地草稿", () => {
  it("切走再回来，正文还在", () => {
    const first = render(composer());
    type(screen.getByRole("textbox"), "写了一半的话");
    first.unmount();

    render(composer());
    expect(editorText(screen.getByRole("textbox"))).toBe("写了一半的话");
  });

  it("换到别的话题不串草稿，回到原话题接着写", () => {
    const first = render(composer({ draftId: "topic-1" }));
    type(screen.getByRole("textbox"), "话题一的话");
    first.unmount();

    const second = render(composer({ draftId: "topic-2" }));
    expect(editorText(screen.getByRole("textbox"))).toBe("");
    second.unmount();

    render(composer({ draftId: "topic-1" }));
    expect(editorText(screen.getByRole("textbox"))).toBe("话题一的话");
  });

  it("切话题时不重挂输入区，正文照样按话题分开", () => {
    const { rerender } = render(wrap(composerElement({ draftId: "topic-1" })));
    type(screen.getByRole("textbox"), "话题一的话");

    rerender(wrap(composerElement({ draftId: "topic-2" })));
    expect(editorText(screen.getByRole("textbox"))).toBe("");
    type(screen.getByRole("textbox"), "话题二的话");

    rerender(wrap(composerElement({ draftId: "topic-1" })));
    expect(editorText(screen.getByRole("textbox"))).toBe("话题一的话");

    rerender(wrap(composerElement({ draftId: "topic-2" })));
    expect(editorText(screen.getByRole("textbox"))).toBe("话题二的话");
  });

  it("没发出去就留在原地，草稿不动", async () => {
    const onSend = vi.fn(async () => false);
    render(composer({ onSend }));
    const editor = screen.getByRole("textbox");
    type(editor, "这条没发出去");

    fireEvent.click(screen.getByRole("button", { name: "发送" }));
    await waitFor(() => expect(onSend).toHaveBeenCalledTimes(1));
    await waitFor(() => expect(editorText(editor)).toBe("这条没发出去"));
    expect(window.localStorage.getItem("podgents.draft.topic-1")).toBe("这条没发出去");
  });

  it("发送成功才清空，草稿一并删掉", async () => {
    const onSend = vi.fn(async () => true);
    render(composer({ onSend }));
    const editor = screen.getByRole("textbox");
    type(editor, "发出去了");

    fireEvent.click(screen.getByRole("button", { name: "发送" }));
    await waitFor(() => expect(editorText(editor)).toBe(""));
    expect(window.localStorage.getItem("podgents.draft.topic-1")).toBeNull();
  });

  it("草稿里的附件按引用回到输入区，图片缩略图从服务端文件补回", async () => {
    window.localStorage.setItem("podgents.draft.topic-1", "看下这张![shot.png](attachment:file-shot)");
    const onRestoreAttachments = vi.fn();
    render(composer({ onRestoreAttachments, attachments: [] }));

    const editor = screen.getByRole("textbox");
    expect(editorText(editor)).toContain("看下这张");
    expect(editor.querySelector('[data-attachment-id="file-shot"]')).not.toBeNull();
    expect(onRestoreAttachments).toHaveBeenCalledWith([
      { id: "file-shot", name: "shot.png", contentType: "image/*", status: "ready" },
    ]);
  });

  it("新话题的首条内容关掉浮层再打开也还在，建好之后才清", async () => {
    const view = render(
      wrap(
        <NewTopicDialog
          open
          config={{ baseUrl: "", token: "t", workspaceId: "w1" }}
          currentUserId="u1"
          agents={[]}
          members={[]}
          groups={[]}
          projects={[]}
          onClose={() => undefined}
          onCreated={() => undefined}
        />,
      ),
    );

    type(screen.getByRole("textbox"), "还没想好怎么发");
    view.unmount();

    // Reopen the dialog: the body is restored from the local draft.
    render(
      wrap(
        <NewTopicDialog
          open
          config={{ baseUrl: "", token: "t", workspaceId: "w1" }}
          currentUserId="u1"
          agents={[]}
          members={[]}
          groups={[]}
          projects={[]}
          onClose={() => undefined}
          onCreated={() => undefined}
        />,
      ),
    );
    expect(editorText(screen.getByRole("textbox"))).toBe("还没想好怎么发");

    fireEvent.click(screen.getByRole("button", { name: "创建并发送" }));
    await waitFor(() => expect(window.localStorage.getItem("podgents.draft.new-topic")).toBeNull());
  });
});
