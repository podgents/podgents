import { describe, expect, it } from "vitest";

import codes from "@contracts-json/errors/v1/codes.json";
import presenceMap from "@contracts-json/animation/v1/presence-map.json";
import animations from "@contracts-json/animation/v1/animations.json";
import { ApiFailure, parseApiFailure } from "@/lib/errors";
import { resolveLocale, translate } from "@/lib/i18n";
import { messages, SUPPORTED_LOCALES, type Locale } from "@/lib/messages";
import { PRESENCE_RULES } from "@/lib/presence";

/**
 * Contract checks (client side): every key used by the UI must resolve in the locale catalogs,
 * with no raw keys rendered and no custom animation/copy mappings.
 */

const LOCALES: Locale[] = [...SUPPORTED_LOCALES];

describe("错误契约", () => {
  it("从 { error } 信封解析出稳定错误码、message_key 与可重试属性", () => {
    const failure = parseApiFailure({
      error: {
        code: "unsupported",
        message_key: "error.unsupported",
        schema_version: "v1",
        retryable: false,
        details: { phase: "apply", operation_id: "GET /api/v1/workspaces" },
      },
    });

    expect(failure).toBeInstanceOf(ApiFailure);
    expect(failure?.code).toBe("unsupported");
    expect(failure?.retryable).toBe(false);
    expect(failure?.phase).toBe("apply");
  });

  it("结构不符时返回 null，不把任意 JSON 当成契约错误", () => {
    expect(parseApiFailure({ message: "boom" })).toBeNull();
    expect(parseApiFailure(null)).toBeNull();
  });

  it("codes.json 的每个 message_key 在两种语言下都有文案", () => {
    for (const code of codes) {
      for (const locale of LOCALES) {
        const text = translate(locale, code.message_key);
        expect(text, `${locale} ${code.message_key}`).not.toBe("");
        expect(text).not.toBe(code.message_key);
      }
    }
  });

  it("缺失键不暴露原始 key：错误命名空间回退到通用文案，其余返回空串", () => {
    expect(translate("zh-CN", "error.not_a_real_code")).toBe("出现未知错误");
    expect(translate("zh-CN", "not.a.real.key")).toBe("");
  });

  it("语言回退：不支持的语言与地区变体都落到英文", () => {
    expect(resolveLocale("fr-FR")).toBe("en");
    expect(resolveLocale("zh-Hans")).toBe("zh-CN");
    expect(resolveLocale("zh")).toBe("zh-CN");
    expect(resolveLocale("en-GB")).toBe("en");
    expect(resolveLocale(null)).toBe("en");
    // Do not fall back to unavailable English when only zh-CN is provided
    expect(resolveLocale("en", ["zh-CN"])).toBe("zh-CN");
  });
});

describe("动效与在场状态契约", () => {
  it("presence-map 的 label_key 在两种语言下都有文案", () => {
    for (const rule of presenceMap.rules) {
      for (const locale of LOCALES) {
        const text = translate(locale, rule.label_key);
        expect(text, `${locale} ${rule.label_key}`).not.toBe("");
        expect(text).not.toBe(rule.label_key);
      }
    }
  });

  it("presence-map 的每个 animation_id 都出现在 animations.json 里", () => {
    const ids = new Set(animations.animations.map((animation) => animation.id));
    for (const rule of presenceMap.rules) {
      expect(ids.has(rule.animation_id), rule.animation_id).toBe(true);
    }
  });

  it("每种在场状态的动效参数与契约声明一致（时长/循环/缓动）", () => {
    const byId = new Map(animations.animations.map((animation) => [animation.id, animation]));
    const expected: Record<string, { duration_ms: number; iteration: string }> = {
      idle: { duration_ms: 5200, iteration: "infinite" },
      thinking: { duration_ms: 1200, iteration: "infinite" },
      working: { duration_ms: 1100, iteration: "infinite" },
      done: { duration_ms: 2600, iteration: "infinite" },
      silent: { duration_ms: 0, iteration: "none" },
      waiting: { duration_ms: 3400, iteration: "infinite" },
      error: { duration_ms: 2800, iteration: "infinite" },
    };

    for (const [state, params] of Object.entries(expected)) {
      const animation = byId.get(PRESENCE_RULES[state as keyof typeof PRESENCE_RULES].animationId);
      expect(animation, state).toBeDefined();
      expect(animation?.duration_ms, state).toBe(params.duration_ms);
      expect(animation?.iteration, state).toBe(params.iteration);
    }
  });

  it("处理中的四块石片错开 140ms", () => {
    const working = animations.animations.find((animation) => animation.id === "gent.working");
    expect(working?.delays_ms).toEqual([0, 140, 280, 420]);
  });

  it("拼合加载是完整循环：石片依次入场、表情与天线最后亮起", () => {
    const loader = animations.animations.find((animation) => animation.id === "loader.assemble");
    expect(loader?.duration_ms).toBe(2200);
    expect(loader?.iteration).toBe("infinite");
    expect(loader?.sequence).toContain("78%→100%");
  });

  it("减少动态效果同时列出系统与产品设置两个来源", () => {
    expect(animations.reduced_motion.sources).toHaveLength(2);
    expect(animations.reduced_motion.sources.join(" ")).toContain("prefers-reduced-motion");
    expect(animations.reduced_motion.keeps).toEqual(
      expect.arrayContaining(["状态角标图标与语义色"]),
    );
  });
});

describe("本地化目录完整性", () => {
  it("两种语言的键集合一致", () => {
    const zh = Object.keys(messages["zh-CN"]).sort();
    const en = Object.keys(messages.en).sort();
    expect(zh).toEqual(en);
  });
});

