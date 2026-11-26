import { describe, expect, it } from "vitest";

import { buildRunSteps, groupRunSteps, splitToolText, stepDurationMs, stepOffset } from "@/components/topics/runLogSteps";
import type { RunLogChunk } from "@/lib/conversation";

const at = (seconds: number) => new Date(Date.UTC(2026, 10, 9, 4, 0, seconds)).toISOString();

function chunk(id: number, stream: RunLogChunk["stream"], content: string, seconds = 0): RunLogChunk {
  return { id, stream, content, created_at: at(seconds) };
}

describe("过程块", () => {
  it("连续的助手片段合成一段思考，时长算到下一次动作", () => {
    const blocks = groupRunSteps(
      buildRunSteps([
        chunk(1, "assistant", "先看组件。", 0),
        chunk(2, "assistant", "再跑测试。", 2),
        chunk(3, "tool", "→ Bash: go test ./...", 6),
        chunk(4, "tool", "← Bash（succeeded）\n  ok", 12),
        chunk(5, "assistant", "测试通过。", 14),
      ]),
    );

    expect(blocks).toHaveLength(3);
    expect(blocks[0]).toMatchObject({ kind: "reasoning", text: "先看组件。\n\n再跑测试。", endAt: at(6) });
    expect(blocks[1]).toMatchObject({ kind: "tool" });
    // Final narration has no next action, so its duration stays unknown rather than fabricated.
    expect(blocks[2]).toMatchObject({ kind: "reasoning", text: "测试通过。" });
    expect(blocks[2]?.kind === "reasoning" ? blocks[2].endAt : "unexpected").toBeUndefined();
  });

  it("工具步骤的耗时来自调用与结果的间隔", () => {
    const steps = buildRunSteps([
      chunk(1, "tool", "→ Bash: sleep 3", 1),
      chunk(2, "tool", "← Bash（succeeded）", 4),
    ]);
    expect(stepDurationMs(steps[0]!)).toBe(3000);
    expect(stepDurationMs({ ...steps[0]!, endAt: undefined })).toBeUndefined();
  });

  it("时间偏移相对运行开始，写成 mm:ss", () => {
    expect(stepOffset(at(65), at(0))).toBe("+01:05");
    expect(stepOffset(at(0), undefined)).toBe("");
  });

  it("工具名与摘要拆开显示，摘要为空时不重复工具名", () => {
    expect(splitToolText("Bash: go test ./...", "Bash")).toEqual({ name: "Bash", summary: "go test ./..." });
    expect(splitToolText("Read", "Read")).toEqual({ name: "Read" });
    expect(splitToolText("奇怪的转录", "Bash")).toEqual({ name: "Bash", summary: "奇怪的转录" });
    expect(splitToolText("没有任何工具名", undefined)).toEqual({ name: "没有任何工具名" });
  });
});
