import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import ImagePreviewLightbox from "@/components/topics/ImagePreviewLightbox";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { MessageAttachment } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, fetchFileBlob: vi.fn() };
});

import { fetchFileBlob } from "@/lib/conversation";
import { setMatchMedia } from "./setup";

const fetchFileBlobMock = vi.mocked(fetchFileBlob);
const CONFIG = { baseUrl: "http://control.test", workspaceId: "ws-1", token: "tok" };

function imgAttachment(id: string, name: string): MessageAttachment {
  return {
    file_id: id,
    name,
    content_type: "image/png",
    size_bytes: 2048,
    status: "attached",
  } as MessageAttachment;
}

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="en">
      <PreferencesProvider>{node}</PreferencesProvider>
    </I18nProvider>
  );
}

beforeEach(() => {
  fetchFileBlobMock.mockReset();
  let seq = 0;
  fetchFileBlobMock.mockResolvedValue(new Blob(["img"], { type: "image/png" }));
  Object.assign(URL, {
    createObjectURL: vi.fn(() => `blob:native-${++seq}`),
    revokeObjectURL: vi.fn(),
  });
});

describe("native ImagePreviewLightbox", () => {
  it("supports zoom buttons, wheel zoom, double-click toggle, drag pan, and keyboard navigation", async () => {
    const a = imgAttachment("f1", "first.png");
    const b = imgAttachment("f2", "second.png");
    const onClose = vi.fn();
    const onDownload = vi.fn();

    render(wrap(<ImagePreviewLightbox attachment={a} gallery={[a, b]} config={CONFIG} onClose={onClose} onDownload={onDownload} />));

    const firstImg = await screen.findByAltText("first.png");
    expect(document.querySelector(".yarl__counter")?.textContent).toBe("1 / 2");

    // Zoom in via button and verify scale transform.
    fireEvent.click(screen.getByRole("button", { name: "Zoom in" }));
    expect(firstImg.style.transform).toContain("scale(1.5)");

    // Zoom out resets back to 1.
    fireEvent.click(screen.getByRole("button", { name: "Zoom out" }));
    expect(firstImg.style.transform).toContain("scale(1)");

    // Double-click toggles zoom to 2x, drag pans it, and double-click resets.
    fireEvent.doubleClick(firstImg);
    expect(firstImg.style.transform).toContain("scale(2)");
    const viewport = firstImg.parentElement!.parentElement!.parentElement!;
    fireEvent(viewport, new MouseEvent("pointerdown", { bubbles: true, button: 0, clientX: 100, clientY: 100 }));
    fireEvent(viewport, new MouseEvent("pointermove", { bubbles: true, clientX: 140, clientY: 125 }));
    fireEvent(viewport, new MouseEvent("pointerup", { bubbles: true, clientX: 140, clientY: 125 }));
    expect(firstImg.style.transform).toContain("translate3d(40px, 25px, 0)");
    fireEvent.doubleClick(firstImg);
    expect(firstImg.style.transform).toContain("scale(1)");

    // Wheel zoom increases scale.
    fireEvent.wheel(viewport, { deltaY: -100 });
    expect(firstImg.style.transform).toContain("scale(1.25)");

    // ArrowRight navigates to slide 2 and resets zoom.
    fireEvent.keyDown(window, { key: "ArrowRight" });
    await waitFor(() => expect(document.querySelector(".yarl__counter")?.textContent).toBe("2 / 2"));
    fireEvent.click(screen.getByRole("button", { name: "Download second.png" }));
    expect(onDownload).toHaveBeenCalledWith(b);

    // ArrowLeft returns to slide 1.
    fireEvent.keyDown(window, { key: "ArrowLeft" });
    await waitFor(() => expect(document.querySelector(".yarl__counter")?.textContent).toBe("1 / 2"));

    // Close button invokes onClose.
    fireEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("hides navigation controls and counter in single-image mode and respects reducedMotion", async () => {
    setMatchMedia({ reduce: true });
    const a = imgAttachment("f-single", "solo.png");
    render(wrap(<ImagePreviewLightbox attachment={a} config={CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />));

    const img = await screen.findByAltText("solo.png");
    expect(screen.queryByRole("button", { name: "Previous" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Next" })).toBeNull();
    expect(document.querySelector(".yarl__counter")).toBeNull();
    expect(img.style.transition).toBe("none");
  });

  it("does not close when swipe or pan ends with a backdrop click, but closes on plain backdrop click", async () => {
    const a = imgAttachment("f1", "first.png");
    const b = imgAttachment("f2", "second.png");
    const onClose = vi.fn();
    render(wrap(<ImagePreviewLightbox attachment={a} gallery={[a, b]} config={CONFIG} onClose={onClose} onDownload={vi.fn()} />));

    const firstImg = await screen.findByAltText("first.png");
    const slideBackdrop = firstImg.parentElement!;
    const viewport = slideBackdrop.parentElement!.parentElement!;

    // Swipe left to slide 2 followed by browser click on backdrop must not close lightbox.
    fireEvent(viewport, new MouseEvent("pointerdown", { bubbles: true, button: 0, clientX: 200, clientY: 100 }));
    fireEvent(viewport, new MouseEvent("pointermove", { bubbles: true, clientX: 120, clientY: 100 }));
    fireEvent(viewport, new MouseEvent("pointerup", { bubbles: true, clientX: 120, clientY: 100 }));
    fireEvent.click(slideBackdrop);
    expect(onClose).not.toHaveBeenCalled();
    expect(document.querySelector(".yarl__counter")?.textContent).toBe("2 / 2");

    // A plain click on backdrop closes lightbox.
    fireEvent.click(slideBackdrop);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it("falls back to PreviewModal when image fetch fails", async () => {
    fetchFileBlobMock.mockRejectedValue(new Error("404"));
    const a = imgAttachment("f-err", "broken.png");
    render(wrap(<ImagePreviewLightbox attachment={a} config={CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />));

    expect(await screen.findByText(/Preview unavailable/i)).toBeInTheDocument();
  });
});
