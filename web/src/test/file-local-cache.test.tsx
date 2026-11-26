import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen, waitFor } from "@testing-library/react";

import { useAttachmentUrl } from "@/components/topics/AttachmentPreview";
import type { ClientConfig } from "@/lib/api";
import { clearFileCache, fileObjectUrl, loadFileBlob } from "@/lib/fileCache";

vi.mock("@/lib/conversation", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/conversation")>();
  return { ...actual, fetchFileBlob: vi.fn(async () => new Blob(["png"], { type: "image/png" })) };
});

import { fetchFileBlob } from "@/lib/conversation";

/**
 * Files are cached on the device: an image or an attachment that was loaded once is served from
 * the local cache afterwards, across remounts and page reloads, instead of being downloaded again.
 */

const CONFIG: ClientConfig = { baseUrl: "", workspaceId: "ws-1", token: "t" };

class MemoryBucket {
  readonly entries = new Map<string, Response>();

  async put(request: Request, response: Response) {
    this.entries.set(request.url, response);
  }

  async match(request: Request) {
    return this.entries.get(request.url)?.clone();
  }

  async keys() {
    return [...this.entries.keys()].map((url) => new Request(url));
  }

  async delete(request: Request) {
    return this.entries.delete(request.url);
  }
}

function installCacheStorage() {
  const buckets = new Map<string, MemoryBucket>();
  vi.stubGlobal("caches", {
    open: async (name: string) => {
      let bucket = buckets.get(name);
      if (!bucket) {
        bucket = new MemoryBucket();
        buckets.set(name, bucket);
      }
      return bucket;
    },
    delete: async (name: string) => buckets.delete(name),
    has: async (name: string) => buckets.has(name),
    keys: async () => [...buckets.keys()],
  });
  return buckets;
}

function imageThumb(config: ClientConfig, fileId: string) {
  function Thumb() {
    const { url } = useAttachmentUrl(config, fileId);
    return <img src={url ?? "loading"} alt="thumb" />;
  }
  return <Thumb />;
}

beforeEach(async () => {
  await clearFileCache();
  vi.mocked(fetchFileBlob).mockClear();
  Object.assign(URL, {
    createObjectURL: vi.fn(() => "blob:file-1"),
    revokeObjectURL: vi.fn(),
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("文件本地缓存", () => {
  it("图片重新挂载时沿用同一个地址，不再次下载", async () => {
    const first = render(imageThumb(CONFIG, "file-1"));
    await waitFor(() => expect(screen.getByAltText("thumb")).toHaveAttribute("src", "blob:file-1"));
    first.unmount();

    render(imageThumb(CONFIG, "file-1"));
    await waitFor(() => expect(screen.getByAltText("thumb")).toHaveAttribute("src", "blob:file-1"));

    expect(fetchFileBlob).toHaveBeenCalledTimes(1);
    expect(vi.mocked(URL.createObjectURL)).toHaveBeenCalledTimes(1);
  });

  it("重新打开页面后从本地缓存读字节，不再下载", async () => {
    const buckets = installCacheStorage();
    const download = vi.fn(async () => new Blob(["png"], { type: "image/png" }));
    await loadFileBlob(CONFIG, "file-1", download);
    expect(download).toHaveBeenCalledTimes(1);
    await vi.waitFor(() => expect(buckets.get("podgents-files-v1")?.entries.size).toBe(1));

    // A reload drops module state but keeps Cache Storage, like a real page refresh.
    vi.resetModules();
    const reloaded = await import("@/lib/fileCache");
    const blob = await reloaded.loadFileBlob(CONFIG, "file-1", download);

    expect(blob.size).toBe(3);
    expect(download).toHaveBeenCalledTimes(1);
  });

  it("下载失败不写缓存，下一次仍会重试", async () => {
    const download = vi
      .fn<() => Promise<Blob>>()
      .mockRejectedValueOnce(new Error("403"))
      .mockResolvedValueOnce(new Blob(["ok"], { type: "image/png" }));

    await expect(loadFileBlob(CONFIG, "file-2", download)).rejects.toThrow("403");
    const blob = await loadFileBlob(CONFIG, "file-2", download);

    expect(blob.size).toBe(2);
    expect(blob.type).toBe("image/png");
    expect(download).toHaveBeenCalledTimes(2);
  });

  it("同一个文件同时读取只下载一次", async () => {
    const download = vi.fn(async () => new Blob(["png"], { type: "image/png" }));

    await Promise.all([loadFileBlob(CONFIG, "file-3", download), loadFileBlob(CONFIG, "file-3", download)]);

    expect(download).toHaveBeenCalledTimes(1);
  });

  it("不同空间里同名的文件互不共用", async () => {
    const download = vi.fn(async () => new Blob(["png"], { type: "image/png" }));

    await loadFileBlob(CONFIG, "file-1", download);
    await loadFileBlob({ ...CONFIG, workspaceId: "ws-2" }, "file-1", download);

    expect(download).toHaveBeenCalledTimes(2);
  });

  it("退出登录后清掉本地字节与地址", async () => {
    const buckets = installCacheStorage();
    const download = vi.fn(async () => new Blob(["png"], { type: "image/png" }));
    expect(await fileObjectUrl(CONFIG, "file-1", download)).toBe("blob:file-1");

    await clearFileCache();

    expect(buckets.has("podgents-files-v1")).toBe(false);
    await fileObjectUrl(CONFIG, "file-1", download);
    expect(download).toHaveBeenCalledTimes(2);
    expect(vi.mocked(URL.createObjectURL)).toHaveBeenCalledTimes(2);
  });
});
