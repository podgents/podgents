import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { AgentCreateSheet } from "@/components/agents/AgentCreateSheet";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { ApiFailure } from "@/lib/errors";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent, Machine } from "@/lib/catalog";

const MACHINE = {
  id: "machine-1",
  name: "chenpeman-mac",
  os: "darwin",
  arch: "arm64",
  daemon_state: "online",
  tools: [
    {
      tool: "pi",
      installed: true,
      version: "1.4.0",
      authenticated: true,
      capabilities: [],
      models: [{ id: "sonnet", label: "Sonnet", thinking_levels: [], fast_tier: "" }],
      reason: "",
    },
  ],
  runtime_skills: [],
  registrations: [],
  created_at: "2026-09-01T00:00:00Z",
  version: 1,
} as unknown as Machine;

const session = {
  config: { baseUrl: "", workspaceId: "w1", token: "t" },
  user: { id: "u1", display_name: "林知远" },
  can: () => false,
};

const catalogMocks = vi.hoisted(() => ({ createAgent: vi.fn(), navigate: vi.fn() }));

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return { ...actual, useSession: () => session };
});

vi.mock("@/hooks/useCatalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useCatalog")>();
  return {
    ...actual,
    useMachines: () => ({ data: [MACHINE], loading: false, failure: null, reload: () => undefined }),
    useAgents: () => ({ data: [], loading: false, failure: null, reload: () => undefined }),
  };
});

vi.mock("@/lib/catalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/catalog")>();
  return { ...actual, createAgent: catalogMocks.createAgent };
});

vi.mock("@/lib/router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/router")>();
  return { ...actual, navigate: catalogMocks.navigate };
});

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

/**
 * New-agent creation lives in a side sheet: the machine and tool come from the connection, and
 * the form takes the sheet's width instead of a wide dialog's.
 */
describe("新建 Agent 侧边弹出层", () => {
  it("机器就绪后填名称即可创建，创建成功跳到详情", async () => {
    catalogMocks.createAgent.mockResolvedValue({ id: "agent-9", name: "结算助手" } as unknown as Agent);
    const onClose = vi.fn();
    wrap(<AgentCreateSheet open onClose={onClose} />);

    const sheet = await screen.findByRole("dialog");
    expect(within(sheet).getByText("新建智能体")).toBeTruthy();
    // The form is a container, so its field grid responds to the sheet rather than the viewport.
    expect(sheet.querySelector(".sheet-form")).toBeTruthy();
    expect(within(sheet).getByLabelText("执行机器").textContent).toContain("chenpeman-mac");

    const submit = within(sheet).getByRole("button", { name: "创建" });
    expect(submit).toBeDisabled();

    fireEvent.change(within(sheet).getByLabelText(/名称/), { target: { value: "结算助手" } });
    await waitFor(() => expect(within(sheet).getByRole("button", { name: "创建" })).not.toBeDisabled());

    fireEvent.click(within(sheet).getByRole("button", { name: "创建" }));

    await waitFor(() => expect(catalogMocks.createAgent).toHaveBeenCalledTimes(1));
    expect(catalogMocks.createAgent.mock.calls[0]?.[2]).toMatchObject({
      name: "结算助手",
      machine_id: "machine-1",
      tool: "pi",
    });
    await waitFor(() => expect(catalogMocks.navigate).toHaveBeenCalledWith("agents/agent-9"));
    expect(onClose).toHaveBeenCalled();
  });

  it("名称已被占用时留在表单里指出名称问题", async () => {
    catalogMocks.createAgent.mockRejectedValue(
      new ApiFailure({
        code: "conflict",
        message_key: "error.conflict",
        retryable: false,
        schema_version: "v1",
        details: { reason: "agent_name_exists" },
      }),
    );
    const onClose = vi.fn();
    wrap(<AgentCreateSheet open onClose={onClose} />);

    const sheet = await screen.findByRole("dialog");
    fireEvent.change(within(sheet).getByLabelText(/名称/), { target: { value: "Codex" } });
    await waitFor(() => expect(within(sheet).getByRole("button", { name: "创建" })).not.toBeDisabled());
    fireEvent.click(within(sheet).getByRole("button", { name: "创建" }));

    expect(await within(sheet).findByText("这个名称已被占用")).toBeTruthy();
    expect(within(sheet).getByText("已有同名智能体，换个名称再保存")).toBeTruthy();
    expect(within(sheet).queryByText("资源当前状态与请求冲突")).toBeNull();
    expect(onClose).not.toHaveBeenCalled();

    // Changing the name answers the conflict, so the notice does not linger over a fixed field.
    fireEvent.change(within(sheet).getByLabelText(/名称/), { target: { value: "Codex 2" } });
    expect(within(sheet).queryByText("已有同名智能体，换个名称再保存")).toBeNull();
    expect(within(sheet).queryByText("这个名称已被占用")).toBeNull();
  });
});
