import { beforeEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { PageGuideOverlay } from "@/components/onboarding/PageGuideOverlay";
import { GuidesPane } from "@/components/settings/GuidesPane";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import {
  guideIdForRoute,
  loadOnboardingState,
  PAGE_GUIDES,
  saveOnboardingState,
  visiblePageGuides,
} from "@/lib/onboarding";
import { parseRoute, type Route } from "@/lib/router";
import { OnboardingProvider } from "@/providers/onboarding";
import { PreferencesProvider } from "@/providers/preferences";
import { WelcomePage } from "@/pages/WelcomePage";

const mockSession = {
  status: "authenticated" as const,
  user: {
    id: "user-1",
    email: "chen@example.com",
    display_name: "陈鹏",
    locale: "zh-CN" as const,
    timezone: "Asia/Shanghai",
  },
  workspace: {
    id: "ws-1",
    name: "PodGents 研发",
    role: "superadmin" as const,
    permissions: [
      "collab.topic.message",
      "collab.topic.create",
      "collab.work_group.manage",
      "collab.automation.manage",
      "collab.project.read",
      "collab.stats.read",
      "app.read",
      "infra.read",
      "infra.machine.connect",
      "workspace.member.invite",
      "workspace.connection.manage",
      "workspace.settings.update",
    ],
  },
  workspaces: [],
  token: "token",
  failure: null,
  config: { baseUrl: "", token: "token", workspaceId: "ws-1" },
  role: "superadmin" as const,
  roleName: null,
  permissions: [] as string[],
  can: (point: string) => mockSession.workspace.permissions.includes(point),
  login: vi.fn(),
  adoptSession: vi.fn(),
  signOut: vi.fn(),
  selectWorkspace: vi.fn(),
  createWorkspace: vi.fn(),
  updateProfile: vi.fn(),
  forgetWorkspace: vi.fn(),
  refresh: vi.fn(),
};

let mockMachines: Array<{ id: string; name: string; state: string }> = [];
let mockAgents: Array<{ id: string; name: string; archived_at?: string | null }> = [];
let mockTopics: Array<{ id: string; title: string; archived_at?: string | null }> = [];
let mockModelService: { api_key_configured: boolean; models: string[] } | null = null;

vi.mock("@/lib/session", () => ({
  useSession: () => mockSession,
  useOptionalSession: () => mockSession,
}));

vi.mock("@/hooks/useCatalog", () => ({
  useMachines: () => ({ data: mockMachines, loading: false, failure: null, reload: vi.fn() }),
  useAgents: () => ({ data: mockAgents, loading: false, failure: null, reload: vi.fn() }),
  useModelService: () => ({ data: mockModelService, loading: false, failure: null, reload: vi.fn() }),
  useSkills: () => ({ data: [], loading: false, failure: null, reload: vi.fn() }),
  useWorkGroups: () => ({ data: [], loading: false, failure: null, reload: vi.fn() }),
  useProjects: () => ({ data: [], loading: false, failure: null, reload: vi.fn() }),
}));

vi.mock("@/hooks/useConsole", () => ({
  useConsoleTopics: () => ({ data: mockTopics, loading: false, failure: null, reload: vi.fn() }),
}));

vi.mock("@/hooks/useControlPlane", () => ({
  useMeta: () => ({
    meta: { features: { official_runtime: true } },
    loading: false,
    failure: null,
    reload: vi.fn(),
  }),
}));

vi.mock("@/hooks/useMembers", () => ({
  useMembers: () => ({ members: [], loading: false, failure: null, reload: vi.fn() }),
}));

vi.mock("@/hooks/useRoles", () => ({
  useRoles: () => ({ roles: [], loading: false, failure: null, reload: vi.fn() }),
}));

function wrap(route: Route, children: ReactNode, settleMs = 0) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>
          <OnboardingProvider userId={mockSession.user.id} route={route} settleMs={settleMs}>
            {children}
            <PageGuideOverlay />
          </OnboardingProvider>
        </ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

beforeEach(() => {
  window.localStorage.clear();
  window.localStorage.setItem("podgents.locale", "zh-CN");
  window.location.hash = "";
  mockMachines = [];
  mockAgents = [];
  mockTopics = [];
  mockModelService = null;
  mockSession.workspace.permissions = [
    "collab.topic.message",
    "collab.topic.create",
    "collab.work_group.manage",
    "collab.automation.manage",
    "collab.project.read",
    "collab.stats.read",
    "app.read",
    "infra.read",
    "infra.machine.connect",
    "workspace.member.invite",
    "workspace.connection.manage",
    "workspace.settings.update",
  ];
});

describe("onboarding core rules", () => {
  it("maps workspace routes to page guides and skips detail or guide-settings routes", () => {
    expect(guideIdForRoute(parseRoute("#/console"))).toBe("console");
    expect(guideIdForRoute(parseRoute("#/topics"))).toBe("topics");
    expect(guideIdForRoute(parseRoute("#/topics/new"))).toBeNull();
    expect(guideIdForRoute(parseRoute("#/topics/plaza"))).toBe("topic-plaza");
    expect(guideIdForRoute(parseRoute("#/agents"))).toBe("agents");
    expect(guideIdForRoute(parseRoute("#/agents/a1"))).toBeNull();
    expect(guideIdForRoute(parseRoute("#/infra/machines"))).toBe("infra");
    expect(guideIdForRoute(parseRoute("#/infra/machines/m1"))).toBeNull();
    expect(guideIdForRoute(parseRoute("#/settings/preferences"))).toBe("settings");
    expect(guideIdForRoute(parseRoute("#/settings/guides"))).toBeNull();
    expect(guideIdForRoute(parseRoute("#/welcome"))).toBeNull();
  });

  it("filters page guides by user permissions", () => {
    const memberOnly = visiblePageGuides((point) => point === "collab.topic.message");
    expect(memberOnly.map((item) => item.id)).toEqual(["console", "topics", "topic-plaza", "agents", "settings"]);
    expect(visiblePageGuides(() => true)).toHaveLength(PAGE_GUIDES.length);
  });

  it("persists state per user independently", () => {
    saveOnboardingState("u-a", { enabled: false, seenPages: ["topics"] });
    expect(loadOnboardingState("u-a")).toEqual({
      enabled: false,
      seenPages: ["topics"],
    });
    expect(loadOnboardingState("u-b")).toEqual({
      enabled: true,
      seenPages: [],
    });
  });
});

describe("first-visit page guide overlay", () => {
  it("opens automatically on first visit and remembers completion", async () => {
    const route = parseRoute("#/agents");
    const view = render(
      wrap(
        route,
        <div>
          <div data-page-scroll="">Agents list</div>
        </div>,
      ),
    );

    expect(await screen.findByText("管理你的智能体团队")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /开始使用/ }));

    await waitFor(() => {
      expect(screen.queryByText("管理你的智能体团队")).not.toBeInTheDocument();
    });

    expect(loadOnboardingState("user-1").seenPages).toContain("agents");

    view.unmount();
    render(wrap(route, <div data-page-scroll="">Agents list</div>));
    expect(screen.queryByText("管理你的智能体团队")).not.toBeInTheDocument();
  });

  it("respects disabled auto-guide setting", () => {
    saveOnboardingState("user-1", { enabled: false, seenPages: [] });
    render(wrap(parseRoute("#/agents"), <div data-page-scroll="">Agents list</div>));
    expect(screen.queryByText("管理你的智能体团队")).not.toBeInTheDocument();
  });

  it("ignores keyboard shortcuts when focused in an input or when another dialog is open", async () => {
    const view = render(
      wrap(
        parseRoute("#/agents"),
        <div>
          <input aria-label="search-box" />
          <div data-page-scroll="">Agents list</div>
        </div>,
      ),
    );

    expect(await screen.findByText("管理你的智能体团队")).toBeInTheDocument();

    const input = screen.getByLabelText("search-box");
    input.focus();
    fireEvent.keyDown(input, { key: "Escape" });
    expect(screen.getByText("管理你的智能体团队")).toBeInTheDocument();

    const otherDialog = document.createElement("div");
    otherDialog.setAttribute("role", "dialog");
    document.body.appendChild(otherDialog);
    try {
      input.blur();
      fireEvent.keyDown(window, { key: "Escape" });
      expect(screen.getByText("管理你的智能体团队")).toBeInTheDocument();
    } finally {
      otherDialog.remove();
    }

    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByText("管理你的智能体团队")).not.toBeInTheDocument();
    });
    view.unmount();
  });
});

describe("Settings GuidesPane", () => {
  it("toggles auto-guide, resets progress, and replays a guide", async () => {
    saveOnboardingState("user-1", { enabled: true, seenPages: ["agents", "topics"] });
    render(wrap(parseRoute("#/settings/guides"), <GuidesPane />));

    expect(screen.getByText("已完成 2 / 12")).toBeInTheDocument();

    const toggle = screen.getByRole("switch", { name: "首次访问页面时自动引导" });
    expect(toggle).toHaveAttribute("aria-checked", "true");
    fireEvent.click(toggle);
    expect(loadOnboardingState("user-1").enabled).toBe(false);

    fireEvent.click(screen.getByRole("button", { name: /全部重置/ }));
    expect(loadOnboardingState("user-1")).toMatchObject({ enabled: true, seenPages: [] });

    fireEvent.click(screen.getByRole("button", { name: /打开空间引导/ }));
    expect(window.location.hash).toBe("#/welcome");
  });
});

describe("WelcomePage workspace launchpad", () => {
  it("shows live 0/3 progress for a fresh workspace and 3/3 ready state when populated", () => {
    const view = render(wrap(parseRoute("#/welcome"), <WelcomePage />));
    expect(screen.getByText("你好，陈鹏")).toBeInTheDocument();
    expect(screen.getByText("0 / 3 已完成")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /接入机器/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /创建智能体/ })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /发起话题/ })).toBeInTheDocument();

    view.unmount();

    mockModelService = { api_key_configured: true, models: ["gpt-5"] };
    mockAgents = [{ id: "a1", name: "Atlas" }];
    mockTopics = [{ id: "t1", title: "Release prep" }];

    render(wrap(parseRoute("#/welcome"), <WelcomePage />));
    expect(screen.getByText("空间已就绪")).toBeInTheDocument();
    expect(screen.getByText("3 / 3 已完成")).toBeInTheDocument();
    expect(screen.getByText("官方运行时已就绪")).toBeInTheDocument();
    expect(screen.getByText("已有 1 个智能体")).toBeInTheDocument();
    expect(screen.getByText("已有 1 个话题")).toBeInTheDocument();
  });
});
