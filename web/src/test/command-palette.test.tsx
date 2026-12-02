import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";

import {
  CommandPalette,
  CommandRegistryProvider,
  filterCommands,
  groupCommands,
  mapSearchResultToCommand,
  type CommandItem,
} from "@/components/shell/CommandPalette";
import { searchWorkspace, type SearchResultItem } from "@/lib/api";
import { I18nProvider } from "@/lib/i18n";
import { presetPermissionPoints } from "@/lib/permissions";
import { PreferencesProvider } from "@/providers/preferences";

const { mockSession, setPermissions, setWorkspaceId } = vi.hoisted(() => {
  let perms = new Set<string>();
  let wsId = "ws-1";
  const build = () => ({
    status: "authenticated" as const,
    user: { id: "u-1", email: "dev@example.dev", display_name: "Dev", locale: "zh-CN", timezone: "Asia/Shanghai" },
    workspace: { id: wsId, name: wsId === "ws-1" ? "Main Workspace" : "Lab Workspace", role: "admin", permissions: [...perms], member_count: 3 },
    workspaces: [
      { id: "ws-1", name: "Main Workspace", role: "admin", permissions: [...perms], member_count: 3 },
      { id: "ws-2", name: "Lab Workspace", role: "member", permissions: [], member_count: 1 },
    ],
    config: { baseUrl: "", workspaceId: wsId, token: "tok-1" },
    can: (point: string) => perms.has(point),
    selectWorkspace: vi.fn(),
    signOut: vi.fn(),
    refresh: vi.fn(),
  });
  return {
    mockSession: build,
    setPermissions: (next: Set<string>) => {
      perms = next;
    },
    setWorkspaceId: (next: string) => {
      wsId = next;
    },
  };
});

vi.mock("@/lib/session", () => ({
  useSession: mockSession,
  useOptionalSession: mockSession,
}));

vi.mock("@/lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/api")>();
  return { ...actual, searchWorkspace: vi.fn() };
});

const searchWorkspaceMock = vi.mocked(searchWorkspace);

function renderPalette(open = true, onClose = vi.fn()) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <CommandRegistryProvider>
          <CommandPalette open={open} onClose={onClose} />
        </CommandRegistryProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("CommandPalette", () => {
  beforeEach(() => {
    setPermissions(new Set<string>(presetPermissionPoints("admin")));
    setWorkspaceId("ws-1");
    window.location.hash = "#/console";
    searchWorkspaceMock.mockReset();
  });

  it("hides searchOnly items when query is empty and supports multi-token filtering", () => {
    const items: CommandItem[] = [
      { id: "primary", group: "pages", label: "应用", keywords: ["apps"], run: () => {} },
      { id: "sub", group: "pages", label: "设置 · 技能", keywords: ["skills"], searchOnly: true, run: () => {} },
    ];
    const label = (group: string) => group;

    expect(filterCommands(items, "", label).map((item) => item.id)).toEqual(["primary"]);
    expect(filterCommands(items, "设置 skills", label).map((item) => item.id)).toEqual(["sub"]);
  });

  it("maps every platform object kind into its user-facing group and route", () => {
    const samples: SearchResultItem[] = [
      { id: "t1", kind: "topic", title: "API Optimization", status: "in_progress", path: "topics/t1" },
      { id: "a1", kind: "agent", title: "Hydrogen", path: "agents/a1" },
      { id: "p1", kind: "project", title: "Core Platform", path: "projects/p1" },
      { id: "app1", kind: "app", title: "checkout-api", path: "apps/app1" },
      { id: "g1", kind: "work_group", title: "Release Squad", path: "groups/g1" },
      { id: "w1", kind: "automation", title: "Nightly Patrol", status: "disabled", path: "automations/w1" },
      { id: "m1", kind: "machine", title: "runner-01", path: "infra/machines/m1" },
      { id: "c1", kind: "cluster", title: "prod-k8s", path: "infra/clusters/c1" },
      { id: "e1", kind: "environment", title: "production", path: "infra/environments/e1" },
      { id: "i1", kind: "ingress", title: "api.example.dev", path: "apps/app1/e1/ingress" },
      { id: "cert1", kind: "certificate", title: "wildcard-tls", path: "infra/environments" },
      { id: "d1", kind: "dashboard", title: "HTTP Latency", path: "monitoring/dashboards" },
      { id: "r1", kind: "alert_rule", title: "High 5xx", path: "monitoring/alerts" },
      { id: "ev1", kind: "alert_event", title: "High 5xx · checkout", path: "monitoring/alerts?event=ev1" },
      { id: "inc1", kind: "ops_incident", title: "Pod CrashLoop", path: "monitoring/ops?incident=inc1" },
      { id: "mc1", kind: "monitoring_config", title: "Node Exporter", path: "monitoring/configs" },
      { id: "sk1", kind: "skill", title: "agent-browser", path: "settings/skills" },
      { id: "rep1", kind: "repository", title: "podgents/podgents", path: "settings/repositories" },
      { id: "con1", kind: "connection", title: "GitHub OAuth", path: "settings/connections" },
      { id: "mem1", kind: "member", title: "Alice", path: "settings/members" },
      { id: "rol1", kind: "role", title: "Operator", path: "settings/roles" },
      { id: "fld1", kind: "field", title: "Priority", path: "settings/fields" },
    ];

    const t = (key: string) => key;
    const mapped = samples.map((sample) => mapSearchResultToCommand(sample, t));
    const groups = groupCommands(mapped).map((entry) => entry.group);
    expect(groups).toEqual(["topics", "agents", "projects", "apps", "groups", "automations", "infra", "monitoring", "resources"]);

    samples.forEach((sample, i) => {
      mapped[i]?.run();
      expect(window.location.hash).toBe(`#/${sample.path}`);
    });
  });

  it("loads workspace objects on open, searches all objects on input, and navigates on selection", async () => {
    searchWorkspaceMock.mockImplementation(async (_cfg, _ws, q) => {
      if (!q) {
        return {
          query: "",
          items: [
            { id: "t-1", kind: "topic", title: "Global Search Plan", status: "in_progress", path: "topics/t-1" },
            { id: "a-1", kind: "agent", title: "Gemini Hydrogen", path: "agents/a-1" },
          ],
        };
      }
      return {
        query: q,
        items: [
          { id: "app-9", kind: "app", title: "billing-service", path: "apps/app-9" },
          { id: "m-2", kind: "machine", title: "billing-node-02", path: "infra/machines/m-2" },
          { id: "p-3", kind: "project", title: "Billing V2", path: "projects/p-3" },
        ],
      };
    });

    const onClose = vi.fn();
    renderPalette(true, onClose);

    await waitFor(() => {
      expect(screen.getByText("Global Search Plan")).toBeInTheDocument();
      expect(screen.getByText("Gemini Hydrogen")).toBeInTheDocument();
    });

    const input = screen.getByRole("combobox");
    fireEvent.change(input, { target: { value: "billing" } });

    await waitFor(() => {
      expect(searchWorkspaceMock).toHaveBeenCalledWith(expect.anything(), "ws-1", "billing", expect.any(AbortSignal));
      expect(screen.getByText("billing-service")).toBeInTheDocument();
      expect(screen.getByText("billing-node-02")).toBeInTheDocument();
      expect(screen.getByText("Billing V2")).toBeInTheDocument();
    });

    fireEvent.click(screen.getByText("billing-service"));
    expect(onClose).toHaveBeenCalled();
    expect(window.location.hash).toBe("#/apps/app-9");
  });

  it("omits restricted pages when the caller lacks permissions", async () => {
    setPermissions(new Set<string>(["collab.topic.message"]));
    searchWorkspaceMock.mockResolvedValue({ query: "", items: [] });

    renderPalette(true);

    await waitFor(() => {
      expect(screen.getByText("话题")).toBeInTheDocument();
    });
    expect(screen.queryByText("应用")).not.toBeInTheDocument();
    expect(screen.queryByText("基础设施")).not.toBeInTheDocument();
    expect(screen.queryByText("监控与告警")).not.toBeInTheDocument();
    expect(screen.queryByText("统计")).not.toBeInTheDocument();
  });

  it("clears previous results on workspace switch and offers retry on search failure", async () => {
    let mode: "ws1" | "fail" | "ws2" = "ws1";
    searchWorkspaceMock.mockImplementation(async (_cfg, ws) => {
      if (mode === "fail") throw new Error("network");
      if (ws === "ws-1") {
        return {
          query: "",
          items: [{ id: "t-old", kind: "topic", title: "Old Workspace Topic", path: "topics/t-old" }],
        };
      }
      return {
        query: "",
        items: [{ id: "t-new", kind: "topic", title: "New Workspace Topic", path: "topics/t-new" }],
      };
    });

    const { rerender } = renderPalette(true);
    await waitFor(() => {
      expect(screen.getByText("Old Workspace Topic")).toBeInTheDocument();
    });

    setWorkspaceId("ws-2");
    mode = "fail";
    rerender(
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <CommandRegistryProvider>
            <CommandPalette open={true} onClose={vi.fn()} />
          </CommandRegistryProvider>
        </I18nProvider>
      </PreferencesProvider>,
    );

    await waitFor(() => {
      expect(screen.queryByText("Old Workspace Topic")).not.toBeInTheDocument();
      expect(screen.getByText("加载失败")).toBeInTheDocument();
      expect(screen.getByText("重试")).toBeInTheDocument();
    });

    mode = "ws2";
    fireEvent.click(screen.getByText("重试"));

    await waitFor(() => {
      expect(screen.getByText("New Workspace Topic")).toBeInTheDocument();
    });
  });
});
