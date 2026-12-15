import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import {
  MessageAttachments,
  describeFile,
  isMarkdownFile,
  isPreviewableImage,
  previewKind,
} from "@/components/topics/AttachmentPreview";
import { AttachmentPreviewDialog } from "@/components/topics/AttachmentPreviewDialog";
import { TopicResources } from "@/components/topics/TopicResources";
import { Sheet, SheetContent, SheetTitle } from "@/components/ui/sheet";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { MessageAttachment } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, fetchFileBlob: vi.fn() };
});

vi.mock("react-pdf", async () => {
  const React = await import("react");
  return {
    pdfjs: { GlobalWorkerOptions: { workerSrc: "" } },
    Document: ({
      children,
      onLoadSuccess,
    }: {
      children?: React.ReactNode;
      onLoadSuccess?: (document: { numPages: number }) => void;
    }) => {
      React.useEffect(() => {
        const timer = window.setTimeout(() => onLoadSuccess?.({ numPages: 3 }), 0);
        return () => window.clearTimeout(timer);
      }, []);
      return React.createElement("div", { "data-testid": "pdf-document" }, children);
    },
    Page: ({ pageNumber, width }: { pageNumber: number; width: number }) =>
      React.createElement("div", { "data-testid": "pdf-page", "data-page": pageNumber, "data-width": width }),
  };
});

import { fetchFileBlob } from "@/lib/conversation";

const fetchFileBlobMock = vi.mocked(fetchFileBlob);
const CONFIG = { baseUrl: "http://control.test", workspaceId: "ws-1", token: "token" };

/** Attachment previews: images show inline thumbnails and open full-size on click, with download on demand; other files remain one-line downloadable rows; failed fetches fall back to a downloadable row instead of a broken image. */

function image(overrides: Partial<MessageAttachment> = {}): MessageAttachment {
  return {
    file_id: "file-img",
    name: "screenshot.png",
    content_type: "image/png",
    size_bytes: 258_935,
    status: "attached",
    ...overrides,
  } as MessageAttachment;
}

function pdf(overrides: Partial<MessageAttachment> = {}): MessageAttachment {
  return {
    file_id: "file-pdf",
    name: "方案 v2.pdf",
    content_type: "application/pdf",
    size_bytes: 1_204_000,
    status: "attached",
    ...overrides,
  } as MessageAttachment;
}

function zip(overrides: Partial<MessageAttachment> = {}): MessageAttachment {
  return {
    file_id: "file-zip",
    name: "构建产物.zip",
    content_type: "application/zip",
    size_bytes: 8_400_000,
    status: "attached",
    ...overrides,
  } as MessageAttachment;
}

function markdown(overrides: Partial<MessageAttachment> = {}): MessageAttachment {
  return {
    file_id: "file-md",
    name: "发布清单.md",
    content_type: "text/markdown",
    size_bytes: 4_711,
    status: "attached",
    ...overrides,
  } as MessageAttachment;
}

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
  // jsdom lacks object URLs; the preview flow only needs an address.
  Object.assign(URL, {
    createObjectURL: vi.fn(() => "blob:preview"),
    revokeObjectURL: vi.fn(),
  });
});

describe("图片识别", () => {
  it("按类型判断是否能直接预览", () => {
    expect(isPreviewableImage("shot.png", "image/png")).toBe(true);
    expect(isPreviewableImage("photo", "image/jpeg; charset=binary")).toBe(true);
    expect(isPreviewableImage("logo.svg", "image/svg+xml")).toBe(false);
    expect(isPreviewableImage("方案.pdf", "application/pdf")).toBe(false);
  });

  it("没有类型时按扩展名兜底，缺类型的老附件也能看图", () => {
    expect(isPreviewableImage("截图.PNG")).toBe(true);
    expect(isPreviewableImage("notes.md")).toBe(false);
  });

  it("PDF 与文本能看，压缩包与 Office 文档不行", () => {
    expect(previewKind("方案 v2.pdf", "application/pdf")).toBe("pdf");
    expect(previewKind("老存档.PDF")).toBe("pdf");
    expect(previewKind("发布清单.md", "text/markdown")).toBe("text");
    expect(previewKind("build.log")).toBe("text");
    expect(previewKind("构建产物.zip", "application/zip")).toBeNull();
    expect(previewKind("规格.docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document")).toBeNull();
  });

  it("Markdown 按扩展名识别，上传类型是 text/plain 或 octet-stream 也算", () => {
    expect(isMarkdownFile("发布清单.md", "text/plain")).toBe(true);
    expect(isMarkdownFile("README.MARKDOWN", "application/octet-stream")).toBe(true);
    expect(isMarkdownFile("notes.md")).toBe(true);
    expect(isMarkdownFile("build.log", "text/plain")).toBe(false);
  });

  it("文件条上写的是可读类型", () => {
    expect(describeFile("application/pdf", "方案 v2.pdf")).toBe("PDF");
    expect(describeFile("text/markdown", "notes.md")).toBe("MARKDOWN");
    expect(describeFile("", "archive.tar.gz")).toBe("GZ");
  });
});

describe("消息里的附件", () => {
  it("图片给缩略图，点击是预览而不是下载", async () => {
    const onPreview = vi.fn();
    const onDownload = vi.fn();
    render(wrap(<MessageAttachments attachments={[image()]} config={CONFIG} onPreview={onPreview} onDownload={onDownload} />));

    const thumb = await screen.findByRole("button", { name: /预览 screenshot.png/ });
    await waitFor(() => expect(screen.getByAltText("screenshot.png")).toBeInTheDocument());
    fireEvent.click(thumb);
    expect(onPreview).toHaveBeenCalledWith(image());
    expect(onDownload).not.toHaveBeenCalled();
  });

  it("PDF 与文本点击先看，压缩包仍是直接下载", () => {
    const onPreview = vi.fn();
    const onDownload = vi.fn();
    render(
      wrap(
        <MessageAttachments
          attachments={[pdf(), markdown(), zip()]}
          config={CONFIG}
          onPreview={onPreview}
          onDownload={onDownload}
        />,
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: /方案 v2.pdf/ }));
    fireEvent.click(screen.getByRole("button", { name: /发布清单.md/ }));
    expect(onPreview).toHaveBeenCalledWith(pdf());
    expect(onPreview).toHaveBeenCalledWith(markdown());

    fireEvent.click(screen.getByRole("button", { name: /构建产物.zip/ }));
    expect(onDownload).toHaveBeenCalledWith(zip());
  });

  it("取不到内容时退回可下载的文件条，不出现破图", async () => {
    fetchFileBlobMock.mockRejectedValue(new Error("403"));
    const onDownload = vi.fn();
    render(wrap(<MessageAttachments attachments={[image()]} config={CONFIG} onPreview={vi.fn()} onDownload={onDownload} />));

    expect(await screen.findByText("无法预览，可直接下载")).toBeInTheDocument();
    expect(screen.queryByAltText("screenshot.png")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: /下载 screenshot.png/ }));
    expect(onDownload).toHaveBeenCalledWith(image());
  });

  it("已不可用的附件不请求内容，直接说明", () => {
    render(wrap(<MessageAttachments attachments={[image({ status: "missing" })]} config={CONFIG} onPreview={vi.fn()} onDownload={vi.fn()} />));
    expect(fetchFileBlobMock).not.toHaveBeenCalled();
    expect(screen.getByText("文件已不可用")).toBeInTheDocument();
  });
});

describe("输入区与预览弹层", () => {

  it("PDF 用内置阅读器渲染，支持翻页和缩放", async () => {
    fetchFileBlobMock.mockResolvedValue(new Blob(["%PDF"], { type: "application/pdf" }));
    render(wrap(<AttachmentPreviewDialog attachment={pdf()} config={CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />));

    expect(await screen.findByTestId("pdf-document", undefined, { timeout: 5000 })).toBeInTheDocument();
    expect(await screen.findByText("1 / 3", undefined, { timeout: 5000 })).toBeInTheDocument();
    expect(screen.getByText(/PDF · 1.1 MB/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "下一页" }));
    expect(await screen.findByText("2 / 3")).toBeInTheDocument();
    expect(screen.getByTestId("pdf-page")).toHaveAttribute("data-page", "2");

    const initialWidth = Number(screen.getByTestId("pdf-page").getAttribute("data-width"));
    fireEvent.click(screen.getByRole("button", { name: "放大" }));
    await waitFor(() => {
      expect(Number(screen.getByTestId("pdf-page").getAttribute("data-width"))).toBeGreaterThan(initialWidth);
    });
  });

  it("Markdown 附件按文档渲染（标题、列表），普通文本仍按原文显示", async () => {
    fetchFileBlobMock.mockImplementation(async () => new Blob(["# 发布清单\n\n- api\n- web"], { type: "text/markdown" }));
    const md = render(
      wrap(<AttachmentPreviewDialog attachment={markdown()} config={CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />),
    );
    const heading = await screen.findByRole("heading", { level: 1, name: "发布清单" });
    expect(heading).toBeInTheDocument();
    expect(screen.getByText("api")).toBeInTheDocument();
    expect(document.querySelector(".attach-preview .md-doc")).not.toBeNull();
    md.unmount();

    fetchFileBlobMock.mockImplementation(async () => new Blob(["plain 原文"], { type: "text/plain" }));
    const txt = render(
      wrap(
        <AttachmentPreviewDialog
          attachment={{ ...markdown(), file_id: "file-txt", name: "build.log", content_type: "text/plain" }}
          config={CONFIG}
          onClose={vi.fn()}
          onDownload={vi.fn()}
        />,
      ),
    );
    const pre = await txt.findByText(/plain 原文/);
    expect(pre.tagName).toBe("PRE");
    expect(screen.queryByRole("radio", { name: "原文" })).toBeNull();
  });

  it("扩展名是 .md 时按文档渲染，并可切换到原文再切回", async () => {
    fetchFileBlobMock.mockImplementation(
      async () => new Blob(["# 发布清单\n\n- api\n- web"], { type: "text/plain" }),
    );
    render(
      wrap(
        <AttachmentPreviewDialog
          attachment={markdown({ content_type: "application/octet-stream" })}
          config={CONFIG}
          onClose={vi.fn()}
          onDownload={vi.fn()}
        />,
      ),
    );

    expect(await screen.findByRole("heading", { level: 1, name: "发布清单" })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "原文" }));
    expect(document.querySelector(".attach-preview .md-doc")).toBeNull();
    expect(document.querySelector(".attach-text")?.textContent).toContain("# 发布清单");

    fireEvent.click(screen.getByRole("radio", { name: "渲染" }));
    expect(screen.getByRole("heading", { level: 1, name: "发布清单" })).toBeInTheDocument();
  });

  it("超过预览上限的文本只给下载", async () => {
    render(
      wrap(
        <AttachmentPreviewDialog
          attachment={markdown({ size_bytes: 2_000_000 })}
          config={CONFIG}
          onClose={vi.fn()}
          onDownload={vi.fn()}
        />,
      ),
    );
    expect(await screen.findByText(/文件较大/)).toBeInTheDocument();
    expect(fetchFileBlobMock).not.toHaveBeenCalled();
  });

  it("大图预览给出完整图片与下载入口", async () => {
    const onDownload = vi.fn();
    render(
      wrap(
        <AttachmentPreviewDialog attachment={image()} config={CONFIG} onClose={vi.fn()} onDownload={onDownload} />,
      ),
    );

    const img = await screen.findByAltText("screenshot.png");
    expect(img).toHaveAttribute("src", "blob:preview");
    fireEvent.click(screen.getByRole("button", { name: /下载 screenshot.png/ }));
    expect(onDownload).toHaveBeenCalledWith(image());
  });

  it("同一消息的多张图片一起进入查看器", async () => {
    const second = image({ file_id: "file-img-2", name: "second.png" });
    let created = 0;
    Object.assign(URL, {
      createObjectURL: vi.fn(() => `blob:preview-${++created}`),
      revokeObjectURL: vi.fn(),
    });
    render(
      wrap(
        <AttachmentPreviewDialog
          attachment={image()}
          gallery={[image(), second]}
          config={CONFIG}
          onClose={vi.fn()}
          onDownload={vi.fn()}
        />,
      ),
    );

    expect(await screen.findByAltText("screenshot.png", undefined, { timeout: 5000 })).toBeInTheDocument();
    expect(screen.getAllByAltText("second.png").length).toBeGreaterThan(0);
    expect(document.querySelector(".yarl__counter")?.textContent).toBe("1 / 2");
    expect(screen.getByRole("button", { name: "下一张" })).toBeInTheDocument();
  });

  it("多图查看器可以前后切换，页面重渲染不会跳回第一张", async () => {
    const second = image({ file_id: "file-img-2", name: "second.png" });
    let created = 0;
    Object.assign(URL, {
      createObjectURL: vi.fn(() => `blob:preview-${++created}`),
      revokeObjectURL: vi.fn(),
    });

    const first = image();
    const gallery = [first, second];
    const view = () => (
      <AttachmentPreviewDialog
        attachment={first}
        gallery={gallery}
        config={CONFIG}
        onClose={vi.fn()}
        onDownload={vi.fn()}
      />
    );

    const { rerender } = render(wrap(view()));
    expect(await screen.findByAltText("screenshot.png", undefined, { timeout: 5000 })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "下一张" }));
    await waitFor(() => expect(document.querySelector(".yarl__counter")?.textContent).toBe("2 / 2"));
    expect(screen.getByRole("button", { name: "下载 second.png" })).toBeInTheDocument();

    // A parent re-render must not move the viewer back to the slide it opened with.
    rerender(wrap(view()));
    expect(document.querySelector(".yarl__counter")?.textContent).toBe("2 / 2");
    expect(screen.getByRole("button", { name: "下载 second.png" })).toBeInTheDocument();
  });

  it("只有一张图时不给翻页和计数", async () => {
    render(
      wrap(<AttachmentPreviewDialog attachment={image()} config={CONFIG} onClose={vi.fn()} onDownload={vi.fn()} />),
    );

    expect(await screen.findByAltText("screenshot.png")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "下一张" })).toBeNull();
    expect(screen.queryByRole("button", { name: "上一张" })).toBeNull();
    expect(document.querySelector(".yarl__counter")).toBeNull();
  });

  it("详情栏从任意一张图进入，都能翻看同一话题的图片", async () => {
    const second = image({ file_id: "file-img-2", name: "second.png" });
    const onPreview = vi.fn();
    render(
      wrap(
        <TopicResources
          state={{
            items: [
              { kind: "file", created_at: "2026-11-17T00:00:00Z", file: image() },
              { kind: "file", created_at: "2026-11-17T00:00:00Z", file: second },
              { kind: "file", created_at: "2026-11-17T00:00:00Z", file: zip() },
            ],
            loading: false,
            failed: false,
            settled: true,
            reload: vi.fn(),
          }}
          config={CONFIG}
          onPreview={onPreview}
          onDownload={vi.fn()}
        />,
      ),
    );

    fireEvent.click(await screen.findByRole("button", { name: "预览 second.png" }));
    expect(onPreview).toHaveBeenCalledWith(second, [image(), second]);
  });

  it("图片内容尚未就绪时立即按 Escape 只关闭预览，不误关底层侧栏", async () => {
    fetchFileBlobMock.mockImplementation(() => new Promise(() => {}));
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
    await screen.findByRole("dialog", { name: "话题侧栏" });

    rerender(
      wrap(
        <>
          <Sheet open onOpenChange={onSheetChange}>
            <SheetContent showClose={false}>
              <SheetTitle>话题侧栏</SheetTitle>
            </SheetContent>
          </Sheet>
          <AttachmentPreviewDialog
            attachment={image({ file_id: "file-pending-esc" })}
            config={CONFIG}
            onClose={onClose}
            onDownload={vi.fn()}
          />
        </>,
      ),
    );

    // Wait for the lazy ImagePreviewLightbox chunk to mount while the blob fetch is still pending (<120ms window).
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "关闭" })).toBeNull();
    });
    expect(screen.getByRole("dialog", { name: "图片预览" })).toBeInTheDocument();

    fireEvent.keyDown(document, { key: "Escape" });
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(onSheetChange).not.toHaveBeenCalled();
  });
});
