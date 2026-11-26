import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

// Simulates a viewer chunk the server failed to deliver: the import rejects until the retry.
const viewer = vi.hoisted(() => ({ fail: true }));

vi.mock("@/components/topics/ImagePreviewLightbox", () => {
  if (viewer.fail) throw new Error("chunk_failed");
  return { default: () => <div data-testid="lightbox-stub" /> };
});

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, fetchFileBlob: vi.fn() };
});

import { AttachmentPreviewDialog } from "@/components/topics/AttachmentPreviewDialog";
import { fetchFileBlob, type MessageAttachment } from "@/lib/conversation";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

const fetchFileBlobMock = vi.mocked(fetchFileBlob);
const CONFIG = { baseUrl: "http://control.test", workspaceId: "ws-1", token: "token" };

const image: MessageAttachment = {
  file_id: "file-img",
  name: "screenshot.png",
  content_type: "image/png",
  size_bytes: 100,
  status: "attached",
} as MessageAttachment;

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

beforeEach(() => {
  fetchFileBlobMock.mockReset();
  fetchFileBlobMock.mockResolvedValue(new Blob(["x"], { type: "image/png" }));
  Object.assign(URL, {
    createObjectURL: vi.fn(() => "blob:preview"),
    revokeObjectURL: vi.fn(),
  });
});

/** A viewer that cannot load must stay inside the preview dialog and be retryable. */
describe("图片查看器加载失败", () => {
  it("只降级预览，不拖垮页面，重试后恢复", async () => {
    render(
      wrap(
        <>
          <span>page still here</span>
          <AttachmentPreviewDialog attachment={image} config={CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />
        </>,
      ),
    );

    expect(await screen.findByText("无法预览，可直接下载")).toBeInTheDocument();
    expect(screen.getByText("page still here")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "下载" })).toBeInTheDocument();

    viewer.fail = false;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByTestId("lightbox-stub")).toBeInTheDocument();
  });
});
