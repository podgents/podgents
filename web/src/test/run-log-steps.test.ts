import { describe, expect, it } from "vitest";

import { buildRunSteps, stepToText } from "@/components/topics/runLogSteps";
import type { RunLogChunk } from "@/lib/conversation";

function chunk(id: number, stream: RunLogChunk["stream"], content: string): RunLogChunk {
  return { id, stream, content, created_at: "2026-11-06T07:00:00Z" };
}

describe("运行日志时间轴", () => {
  it("把转录折成助手 / 工具 / 说明三类步骤，工具调用与结果配对", () => {
    const steps = buildRunSteps([
      chunk(1, "system", "开始执行（claude-code）"),
      chunk(2, "assistant", "我先跑一下测试"),
      chunk(3, "tool", "→ Bash: go test ./..."),
      chunk(4, "tool", "← Bash（succeeded）\n  ok  podgents/server 0.42s"),
    ]);

    expect(steps).toHaveLength(3);
    expect(steps[0]).toMatchObject({ kind: "note", text: "开始执行（claude-code）", failed: false });
    expect(steps[1]).toMatchObject({ kind: "assistant", text: "我先跑一下测试" });
    expect(steps[2]).toMatchObject({
      kind: "tool",
      tool: "Bash",
      status: "succeeded",
      text: "Bash: go test ./...",
      result: "ok  podgents/server 0.42s",
      failed: false,
    });
  });

  it("工具失败与错误说明标成 failed", () => {
    const steps = buildRunSteps([
      chunk(1, "tool", "→ Bash: npm test"),
      chunk(2, "tool", "← Bash（failed）\n  exit status 1"),
      chunk(3, "system", "! 工具进程以 1 退出"),
    ]);
    expect(steps[0]).toMatchObject({ failed: true, status: "failed" });
    expect(steps[1]).toMatchObject({ kind: "note", failed: true });
  });

  it("同名工具并发时按顺序配对，结果不会挂到别人的步骤上", () => {
    const steps = buildRunSteps([
      chunk(1, "tool", "→ Read: a.go"),
      chunk(2, "tool", "→ Read: b.go"),
      chunk(3, "tool", "← Read（succeeded）\n  package a"),
      chunk(4, "tool", "← Read（failed）\n  no such file"),
    ]);
    expect(steps).toHaveLength(2);
    expect(steps[0]).toMatchObject({ text: "Read: a.go", status: "succeeded" });
    expect(steps[1]).toMatchObject({ text: "Read: b.go", status: "failed", failed: true });
  });

  it("没有配对结果的工具调用仍然是一个步骤，不会丢", () => {
    const steps = buildRunSteps([chunk(1, "tool", "→ Bash: sleep 600")]);
    expect(steps).toHaveLength(1);
    expect(steps[0]?.tool).toBe("Bash");
    expect(steps[0]?.status).toBeUndefined();
    expect(stepToText(steps[0]!)).toBe("✓ Bash: sleep 600");
  });

  it("未识别的工具输出挂到最近的调用上，而不是新起一步", () => {
    const steps = buildRunSteps([
      chunk(1, "tool", "→ Bash: ls"),
      chunk(2, "tool", "a.go\nb.go"),
    ]);
    expect(steps).toHaveLength(1);
    expect(steps[0]?.result).toBe("a.go\nb.go");
  });

  it("长结果被切成多段时，续段接回同一条工具结果", () => {
    const steps = buildRunSteps([
      chunk(1, "tool", "→ Bash: git log"),
      chunk(2, "tool", "← Bash（succeeded）\n  7b46315 first\n  227de0e merge"),
      chunk(3, "tool", "  2026-11-09 17:51:06 +0800 main\n  2026-11-09 1…"),
      chunk(4, "tool", "→ Bash: echo done"),
    ]);

    expect(steps).toHaveLength(2);
    expect(steps[0]).toMatchObject({ kind: "tool", status: "succeeded" });
    expect(steps[0]?.result).toBe("7b46315 first\n227de0e merge\n2026-11-09 17:51:06 +0800 main\n2026-11-09 1…");
    expect(steps.some((step) => step.kind === "note")).toBe(false);
  });
});
