import { afterEach, describe, expect, it, vi } from "vitest";

import { request } from "../api";
import { mapEventKindToResource } from "../kube";
import { listBotWorkflows } from "../workflows";

describe("web lib review regressions", () => {
  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it("guards mapEventKindToResource against Object.prototype keys", () => {
    expect(mapEventKindToResource("Pod")).toBe("pods");
    expect(mapEventKindToResource("PersistentVolumeClaim")).toBe("pvcs");
    expect(mapEventKindToResource("constructor")).toBeNull();
    expect(mapEventKindToResource("toString")).toBeNull();
    expect(mapEventKindToResource("__proto__")).toBeNull();
  });

  it("short-circuits listBotWorkflows when botAgentId is empty", async () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal("fetch", fetchSpy);
    const rows = await listBotWorkflows({ baseUrl: "http://control.test", token: "tok" }, "ws-1", "");
    expect(rows).toEqual([]);
    expect(fetchSpy).not.toHaveBeenCalled();
  });

  it("honors per-request token override in request()", async () => {
    const fetchSpy = vi.fn(async () => new Response(JSON.stringify({ ok: true }), { status: 200 }));
    vi.stubGlobal("fetch", fetchSpy);
    await request({ baseUrl: "http://control.test", token: "base-tok" }, "/api/v1/test", {
      token: "override-tok",
    });
    expect(fetchSpy).toHaveBeenCalledWith(
      "http://control.test/api/v1/test",
      expect.objectContaining({
        headers: expect.objectContaining({ Authorization: "Bearer override-tok" }),
      }),
    );
  });
});
