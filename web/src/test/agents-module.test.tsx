import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent, Machine } from "@/lib/catalog";

const AGENTS = [
  {
    id: "a1", name: "阿岩", description: "服务端接口", visibility: "public", public: true, enabled: true, can_use: true,
    machine_id: "m1", tool: "claude-code", model: "claude-opus-4", created_by: "u1",
    created_at: "2026-11-01T00:00:00Z", updated_at: "2026-11-16T00:00:00Z", runtime_kind: "machine",
  },
  {
    id: "a2", name: "周野", description: "测试与发布", visibility: "private", public: false, enabled: true, can_use: false,
    machine_id: "m2", tool: "pi", model: "glm-4.6", created_by: "u2",
    created_at: "2026-11-02T00:00:00Z", updated_at: "2026-11-15T00:00:00Z", runtime_kind: "machine",
  },
] as unknown as Agent[];

const MACHINES = [
  { id: "m1", name: "hz-prod-01", daemon_state: "online", tools: [], runtime_skills: [], runtime_mcp_servers: [], registrations: [] },
  { id: "m2", name: "hz-build-02", daemon_state: "offline", tools: [], runtime_skills: [], runtime_mcp_servers: [], registrations: [] },
] as unknown as Machine[];

vi.mock("@/hooks/useCatalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useCatalog")>();
  return {
    ...actual,
    useAgents: () => ({ data: AGENTS, loading: false, failure: null, reload: () => undefined }),
    useAgentsPaged: () => ({
      items: AGENTS,
      loading: false,
      loadingMore: false,
      failure: null,
      hasMore: false,
      counts: { all: 2, mine: 1, public: 1, private: 1 },
      reload: () => undefined,
      loadMore: () => undefined,
    }),
    useMachines: () => ({ data: MACHINES, loading: false, failure: null, reload: () => undefined }),
  };
});

vi.mock("@/hooks/useAgentActivity", () => ({
  useWorkspaceAgentRuns: () => ({ data: { rows: [] }, loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({ members: [], loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => ({
      config: { baseUrl: "", workspaceId: "w1", token: "t" },
      user: { id: "u1", display_name: "陈鹏" },
      can: () => false,
    }),
  };
});

const { AgentsPage } = await import("@/pages/AgentsPage");

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

/** The agent list uses the shared module collection: cards and rows expose the same record. */
describe("Agent 模块", () => {
  it("卡片可切换为列表行", async () => {
    wrap(<AgentsPage />);
    await waitFor(() => expect(screen.getByRole("heading", { level: 3, name: "阿岩" })).toBeTruthy());

    fireEvent.click(screen.getByText("列表").closest("button")!);

    expect(document.querySelectorAll("[data-module-row]")).toHaveLength(2);
    expect(screen.getByRole("link", { name: "阿岩" })).toHaveAttribute("href", "#/agents/a1");
  });

  it("只有能用的 Agent 提供新建话题入口", async () => {
    wrap(<AgentsPage />);
    await waitFor(() => expect(screen.getByRole("heading", { level: 3, name: "阿岩" })).toBeTruthy());

    expect(screen.getByRole("button", { name: "与「阿岩」新建话题" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "与「周野」新建话题" })).toBeNull();
  });

  it("每张卡片都提供复制入口", async () => {
    wrap(<AgentsPage />);
    await waitFor(() => expect(screen.getByRole("heading", { level: 3, name: "阿岩" })).toBeTruthy());
    expect(screen.getAllByRole("button", { name: "复制" })).toHaveLength(2);
  });

  it("卡片用执行工具的品牌图标标出运行时", async () => {
    wrap(<AgentsPage />);
    await waitFor(() => expect(screen.getByRole("heading", { level: 3, name: "阿岩" })).toBeTruthy());

    expect(document.querySelector('img[src="/runtimes/claude-code.png"]')).toBeTruthy();
    expect(document.querySelector('img[src="/runtimes/pi.svg"]')).toBeTruthy();
  });

  it("搜索覆盖机器名", async () => {
    wrap(<AgentsPage />);
    await waitFor(() => expect(screen.getByRole("heading", { level: 3, name: "阿岩" })).toBeTruthy());

    fireEvent.change(screen.getByPlaceholderText("搜索智能体"), { target: { value: "hz-build-02" } });

    expect(screen.getByRole("heading", { level: 3, name: "周野" })).toBeTruthy();
    expect(screen.queryByRole("heading", { level: 3, name: "阿岩" })).toBeNull();
  });
});
