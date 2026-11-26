import { useState } from "react";
import { describe, expect, it } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { SkillsPane } from "@/components/agents/SkillsPane";
import { countChanges, draftFrom, toAgentWrite } from "@/components/agents/draft";
import { I18nProvider } from "@/lib/i18n";
import { ToastProvider } from "@/components/ui/toast";
import { PreferencesProvider } from "@/providers/preferences";
import type { Agent, RuntimeSkill, RuntimeSkillToggle, Skill } from "@/lib/catalog";

/**
 * Runtime skill toggles and draft semantics.
 * - Toggles are not saved by default (missing entry = tool default enabled); only disabled entries are written.
 * - All three tools render per-skill toggles.
 */

const AGENT: Agent = {
  id: "a1",
  name: "Forge",
  visibility: "public",
  public: true,
  enabled: true,
  config_version: 1,
  machine_id: "m1",
  tool: "pi",
  model: "",
  thinking_level: "",
  fast_mode: false,
  launch_args: [],
  role_prompt: "",
  work_dir: "",
  my_permission_points: [],
  grantable_permission_points: [],
  can_use: true,
  skills: [],
  runtime_skills: [],
  mcp_servers: [],
  variables: [],
  created_by: "u1",
  created_at: "2026-11-06T10:00:00Z",
  updated_at: "2026-11-06T10:00:00Z",
  avatar: "",
};

const RUNTIME_SKILLS: RuntimeSkill[] = [
  { tool: "pi", name: "review", path: "/home/u/.pi/agent/skills/review", hash: "h1" },
  { tool: "pi", name: "deploy", path: "/home/u/.pi/agent/skills/deploy", hash: "h2" },
];

function Harness({
  tool,
  initial = [],
  skills = RUNTIME_SKILLS,
}: {
  tool: "pi" | "claude-code" | "codex";
  initial?: RuntimeSkillToggle[];
  skills?: RuntimeSkill[];
}) {
  const [selected, setSelected] = useState<RuntimeSkillToggle[]>(initial);
  return (
    <SkillsPane
      config={{ baseUrl: "", workspaceId: "w1", token: "t" }}
      catalog={[]}
      loading={false}
      failure={null}
      onReload={() => {}}
      selected={[]}
      onChange={() => {}}
      canManage
      boundRefs={[]}
      tool={tool}
      runtimeSkills={skills.map((item) => ({ ...item, tool }))}
      runtimeLoading={false}
      runtimeFailure={null}
      onRuntimeReload={() => {}}
      runtimeSelected={selected}
      onRuntimeChange={setSelected}
    />
  );
}

function CatalogHarness({ skills, initial = [] }: { skills: Skill[]; initial?: string[] }) {
  const [selected, setSelected] = useState(initial);
  return (
    <SkillsPane
      config={{ baseUrl: "", workspaceId: "w1", token: "t" }}
      catalog={skills}
      loading={false}
      failure={null}
      onReload={() => {}}
      selected={selected}
      onChange={setSelected}
      canManage={false}
      boundRefs={[]}
      tool="pi"
      runtimeSkills={[]}
      runtimeLoading={false}
      runtimeFailure={null}
      onRuntimeReload={() => {}}
      runtimeSelected={[]}
      onRuntimeChange={() => {}}
    />
  );
}

const FEISHU_SKILLS: RuntimeSkill[] = [
  { tool: "pi", name: "documents", path: "/home/u/.agents/skills/feishu-cli/documents", hash: "h1" },
  { tool: "pi", name: "messages", path: "/home/u/.agents/skills/feishu-cli/messages", hash: "h2" },
  { tool: "pi", name: "review", path: "/home/u/.pi/agent/skills/review", hash: "h3" },
];

const CATALOG: Skill[] = [
  {
    id: "s1",
    name: "documents",
    content: "",
    version: 1,
    source: "runtime",
    auto_update: false,
    origin: { path: "/home/u/.agents/skills/feishu-cli/documents" },
  } as Skill,
  {
    id: "s2",
    name: "messages",
    content: "",
    version: 1,
    source: "runtime",
    auto_update: false,
    origin: { path: "/home/u/.agents/skills/feishu-cli/messages" },
  } as Skill,
  { id: "s3", name: "review", content: "", version: 1, source: "manual", auto_update: false } as Skill,
];

function wrap(node: React.ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{node}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

describe("runtime skills", () => {
  it("draft 只记录被关闭的运行时技能，保存时随配置提交", () => {
    const base = draftFrom(AGENT);
    expect(base.runtimeSkills).toEqual([]);

    const off: RuntimeSkillToggle = {
      tool: "pi",
      name: "review",
      path: "/home/u/.pi/agent/skills/review",
      enabled: false,
    };
    const next = { ...base, runtimeSkills: [off] };
    expect(countChanges(base, next)).toBe(1);
    expect(toAgentWrite(next).runtime_skills).toEqual([off]);

    // Name changes are not toggle changes: compare only path and enabled state.
    const renamed = { ...base, runtimeSkills: [{ ...off, name: "review-2" }] };
    expect(countChanges(next, renamed)).toBe(0);
  });

  it("Pi 逐项开关，关闭后写入禁用条目", () => {
    render(wrap(<Harness tool="pi" />));
    const toggle = screen.getByRole("switch", { name: "review" });
    expect(toggle.getAttribute("data-state")).toBe("checked");
    fireEvent.click(toggle);
    expect(toggle.getAttribute("data-state")).toBe("unchecked");
    // Re-enabling removes the entry (returns to tool default).
    fireEvent.click(toggle);
    expect(toggle.getAttribute("data-state")).toBe("checked");
  });

  it("技能路径变化后保留禁用状态，下一次开关写入当前路径", () => {
    render(
      wrap(
        <Harness
          tool="pi"
          initial={[{ tool: "pi", name: "review", path: "/old/library/review", enabled: false }]}
        />,
      ),
    );
    const toggle = screen.getByRole("switch", { name: "review" });
    expect(toggle.getAttribute("data-state")).toBe("unchecked");
    fireEvent.click(toggle);
    expect(toggle.getAttribute("data-state")).toBe("checked");
  });

  it("Claude 也按逐项开关呈现", () => {
    render(wrap(<Harness tool="claude-code" />));
    const toggle = screen.getByRole("switch", { name: "review" });
    fireEvent.click(toggle);
    expect(toggle.getAttribute("data-state")).toBe("unchecked");
  });

  it("按技能包分组，整组和全部技能都能一次开关", () => {
    render(wrap(<Harness tool="pi" skills={FEISHU_SKILLS} />));

    expect(screen.getByText("feishu-cli")).toBeTruthy();
    expect(screen.getByText("2/2")).toBeTruthy();

    // The package toggle turns off every skill inside it, leaving other packages untouched.
    fireEvent.click(screen.getByRole("checkbox", { name: "feishu-cli 组：批量开关" }));
    expect(screen.getByRole("switch", { name: "documents" }).getAttribute("data-state")).toBe("unchecked");
    expect(screen.getByRole("switch", { name: "messages" }).getAttribute("data-state")).toBe("unchecked");
    expect(screen.getByRole("switch", { name: "review" }).getAttribute("data-state")).toBe("checked");
    expect(screen.getByText("0/2")).toBeTruthy();

    fireEvent.click(screen.getByRole("checkbox", { name: "feishu-cli 组：批量开关" }));
    expect(screen.getByRole("switch", { name: "documents" }).getAttribute("data-state")).toBe("checked");
    expect(screen.getByRole("switch", { name: "messages" }).getAttribute("data-state")).toBe("checked");

    // The card header toggles the whole runtime skill list.
    fireEvent.click(screen.getByRole("checkbox", { name: "全部运行时技能：批量开关" }));
    expect(screen.getByRole("switch", { name: "review" }).getAttribute("data-state")).toBe("unchecked");
    expect(screen.getByRole("switch", { name: "documents" }).getAttribute("data-state")).toBe("unchecked");
  });

  it("用户配置的技能也按来源分组并支持整组和全部开关", () => {
    render(wrap(<CatalogHarness skills={CATALOG} />));

    expect(screen.getByText("feishu-cli")).toBeTruthy();
    fireEvent.click(screen.getByRole("checkbox", { name: "feishu-cli 组：批量开关" }));
    expect((screen.getByRole("checkbox", { name: "documents" }) as HTMLElement).dataset.state).toBe("checked");
    expect((screen.getByRole("checkbox", { name: "messages" }) as HTMLElement).dataset.state).toBe("checked");
    expect((screen.getByRole("checkbox", { name: "review" }) as HTMLElement).dataset.state).toBe("unchecked");

    fireEvent.click(screen.getByRole("checkbox", { name: "全部技能：批量开关" }));
    expect((screen.getByRole("checkbox", { name: "review" }) as HTMLElement).dataset.state).toBe("checked");
  });

  it("Codex 的运行时技能按逐项开关呈现", () => {
    render(
      wrap(
        <SkillsPane
          config={{ baseUrl: "", workspaceId: "w1", token: "t" }}
          catalog={[]}
          loading={false}
          failure={null}
          onReload={() => {}}
          selected={[]}
          onChange={() => {}}
          canManage={false}
          boundRefs={[]}
          tool="codex"
          runtimeSkills={[{ tool: "codex", name: "review", path: "/u/review", description: "代码审查", hash: "h3" }]}
          runtimeLoading={false}
          runtimeFailure={null}
          onRuntimeReload={() => {}}
          runtimeSelected={[]}
          onRuntimeChange={() => {}}
        />,
      ),
    );
    expect(screen.getByText("review")).toBeTruthy();
    expect(screen.getByRole("switch", { name: "review" })).toBeTruthy();
  });
});
