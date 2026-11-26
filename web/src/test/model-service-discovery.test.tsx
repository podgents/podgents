import { describe, expect, it } from "vitest";

import { mergeDiscoveredModels } from "@/lib/modelService";

/**
 * Discovery fills the catalog from the endpoint without discarding manual work: existing rows keep
 * their values, blank placeholder rows are dropped, and new ids are appended.
 */
describe("模型探测合并", () => {
  it("保留手填值，只补空字段并追加新模型", () => {
    const current = [
      { id: "gpt-5", reasoning: false, vision: false, context_window: 200000 },
      { id: "" },
    ];
    const discovered = [
      { id: "gpt-5", name: "GPT-5", reasoning: true, vision: true, context_window: 400000, max_tokens: 128000, thinking_levels: ["low", "high"] },
      { id: "claude-sonnet-4-5", name: "Claude Sonnet 4.5", reasoning: true, vision: true, context_window: 200000, thinking_levels: ["low", "high", "max"] },
    ];

    const result = mergeDiscoveredModels(current, discovered);
    expect(result.added).toBe(1);
    expect(result.models).toHaveLength(2);
    // The manual switch stays off; the empty fields get what the endpoint reported.
    expect(result.models[0]).toMatchObject({
      id: "gpt-5",
      name: "GPT-5",
      reasoning: false,
      vision: false,
      context_window: 200000,
      max_tokens: 128000,
      thinking_levels: undefined,
    });
    expect(result.models[1]).toMatchObject({
      id: "claude-sonnet-4-5",
      vision: true,
      context_window: 200000,
      thinking_levels: ["low", "high", "max"],
    });
  });

  it("合并后不超过服务端保存上限", () => {
    const current = Array.from({ length: 63 }, (_, index) => ({ id: `model-${index}` }));
    const result = mergeDiscoveredModels(current, [{ id: "new-1" }, { id: "new-2" }]);
    expect(result.models).toHaveLength(64);
    expect(result.added).toBe(1);
  });

  it("端点没有返回模型时不动现有输入", () => {
    const current = [{ id: "manual-model", reasoning: true }];
    const result = mergeDiscoveredModels(current, []);
    expect(result.added).toBe(0);
    expect(result.models).toEqual(current);
  });
});
