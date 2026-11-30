import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import type { ReactNode } from "react";

import { AgentCreateSheet } from "@/components/agents/AgentCreateSheet";
import { SkillsPane } from "@/components/agents/SkillsPane";
import { SkillsLibrary } from "@/components/settings/SkillsLibrary";
import { SkillDialog } from "@/components/skills/SkillDialog";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent, Machine, Skill } from "@/lib/catalog";

const BUILTIN_BROWSER: Skill = {
  id: "s-browser",
  name: "agent-browser",
  description: "Browser automation CLI",
  content: "# agent-browser",
  version: 1,
  source: "builtin",
  is_builtin: true,
  builtin_key: "agent-browser",
  upstream_version: "0.43.0",
  auto_update: false,
  created_at: "2026-11-25T00:00:00Z",
  updated_at: "2026-11-25T00:00:00Z",
};

const BUILTIN_DESKTOP: Skill = {
  id: "s-desktop",
  name: "agent-desktop",
  description: "Drive desktop apps",
  content: "# agent-desktop",
  version: 1,
  source: "builtin",
  is_builtin: true,
  builtin_key: "agent-desktop",
  upstream_version: "1.3.1",
  auto_update: false,
  created_at: "2026-11-25T00:00:00Z",
  updated_at: "2026-11-25T00:00:00Z",
};

const CUSTOM_SKILL: Skill = {
  id: "s-custom",
  name: "release-check",
  description: "Custom release checklist",
  content: "# release",
  version: 1,
  source: "manual",
  is_builtin: false,
  auto_update: false,
  created_at: "2026-11-25T00:00:00Z",
  updated_at: "2026-11-25T00:00:00Z",
};

const DESKTOP_MACHINE: Machine = {
  id: "desk-1",
  kind: "desktop",
  owner_user_id: "u1",
  name: "MacBook",
  os: "darwin",
  arch: "arm64",
  daemon_state: "online",
  tools: [],
  runtime_skills: [],
  registrations: [],
  created_at: "2026-11-25T00:00:00Z",
  version: 1,
};

const mocks = vi.hoisted(() => ({
  createAgent: vi.fn(),
  navigate: vi.fn(),
  skills: [] as Skill[],
  machines: [] as Machine[],
}));

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => ({
      config: { baseUrl: "", workspaceId: "w1", token: "t" },
      user: { id: "u1", display_name: "Tester" },
      can: () => true,
    }),
  };
});

vi.mock("@/lib/desktop", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/desktop")>();
  return {
    ...actual,
    localRuntimeBridge: () => ({
      status: vi.fn().mockResolvedValue({ state: "enrolled", machineIds: { w1: "desk-1" } }),
    }),
  };
});

vi.mock("@/hooks/useCatalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useCatalog")>();
  return {
    ...actual,
    useSkills: () => ({ data: mocks.skills, loading: false, failure: null, reload: () => {} }),
    useMachines: () => ({ data: mocks.machines, loading: false, failure: null, reload: () => {} }),
    useModelService: () => ({
      data: {
        base_url: "https://api.example.com/v1",
        api: "openai-completions",
        models: [{ id: "fast", name: "Fast" }],
        default_model: "fast",
        api_key_configured: true,
      },
      loading: false,
      failure: null,
      reload: () => {},
    }),
    useAgents: () => ({ data: [], loading: false, failure: null, reload: () => {} }),
  };
});

vi.mock("@/lib/catalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/catalog")>();
  return {
    ...actual,
    createAgent: mocks.createAgent,
  };
});

vi.mock("@/lib/router", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/router")>();
  return {
    ...actual,
    navigate: mocks.navigate,
  };
});

function wrap(node: ReactNode) {
  return render(
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>,
  );
}

describe("system built-in skills", () => {
  it("SkillsLibrary marks built-in skills and hides delete and auto-update", () => {
    mocks.skills = [BUILTIN_BROWSER, CUSTOM_SKILL];
    mocks.machines = [DESKTOP_MACHINE];
    wrap(<SkillsLibrary />);

    const builtinRow = screen.getByText("agent-browser").closest("li")!;
    expect(within(builtinRow).getByText("系统内置")).toBeTruthy();
    expect(within(builtinRow).queryByRole("button", { name: "删除" })).toBeNull();
    expect(within(builtinRow).queryByRole("switch")).toBeNull();
    expect(within(builtinRow).getByRole("button", { name: "编辑" })).toBeTruthy();

    const customRow = screen.getByText("release-check").closest("li")!;
    expect(within(customRow).getByRole("button", { name: "删除" })).toBeTruthy();

    // Rows carry the version the source declares, never a bare revision number.
    expect(within(builtinRow).getByText("0.43.0")).toBeTruthy();
    expect(within(builtinRow).queryByText(/^v\d+$/)).toBeNull();
    expect(within(customRow).queryByText(/^v\d+$/)).toBeNull();
  });

  it("SkillDialog locks name and hides delete for built-in skills", () => {
    wrap(
      <SkillDialog
        config={{ baseUrl: "", workspaceId: "w1", token: "t" }}
        skill={BUILTIN_DESKTOP}
        onClose={() => {}}
        onSaved={() => {}}
        onDelete={() => {}}
      />,
    );

    expect(screen.getByLabelText("名称")).toBeDisabled();
    expect(screen.queryByRole("button", { name: "删除" })).toBeNull();
  });

  it("SkillsPane shows built-in badge and lets users toggle built-in skills", () => {
    const onChange = vi.fn();
    wrap(
      <SkillsPane
        config={{ baseUrl: "", workspaceId: "w1", token: "t" }}
        catalog={[BUILTIN_BROWSER, BUILTIN_DESKTOP]}
        loading={false}
        failure={null}
        onReload={() => {}}
        selected={["s-browser", "s-desktop"]}
        onChange={onChange}
        canManage
        boundRefs={[]}
        tool="pi"
        runtimeSkills={[]}
        runtimeLoading={false}
        runtimeFailure={null}
        onRuntimeReload={() => {}}
        runtimeSelected={[]}
        onRuntimeChange={() => {}}
      />,
    );

    expect(screen.getAllByText("系统内置")).toHaveLength(2);
    const desktopCheckbox = screen.getByRole("checkbox", { name: "agent-desktop" });
    expect(desktopCheckbox).toHaveAttribute("data-state", "checked");
    fireEvent.click(desktopCheckbox);
    expect(onChange).toHaveBeenCalledWith(["s-browser"]);
  });

  it("AgentCreateSheet enables both built-in skills for desktop Pi by default and lets user turn one off", async () => {
    mocks.skills = [BUILTIN_BROWSER, BUILTIN_DESKTOP];
    mocks.machines = [DESKTOP_MACHINE];
    mocks.createAgent.mockReset().mockResolvedValue({ id: "a-new", name: "DesktopPi" } as unknown as Agent);

    wrap(<AgentCreateSheet open onClose={() => {}} />);

    const sheet = await screen.findByRole("dialog");
    const browserSwitch = await within(sheet).findByRole("switch", { name: "agent-browser" });
    const desktopSwitch = await within(sheet).findByRole("switch", { name: "agent-desktop" });
    expect(browserSwitch).toHaveAttribute("data-state", "checked");
    expect(desktopSwitch).toHaveAttribute("data-state", "checked");

    // User manually turns off agent-desktop during creation.
    fireEvent.click(desktopSwitch);
    expect(desktopSwitch).toHaveAttribute("data-state", "unchecked");

    fireEvent.change(within(sheet).getByLabelText(/名称/), { target: { value: "DesktopPi" } });
    const modelTrigger = within(sheet).getByRole("combobox", { name: /模型/ });
    fireEvent.keyDown(modelTrigger, { key: "ArrowDown" });
    fireEvent.click(await screen.findByRole("option", { name: "Fast" }));

    await waitFor(() => expect(within(sheet).getByRole("button", { name: "创建" })).not.toBeDisabled());
    fireEvent.click(within(sheet).getByRole("button", { name: "创建" }));

    await waitFor(() => expect(mocks.createAgent).toHaveBeenCalledTimes(1));
    expect(mocks.createAgent.mock.calls[0]?.[2]).toMatchObject({
      name: "DesktopPi",
      runtime_kind: "local",
      tool: "pi",
      skills: ["s-browser"],
    });
  });
});
