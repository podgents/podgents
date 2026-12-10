import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";

import { ProjectDetailPage } from "@/pages/ProjectDetailPage";
import { ProjectsPage } from "@/pages/ProjectsPage";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { App } from "@/lib/delivery";
import type { Project } from "@/lib/catalog";

const PROJECT: Project = {
  id: "p1",
  name: "结算中心 2.0",
  description: "统一收银、退款与对账。",
  links: ["https://github.com/podgents-lab/settlement"],
  apps: ["app-1", "app-2", "secret-unauth-uuid-9999"],
  avatar: "",
  created_by: "u1",
  created_at: "2026-10-01T00:00:00Z",
  updated_at: "2026-11-12T08:00:00Z",
  version: 1,
  topics: [
    { id: "t1", title: "沙箱对账差异定位", visibility: "public", status: "in_progress", created_at: "2026-11-12T06:00:00Z" },
    { id: "t2", title: "退款回调幂等补齐", visibility: "public", status: "awaiting_feedback", created_at: "2026-11-11T06:00:00Z" },
    { id: "t3", title: "灰度切换清单", visibility: "public", status: "todo", created_at: "2026-11-10T06:00:00Z" },
    { id: "t4", title: "支付网关压测结论", visibility: "public", status: "done", created_at: "2026-11-08T06:00:00Z" },
    { id: "t5", title: "账单导出格式对齐", visibility: "public", status: "done", created_at: "2026-11-06T06:00:00Z" },
    { id: "t6", title: "旧链路下线评审", visibility: "public", status: "cancelled", created_at: "2026-11-04T06:00:00Z" },
  ],
};

const APP = {
  id: "app-1",
  name: "结算服务",
  description: "统一收银与退款接口",
  owner_id: "u1",
  source: "git",
  service_port: 8080,
  project_ids: ["p1"],
  avatar: "",
  created_by: "u1",
  created_at: "2026-09-01T00:00:00Z",
  updated_at: "2026-11-10T00:00:00Z",
  version: 1,
} as App;

const EXTRA_APPS = [
  { ...APP, id: "app-2", name: "对账台", project_ids: ["p1"] },
  { ...APP, id: "app-3", name: "通知网关", project_ids: [] },
] as App[];

const sessionState = vi.hoisted(() => ({
  userId: "u1",
  role: "member" as "member" | "admin" | "superadmin",
  can: (_point: string) => true,
}));

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => ({
      config: { baseUrl: "", workspaceId: "w1", token: "t" },
      user: { id: sessionState.userId, display_name: "陈鹏" },
      role: sessionState.role,
      can: (point: string) => sessionState.can(point),
    }),
    useOptionalSession: () => ({
      config: { baseUrl: "", workspaceId: "w1", token: "t" },
      user: { id: sessionState.userId, display_name: "陈鹏" },
      role: sessionState.role,
      can: (point: string) => sessionState.can(point),
    }),
  };
});

const catalogMocks = vi.hoisted(() => ({
  getProject: vi.fn(),
  linkProjectApp: vi.fn(),
  unlinkProjectApp: vi.fn(),
  updateProject: vi.fn(),
  createProject: vi.fn(),
}));

vi.mock("@/lib/catalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/catalog")>();
  return { ...actual, ...catalogMocks };
});

vi.mock("@/hooks/useCatalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useCatalog")>();
  return { ...actual, useProjects: () => ({ data: [PROJECT], loading: false, failure: null, reload: () => undefined }) };
});

const ENV_PROD = { id: "env-prod", name: "生产", kind: "prod" };
const ENV_STAGE = { id: "env-stage", name: "预发", kind: "staging" };

vi.mock("@/hooks/useInfra", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useInfra")>();
  return {
    ...actual,
    useEnvironments: () => ({ data: [ENV_PROD, ENV_STAGE], loading: false, failure: null, reload: () => undefined }),
  };
});

vi.mock("@/hooks/useDelivery", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useDelivery")>();
  const byApp = new Map([
    [
      "app-1",
      new Map([
        ["env-prod", { states: ["running"] }],
        ["env-stage", { states: ["failed"] }],
      ]),
    ],
  ]);
  return {
    ...actual,
    useApps: () => ({ data: [APP, ...EXTRA_APPS], loading: false, failure: null, reload: () => undefined }),
    useAppEnvironmentIndex: () => ({ data: { byApp }, loading: false, failure: null, reload: () => undefined }),
  };
});

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({ members: [], loading: false, failure: null, reload: () => undefined }),
}));

vi.mock("@/hooks/useProjectDetails", () => ({
  useProjectDetails: () => ({
    project: PROJECT,
    allProjects: [PROJECT],
    loading: false,
    failure: null,
    reload: () => undefined,
  }),
}));

function wrap(node: React.ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("项目页", () => {
  it("项目卡片直接用列表数据渲染，不触发逐条详情请求，也不渲染无权限应用 UUID", async () => {
    sessionState.userId = "u1";
    sessionState.role = "member";
    sessionState.can = () => true;
    catalogMocks.getProject.mockClear();

    wrap(<ProjectsPage />);

    expect(screen.getByRole("link", { name: "打开项目「结算中心 2.0」" })).toHaveAttribute("href", "#/projects/p1");

    const topic = await screen.findByRole("link", { name: "打开话题「沙箱对账差异定位」" });
    expect(topic).toHaveAttribute("href", "#/topics/t1");
    expect(screen.getByRole("link", { name: "结算服务" })).toHaveAttribute("href", "#/apps/app-1");
    expect(screen.queryByText(/secret-u/)).toBeNull();
    expect(catalogMocks.getProject).not.toHaveBeenCalled();
  });

  it("普通成员对他人创建的项目不展示编辑入口", () => {
    sessionState.userId = "u2";
    sessionState.role = "member";
    sessionState.can = () => true;

    wrap(<ProjectDetailPage projectId="p1" />);
    expect(screen.queryByRole("button", { name: "编辑" })).toBeNull();
    expect(screen.queryByRole("button", { name: "归档" })).toBeNull();

    sessionState.userId = "u1";
  });

  it("话题列表中的话题可直接打开，且展示关联应用的环境状态并隐藏无权限应用", () => {
    sessionState.userId = "u1";
    sessionState.role = "member";
    sessionState.can = () => true;

    wrap(<ProjectDetailPage projectId="p1" />);

    expect(screen.getByRole("link", { name: "打开话题「沙箱对账差异定位」" })).toHaveAttribute("href", "#/topics/t1");
    expect(screen.getByRole("link", { name: "生产" })).toHaveAttribute("href", "#/apps/app-1/env-prod/deploy");
    expect(screen.getByRole("link", { name: "预发" })).toHaveAttribute("href", "#/apps/app-1/env-stage/deploy");
    expect(screen.queryByText(/secret-u/)).toBeNull();
  });

  it("详情只做展示：应用不在这里增删，编辑从侧边弹出层进入", async () => {
    sessionState.userId = "u1";
    sessionState.role = "member";
    sessionState.can = () => true;

    wrap(<ProjectDetailPage projectId="p1" />);

    expect(screen.queryByRole("button", { name: "关联应用" })).toBeNull();
    expect(screen.queryByRole("button", { name: "取消关联" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    expect(await screen.findByRole("dialog")).toBeTruthy();
  });

  it("创建项目时可直接勾选关联应用并原子提交", async () => {
    sessionState.userId = "u1";
    sessionState.role = "member";
    sessionState.can = () => true;
    catalogMocks.createProject.mockReset();
    catalogMocks.createProject.mockResolvedValue({ ...PROJECT, id: "p-new", name: "新项目", apps: ["app-1"] });

    wrap(<ProjectsPage />);
    fireEvent.click(screen.getAllByRole("button", { name: "新建项目" })[0]!);
    const sheet = await screen.findByRole("dialog");
    fireEvent.change(within(sheet).getByLabelText("名称"), { target: { value: "新项目" } });
    const apps = within(sheet).getByRole("group", { name: "应用" });
    fireEvent.click(within(apps).getByRole("button", { name: "结算服务" }));
    fireEvent.click(within(sheet).getByRole("button", { name: "保存" }));

    await waitFor(() => expect(catalogMocks.createProject).toHaveBeenCalledTimes(1));
    expect(catalogMocks.createProject.mock.calls[0]?.[2]).toMatchObject({
      name: "新项目",
      apps: ["app-1"],
    });
  });

  it("应用的增减随表单原子保存，不再拆成多次请求", async () => {
    sessionState.userId = "u1";
    sessionState.role = "member";
    sessionState.can = () => true;
    catalogMocks.unlinkProjectApp.mockReset();
    catalogMocks.linkProjectApp.mockReset();
    catalogMocks.updateProject.mockReset();
    catalogMocks.updateProject.mockResolvedValue({ ...PROJECT, apps: ["app-1", "secret-unauth-uuid-9999", "app-3"], version: 2 });
    wrap(<ProjectDetailPage projectId="p1" />);

    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    const sheet = await screen.findByRole("dialog");
    const apps = within(sheet).getByRole("group", { name: "应用" });
    fireEvent.click(within(apps).getByRole("button", { name: "对账台" }));
    fireEvent.click(within(apps).getByRole("button", { name: "通知网关" }));
    fireEvent.click(within(sheet).getByRole("button", { name: "保存" }));

    await waitFor(() => expect(catalogMocks.updateProject).toHaveBeenCalledTimes(1));
    expect(catalogMocks.unlinkProjectApp).not.toHaveBeenCalled();
    expect(catalogMocks.linkProjectApp).not.toHaveBeenCalled();
    expect(catalogMocks.updateProject.mock.calls[0]?.[3]).toMatchObject({
      apps: ["app-1", "secret-unauth-uuid-9999", "app-3"],
    });
  });

  it("按状态筛选只留下已结束的话题", async () => {
    sessionState.userId = "u1";
    sessionState.role = "member";
    sessionState.can = () => true;
    wrap(<ProjectDetailPage projectId="p1" />);

    const closed = screen.getByText("已结束").closest("button");
    expect(closed).toBeTruthy();
    fireEvent.click(closed as HTMLButtonElement);

    await waitFor(() => expect(screen.queryByText("沙箱对账差异定位")).toBeNull());
    expect(screen.getByText("支付网关压测结论")).toBeTruthy();
    expect(screen.getByText("旧链路下线评审")).toBeTruthy();
  });
});
