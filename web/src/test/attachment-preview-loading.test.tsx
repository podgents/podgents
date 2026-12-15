import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";

// The viewer bundle never arrives, as when the server stalls on the chunk request.
vi.mock("@/components/topics/ImagePreviewLightbox", () => new Promise(() => {}));

import { AttachmentPreviewDialog } from "@/components/topics/AttachmentPreviewDialog";
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet";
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

  it("在已打开的侧栏上关闭加载遮罩时，不会连带关闭底层侧栏", async () => {
    const onSheetChange = vi.fn();
    const onClose = vi.fn();
    const { rerender } = render(
      wrap(
        <Sheet open onOpenChange={onSheetChange}>
          <SheetContent showClose={false}>
            <SheetTitle>话题侧栏</SheetTitle>
          </SheetContent>
        </Sheet>,
      ),
    );
    // Let Radix Sheet finish attaching its deferred document pointerdown listener.
    await new Promise((resolve) => window.setTimeout(resolve, 10));

    rerender(
      wrap(
        <>
          <Sheet open onOpenChange={onSheetChange}>
            <SheetContent showClose={false}>
              <SheetTitle>话题侧栏</SheetTitle>
            </SheetContent>
          </Sheet>
          <AttachmentPreviewDialog attachment={image} config={CONFIG} onClose={onClose} onDownload={vi.fn()} />
        </>,
      ),
    );

    const loadingDialog = screen.getByRole("dialog", { name: "图片预览" });
    const closeBtn = within(loadingDialog).getByRole("button", { name: "关闭" });
    fireEvent.pointerDown(closeBtn, { button: 0 });
    fireEvent.click(closeBtn);
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onSheetChange).not.toHaveBeenCalled();

    fireEvent.keyDown(loadingDialog, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(2);
    expect(onSheetChange).not.toHaveBeenCalled();
  });
});
