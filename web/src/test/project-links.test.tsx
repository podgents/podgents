import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { ProjectEditorSheet } from "@/components/projects/ProjectEditorSheet";
import {
  MAX_PROJECT_LINKS,
  linkHost,
  linkPath,
  normalizeProjectLinkRows,
} from "@/components/projects/projectLinks";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Project } from "@/lib/catalog";

/**
 * Project public links (multiple allowed, usually Git repositories).
 * Asserts the UI-contract mapping: link rows to `links` validation and submission,
 * plus inline rejection before save. The network layer is injected; the server is not rerun.
 */

const mockSession = vi.hoisted(() => ({
  can: vi.fn(() => true),
  status: "authenticated" as const,
  config: { baseUrl: "", workspaceId: "w1", token: "t" },
  user: { id: "u1", email: "u1@example.dev", display_name: "U1", locale: "zh-CN", timezone: "UTC" },
  workspaces: [{ id: "w1", name: "空间", role: "admin" }],
  workspace: { id: "w1", name: "空间", role: "admin" },
  token: "t",
  role: "admin",
}));

vi.mock("@/lib/session", () => ({
  useSession: () => mockSession,
  useOptionalSession: () => mockSession,
}));

const catalogMocks = vi.hoisted(() => ({
  createProject: vi.fn(),
  updateProject: vi.fn(),
}));

vi.mock("@/lib/catalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/catalog")>();
  return { ...actual, ...catalogMocks };
});

const workspaceLinks = vi.hoisted(() => ({ items: [] as string[] }));

vi.mock("@/hooks/useDelivery", () => ({
  useApps: () => ({ data: [], loading: false, failure: null, reload: () => {} }),
}));

vi.mock("@/hooks/useCatalog", () => ({
  useAgents: () => ({ data: [], loading: false, failure: null }),
  useWorkspaceLinks: () => ({
    data: workspaceLinks.items.map((url) => ({ url })),
    loading: false,
    failure: null,
    reload: () => {},
  }),
}));

function wrap(node: React.ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

function project(overrides: Partial<Project> = {}): Project {
  return {
    id: "p1",
    name: "结算中心",
    description: "订单域",
    links: [],
    apps: [],
    avatar: "",
    created_by: "u1",
    created_at: "2026-11-05T00:00:00Z",
    updated_at: "2026-11-05T00:00:00Z",
    version: 1,
    ...overrides,
  };
}

describe("公共链接的界面校验", () => {
  it("保留顺序、丢弃空行、去掉重复", () => {
    expect(
      normalizeProjectLinkRows([" https://github.com/org/repo ", "", "  ", "https://github.com/org/repo"]),
    ).toEqual({ ok: true, links: ["https://github.com/org/repo"] });
  });

  it("只接受 http/https 绝对地址", () => {
    expect(normalizeProjectLinkRows(["github.com/org/repo"])).toEqual({ ok: false, reason: "invalid", index: 0 });
    expect(normalizeProjectLinkRows(["git@github.com:org/repo.git"])).toEqual({
      ok: false,
      reason: "invalid",
      index: 0,
    });
    expect(normalizeProjectLinkRows(["ftp://files.example.com/repo"])).toEqual({
      ok: false,
      reason: "invalid",
      index: 0,
    });
  });

  it("条数上限与服务端一致", () => {
    const rows = Array.from({ length: MAX_PROJECT_LINKS + 1 }, (_, index) => `https://example.com/${index}`);
    expect(normalizeProjectLinkRows(rows)).toEqual({ ok: false, reason: "too_many", index: MAX_PROJECT_LINKS });
    expect(normalizeProjectLinkRows(rows.slice(0, MAX_PROJECT_LINKS))).toEqual({
      ok: true,
      links: rows.slice(0, MAX_PROJECT_LINKS),
    });
  });

  it("展示时拆出主机名与路径", () => {
    expect(linkHost("https://github.com/org/repo")).toBe("github.com");
    expect(linkPath("https://github.com/org/repo/")).toBe("/org/repo");
    expect(linkPath("https://github.com")).toBe("");
  });
});

describe("项目表单里的公共链接", () => {
  beforeEach(() => {
    catalogMocks.createProject.mockReset();
    catalogMocks.updateProject.mockReset();
    mockSession.can = vi.fn(() => true);
    workspaceLinks.items = [];
  });

  it("编辑时回填已有链接，新增后随保存提交", async () => {
    catalogMocks.updateProject.mockResolvedValue(project());
    render(
      wrap(
        <ProjectEditorSheet
          open
          project={project({ links: ["https://github.com/org/repo"] })}
          onClose={() => {}}
          onSaved={() => {}}
        />,
      ),
    );

    expect(await screen.findByDisplayValue("https://github.com/org/repo")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /添加链接/ }));
    fireEvent.change(screen.getByLabelText("公共链接 2"), { target: { value: "https://gitlab.com/team/app" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(catalogMocks.updateProject).toHaveBeenCalledTimes(1));
    expect(catalogMocks.updateProject.mock.calls[0]?.[3]).toMatchObject({
      name: "结算中心",
      links: ["https://github.com/org/repo", "https://gitlab.com/team/app"],
    });
  });

  it("新建项目时可以一次填多个链接", async () => {
    catalogMocks.createProject.mockResolvedValue(project());
    render(wrap(<ProjectEditorSheet open project={null} onClose={() => {}} onSaved={() => {}} />));

    fireEvent.change(screen.getByLabelText("名称"), { target: { value: "结算中心" } });
    fireEvent.click(screen.getByRole("button", { name: /添加链接/ }));
    fireEvent.click(screen.getByRole("button", { name: /添加链接/ }));
    fireEvent.change(screen.getByLabelText("公共链接 1"), { target: { value: "https://github.com/org/repo" } });
    fireEvent.change(screen.getByLabelText("公共链接 2"), { target: { value: "https://github.com/org/api" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(catalogMocks.createProject).toHaveBeenCalledTimes(1));
    expect(catalogMocks.createProject.mock.calls[0]?.[2]).toMatchObject({
      links: ["https://github.com/org/repo", "https://github.com/org/api"],
    });
  });

  it("非法地址就地提示，不发请求", async () => {
    render(wrap(<ProjectEditorSheet open project={null} onClose={() => {}} onSaved={() => {}} />));

    fireEvent.change(screen.getByLabelText("名称"), { target: { value: "结算中心" } });
    fireEvent.click(screen.getByRole("button", { name: /添加链接/ }));
    fireEvent.change(screen.getByLabelText("公共链接 1"), { target: { value: "git@github.com:org/repo.git" } });
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    expect(await screen.findByText(/链接需以 http:\/\/ 或 https:\/\//)).toBeInTheDocument();
    expect(catalogMocks.createProject).not.toHaveBeenCalled();
  });

  it("清空所有链接时提交空数组", async () => {
    catalogMocks.updateProject.mockResolvedValue(project());
    render(
      wrap(
        <ProjectEditorSheet
          open
          project={project({ links: ["https://github.com/org/repo"] })}
          onClose={() => {}}
          onSaved={() => {}}
        />,
      ),
    );

    fireEvent.click(await screen.findByRole("button", { name: "移除" }));
    fireEvent.click(screen.getByRole("button", { name: "保存" }));

    await waitFor(() => expect(catalogMocks.updateProject).toHaveBeenCalledTimes(1));
    expect(catalogMocks.updateProject.mock.calls[0]?.[3]).toMatchObject({ links: [] });
  });
});

describe("公共链接的空间候选", () => {
  beforeEach(() => {
    catalogMocks.createProject.mockReset();
    catalogMocks.updateProject.mockReset();
    workspaceLinks.items = [];
  });

  it("输入框不再挂说明文字", async () => {
    render(wrap(<ProjectEditorSheet open project={null} onClose={() => {}} onSaved={() => {}} />));
    expect(screen.queryByText(/可添加多个/)).not.toBeInTheDocument();
  });

  it("点开候选后从空间已有链接里挑一条，直接填进当前行", async () => {
    workspaceLinks.items = ["https://github.com/podgents/podgents", "https://gitlab.example.com/ops/deploy"];
    catalogMocks.createProject.mockResolvedValue(project());
    render(wrap(<ProjectEditorSheet open project={null} onClose={() => {}} onSaved={() => {}} />));

    fireEvent.change(screen.getByLabelText("名称"), { target: { value: "结算中心" } });
    fireEvent.click(screen.getByRole("button", { name: /添加链接/ }));
    const row = screen.getByLabelText("公共链接 1");
    fireEvent.click(row);

    const option = await screen.findByRole("option", { name: /podgents\/podgents/ });
    fireEvent.click(option);
    expect(row).toHaveValue("https://github.com/podgents/podgents");

    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() => expect(catalogMocks.createProject).toHaveBeenCalledTimes(1));
    expect(catalogMocks.createProject.mock.calls[0]?.[2]).toMatchObject({
      links: ["https://github.com/podgents/podgents"],
    });
  });

  it("输入片段过滤候选，实际用掉的地址不再出现在候选里", async () => {
    workspaceLinks.items = ["https://github.com/podgents/podgents", "https://gitlab.example.com/ops/deploy"];
    render(
      wrap(
        <ProjectEditorSheet
          open
          project={project({ links: ["https://github.com/podgents/podgents"] })}
          onClose={() => {}}
          onSaved={() => {}}
        />,
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: /添加链接/ }));
    const second = screen.getByLabelText("公共链接 2");
    fireEvent.change(second, { target: { value: "gitlab" } });

    expect(await screen.findByRole("option", { name: /ops\/deploy/ })).toBeInTheDocument();
    expect(screen.queryByRole("option", { name: /podgents\/podgents/ })).not.toBeInTheDocument();
  });
});
