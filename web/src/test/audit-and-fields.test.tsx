import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";

import { AuditLogsPane } from "@/components/settings/AuditLogsPane";
import { FieldsPane } from "@/components/settings/FieldsPane";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  const session = {
    config: { baseUrl: "", workspaceId: "w1", token: "t" },
    user: { id: "u1", display_name: "管理员" },
    role: "admin",
    can: () => true,
  };
  return { ...actual, useSession: () => session, useOptionalSession: () => session };
});

const apiMocks = vi.hoisted(() => ({
  listAuditLogs: vi.fn(),
  listFields: vi.fn(),
}));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, ...apiMocks };
});

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

afterEach(() => {
  cleanup();
  apiMocks.listAuditLogs.mockReset();
  apiMocks.listFields.mockReset();
});

const PAGE_ONE = {
  items: [
    {
      id: 42,
      workspace_id: "w1",
      actor_kind: "user",
      actor_id: "u1",
      actor_name: "管理员",
      action: "project.created",
      target_kind: "project",
      target_id: "proj-1234567890",
      target_name: "核心支付",
      request_id: "req-42",
      trace_id: "trace-42",
      details: { apps: ["app-1"] },
      created_at: "2026-12-10T10:00:00Z",
    },
  ],
  has_more: true,
  next_before_id: 42,
};

const PAGE_TWO = {
  items: [
    {
      id: 41,
      workspace_id: "w1",
      actor_kind: "agent",
      actor_id: "a1",
      actor_name: "值班助手",
      action: "topic.created",
      target_kind: "topic",
      target_id: "topic-1",
      target_name: "发布复盘",
      details: {},
      created_at: "2026-12-10T09:00:00Z",
    },
  ],
  has_more: false,
};

describe("AuditLogsPane", () => {
  it("loads audit entries, expands details, and navigates pages with cursor state", async () => {
    apiMocks.listAuditLogs
      .mockResolvedValueOnce(PAGE_ONE)
      .mockResolvedValueOnce(PAGE_TWO)
      .mockResolvedValueOnce(PAGE_ONE);

    wrap(<AuditLogsPane />);

    expect(await screen.findByText("project.created")).toBeTruthy();
    expect(screen.getByText("管理员")).toBeTruthy();
    expect(screen.getByText("项目")).toBeTruthy();
    expect(screen.getByText("核心支付")).toBeTruthy();
    expect(screen.getByText("第 1 页")).toBeTruthy();
    expect(apiMocks.listAuditLogs.mock.calls[0]?.[2]).toMatchObject({ limit: 20, before_id: undefined });

    const prevButton = screen.getByRole("button", { name: "上一页" }) as HTMLButtonElement;
    const nextButton = screen.getByRole("button", { name: "下一页" }) as HTMLButtonElement;
    expect(prevButton.disabled).toBe(true);
    expect(nextButton.disabled).toBe(false);

    fireEvent.click(screen.getByText("project.created"));
    expect(await screen.findByText("req-42")).toBeTruthy();
    expect(screen.getByText(/"app-1"/)).toBeTruthy();

    fireEvent.click(nextButton);
    expect(await screen.findByText("topic.created")).toBeTruthy();
    expect(screen.queryByText("project.created")).toBeNull();
    expect(screen.getByText("第 2 页")).toBeTruthy();
    expect(apiMocks.listAuditLogs).toHaveBeenCalledTimes(2);
    expect(apiMocks.listAuditLogs.mock.calls[1]?.[2]).toMatchObject({ before_id: 42, limit: 20 });
    expect((screen.getByRole("button", { name: "上一页" }) as HTMLButtonElement).disabled).toBe(false);
    expect((screen.getByRole("button", { name: "下一页" }) as HTMLButtonElement).disabled).toBe(true);

    fireEvent.click(screen.getByRole("button", { name: "上一页" }));
    expect(await screen.findByText("project.created")).toBeTruthy();
    expect(screen.getByText("第 1 页")).toBeTruthy();
    expect(apiMocks.listAuditLogs).toHaveBeenCalledTimes(3);
    expect(apiMocks.listAuditLogs.mock.calls[2]?.[2]).toMatchObject({ before_id: undefined, limit: 20 });
  });

  it("resets back to page 1 when filters change", async () => {
    apiMocks.listAuditLogs
      .mockResolvedValueOnce(PAGE_ONE)
      .mockResolvedValueOnce(PAGE_TWO)
      .mockResolvedValueOnce(PAGE_ONE);

    wrap(<AuditLogsPane />);

    expect(await screen.findByText("project.created")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "下一页" }));
    expect(await screen.findByText("第 2 页")).toBeTruthy();

    fireEvent.click(screen.getByRole("radio", { name: "30 天" }));
    expect(await screen.findByText("第 1 页")).toBeTruthy();
    expect(apiMocks.listAuditLogs).toHaveBeenCalledTimes(3);
    expect(apiMocks.listAuditLogs.mock.calls[2]?.[2]).toMatchObject({ before_id: undefined, limit: 20 });
  });
});

describe("FieldsPane", () => {
  it("only offers wired resource kinds when creating a field", async () => {
    apiMocks.listFields.mockResolvedValue([]);
    wrap(<FieldsPane />);

    await waitFor(() => expect(apiMocks.listFields).toHaveBeenCalledTimes(1));
    const addButtons = await screen.findAllByRole("button", { name: "新建字段" });
    fireEvent.click(addButtons[0]!);
    expect(await screen.findByRole("dialog")).toBeTruthy();
    expect(screen.queryByText("应用")).toBeNull();
    expect(screen.queryByText("机器")).toBeNull();
    expect(screen.queryByText("项目")).toBeNull();
  });
});
