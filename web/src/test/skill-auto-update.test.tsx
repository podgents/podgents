import { describe, expect, it, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { SkillsLibrary } from "@/components/settings/SkillsLibrary";
import { SkillsPane } from "@/components/agents/SkillsPane";
import { countChanges, draftFrom, toAgentWrite } from "@/components/agents/draft";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent, RuntimeSkill, Skill } from "@/lib/catalog";

/**
 * Auto update only changes the sync policy, not the version; manual skills have no toggle.
 */

const updateSkill = vi.fn();
const importRuntimeSkills = vi.fn();
const checkSkillUpdates = vi.fn();
const applySkillUpdate = vi.fn();
const linkSkillSource = vi.fn();
const reload = vi.fn();

const REPO_SKILL: Skill = {
  id: "s1",
  name: "release",
  description: "发布流程",
  content: "步骤",
  version: 3,
  source: "repo",
  origin: { kind: "repo", url: "https://github.com/acme/skills/tree/main/release" },
  upstream_version: "3.2.0",
  auto_update: false,
  created_at: "2026-11-06T10:00:00Z",
  updated_at: "2026-11-06T10:00:00Z",
};

const MANUAL_SKILL: Skill = {
  ...REPO_SKILL,
  id: "s2",
  name: "local",
  source: "manual",
  origin: undefined,
  version: 1,
};

const FAILING_SKILL: Skill = {
  ...REPO_SKILL,
  id: "s3",
  name: "flaky",
  auto_update: true,
  last_synced_at: "2026-11-06T11:00:00Z",
  last_sync_status: "failed",
  last_sync_error: "repo_fetch_failed",
};

const RUNTIME_SKILLS = [
  { tool: "pi" as const, name: "review", path: "/home/u/.pi/agent/skills/review", hash: "h1" },
  { tool: "pi" as const, name: "deploy", path: "/home/u/.pi/agent/skills/deploy", hash: "h2" },
];

let runtimeSkills: RuntimeSkill[] = [...RUNTIME_SKILLS];

let skills: Skill[] = [REPO_SKILL, MANUAL_SKILL, FAILING_SKILL];

vi.mock("@/lib/session", () => ({
  useSession: () => ({
    config: { baseUrl: "", workspaceId: "w1", token: "t" },
    can: () => true,
  }),
}));

vi.mock("@/hooks/useCatalog", () => ({
  useSkills: () => ({ data: skills, loading: false, failure: null, reload }),
  useMachines: () => ({
    data: [{ id: "m1", name: "MacBook", os: "darwin", arch: "arm64", daemon_state: "online", tools: [], runtime_skills: [], registrations: [], created_at: "", version: 1 }],
    loading: false,
    failure: null,
    reload: () => {},
  }),
  useRuntimeSkills: () => ({ data: runtimeSkills, loading: false, failure: null, reload: () => {} }),
}));

vi.mock("@/lib/catalog", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/catalog")>();
  return {
    ...actual,
    updateSkill: (...args: unknown[]) => updateSkill(...args),
    importRuntimeSkills: (...args: unknown[]) => importRuntimeSkills(...args),
    checkSkillUpdates: (...args: unknown[]) => checkSkillUpdates(...args),
    applySkillUpdate: (...args: unknown[]) => applySkillUpdate(...args),
    linkSkillSource: (...args: unknown[]) => linkSkillSource(...args),
  };
});

function wrap() {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      <PreferencesProvider>
        <ToastProvider>{<SkillsLibrary />}</ToastProvider>
      </PreferencesProvider>
    </I18nProvider>
  );
}

describe("skill auto update", () => {
  beforeEach(() => {
    skills = [REPO_SKILL, MANUAL_SKILL, FAILING_SKILL];
    runtimeSkills = [...RUNTIME_SKILLS];
    updateSkill.mockReset().mockResolvedValue({ ...REPO_SKILL, auto_update: true });
    reload.mockReset();
  });

  it("只在导入的技能上给出开关，并按当前版本提交", async () => {
    render(wrap());
    const switches = screen.getAllByRole("switch", { name: "自动更新" });
    expect(switches).toHaveLength(2);

    fireEvent.click(switches[0]!);

    expect(updateSkill).toHaveBeenCalledTimes(1);
    expect(updateSkill.mock.calls[0]!.slice(1)).toEqual(["w1", "s1", { auto_update: true }, 3]);
    await waitFor(() => expect(reload).toHaveBeenCalledTimes(1));
  });

  it("运行时导入支持多选，按路径批量提交", async () => {
    importRuntimeSkills.mockReset().mockResolvedValue({
      items: [
        { path: RUNTIME_SKILLS[0]!.path, result: { status: "created" } },
        { path: RUNTIME_SKILLS[1]!.path, result: { status: "conflict" } },
      ],
    });
    render(wrap());
    fireEvent.click(screen.getByRole("button", { name: /从运行时导入/ }));
    fireEvent.click(screen.getByRole("button", { name: "全选" }));
    fireEvent.click(screen.getByRole("button", { name: /导入选中（2）/ }));

    await waitFor(() => expect(importRuntimeSkills).toHaveBeenCalledTimes(1));
    expect(importRuntimeSkills.mock.calls[0]!.slice(1)).toEqual([
      "w1",
      { source: "runtime", machine_id: "m1", paths: RUNTIME_SKILLS.map((item) => item.path), on_conflict: "fail" },
    ]);
  });

  it("共享目录中的同一技能按路径只导入一次", async () => {
    runtimeSkills = [
      ...RUNTIME_SKILLS,
      { tool: "codex" as const, name: "review", path: RUNTIME_SKILLS[0]!.path, hash: "h1" },
    ];
    importRuntimeSkills.mockReset().mockResolvedValue({ items: [] });
    render(wrap());
    fireEvent.click(screen.getByRole("button", { name: /从运行时导入/ }));
    fireEvent.click(screen.getByRole("button", { name: "全选" }));
    fireEvent.click(screen.getByRole("button", { name: /导入选中（2）/ }));

    await waitFor(() => expect(importRuntimeSkills).toHaveBeenCalledTimes(1));
    expect(importRuntimeSkills.mock.calls[0]!.slice(1)).toEqual([
      "w1",
      {
        source: "runtime",
        machine_id: "m1",
        paths: RUNTIME_SKILLS.map((item) => item.path),
        on_conflict: "fail",
      },
    ]);
  });

  it("同步失败显示归因，而不是上游原文", () => {
    render(wrap());
    const failed = screen.getByText("同步失败");
    expect(failed).toHaveAttribute("title", "仓库地址读取失败，下一轮会重试");
  });

  it("支持检查更新、一键更新可升级技能以及关联源头", async () => {
    skills = [{ ...REPO_SKILL, update_available: true, upstream_version: "4.0.0" }, MANUAL_SKILL];
    checkSkillUpdates.mockReset().mockResolvedValue(skills);
    applySkillUpdate.mockReset().mockResolvedValue({ ...REPO_SKILL, version: 4, update_available: false });
    linkSkillSource.mockReset().mockResolvedValue({ ...MANUAL_SKILL, source: "repo" });

    render(wrap());
    fireEvent.click(screen.getByRole("button", { name: "检查更新" }));
    await waitFor(() => expect(checkSkillUpdates).toHaveBeenCalledWith({ baseUrl: "", workspaceId: "w1", token: "t" }, "w1"));

    fireEvent.click(screen.getByRole("button", { name: "更新" }));
    await waitFor(() => expect(applySkillUpdate).toHaveBeenCalledWith({ baseUrl: "", workspaceId: "w1", token: "t" }, "w1", "s1", 3));

    const linkButtons = screen.getAllByRole("button", { name: "关联源头" });
    fireEvent.click(linkButtons[1]!);
    fireEvent.change(screen.getByLabelText("来源地址"), {
      target: { value: "https://custom.example.org/skills/local/SKILL.md" },
    });
    fireEvent.click(screen.getByRole("checkbox", { name: "允许自定义 HTTPS 地址" }));
    fireEvent.click(screen.getByRole("button", { name: "保存" }));
    await waitFor(() =>
      expect(linkSkillSource).toHaveBeenCalledWith(
        { baseUrl: "", workspaceId: "w1", token: "t" },
        "w1",
        "s2",
        { url: "https://custom.example.org/skills/local/SKILL.md", allow_custom: true },
        1,
      ),
    );
  });

  it("Agent 技能绑定支持固定版本展示与跟随最新开关", () => {
    const agent = {
      id: "a1",
      name: "Coder",
      visibility: "private",
      public: false,
      enabled: true,
      config_version: 1,
      machine_id: "m1",
      tool: "codex",
      model: "",
      thinking_level: "",
      fast_mode: false,
      launch_args: [],
      role_prompt: "",
      work_dir: "",
      my_permission_points: [],
      grantable_permission_points: [],
      can_use: true,
      skills: [{ id: "s1", name: "release", version: 2, latest_version: 3, follow_latest: false, available: true }],
      runtime_skills: [],
      mcp_servers: [],
      variables: [],
      avatar: "",
      created_by: "u1",
      created_at: "",
      updated_at: "",
    } as Agent;
    const baseDraft = draftFrom(agent);
    expect(baseDraft.followLatestSkills).toEqual([]);
    const toggled = { ...baseDraft, followLatestSkills: ["s1"] };
    expect(countChanges(baseDraft, toggled)).toBe(1);
    expect(toAgentWrite(toggled).follow_latest_skills).toEqual(["s1"]);

    const onFollow = vi.fn();
    render(
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <PreferencesProvider>
          <ToastProvider>
            <SkillsPane
              config={{ baseUrl: "", workspaceId: "w1", token: "t" }}
              catalog={[REPO_SKILL]}
              loading={false}
              failure={null}
              onReload={() => {}}
              selected={["s1"]}
              onChange={() => {}}
              followLatest={[]}
              onFollowLatestChange={onFollow}
              canManage={false}
              boundRefs={agent.skills}
              tool="codex"
              runtimeSkills={[]}
              runtimeLoading={false}
              runtimeFailure={null}
              onRuntimeReload={() => {}}
              runtimeSelected={[]}
              onRuntimeChange={() => {}}
            />
          </ToastProvider>
        </PreferencesProvider>
      </I18nProvider>,
    );
    // The row shows the version the source declares, and the pin is just marked as behind.
    expect(screen.getByText("3.2.0")).toBeTruthy();
    expect(screen.getByText("有更新")).toBeTruthy();
    expect(screen.queryByText(/^v\d+ → v\d+$/)).toBeNull();
    fireEvent.click(screen.getByRole("switch", { name: "release 跟随最新" }));
    expect(onFollow).toHaveBeenCalledWith(["s1"]);
  });
});

