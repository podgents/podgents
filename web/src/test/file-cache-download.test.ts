import { describe, expect, it, vi } from "vitest";

import type { ClientConfig } from "@/lib/api";
import { fetchFileBlob } from "@/lib/conversation";
import { fileObjectUrl } from "@/lib/fileCache";

/** Attachment bytes go through the local file cache, so repeated reads of one file download it once. */

const CONFIG: ClientConfig = { baseUrl: "http://control.test", workspaceId: "ws-1", token: "t" };

describe("附件读取", () => {
  it("同一文件第二次读取不再请求网络", async () => {
    const fetchMock = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValue(new Response("png", { status: 200, headers: { "Content-Type": "image/png" } }));

    const first = await fetchFileBlob(CONFIG, "file-1");
    const second = await fetchFileBlob(CONFIG, "file-1");

    expect(await first.text()).toBe("png");
    expect(await second.text()).toBe("png");
    expect(fetchMock).toHaveBeenCalledTimes(1);
    fetchMock.mockRestore();
  });

  it("失败的下载不写缓存，下一次重新请求", async () => {
    const fetchMock = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValueOnce(new Response("{}", { status: 404 }))
      .mockResolvedValueOnce(new Response("ok", { status: 200, headers: { "Content-Type": "text/plain" } }));

    await expect(fetchFileBlob(CONFIG, "file-2")).rejects.toThrow();
    const blob = await fetchFileBlob(CONFIG, "file-2");

    expect(await blob.text()).toBe("ok");
    expect(fetchMock).toHaveBeenCalledTimes(2);
    fetchMock.mockRestore();
  });

  it("图片地址读取走同一套缓存，不会互相等待", async () => {
    const fetchMock = vi
      .spyOn(globalThis, "fetch")
      .mockResolvedValue(new Response("png", { status: 200, headers: { "Content-Type": "image/png" } }));
    Object.assign(URL, {
      createObjectURL: vi.fn(() => "blob:file-img"),
      revokeObjectURL: vi.fn(),
    });

    const url = await fileObjectUrl(CONFIG, "file-img", () => fetchFileBlob(CONFIG, "file-img"));

    expect(url).toBe("blob:file-img");
    expect(fetchMock).toHaveBeenCalledTimes(1);
    fetchMock.mockRestore();
  });
});
