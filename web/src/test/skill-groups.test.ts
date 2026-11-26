import { describe, expect, it } from "vitest";

import { catalogSkillGroup, groupSkills, skillPackageOf } from "@/components/agents/skillGroups";
import type { Skill } from "@/lib/catalog";

/**
 * Skill grouping follows the directory layout reported by the machine: the folder directly above
 * a skill names its package, while skills placed directly under the skills root stay ungrouped.
 */
describe("技能分组", () => {
  it("把 skills 目录下的上一层目录作为分组", () => {
    expect(skillPackageOf("/home/u/.agents/skills/feishu-cli/documents")).toBe("feishu-cli");
    expect(skillPackageOf("/home/u/.pi/agent/skills/feishu-cli/documents")).toBe("feishu-cli");
    // A nested category does not hide the package: the closest folder above the skill wins.
    expect(skillPackageOf("/home/u/.agents/skills/plugin/feishu-cli/documents")).toBe("feishu-cli");
    expect(skillPackageOf("C:\\Users\\u\\.agents\\skills\\feishu-cli\\documents")).toBe("feishu-cli");
  });

  it("直接在根目录下的技能不分组，仓库路径也按同样的规则处理", () => {
    expect(skillPackageOf("/home/u/.pi/agent/skills/review")).toBe("");
    expect(skillPackageOf("/home/u/.agents/skills/feishu-cli/SKILL.md")).toBe("");
    expect(skillPackageOf("skills/review/SKILL.md")).toBe("");
    expect(skillPackageOf("skills/feishu-cli/documents/SKILL.md")).toBe("feishu-cli");
    expect(skillPackageOf("/home/u/notes/review")).toBe("");
  });

  it("用户配置的技能从导入来源取分组，没有来源路径时不分组", () => {
    const imported = {
      id: "s1",
      name: "documents",
      content: "",
      version: 1,
      source: "runtime",
      origin: { path: "/home/u/.agents/skills/feishu-cli/documents" },
    } as Skill;
    const repoPackage = {
      id: "s2",
      name: "documents",
      content: "",
      version: 1,
      source: "repo",
      origin: { path: "feishu-cli/documents/SKILL.md" },
    } as Skill;
    const repoRoot = {
      id: "s3",
      name: "review",
      content: "",
      version: 1,
      source: "repo",
      origin: { path: "skills/review/SKILL.md" },
    } as Skill;
    const manual = { id: "s4", name: "review", content: "", version: 1, source: "manual" } as Skill;
    expect(catalogSkillGroup(imported)).toBe("feishu-cli");
    expect(catalogSkillGroup(repoPackage)).toBe("feishu-cli");
    expect(catalogSkillGroup(repoRoot)).toBe("");
    expect(catalogSkillGroup(manual)).toBe("");
  });

  it("未分组的技能排在前面，组内保持原有顺序", () => {
    const items = ["/skills/solo", "/skills/feishu-cli/a", "/skills/other/b", "/skills/feishu-cli/c"];
    const groups = groupSkills(items, skillPackageOf);
    expect(groups.map((group) => group.key)).toEqual(["", "feishu-cli", "other"]);
    expect(groups[1]?.items).toEqual(["/skills/feishu-cli/a", "/skills/feishu-cli/c"]);
  });
});
