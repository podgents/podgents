import { describe, expect, it, vi, beforeEach } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";

import { SkillsLibrary } from "@/components/settings/SkillsLibrary";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";
import type { RuntimeSkill, Skill } from "@/lib/catalog";

/**
 * Auto update only changes the sync policy, not the version; manual skills have no toggle.
 */

const updateSkill = vi.fn();
const importRuntimeSkills = vi.fn();
const reload = vi.fn();

const REPO_SKILL: Skill = {
  id: "s1",
  name: "release",
  description: "发布流程",
  content: "步骤",
  version: 3,
  source: "repo",
  origin: { kind: "repo", url: "https://github.com/acme/skills/tree/main/release" },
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
});

