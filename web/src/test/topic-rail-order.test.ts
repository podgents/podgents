import { describe, expect, it } from "vitest";

import type { Topic } from "@/lib/conversation";
import {
  EMPTY_TOPIC_ORDER,
  groupTopicsByDimension,
  previewText,
  reorderTopicIds,
  sortTopicGroup,
  topicGroupOf,
} from "@/lib/topicRail";

/**
 * Default order follows the newest message, so a reply lifts its topic to the top; a manual
 * order then decides among rows that have been quiet since it was saved.
 */

function topic(id: string, created: string, updated = created): Topic {
  return {
    id,
    workspace_id: "w1",
    title: id,
    visibility: "public",
    mode: "free",
    status: "in_progress",
    owner: { kind: "user", id: "u1" },
    participants: [],
    subtopics: [],
    watermark: 1,
    pending_work: 0,
    created_by: "u1",
    created_at: created,
    updated_at: updated,
    version: 1,
  };
}

describe("话题排序", () => {
  it("默认按最新回复逆序，没有回复时等同于创建时间逆序", () => {
    const items = [
      topic("old", "2026-01-01T00:00:00Z"),
      topic("new", "2026-01-03T00:00:00Z"),
      topic("replied", "2026-01-02T00:00:00Z", "2026-01-04T00:00:00Z"),
    ];
    const sorted = sortTopicGroup(items, EMPTY_TOPIC_ORDER, "active");
    expect(sorted.map((item) => item.id)).toEqual(["replied", "new", "old"]);
  });

  it("手动顺序只对保存之后没有更新的行生效", () => {
    const items = [topic("a", "2026-01-01T00:00:00Z"), topic("b", "2026-01-02T00:00:00Z"), topic("c", "2026-01-03T00:00:00Z")];
    const order = {
      ...EMPTY_TOPIC_ORDER,
      active: ["c", "a", "b"],
      savedAt: Date.parse("2026-01-05T00:00:00Z"),
    };
    expect(sortTopicGroup(items, order, "active").map((item) => item.id)).toEqual(["c", "a", "b"]);
  });

  it("保存之后来了新回复的话题仍然浮到第一个", () => {
    const items = [
      topic("a", "2026-01-01T00:00:00Z"),
      topic("b", "2026-01-02T00:00:00Z"),
      topic("c", "2026-01-03T00:00:00Z", "2026-01-06T00:00:00Z"),
    ];
    const order = {
      ...EMPTY_TOPIC_ORDER,
      active: ["b", "a", "c"],
      savedAt: Date.parse("2026-01-05T00:00:00Z"),
    };
    expect(sortTopicGroup(items, order, "active").map((item) => item.id)).toEqual(["c", "b", "a"]);
  });

  it("手动顺序里没有的行（分页后才载入）排在其后", () => {
    const items = [topic("a", "2026-01-01T00:00:00Z"), topic("b", "2026-01-02T00:00:00Z"), topic("late", "2026-01-03T00:00:00Z")];
    const order = {
      ...EMPTY_TOPIC_ORDER,
      active: ["b", "a"],
      savedAt: Date.parse("2026-01-05T00:00:00Z"),
    };
    expect(sortTopicGroup(items, order, "active").map((item) => item.id)).toEqual(["b", "a", "late"]);
  });

  it("置顶、活跃、更早按分组的基准划分", () => {
    const now = Date.parse("2026-01-10T00:00:00Z");
    expect(topicGroupOf({ ...topic("p", "2025-01-01T00:00:00Z"), pinned_at: "2026-01-09T00:00:00Z" }, now)).toBe("pinned");
    expect(topicGroupOf(topic("fresh", "2026-01-09T12:00:00Z"), now)).toBe("active");
    expect(topicGroupOf(topic("stale", "2025-12-01T00:00:00Z"), now)).toBe("earlier");
  });
});

describe("拖动排序", () => {
  it("向前、向后移动都只改变被拖行", () => {
    const ids = ["a", "b", "c", "d"];
    expect(reorderTopicIds(ids, "d", "b", "before")).toEqual(["a", "d", "b", "c"]);
    expect(reorderTopicIds(ids, "a", "c", "after")).toEqual(["b", "c", "a", "d"]);
  });

  it("拖到自己身上或目标不存在时保持原样", () => {
    expect(reorderTopicIds(["a", "b"], "a", "a", "before")).toEqual(["a", "b"]);
    expect(reorderTopicIds(["a", "b"], "a", "gone", "after")).toEqual(["a", "b"]);
  });
});

describe("预览文本", () => {
  it("压成一行并去掉代码块、标题与列表记号", () => {
    const body = "# 结论\n\n- 第一点\n- 第二点\n\n```ts\nconst a = 1;\n```";
    expect(previewText(body)).toBe("结论 第一点 第二点 const a = 1;");
  });

  it("空正文返回空串", () => {
    expect(previewText("")).toBe("");
    expect(previewText(undefined)).toBe("");
  });
});

describe("目录维度分组", () => {
  const source = {
    projectName: (id: string) => ({ p1: "Alpha", p2: "Beta" })[id],
    projectApps: () => [],
  };

  it("项目分组按名称排序，置顶在前，未关联项目最后", () => {
    const items = [
      { ...topic("b", "2026-01-02T00:00:00Z"), project_id: "p1" },
      { ...topic("a", "2026-01-01T00:00:00Z"), project_id: "p1", pinned_at: "2026-01-05T00:00:00Z" },
      { ...topic("c", "2026-01-03T00:00:00Z"), project_id: "p2" },
      topic("none", "2026-01-04T00:00:00Z"),
    ];
    const groups = groupTopicsByDimension(items, "project", source, "No project", "en");
    expect(groups.map((group) => group.label)).toEqual(["Alpha", "Beta", "No project"]);
    expect(groups[0]?.items.map((item) => item.id)).toEqual(["a", "b"]);
  });

  it("应用分组通过项目关联展开，同一应用的重复关联只算一次", () => {
    const items = [{ ...topic("t", "2026-01-01T00:00:00Z"), project_id: "p1" }];
    const groups = groupTopicsByDimension(
      items,
      "app",
      {
        projectName: source.projectName,
        projectApps: () => [
          { id: "x", name: "X" },
          { id: "x", name: "X" },
          { id: "y", name: "Y" },
        ],
      },
      "No app",
      "en",
    );
    expect(groups.map((group) => group.key)).toEqual(["app:x", "app:y"]);
    expect(groups.every((group) => group.items.length === 1)).toBe(true);
  });

  it("工作群分组使用创建时的群名，缺失时归入未关联", () => {
    const items = [
      { ...topic("g", "2026-01-01T00:00:00Z"), group: { group_id: "g1", name: "Platform", routing_rules: [], roster: [] } },
      topic("none", "2026-01-02T00:00:00Z"),
    ];
    const groups = groupTopicsByDimension(items, "group", source, "No work group", "en");
    expect(groups.map((group) => group.label)).toEqual(["Platform", "No work group"]);
  });
});
