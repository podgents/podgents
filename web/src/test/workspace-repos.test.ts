import { afterEach, describe, expect, it, vi } from "vitest";

import { listRepositories } from "@/lib/repositories";
import { parseRoute } from "@/lib/router";

/** Routing and read-only client for the workspace repository directory. */

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("工作空间仓库", () => {
  it("仓库目录是设置分区路由", () => {
    expect(parseRoute("#/settings/repositories")).toEqual({ name: "settings", section: "repositories" });
  });

  it("读取仓库目录时带上空间与认证，不请求本机路径", async () => {
    const fetchMock = vi.fn(async () =>
      new Response(
        JSON.stringify([
          {
            id: "repo-1",
            url: "https://github.com/podgents/podgents",
            name: "podgents",
            default_branch: "main",
            worktree_count: 2,
            caches: [{ machine_id: "m1", machine_name: "build-01", worktree_count: 2 }],
            machine_count: 1,
            created_at: "2026-11-10T00:00:00Z",
            updated_at: "2026-11-10T00:00:00Z",
          },
        ]),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );
    vi.stubGlobal("fetch", fetchMock);

    const repositories = await listRepositories({ baseUrl: "", workspaceId: "w1", token: "t" }, "w1");
    expect(repositories[0]!.name).toBe("podgents");
    expect(repositories[0]!.worktree_count).toBe(2);

    const [url, init] = fetchMock.mock.calls[0]! as unknown as [string, RequestInit];
    expect(url).toBe("/api/v1/workspaces/w1/repos");
    expect((init.headers as Record<string, string>).Authorization).toBe("Bearer t");
  });
});

