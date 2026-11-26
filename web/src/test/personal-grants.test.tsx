import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { PermissionGrantPane } from "@/components/agents/PermissionGrantPane";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import { PERMISSION_ITEMS } from "@/lib/permissions";
import type { Agent } from "@/lib/catalog";

/**
 * Grants follow the user.
 *
 * UI contract: read and write only the current user's grants; points beyond
 * the user's role are disabled; users who cannot use the agent have no grants
 * to configure; saving uses the page's single save bar. Server-side checks are
 * covered by Go tests.
 */

const setGrant = vi.fn();

vi.mock("@/lib/catalog", async (importOriginal) => {
  const original = await importOriginal<typeof import("@/lib/catalog")>();
  return { ...original, setAgentPermissionGrant: (...args: unknown[]) => setGrant(...args) };
});

vi.mock("@/lib/session", () => ({
  useSession: () => ({
    config: { baseUrl: "", token: "t", workspaceId: "ws-1" },
    can: () => true,
  }),
}));

const GRANTABLE = PERMISSION_ITEMS.filter((item) => !item.point.startsWith("workspace.")).map((item) => item.point);

function agent(overrides: Partial<Agent> = {}): Agent {
  return {
    id: "agent-1",
    name: "发布助手",
    visibility: "public",
    public: true,
    enabled: true,
    config_version: 3,
    machine_id: "machine-1",
    tool: "claude-code",
    model: "",
    thinking_level: "",
    fast_mode: false,
    launch_args: [],
    role_prompt: "",
    work_dir: "",
    my_permission_points: ["app.release.deploy"],
    grantable_permission_points: GRANTABLE,
    can_use: true,
    skills: [],
    runtime_skills: [],
    mcp_servers: [],
    variables: [],
    avatar: "",
    created_by: "u1",
    created_at: "2026-11-10T00:00:00Z",
    updated_at: "2026-11-10T00:00:00Z",
    ...overrides,
  };
}

function wrap(node: ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

function checkboxFor(text: string) {
  return screen.getAllByRole("checkbox").find((item) => item.closest("label")?.textContent?.includes(text));
}

describe("我的操作授权", () => {
  it("未修改时不出现保存条", () => {
    render(wrap(<PermissionGrantPane agent={agent()} onSaved={() => {}} />));
    expect(screen.getByText("已授权 1 项")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
  });

  it("勾选后走同一条保存条提交本人的授权", async () => {
    setGrant.mockReset();
    setGrant.mockResolvedValue({ permission_points: ["app.release.deploy", "app.instance.restart"] });
    const onSaved = vi.fn();
    render(wrap(<PermissionGrantPane agent={agent()} onSaved={onSaved} />));

    fireEvent.click(checkboxFor("重启实例")!);

    // Same unsaved-changes prompt as the settings page: count, save, and discard are in the bottom floating bar.
    expect(await screen.findByText("1 项修改未保存")).toBeInTheDocument();
    expect(screen.getByText("保存后对后续工具请求立即生效；撤销同样即时生效")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(setGrant).toHaveBeenCalledTimes(1));
    expect(setGrant.mock.calls[0]?.slice(1)).toEqual([
      "ws-1",
      "agent-1",
      ["app.release.deploy", "app.instance.restart"],
    ]);
    expect(onSaved).toHaveBeenCalledTimes(1);
    expect(await screen.findByText("授权已保存")).toBeInTheDocument();
  });

  it("放弃回到已保存的授权，保存条随之收起", async () => {
    setGrant.mockReset();
    render(wrap(<PermissionGrantPane agent={agent()} onSaved={() => {}} />));

    fireEvent.click(checkboxFor("重启实例")!);
    fireEvent.click(await screen.findByRole("button", { name: "放弃" }));

    await waitFor(() => expect(screen.queryByText(/项修改未保存/)).toBeNull());
    expect(screen.getByText("已授权 1 项")).toBeInTheDocument();
    expect(checkboxFor("重启实例")).not.toBeChecked();
    expect(setGrant).not.toHaveBeenCalled();
  });

  it("超出本人角色的点位不可选，成员不能给自己授权管理员点", () => {
    render(wrap(<PermissionGrantPane agent={agent()} onSaved={() => {}} />));
    fireEvent.click(screen.getByRole("button", { name: "全部展开" }));
    expect(checkboxFor("修改空间设置")).toBeDisabled();
    expect(checkboxFor("重启实例")).not.toBeDisabled();
  });

  it("取消全部授权后可以保存为空：撤销只影响自己", async () => {
    setGrant.mockReset();
    setGrant.mockResolvedValue({ permission_points: [] });
    render(wrap(<PermissionGrantPane agent={agent()} onSaved={() => {}} />));
    fireEvent.click(screen.getByRole("button", { name: "批量清除" }));
    fireEvent.click(await screen.findByRole("button", { name: "保存" }));
    await waitFor(() => expect(setGrant).toHaveBeenCalledTimes(1));
    expect(setGrant.mock.calls[0]?.[3]).toEqual([]);
  });

  it("不能用这个 Agent 时只能查看，没有可设置的授权", () => {
    render(
      wrap(
        <PermissionGrantPane
          agent={agent({ can_use: false, visibility: "private", public: false })}
          onSaved={() => {}}
        />,
      ),
    );
    expect(screen.getByText("你目前不能使用这个智能体，因此没有可设置的个人授权。")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "保存" })).toBeNull();
    for (const checkbox of screen.getAllByRole("checkbox")) {
      expect(checkbox).toBeDisabled();
    }
  });
});
