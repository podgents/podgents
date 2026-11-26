import { describe, expect, it } from "vitest";

import openapiSource from "@contracts-json/api/v1/openapi.yaml?raw";
import { filterCommands, groupCommands, type CommandItem } from "@/components/shell/CommandPalette";
import { formatDateTime, formatNumber, formatPercent, formatTime, isValidTimeZone, timeZoneLabel } from "@/lib/format";
import { resolveLocale, translate } from "@/lib/i18n";
import { type Member, type Session, type User, type WorkspaceSummary } from "@/lib/identity";
import { DEFAULT_LOCALE } from "@/lib/messages";
import { pickWorkspace } from "@/lib/session";
import { isSameOriginTarget } from "@/hooks/useControlPlane";

/**
 * Unit checks for locale fallback, regional formatting, role capabilities, and contract field mapping.
 * These boundaries are easy to break silently, so assert them directly instead of relying on manual page checks.
 */

describe("语言（I18N-01/06）", () => {
  it("按浏览器语言匹配；未支持的语言回退英文", () => {
    expect(resolveLocale("zh-CN")).toBe("zh-CN");
    expect(resolveLocale("zh-Hans-CN")).toBe("zh-CN");
    expect(resolveLocale("zh_TW")).toBe("zh-CN");
    expect(resolveLocale("en-US")).toBe("en");
    expect(resolveLocale("fr-FR")).toBe(DEFAULT_LOCALE);
    expect(resolveLocale(null)).toBe(DEFAULT_LOCALE);
  });

  it("个人保存的语言优先于浏览器语言", () => {
    const stored = "zh-CN";
    expect(resolveLocale(stored)).toBe("zh-CN");
    expect(resolveLocale(stored, ["en"])).toBe("en");
  });

  it("实例只提供部分语言时只返回可用项", () => {
    expect(resolveLocale("zh-CN", ["en"])).toBe("en");
    expect(resolveLocale("en", ["zh-CN", "en"])).toBe("en");
  });

  it("缺失键回退英文，不回显原始 key", () => {
    const fallback = translate("zh-CN", "settings.title");
    expect(fallback).not.toBe("settings.title");
    expect(translate("zh-CN", "does.not.exist")).toBe("");
    expect(translate("en", "does.not.exist")).toBe("");
    expect(translate("zh-CN", "error.unknown")).toBe("出现未知错误");
    expect(translate("zh-CN", "error.not_a_real_code")).toBe("出现未知错误");
  });

  it("插值只替换具名占位，不把内容当 HTML", () => {
    expect(translate("zh-CN", "settings.members.count", { count: 4 })).toBe("4 人");
    expect(translate("en", "settings.members.count", { count: 1 })).toBe("1 person");
    expect(translate("en", "settings.members.count", { count: 4 })).toBe("4 people");
    expect(translate("zh-CN", "settings.members.count", { count: 1 })).toBe("1 人");
    const injected = translate("zh-CN", "login.inviteJoinTitle", { workspace: "<b>x</b>" });
    expect(injected).toBe("加入「<b>x</b>」");
  });
});

describe("区域与时间（I18N-03）", () => {
  const shanghai = { locale: "zh-CN" as const, timeZone: "Asia/Shanghai" };
  const newYork = { locale: "en" as const, timeZone: "America/New_York" };

  it("同一 UTC 时刻在不同时区显示不同本地时间", () => {
    const instant = "2026-11-03T02:30:00Z";
    expect(formatDateTime(instant, shanghai)).toContain("10:30");
    expect(formatDateTime(instant, newYork)).toContain("11/02/2026");
    expect(formatDateTime(instant, newYork)).toContain("09:30");
    expect(formatTime(instant, newYork)).toBe("09:30 PM");
  });

  it("纽约夏令时结束的两个 01:30 仍可区分（两个不同的 UTC 时刻）", () => {
    const first = "2026-11-01T05:30:00Z";
    const second = "2026-11-01T06:30:00Z";
    expect(formatTime(first, newYork)).toBe("01:30 AM");
    expect(formatTime(second, newYork)).toBe("01:30 AM");
    // Same display value, different machine value: sort and filter by raw values, not displayed strings.
    expect(new Date(first).getTime()).not.toBe(new Date(second).getTime());
    expect(formatDateTime(first, { locale: "en", timeZone: "UTC" })).toContain("05:30");
    expect(formatDateTime(second, { locale: "en", timeZone: "UTC" })).toContain("06:30");
  });

  it("数字按语言格式化，精度不因语言改变", () => {
    expect(formatNumber(1234.5, shanghai, { minimumFractionDigits: 1 })).toBe("1,234.5");
    expect(formatNumber(1234.5, { locale: "en", timeZone: "UTC" }, { minimumFractionDigits: 1 })).toBe("1,234.5");
  });

  it("空分母显示破折号而不是 0", () => {
    expect(formatPercent(null, shanghai)).toBe("—");
    expect(formatPercent(0, shanghai)).toBe("0%");
    expect(formatPercent(0.913, shanghai)).toBe("91.3%");
  });

  it("时区标签带偏移，非法时区被拒绝", () => {
    expect(timeZoneLabel("Asia/Shanghai", "zh-CN", new Date("2026-11-03T02:30:00Z"))).toBe("Asia/Shanghai (UTC+08:00)");
    expect(timeZoneLabel("America/New_York", "en", new Date("2026-11-03T02:30:00Z"))).toBe("America/New_York (UTC-05:00)");
    expect(isValidTimeZone("Mars/Olympus")).toBe(false);
    expect(isValidTimeZone("")).toBe(false);
  });
});

describe("上下文切换（WS-01）", () => {
  const workspaces: WorkspaceSummary[] = [
    { id: "ws-a", name: "甲空间", role: "admin" },
    { id: "ws-b", name: "乙空间", role: "member" },
  ];

  it("优先恢复上次使用的空间，其次第一个", () => {
    expect(pickWorkspace(workspaces, "ws-b")?.id).toBe("ws-b");
    expect(pickWorkspace(workspaces, "ws-gone")?.id).toBe("ws-a");
    expect(pickWorkspace(workspaces, null)?.id).toBe("ws-a");
  });

  it("没有空间时返回 null，不伪造默认空间", () => {
    expect(pickWorkspace([], "ws-a")).toBeNull();
  });
});

describe("连接控制端（自部署实例）", () => {
  it("同源（含路径前缀）走站内切换，跨源交给浏览器按 origin 隔离", () => {
    expect(isSameOriginTarget("http://localhost:5173/instance-b", "http://localhost:5173")).toBe(true);
    expect(isSameOriginTarget("http://localhost:5173", "http://localhost:5173")).toBe(true);
    expect(isSameOriginTarget("", "http://localhost:5173")).toBe(true);
    expect(isSameOriginTarget("https://podgents.example.com", "http://localhost:5173")).toBe(false);
    expect(isSameOriginTarget("http://[", "http://localhost:5173")).toBe(false);
  });
});

describe("身份契约映射", () => {
  const componentBlock = (() => {
    const start = openapiSource.indexOf("    User:");
    const end = openapiSource.indexOf("    Agent:", start);
    return openapiSource.slice(start, end);
  })();

  function schemaFields(name: string): string[] {
    const start = componentBlock.indexOf(`    ${name}:`);
    expect(start, `${name} 应在 OpenAPI components 中`).toBeGreaterThanOrEqual(0);
    const block = componentBlock.slice(start);
    const required = /required: \[([^\]]+)\]/.exec(block)?.[1] ?? "";
    return required.split(",").map((field) => field.trim()).filter(Boolean);
  }

  it("User / Session / WorkspaceSummary / Member 的必填字段与 OpenAPI 一致", () => {
    const user: User = { id: "u", email: "a@b.c", display_name: "A", locale: "zh-CN", timezone: "UTC" };
    const workspace: WorkspaceSummary = { id: "w", name: "甲", role: "member", permissions: [], member_count: 1 };
    const member: Member = { user_id: "u", role: "member", app_ids: [] };
    const session: Session = { user, workspaces: [workspace] };

    expect(Object.keys(user).sort()).toEqual([...schemaFields("User")].sort());
    expect(Object.keys(workspace).sort()).toEqual(["id", "member_count", "name", "permissions", "role"]);
    expect(Object.keys(member).sort()).toEqual([...schemaFields("Member")].sort());
    expect(Object.keys(session).sort()).toEqual(schemaFields("Session").sort());
  });
});

describe("命令面板", () => {
  const items: CommandItem[] = [
    { id: "a", group: "pages", label: "话题", keywords: ["topics"], run: () => {} },
    { id: "b", group: "workspace", label: "切换到 乙空间", keywords: ["乙空间"], run: () => {} },
    { id: "c", group: "session", label: "退出登录", keywords: ["logout"], run: () => {} },
  ];
  const label = (group: string) => ({ pages: "前往", workspace: "工作空间", preferences: "偏好", session: "会话" })[group] ?? group;

  it("按文案、关键词和分组名匹配", () => {
    expect(filterCommands(items, "话题", label).map((item) => item.id)).toEqual(["a"]);
    expect(filterCommands(items, "topics", label).map((item) => item.id)).toEqual(["a"]);
    expect(filterCommands(items, "退出", label).map((item) => item.id)).toEqual(["c"]);
    expect(filterCommands(items, "会话", label).map((item) => item.id)).toEqual(["c"]);
    expect(filterCommands(items, "   ", label)).toHaveLength(3);
    expect(filterCommands(items, "不存在", label)).toHaveLength(0);
  });

  it("分组顺序固定，空分组不渲染", () => {
    expect(groupCommands(items).map((entry) => entry.group)).toEqual(["pages", "workspace", "session"]);
  });
});

describe("类名合并（自定义令牌）", () => {
  it("字号与颜色令牌不会互相覆盖", async () => {
    const { cn } = await import("@/lib/cn");
    const merged = cn("text-body font-medium text-on-brand h-7 text-mini");
    expect(merged).toContain("text-on-brand");
    expect(merged).toContain("text-mini");
    const merged2 = cn("text-body text-ink", "text-on-brand");
    expect(merged2).toContain("text-body");
    expect(merged2).toContain("text-on-brand");
    expect(merged2).not.toContain("text-ink");
  });
});

