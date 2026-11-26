import { describe, expect, it } from "vitest";

import { limitReached, limitShare, memberLimit, tokenDigits } from "@/lib/modelUsage";

/**
 * Official model limits: zero means unlimited, an override replaces the policy limit, and shared
 * mode has no per-member cap at all.
 */
describe("官方模型额度", () => {
  const overrides = [{ user_id: "u-1", token_limit: 500 }];

  it("按成员时单独额度替换策略上限，未设置时用策略上限", () => {
    expect(memberLimit("per_member", 1000, overrides, "u-1")).toBe(500);
    expect(memberLimit("per_member", 1000, overrides, "u-2")).toBe(1000);
    expect(memberLimit("per_member", 0, overrides, "u-2")).toBe(0);
  });

  it("空间共享时不使用成员上限", () => {
    expect(memberLimit("shared", 1000, overrides, "u-1")).toBe(0);
  });

  it("0 表示不限：永不到达上限，进度为 0", () => {
    expect(limitReached(999999, 0)).toBe(false);
    expect(limitShare(999999, 0)).toBe(0);
  });

  it("到达或超过上限即视为达到，进度封顶 100%", () => {
    expect(limitReached(999, 1000)).toBe(false);
    expect(limitReached(1000, 1000)).toBe(true);
    expect(limitShare(1500, 1000)).toBe(1);
    expect(limitShare(250, 1000)).toBe(0.25);
  });

  it("额度输入只保留数字", () => {
    expect(tokenDigits("1,000,000 tokens")).toBe("1000000");
    expect(tokenDigits("")).toBe("");
  });
});
