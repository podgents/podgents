import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { TopicResources } from "@/components/topics/TopicResources";
import { ResourceDialog } from "@/components/topics/ResourceDialog";
import { describeResourceLink } from "@/components/topics/resourceDisplay";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { TopicResourcesState } from "@/hooks/useTopicResources";
import type { MessageAttachment, TopicResource } from "@/lib/conversation";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, fetchFileBlob: vi.fn(async () => new Blob(["png"], { type: "image/png" })) };
});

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

function fileResource(overrides: Partial<MessageAttachment> = {}): TopicResource {
  return { kind: "file", created_at: "2026-11-17T00:00:00Z", file: attachment(overrides) };
}

function linkResource(url: string, title?: string): TopicResource {
  return { kind: "link", created_at: "2026-11-17T00:00:00Z", link: { url, title } };
}

function state(overrides: Partial<TopicResourcesState> = {}): TopicResourcesState {
  return { items: [], loading: false, failed: false, settled: true, reload: noop, ...overrides };
}

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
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

describe("话题的资源栏", () => {
  it("没有资源时整段不占位", () => {
    render(wrap(<TopicResources state={state()} config={CONFIG} onPreview={noop} onDownload={noop} />));
    expect(screen.queryByRole("region", { name: "资源" })).toBeNull();
  });

  it("只展示最新的 5 条，其余交给资源弹窗", () => {
    const onOpenAll = vi.fn();
    const items = Array.from({ length: 7 }, (_, index) =>
      fileResource({ file_id: `file-${index}`, name: `构建产物-${index}.zip`, content_type: "application/zip" }),
    );
    const { container } = render(
      wrap(
        <TopicResources state={state({ items })} config={CONFIG} onPreview={noop} onDownload={noop} onOpenAll={onOpenAll} />,
      ),
    );

    expect(container.querySelectorAll('[data-slot="topic-resources"] [data-slot="attachment"]')).toHaveLength(5);
    fireEvent.click(screen.getByRole("button", { name: "查看全部" }));
    expect(onOpenAll).toHaveBeenCalledTimes(1);
  });

  it("资源不超过 5 条时不给查看全部", () => {
    render(
      wrap(
        <TopicResources
          state={state({ items: [fileResource({ name: "构建产物.zip", content_type: "application/zip" })] })}
          config={CONFIG}
          onPreview={noop}
          onDownload={noop}
          onOpenAll={noop}
        />,
      ),
    );
    expect(screen.queryByRole("button", { name: "查看全部" })).toBeNull();
  });

  it("列出话题里的文件，图片点开预览，其余直接下载", async () => {
    const onPreview = vi.fn();
    const onDownload = vi.fn();
    render(
      wrap(
        <TopicResources
          state={state({
            items: [fileResource(), fileResource({ file_id: "file-2", name: "构建产物.zip", content_type: "application/zip" })],
          })}
          config={CONFIG}
          onPreview={onPreview}
          onDownload={onDownload}
        />,
      ),
    );

    expect(screen.getByText("截图.png")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "预览 截图.png" }));
    // The viewer gets every image in the topic so it can page through them.
    expect(onPreview).toHaveBeenCalledWith(expect.objectContaining({ file_id: "file-1" }), [
      expect.objectContaining({ file_id: "file-1" }),
    ]);

    fireEvent.click(screen.getByRole("button", { name: "下载 构建产物.zip" }));
    expect(onDownload).toHaveBeenCalledWith(expect.objectContaining({ file_id: "file-2" }));

    // Let the thumbnail finish so the byte read does not land after the test.
    await waitFor(() =>
      expect(document.querySelector('[data-slot="attachment"][data-kind="image"]')?.getAttribute("data-state")).toBe("done"),
    );
  });

  it("消息里识别出的链接带标题和站点，点开在新窗口", () => {
    render(
      wrap(
        <TopicResources
          state={state({ items: [linkResource("https://github.com/podgents/podgents/pull/128", "修复登录跳转")] })}
          config={CONFIG}
          onPreview={noop}
          onDownload={noop}
        />,
      ),
    );

    expect(screen.getByText("修复登录跳转")).toBeInTheDocument();
    expect(screen.getByText("podgents/podgents#128")).toBeInTheDocument();
    const link = screen.getByRole("link", { name: "打开 修复登录跳转" });
    expect(link).toHaveAttribute("href", "https://github.com/podgents/podgents/pull/128");
    expect(link).toHaveAttribute("target", "_blank");
  });

  it("取资源时显示骨架，不用空白占位", () => {
    render(wrap(<TopicResources state={state({ loading: true, settled: false })} config={CONFIG} onPreview={noop} onDownload={noop} />));
    expect(screen.getByRole("status", { name: "加载中" })).toBeInTheDocument();
    expect(document.querySelector('[data-slot="topic-resources-loading"]')).not.toBeNull();
  });

  it("图片字节未到时缩略图处于加载态", async () => {
    render(
      wrap(
        <TopicResources state={state({ items: [fileResource()] })} config={CONFIG} onPreview={noop} onDownload={noop} />,
      ),
    );
    const row = document.querySelector('[data-slot="attachment"][data-kind="image"]');
    expect(row?.getAttribute("data-state")).toBe("processing");
    await waitFor(() => expect(row?.getAttribute("data-state")).toBe("done"));
  });

  it("已删除的文件只留记录，点它不会再触发下载", () => {
    const onDownload = vi.fn();
    render(
      wrap(
        <TopicResources
          state={state({
            items: [fileResource({ file_id: "file-gone", name: "旧报告.pdf", content_type: "application/pdf", status: "missing" })],
          })}
          config={CONFIG}
          onPreview={noop}
          onDownload={onDownload}
        />,
      ),
    );

    const trigger = screen.getByRole("button", { name: "文件已不可用" });
    expect(trigger).toBeDisabled();
    fireEvent.click(trigger);
    expect(onDownload).not.toHaveBeenCalled();
  });

  it("加载失败时给一次重试，不假装没有资源", async () => {
    const reload = vi.fn();
    render(wrap(<TopicResources state={state({ failed: true, reload })} config={CONFIG} onPreview={noop} onDownload={noop} />));

    fireEvent.click(screen.getByRole("button", { name: /资源加载失败/ }));
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
  });
});

describe("资源弹窗", () => {
  it("按附件与链接分类，切到某一类只看这一类", () => {
    render(
      wrap(
        <ResourceDialog
          open
          onClose={noop}
          state={state({
            items: [
              fileResource({ file_id: "file-1", name: "上线清单.md", content_type: "text/markdown" }),
              linkResource("https://github.com/podgents/podgents/pull/128"),
              linkResource("https://github.com/podgents/podgents/issues/12"),
            ],
          })}
          config={CONFIG}
          onPreview={noop}
          onDownload={noop}
        />,
      ),
    );

    expect(screen.getByRole("tab", { name: /全部/ })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /附件/ })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: /链接/ })).toBeInTheDocument();
    expect(document.querySelectorAll('[data-slot="attachment"]')).toHaveLength(3);

    fireEvent.click(screen.getByRole("tab", { name: /链接/ }));
    const links = document.querySelectorAll('[data-slot="attachment"][data-kind="link"]');
    expect(links).toHaveLength(2);
    expect(document.querySelectorAll('[data-slot="attachment"][data-kind="file"]')).toHaveLength(0);
  });

  it("没有链接时不给链接分类", () => {
    render(
      wrap(
        <ResourceDialog
          open
          onClose={noop}
          state={state({ items: [fileResource({ name: "构建产物.zip", content_type: "application/zip" })] })}
          config={CONFIG}
          onPreview={noop}
          onDownload={noop}
        />,
      ),
    );
    expect(screen.queryByRole("tab", { name: /链接/ })).toBeNull();
    expect(screen.getByRole("tab", { name: /附件/ })).toBeInTheDocument();
  });
});

describe("链接名称", () => {
  it("PR、Issue 和提交读成仓库内的简短标识", () => {
    expect(describeResourceLink({ url: "https://github.com/podgents/podgents/pull/128" })).toMatchObject({
      kind: "pull_request",
      title: "podgents/podgents#128",
      host: "github.com",
    });
    expect(describeResourceLink({ url: "https://github.com/podgents/podgents/issues/12" })).toMatchObject({
      kind: "issue",
      title: "podgents/podgents#12",
    });
    expect(
      describeResourceLink({ url: "https://github.com/podgents/podgents/commit/9f8a7b6c5d4e3f2a1b0c9d8e7f6a5b4c3d2e1f0a" }),
    ).toMatchObject({ kind: "commit", title: "podgents/podgents@9f8a7b6" });
  });

  it("消息里给了链接文字就用它，其他链接用路径末段", () => {
    expect(describeResourceLink({ url: "https://example.dev/docs/runbook", title: "发布手册" })).toMatchObject({
      kind: "link",
      title: "发布手册",
      host: "example.dev",
    });
    expect(describeResourceLink({ url: "https://www.example.dev/docs/runbook" })).toMatchObject({
      title: "runbook",
      host: "example.dev",
    });
  });
});
