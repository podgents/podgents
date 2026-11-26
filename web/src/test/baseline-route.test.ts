import { afterEach, describe, expect, it, vi } from "vitest";

import { parseRoute } from "@/lib/router";

/**
 * The diagnostics page can point the client at another instance, so only development builds route to it.
 */
describe("诊断页路由", () => {
  afterEach(() => vi.unstubAllEnvs());

  it("开发构建可以打开", () => {
    vi.stubEnv("DEV", true);
    expect(parseRoute("#/__baseline")).toEqual({ name: "baseline" });
  });

  it("生产构建按未知路由处理", () => {
    vi.stubEnv("DEV", false);
    expect(parseRoute("#/__baseline").name).toBe("not-found");
  });
});
