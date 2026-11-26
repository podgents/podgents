import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { NewTopicDialog } from "@/components/topics/NewTopicDialog";
import { ToastProvider } from "@/components/ui/toast";
import { typeInto } from "./editor";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

const mocks = vi.hoisted(() => ({
  createTopic: vi.fn(),
  uploadFile: vi.fn(),
}));

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return {
    ...actual,
    createTopic: (...args: Parameters<typeof mocks.createTopic>) => mocks.createTopic(...args),
    uploadFile: (...args: Parameters<typeof mocks.uploadFile>) => mocks.uploadFile(...args),
  };
});

/** Renders the dialog; attachments appear as components and merge into the body on send. */
function renderDialog() {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN"]} preferred="zh-CN">
        <ToastProvider>
          <NewTopicDialog
            open
            config={{ baseUrl: "", token: "t", workspaceId: "w1" }}
            currentUserId="user-1"
            agents={[]}
            members={[]}
            groups={[]}
            projects={[]}
            onClose={() => undefined}
            onCreated={() => undefined}
          />
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

beforeEach(() => {
  mocks.createTopic.mockReset();
  mocks.uploadFile.mockReset();
  mocks.createTopic.mockResolvedValue({ id: "topic-9" });
  mocks.uploadFile.mockImplementation(async (_config: unknown, file: File) => ({
    id: `file-${file.name}`,
    name: file.name,
    content_type: file.type,
    size_bytes: file.size,
  }));
});

describe("新话题首条内容的附件", () => {
  it("粘贴的截图以缩略图出现在表单里，创建时并入首条正文", async () => {
    renderDialog();

    const shot = new File(["png"], "shot.png", { type: "image/png" });
    const editor = screen.getByRole("textbox");
    typeInto(editor, "看下这张截图");

    const event = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(event, "clipboardData", {
      value: { files: [shot], items: [{ kind: "file", getAsFile: () => shot }] },
    });
    editor.dispatchEvent(event);

    await waitFor(() => expect(mocks.uploadFile).toHaveBeenCalledTimes(1));
    expect(event.defaultPrevented).toBe(true);
    // The form shows an attachment component, not raw markdown.
    await waitFor(() =>
      expect(editor.querySelector('[data-draft-id="file-shot.png"]')?.getAttribute("data-state")).toBe("ready"),
    );
    expect(editor.textContent).toContain("看下这张截图");
    expect(editor.textContent).not.toContain("attachment:");

    fireEvent.click(screen.getByRole("button", { name: /创建并发送/ }));

    await waitFor(() => expect(mocks.createTopic).toHaveBeenCalledTimes(1));
    const body = mocks.createTopic.mock.calls[0]![1];
    // The body is the document itself: the image follows the text at its position.
    expect(body.first_message.body).toBe("看下这张截图![shot.png](attachment:file-shot.png)");
    expect(body.first_message.attachment_ids).toBeUndefined();
  });

  it("回形针选中的非图片文件是一条可点的文件条", async () => {
    renderDialog();

    const zip = new File(["zip"], "build.zip", { type: "application/zip" });
    const input = document.querySelector('input[type="file"]') as HTMLInputElement;
    fireEvent.change(input, { target: { files: [zip] } });

    await waitFor(() => expect(screen.getByText("build.zip")).toBeInTheDocument());
    expect(screen.getByRole("textbox").textContent).not.toContain("attachment:");
  });

  it("粘贴纯文本写进正文", () => {
    renderDialog();

    const event = new Event("paste", { bubbles: true, cancelable: true });
    Object.defineProperty(event, "clipboardData", {
      value: { files: [], items: [{ kind: "string", getAsFile: () => null }], getData: () => "你好" },
    });
    const editor = screen.getByRole("textbox");
    editor.dispatchEvent(event);

    expect(mocks.uploadFile).not.toHaveBeenCalled();
    expect(editor.textContent).toBe("你好");
  });
});
