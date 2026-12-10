import { describe, expect, it } from "vitest";

import { visibleNav } from "@/components/shell/nav";
import { visibleSettingsSections } from "@/pages/SettingsPage";
import { presetPermissionPoints } from "@/lib/permissions";

/**
 * Navigation follows permissions: a menu entry or settings section the role cannot read is
 * left out rather than rendered locked.
 */

const canWith = (points: string[]) => (point: string) => points.includes(point);

describe("菜单按权限展示", () => {
  it("成员预设能看到协作、应用、基础设施与统计", () => {
    const keys = visibleNav(canWith(presetPermissionPoints("member"))).map((item) => item.key);
    expect(keys).toContain("topics");
    expect(keys).toContain("apps");
    expect(keys).toContain("infra");
    expect(keys).toContain("stats");
    expect(keys).toContain("settings");
  });

  it("只有话题权限时，其他受权限约束的菜单不出现", () => {
    const keys = visibleNav(canWith(["collab.topic.message"])).map((item) => item.key);
    expect(keys).toEqual(["console", "topics", "agents", "settings"]);
  });

  it("没有协作权限时，话题入口也不出现", () => {
    const keys = visibleNav(() => false).map((item) => item.key);
    expect(keys).not.toContain("topics");
    expect(keys).not.toContain("infra");
    expect(keys).toContain("settings");
  });
});

describe("设置分区按权限展示", () => {
  it("成员只看到个人分区与可读的连接、技能和字段", () => {
    const sections = visibleSettingsSections(canWith([]), { desktop: false });
    expect(sections).toEqual(["preferences", "guides", "notifications", "credentials", "connections", "skills", "fields"]);
  });

  it("管理角色按点看到成员、角色与仓库分区", () => {
    const sections = visibleSettingsSections(
      canWith(["workspace.member.invite", "workspace.role.manage", "workspace.repo.read"]),
      { desktop: false },
    );
    expect(sections).toContain("members");
    expect(sections).toContain("roles");
    expect(sections).toContain("repositories");
    expect(sections).not.toContain("workspace");
  });

  it("超管设置分区只在持有空间设置权限时出现", () => {
    expect(visibleSettingsSections(canWith(["workspace.settings.update"]), { desktop: false })).toContain("workspace");
    expect(visibleSettingsSections(canWith([]), { desktop: false })).not.toContain("workspace");
  });

  it("审计日志分区只在持有审计查询权限时出现", () => {
    expect(visibleSettingsSections(canWith(["workspace.audit.read"]), { desktop: false })).toContain("audit");
    expect(visibleSettingsSections(canWith(presetPermissionPoints("admin")), { desktop: false })).toContain("audit");
    expect(visibleSettingsSections(canWith(presetPermissionPoints("member")), { desktop: false })).not.toContain("audit");
  });

  it("桌面分区只在桌面端出现", () => {
    expect(visibleSettingsSections(canWith([]), { desktop: true })).toContain("desktop");
    expect(visibleSettingsSections(canWith([]), { desktop: false })).not.toContain("desktop");
  });
});
