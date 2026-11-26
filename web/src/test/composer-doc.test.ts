import { describe, expect, it } from "vitest";

import { splitDoc } from "@/components/topics/composerDoc";

/** Reading attachment references out of a saved composer body, in document order. */
describe("Markdown → 附件引用", () => {
  it("按出现顺序拆成文字与附件", () => {
    const parts = splitDoc("甲 ![图](attachment:FILE-1) 乙 [文件](attachment:file-2) 丙");
    expect(parts).toEqual([
      { kind: "text", text: "甲 " },
      { kind: "attachment", attachment: { id: "file-1", name: "图", kind: "image" } },
      { kind: "text", text: " 乙 " },
      { kind: "attachment", attachment: { id: "file-2", name: "文件", kind: "file" } },
      { kind: "text", text: " 丙" },
    ]);
  });

  it("没有引用时只有一段文字", () => {
    expect(splitDoc("只有文字")).toEqual([{ kind: "text", text: "只有文字" }]);
  });
});
