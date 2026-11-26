import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

// The viewer bundle never arrives, as when the server stalls on the chunk request.
vi.mock("@/components/topics/ImagePreviewLightbox", () => new Promise(() => {}));

import { AttachmentPreviewDialog } from "@/components/topics/AttachmentPreviewDialog";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { MessageAttachment } from "@/lib/conversation";

const image: MessageAttachment = {
  file_id: "file-img",
  name: "screenshot.png",
  content_type: "image/png",
  status: "attached",
} as MessageAttachment;

const CONFIG = { baseUrl: "http://control.test", workspaceId: "ws-1", token: "token" };

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

/** A pending viewer chunk leaves a full-screen loading overlay that must be closable. */
describe("图片查看器加载中", () => {
  it("加载遮罩可以关闭，页面不会被锁住", () => {
    const onClose = vi.fn();
    render(wrap(<AttachmentPreviewDialog attachment={image} config={CONFIG} onClose={onClose} onDownload={vi.fn()} />));

    expect(screen.getByRole("dialog", { name: "图片预览" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "关闭" }));
    expect(onClose).toHaveBeenCalled();
  });
});
