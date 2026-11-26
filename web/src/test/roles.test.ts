import { describe, expect, it } from "vitest";

import { customRoleAllowed, presetPermissionPoints, selectionState } from "@/lib/permissions";

describe("自定义角色权限", () => {
  it("成员预设包含协作点，不包含基础设施管理点", () => {
    const points = presetPermissionPoints("member");
    expect(points).toContain("collab.topic.message");
    expect(points).not.toContain("infra.machine.connect");
    expect(points).not.toContain("workspace.role.manage");
  });

  it("管理员预设包含基础设施与角色管理，仍不包含超管专属点", () => {
    const points = presetPermissionPoints("admin");
    expect(points).toContain("infra.cluster.create");
    expect(points).toContain("workspace.member.role");
    expect(points).not.toContain("workspace.delete");
    expect(points).not.toContain("workspace.role.transfer");
  });

  it("超管专属点不能进入自定义角色", () => {
    expect(customRoleAllowed("workspace.delete")).toBe(false);
    expect(customRoleAllowed("workspace.settings.update")).toBe(false);
    expect(customRoleAllowed("workspace.role.manage")).toBe(true);
    expect(customRoleAllowed("not.a.point")).toBe(false);
  });

  it("分类全选状态区分全选、部分与未选", () => {
    const points = ["a", "b"];
    expect(selectionState(new Set(["a", "b"]), points)).toBe(true);
    expect(selectionState(new Set(["a"]), points)).toBe("mixed");
    expect(selectionState(new Set(), points)).toBe(false);
  });
});
