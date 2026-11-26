import { useState } from "react";
import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { PermissionMatrix } from "@/components/agents/PermissionMatrix";
import { AgentSaveBar } from "@/components/agents/AgentSaveBar";
import { ApiFailure } from "@/lib/errors";
import {
  countChanges,
  draftFrom,
  toAgentWrite,
  variableIssues,
  type AgentDraft,
} from "@/components/agents/draft";
import { I18nProvider, translate } from "@/lib/i18n";
import {
  PERMISSION_CATEGORIES,
  PERMISSION_ITEMS,
  PERMISSION_TOTAL,
  permissionsByCategory,
  selectionState,
  toggleCategory,
} from "@/lib/permissions";
import { projectColor } from "@/lib/projectColor";
import type { Agent } from "@/lib/catalog";

/**
 * Unit and component tests:
 * - Permission catalog matches the contract; tri-state, category, item, and clear results are reproducible.
 * - Drafts contain only intent; sensitive values are neither echoed nor written back.
 * - Unsaved prompt appears only for real changes; blocking causes come from invalid bindings.
 */

const AGENT: Agent = {
  id: "a1",
  name: "Forge",
  visibility: "public",
  public: true,
  enabled: true,
  config_version: 3,
  machine_id: "m1",
  tool: "claude-code",
  model: "claude-sonnet-5",
  thinking_level: "",
  fast_mode: false,
  launch_args: [],
  role_prompt: "backend",
  work_dir: "",
  my_permission_points: ["collab.topic.message", "app.read"],
  grantable_permission_points: PERMISSION_ITEMS.map((item) => item.point),
  can_use: true,
  skills: [{ id: "s1", name: "Go", version: 2, available: true }],
  runtime_skills: [],
  mcp_servers: [{ connection_id: "c1", name: "db", available: true }],
  variables: [{ key: "DB_DSN", secret: true, configured: true, version: 1 }],
  created_by: "u1",
  created_at: "2026-11-03T10:00:00Z",
  avatar: "",
  updated_at: "2026-11-03T10:00:00Z",
};

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      {node}
    </I18nProvider>
  );
}

describe("权限点目录（AG-03）", () => {
  it("类别与契约一致，每项都有可取的标签与说明", () => {
    expect(PERMISSION_CATEGORIES).toHaveLength(5);
    expect(PERMISSION_ITEMS.length).toBeGreaterThanOrEqual(30);
    for (const item of PERMISSION_ITEMS) {
      expect(translate("zh-CN", item.labelKey)).not.toBe("");
      expect(translate("en", item.labelKey)).not.toBe("");
      expect(translate("zh-CN", item.descriptionKey)).not.toBe("");
      expect(permissionsByCategory(item.category)).toContain(item);
    }
  });

  it("整类勾选得到全选，取消一项得到半选，清空回到未选", () => {
    const points = permissionsByCategory("collab").map((item) => item.point);
    let selected = new Set<string>();
    selected = toggleCategory(selected, points, true);
    expect(selectionState(selected, points)).toBe(true);
    selected.delete(points[0] as string);
    expect(selectionState(selected, points)).toBe("mixed");
    selected = toggleCategory(selected, points, false);
    expect(selectionState(selected, points)).toBe(false);
  });

  it("配置保存不携带授权：授权按使用者单独读写（ADR-0010）", () => {
    const draft = draftFrom(AGENT);
    expect("permission_points" in toAgentWrite(draft)).toBe(false);
    expect("permissions" in draft).toBe(false);
  });
});

describe("配置草稿与秘密（AG-08）", () => {
  it("已有敏感值只保留配置标记，不回显、不进入请求值", () => {
    const draft = draftFrom(AGENT);
    expect(draft.variables[0]).toMatchObject({ key: "DB_DSN", secret: true, configured: true, mode: "keep", value: "" });
    const body = toAgentWrite(draft);
    expect(body.variables).toEqual([{ key: "DB_DSN", secret: true, operation: "keep" }]);
  });

  it("keep / set / clear 三种意图分别生成对应操作", () => {
    const draft: AgentDraft = draftFrom(AGENT);
    const body = toAgentWrite({
      ...draft,
      variables: [
        { ...draft.variables[0]!, mode: "keep" },
        { key: "NEW_TOKEN", secret: true, configured: false, mode: "set", value: "s3cret" },
        { key: "OLD", secret: false, configured: true, mode: "clear", value: "" },
      ],
    });
    expect(body.variables).toEqual([
      { key: "DB_DSN", secret: true, operation: "keep" },
      { key: "NEW_TOKEN", secret: true, operation: "set", value: "s3cret" },
      { key: "OLD", secret: false, operation: "clear" },
    ]);
  });

  it("已设置为空的值按 clear 提交，避免 keep 缺少旧值", () => {
    const draft = draftFrom({ ...AGENT, variables: [{ key: "EMPTY", secret: false, configured: false, version: 2 }] });
    expect(toAgentWrite(draft).variables).toEqual([{ key: "EMPTY", secret: false, operation: "clear" }]);
  });

  it("差异计数区分字段、技能与变量，未修改时为 0", () => {
    const base = draftFrom(AGENT);
    expect(countChanges(base, base)).toBe(0);
    expect(countChanges(base, { ...base, name: "Atlas" })).toBe(1);
    expect(countChanges(base, { ...base, skills: [] })).toBe(1);
    expect(
      countChanges(base, {
        ...base,
        variables: [{ ...base.variables[0]!, mode: "clear" }],
      }),
    ).toBe(1);
  });

  it("变量名与取值在同一处校验，重复与缺失都被拦住", () => {
    expect(
      variableIssues([
        { key: "OK", secret: false, configured: false, mode: "set", value: "v" },
        { key: "bad-key", secret: false, configured: false, mode: "set", value: "v" },
        { key: "OK", secret: false, configured: false, mode: "set", value: "v" },
        { key: "EMPTY", secret: false, configured: false, mode: "set", value: "" },
      ]).map((issue) => issue.reason),
    ).toEqual(["invalid_key", "duplicate_key", "value_required"]);
  });

  it("项目图标色按标识稳定，不受渲染次数影响", () => {
    expect(projectColor("p1")).toBe(projectColor("p1"));
    expect(projectColor("p1")).toMatch(/^#[0-9A-F]{6}$/i);
  });
});

function PermissionHarness() {
  const [selected, setSelected] = useState<string[]>(AGENT.my_permission_points);
  return <PermissionMatrix selected={selected} onChange={setSelected} defaultOpen={["collab", "app_delivery"]} />;
}

describe("权限点交互（AG-03）", () => {
  it("半选点击整类补齐全选，再点一次清空该类，计数同步", () => {
    render(wrap(<PermissionHarness />));
    const collab = PERMISSION_CATEGORIES[0]!;
    const label = translate("zh-CN", collab.labelKey);
    const toggle = screen.getByRole("checkbox", { name: `${label}：整类勾选` });
    expect(toggle).toHaveAttribute("aria-checked", "mixed");
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-checked", "true");
    const collabCount = permissionsByCategory("collab").length;
    // Initially selected collab.topic.message + app.read; selecting the whole category yields category + app.read.
    expect(
      screen.getByText(new RegExp(`已选 ${collabCount + 1} / ${PERMISSION_TOTAL} 项`)),
    ).toBeInTheDocument();
    fireEvent.click(toggle);
    expect(toggle).toHaveAttribute("aria-checked", "false");
    expect(screen.getByText(new RegExp(`已选 1 / ${PERMISSION_TOTAL} 项`))).toBeInTheDocument();
  });

  it("单项勾选与批量清除落到同一份选择集合", () => {
    render(wrap(<PermissionHarness />));
    const item = PERMISSION_ITEMS.find((entry) => entry.point === "app.build");
    expect(item).toBeDefined();
    const itemBox = screen.getByRole("checkbox", { name: new RegExp(translate("zh-CN", item!.labelKey)) });
    fireEvent.click(itemBox);
    expect(screen.getByText(new RegExp(`已选 3 / ${PERMISSION_TOTAL} 项`))).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /批量清除/ }));
    expect(screen.getByText(new RegExp(`已选 0 / ${PERMISSION_TOTAL} 项`))).toBeInTheDocument();
  });
});

describe("未保存提示（UX-01）", () => {
  it("有差异时显示条数与版本提示；保存失败保留错误入口", () => {
    const onSave = vi.fn();
    render(
      wrap(
        <AgentSaveBar
          changes={2}
          saving={false}
          failure={null}
          onSave={onSave}
          onDiscard={() => {}}
        />,
      ),
    );
    expect(screen.getByText(/2 项修改未保存/)).toBeInTheDocument();
    expect(screen.getByText(/后续运行/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /保存/ }));
    expect(onSave).toHaveBeenCalledTimes(1);
  });

  it("失效绑定阻塞保存并给出原因", () => {
    render(
      wrap(
        <AgentSaveBar
          changes={1}
          saving={false}
          failure={null}
          blockedReason="有已删除的 Skill，需要先在 Skills 里移除"
          onSave={() => {}}
          onDiscard={() => {}}
        />,
      ),
    );
    expect(screen.getByRole("button", { name: /保存/ })).toBeDisabled();
  });

  it("同名冲突直说名称被占用，不甩一个冲突码", () => {
    render(
      wrap(
        <AgentSaveBar
          changes={36}
          saving={false}
          failure={nameConflict()}
          onSave={() => {}}
          onDiscard={() => {}}
        />,
      ),
    );
    expect(screen.getByText("已有同名智能体，换个名称再保存")).toBeInTheDocument();
    expect(screen.queryByText("资源当前状态与请求冲突")).toBeNull();
  });
});

function nameConflict() {
  return new ApiFailure({
    code: "conflict",
    message_key: "error.conflict",
    retryable: false,
    schema_version: "v1",
    details: { reason: "agent_name_exists" },
  });
}

