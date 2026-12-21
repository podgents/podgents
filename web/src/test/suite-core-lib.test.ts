import { existsSync, readFileSync } from "node:fs";
import { resolve } from "node:path";
import { createElement } from "react";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { Ban, CircleCheck, CircleX, ShieldCheck, ShieldX } from "lucide-react";
import postcss from "postcss";
import tailwindcss from "tailwindcss";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import animations from "@contracts-json/animation/v1/animations.json";
import presenceMap from "@contracts-json/animation/v1/presence-map.json";
import openapiSource from "@contracts-json/api/v1/openapi.yaml?raw";
import codes from "@contracts-json/errors/v1/codes.json";
import { catalogSkillGroup, groupSkills, skillPackageOf } from "@/components/agents/skillGroups";
import { healthDraftFromConfig, healthDraftToConfig } from "@/components/apps/configHelpers";
import { TriggerPopover } from "@/components/automations/TriggerPopover";
import { MONOCHROME_LOGOS, RUNTIME_LOGOS } from "@/components/brand/RuntimeLogo";
import { filterCommands, groupCommands, type CommandItem } from "@/components/shell/CommandPalette";
import { visibleNav } from "@/components/shell/nav";
import { useAttachmentUrl } from "@/components/topics/AttachmentPreview";
import { findDoc } from "@/docs/catalog";
import { isSameOriginTarget } from "@/hooks/useControlPlane";
import { createInvitation, deleteConnection, previewInvitation, request, requestPage, updateMe, updateMemberRole, updateWorkspace } from "@/lib/api";
import { AGENT_TOOLS, type Skill } from "@/lib/catalog";
import { cn } from "@/lib/cn";
import type { DesktopNotificationPayload } from "@/lib/desktop";
import { ApiFailure, parseApiFailure } from "@/lib/errors";
import { clearFileCache, fileObjectUrl, loadFileBlob } from "@/lib/fileCache";
import { formatDateTime, formatNumber, formatPercent, formatTime, isValidTimeZone, timeZoneLabel } from "@/lib/format";
import { resolveLocale, translate } from "@/lib/i18n";
import type { Member, Session, User, WorkspaceSummary } from "@/lib/identity";
import { nodeCountsCurrent, type Cluster } from "@/lib/infra";
import { DEFAULT_LOCALE, messages, SUPPORTED_LOCALES, type Locale } from "@/lib/messages";
import { mergeDiscoveredModels } from "@/lib/modelService";
import { limitReached, limitShare, memberLimit, tokenDigits } from "@/lib/modelUsage";
import { notificationIcon } from "@/lib/notificationMeta";
import { toNotificationFrame } from "@/lib/notifications";
import { customRoleAllowed, presetPermissionPoints, selectionState } from "@/lib/permissions";
import { deriveMessages, derivePresence, deriveRound, PRESENCE_PRIORITY, PRESENCE_RULES, transitionFor } from "@/lib/presence";
import { listRepositories } from "@/lib/repositories";
import { invalidateShared, peekShared, readShared, resetSharedReads, sharedReadCount } from "@/lib/resourceCache";
import { parseRoute, SETTINGS_SECTIONS } from "@/lib/router";
import { pickWorkspace } from "@/lib/session";
import { SseDecoder, streamUrl, toStreamFrame } from "@/lib/sse";
import {
  isWindowInBackground, notificationScope, onSystemNotificationActivated, requestSystemNotifications,
  setSystemNotificationsEnabled, setSystemNotificationsForegroundEnabled, showSystemNotification,
  systemNotificationCapability, systemNotificationsEnabled, systemNotificationsForegroundEnabled,
  testSystemNotification, type SystemNotificationCapability,
} from "@/lib/systemNotifications";
import { createShellTicket, shellWebSocketUrl } from "@/lib/terminal";
import { visibleSettingsSections } from "@/pages/SettingsPage";
import { makeEnvelope, TEST_CONFIG } from "@/test/fixtures";
import { apiErrorResponse, installFetchMock, jsonResponse, mockObjectUrl, renderApp } from "@/test/harness";
import tailwindConfig from "../../tailwind.config";

const LOCALES: Locale[] = [...SUPPORTED_LOCALES];
const flush = async () => { await Promise.resolve(); await Promise.resolve(); };
const ev = (type: string, sequence: number, subject?: Record<string, string>, payload?: Record<string, unknown>) =>
  makeEnvelope({ type, sequence, subject, payload });

afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

describe("api contract requests and pagination", () => {
  it("parses pagination headers, enforces mutation headers, and preserves ApiFailure details", async () => {
    installFetchMock([["/agents", jsonResponse([{ id: "a1" }], 200, { "X-PodGents-Has-More": "true", "X-PodGents-Next-Cursor": "v1:1", "X-PodGents-Count-all": "5", "X-PodGents-Count-mine": "2" })]]);
    const page = await requestPage<{ id: string }[]>({ baseUrl: "", token: "t" }, "/api/v1/workspaces/w1/agents?limit=1");
    expect(page.data).toEqual([{ id: "a1" }]);
    expect(page.page).toMatchObject({ hasMore: true, nextCursor: "v1:1", counts: { all: 5, mine: 2 } });

    const net = installFetchMock([], () => jsonResponse(null, 204));
    await deleteConnection({ baseUrl: "https://t.example", token: "t" }, "ws-1", "conn-1");
    await updateMemberRole({ baseUrl: "", token: "t" }, "ws-1", "u-2", "admin", null, 7);
    await updateWorkspace({ baseUrl: "", token: "t" }, "ws-1", { name: "Renamed" }, 3);
    await createInvitation({ baseUrl: "", token: "t" }, "ws-1", "member");
    await previewInvitation({ baseUrl: "https://t.example", token: "secret" }, "ts_inv_abc");
    await updateMe({ baseUrl: "", token: "t" }, { locale: "zh-CN" });

    expect(net.calls[0]).toMatchObject({ method: "DELETE", url: "https://t.example/api/v1/workspaces/ws-1/connections/conn-1" });
    expect(net.calls[0]!.headers["Idempotency-Key"]).toBeTruthy();
    expect(net.calls[1]).toMatchObject({ method: "PUT", url: "/api/v1/workspaces/ws-1/members/u-2/role", body: { role: "admin", role_id: null } });
    expect([net.calls[1]!.headers["If-Match"], net.calls[2]!.headers["If-Match"], Boolean(net.calls[2]!.headers["Idempotency-Key"])]).toEqual(["7", "3", true]);
    expect(net.calls[3]).toMatchObject({ url: "/api/v1/workspaces/ws-1/invitations", body: { role: "member" } });
    expect([net.calls[4]!.url, net.calls[4]!.headers.Authorization, net.calls[5]!.method, net.calls[5]!.url]).toEqual([
      "https://t.example/api/v1/auth/invitations/preview?token=ts_inv_abc", undefined, "PATCH", "/api/v1/me",
    ]);

    const errNet = installFetchMock([
      ["/auth/login", apiErrorResponse("invalid_credentials", "error.invalid_credentials", 401, { reason: "password_mismatch" })],
      ["/invitations/accept", apiErrorResponse("invitation_invalid", "error.invitation_invalid", 410, { reason: "email_mismatch" })],
    ]);
    await expect(request({ baseUrl: "", token: "secret" }, "/api/v1/auth/login", { method: "POST", body: {}, anonymous: true })).rejects.toMatchObject({ code: "invalid_credentials" });
    expect([errNet.calls[0]!.headers.Authorization, Boolean(errNet.calls[0]!.headers["Idempotency-Key"])]).toEqual([undefined, true]);
    const err = await request({ baseUrl: "", token: "t" }, "/api/v1/auth/invitations/accept", { method: "POST", body: { token: "x" } }).catch((e) => e);
    expect(err).toBeInstanceOf(ApiFailure);
    expect((err as ApiFailure).details.reason).toBe("email_mismatch");
  });
});

describe("contract parity across errors, animations, and locales", () => {
  it("parses error envelopes, verifies codes.json & presence-map i18n parity, and checks animation contracts", () => {
    const failure = parseApiFailure({ error: { code: "unsupported", message_key: "error.unsupported", schema_version: "v1", retryable: false, details: { phase: "apply" } } });
    expect(failure).toBeInstanceOf(ApiFailure);
    expect(failure).toMatchObject({ code: "unsupported", retryable: false, phase: "apply" });
    expect([parseApiFailure({ message: "boom" }), parseApiFailure(null)]).toEqual([null, null]);

    for (const key of [...codes.map((c) => c.message_key), ...presenceMap.rules.map((r) => r.label_key)]) {
      for (const locale of LOCALES) {
        const text = translate(locale, key);
        expect(text, `${locale} ${key}`).not.toBe("");
        expect(text).not.toBe(key);
      }
    }
    expect(Object.keys(messages["zh-CN"]).sort()).toEqual(Object.keys(messages.en).sort());

    const byId = new Map(animations.animations.map((a) => [a.id, a]));
    for (const rule of presenceMap.rules) expect(byId.has(rule.animation_id), rule.animation_id).toBe(true);
    for (const [state, duration_ms, iteration] of [
      ["idle", 5200, "infinite"], ["thinking", 1200, "infinite"], ["working", 1100, "infinite"],
      ["done", 2600, "infinite"], ["silent", 0, "none"], ["waiting", 3400, "infinite"], ["error", 2800, "infinite"],
    ] as const) {
      expect(byId.get(PRESENCE_RULES[state].animationId), state).toMatchObject({ duration_ms, iteration });
    }
    expect(byId.get("gent.working")?.delays_ms).toEqual([0, 140, 280, 420]);
    expect(byId.get("loader.assemble")).toMatchObject({ duration_ms: 2200, iteration: "infinite" });
    expect([byId.get("loader.assemble")?.sequence?.includes("78%→100%"), animations.reduced_motion.sources.length, animations.reduced_motion.sources.join(" ").includes("prefers-reduced-motion")]).toEqual([true, 2, true]);
    expect(animations.reduced_motion.keeps).toEqual(expect.arrayContaining(["状态角标图标与语义色"]));
  });
});

describe("locale resolution, formatting, OpenAPI identity, commands, and cn", () => {
  it("handles locale resolution, interpolation, DST formatting, workspace pick, same-origin, OpenAPI schemas, commands, and cn", () => {
    const locCases: Array<[string | null, Locale[] | undefined, Locale]> = [
      ["zh-CN", undefined, "zh-CN"], ["zh-Hans-CN", undefined, "zh-CN"], ["zh_TW", undefined, "zh-CN"],
      ["zh", undefined, "zh-CN"], ["en-GB", undefined, "en"], ["fr-FR", undefined, DEFAULT_LOCALE],
      [null, undefined, DEFAULT_LOCALE], ["en", ["zh-CN"], "zh-CN"], ["zh-CN", ["en"], "en"],
    ];
    for (const [input, avail, expected] of locCases) expect(resolveLocale(input, avail)).toBe(expected);
    expect([
      translate("zh-CN", "error.not_a_real_code"), translate("zh-CN", "not.a.real.key"), translate("en", "does.not.exist"),
      translate("zh-CN", "settings.members.count", { count: 4 }), translate("en", "settings.members.count", { count: 1 }),
      translate("en", "settings.members.count", { count: 4 }), translate("zh-CN", "login.inviteJoinTitle", { workspace: "<b>x</b>" }),
    ]).toEqual(["出现未知错误", "", "", "4 人", "1 person", "4 people", "加入「<b>x</b>」"]);

    const shanghai = { locale: "zh-CN" as const, timeZone: "Asia/Shanghai" };
    const newYork = { locale: "en" as const, timeZone: "America/New_York" };
    const instant = "2026-11-03T02:30:00Z";
    const [dst1, dst2] = ["2026-11-01T05:30:00Z", "2026-11-01T06:30:00Z"];
    expect([
      formatDateTime(instant, shanghai).includes("10:30"), formatDateTime(instant, newYork).includes("11/02/2026"),
      formatTime(instant, newYork), formatTime(dst1, newYork), formatTime(dst2, newYork),
      new Date(dst1).getTime() !== new Date(dst2).getTime(),
      formatNumber(1234.5, shanghai, { minimumFractionDigits: 1 }), formatPercent(null, shanghai), formatPercent(0, shanghai), formatPercent(0.913, shanghai),
      timeZoneLabel("Asia/Shanghai", "zh-CN", new Date(instant)), timeZoneLabel("America/New_York", "en", new Date(instant)),
      isValidTimeZone("Mars/Olympus"), isValidTimeZone(""),
    ]).toEqual([
      true, true, "09:30 PM", "01:30 AM", "01:30 AM", true,
      "1,234.5", "—", "0%", "91.3%", "Asia/Shanghai (UTC+08:00)", "America/New_York (UTC-05:00)", false, false,
    ]);

    const wsList: WorkspaceSummary[] = [{ id: "ws-a", name: "A", role: "admin" }, { id: "ws-b", name: "B", role: "member" }];
    expect([pickWorkspace(wsList, "ws-b")?.id, pickWorkspace(wsList, "ws-gone")?.id, pickWorkspace(wsList, null)?.id, pickWorkspace([], "ws-a")]).toEqual(["ws-b", "ws-a", "ws-a", null]);
    expect([
      isSameOriginTarget("http://localhost:5173/sub", "http://localhost:5173"), isSameOriginTarget("", "http://localhost:5173"),
      isSameOriginTarget("https://podgents.example.com", "http://localhost:5173"), isSameOriginTarget("http://[", "http://localhost:5173"),
    ]).toEqual([true, true, false, false]);

    const block = openapiSource.slice(openapiSource.indexOf("    User:"), openapiSource.indexOf("    Agent:"));
    const reqFields = (name: string) => (/required: \[([^\]]+)\]/.exec(block.slice(block.indexOf(`    ${name}:`)))?.[1] ?? "").split(",").map((f) => f.trim()).filter(Boolean).sort();
    const user: User = { id: "u", email: "a@b.c", display_name: "A", locale: "zh-CN", timezone: "UTC" };
    const ws: WorkspaceSummary = { id: "w", name: "W", role: "member", permissions: [], member_count: 1 };
    const member: Member = { user_id: "u", role: "member", app_ids: [] };
    const session: Session = { user, workspaces: [ws] };
    expect([Object.keys(user).sort(), Object.keys(ws).sort(), Object.keys(member).sort(), Object.keys(session).sort()]).toEqual([
      reqFields("User"), ["id", "member_count", "name", "permissions", "role"], reqFields("Member"), reqFields("Session"),
    ]);

    const items: CommandItem[] = [
      { id: "a", group: "pages", label: "话题", keywords: ["topics"], run: () => {} },
      { id: "b", group: "workspace", label: "切换到 乙空间", keywords: ["乙空间"], run: () => {} },
      { id: "c", group: "session", label: "退出登录", keywords: ["logout"], run: () => {} },
    ];
    const gLabel = (g: string) => ({ pages: "前往", workspace: "工作空间", preferences: "偏好", session: "会话" })[g] ?? g;
    expect([filterCommands(items, "topics", gLabel).map((i) => i.id), filterCommands(items, "会话", gLabel).map((i) => i.id), filterCommands(items, "   ", gLabel).length, filterCommands(items, "missing", gLabel).length, groupCommands(items).map((g) => g.group)]).toEqual([
      ["a"], ["c"], 3, 0, ["pages", "workspace", "session"],
    ]);

    const merged = cn("text-body font-medium text-on-brand h-7 text-mini");
    const mergedColor = cn("text-body text-ink", "text-on-brand");
    expect([merged.includes("text-on-brand"), merged.includes("text-mini"), mergedColor.includes("text-body"), mergedColor.includes("text-on-brand"), mergedColor.includes("text-ink")]).toEqual([true, true, true, true, false]);
  });
});

describe("presence, rounds, messages, and SSE decoding", () => {
  const [AGENT_A, AGENT_B, RUN] = ["a0000000-0000-4000-8000-00000000000a", "a0000000-0000-4000-8000-00000000000b", "f0000000-0000-4000-8000-00000000000a"];

  it("derives agent presence, run_id correlation, contract parity, rounds, messages, and SSE frames", () => {
    const start = ev("run.started", 2, { run_id: RUN, agent_id: AGENT_A });
    const lifecycle = [
      ev("run.queued", 1, { run_id: RUN, agent_id: AGENT_A }, { reason: "capacity" }), start,
      ev("run.progress", 3, { run_id: RUN }, { phase: "thinking" }),
      ev("run.progress", 4, { run_id: RUN }, { phase: "tool_call", tool_name: "Bash" }),
      ev("run.succeeded", 5, { run_id: RUN }, { attempt_id: "b1", duration_ms: 10 }),
    ];
    expect(derivePresence(lifecycle).agents.get(AGENT_A)).toMatchObject({ state: "done", eventType: "run.succeeded" });
    expect(derivePresence([ev("run.progress", 9, { run_id: "unknown" }, { phase: "tool_call" })]).agents.size).toBe(0);
    expect(derivePresence([start, ev("run.no_reply", 3, { run_id: RUN }, { watermark: 1 })]).agents.get(AGENT_A)?.state).toBe("silent");
    expect(derivePresence([ev("message.processed", 1, { message_id: "m1", agent_id: AGENT_A }, { reply: true })]).agents.get(AGENT_A)?.state).toBe("done");
    expect(derivePresence([ev("message.processed", 1, { message_id: "m2", agent_id: AGENT_B }, { reply: false })]).agents.get(AGENT_B)?.state).toBe("silent");

    const failed = [start, ev("run.failed", 3, { run_id: RUN }, { code: "timeout" })];
    expect(derivePresence(failed).agents.get(AGENT_A)?.state).toBe("error");
    expect(derivePresence([...failed, ev("run.started", 4, { run_id: "r2", agent_id: AGENT_A })]).agents.get(AGENT_A)?.state).toBe("thinking");

    expect([
      transitionFor(ev("run.progress", 1, {}, { phase: "thinking" }))?.state,
      transitionFor(ev("run.progress", 2, {}, { phase: "tool_result" }))?.state,
      transitionFor(ev("run.progress", 3, {}, { phase: "finalizing" })),
      transitionFor(ev("release.finished", 4)),
    ]).toEqual(["thinking", "working", null, null]);
    expect(PRESENCE_PRIORITY).toEqual({ idle: 0, waiting: 1, thinking: 2, working: 3, silent: 4, done: 5, error: 6 });
    expect(Object.keys(PRESENCE_PRIORITY)).toEqual(presenceMap.priority);
    for (const rule of presenceMap.rules) expect(PRESENCE_RULES[rule.state as keyof typeof PRESENCE_RULES].enterOn).toEqual(rule.enter_on);

    const rOpen = ev("round.opened", 1, { round_id: "r1" }, { mode: "directed", trigger_message_id: "m1" });
    expect(deriveRound([rOpen])).toMatchObject({ roundId: "r1", mode: "directed", status: "open", silent: false });
    expect(deriveRound([rOpen, ev("round.silent", 2, { round_id: "r1" })])).toMatchObject({ status: "open", silent: true });
    expect(deriveRound([rOpen, ev("round.ended", 2, { round_id: "r1" })])?.status).toBe("ended");

    const [created, delivered, processed] = [
      ev("message.created", 1, { message_id: "m1" }, { kind: "user" }),
      ev("message.delivered", 2, { message_id: "m1", agent_id: AGENT_A }),
      ev("message.processed", 3, { message_id: "m1", agent_id: AGENT_A }, { reply: true }),
    ];
    expect([
      deriveMessages([created]).get("m1")?.status,
      deriveMessages([created, delivered]).get("m1")?.status,
      deriveMessages([delivered, processed]).get("m1")?.replied,
      deriveMessages([created, ev("message.failed", 2, { message_id: "m1" })]).get("m1")?.status,
    ]).toEqual(["pending", "delivered", true, "pending"]);

    const dec = new SseDecoder();
    expect(toStreamFrame(dec.push(`event: event\nid: 7\ndata: ${JSON.stringify(ev("run.progress", 7, {}, { phase: "tool_call" }))}\n\n`)[0]!)).toMatchObject({ kind: "event", sequence: 7, id: "7" });
    const chunked = `event: heartbeat\ndata: {"latest_sequence":42}\n\n`;
    expect(dec.push(chunked.slice(0, 20))).toHaveLength(0);
    expect([
      toStreamFrame(dec.push(chunked.slice(20))[0]!),
      toStreamFrame(dec.push(`: keep-alive\r\nevent: heartbeat\r\ndata: {"latest_sequence":9}\r\n\r\n`)[0]!),
      toStreamFrame(dec.push(`event: heartbeat\ndata: {"latest_sequence":\ndata: 11}\n\n`)[0]!),
      toStreamFrame(dec.push(`event: stream.reset\ndata: {"reason":"cursor_expired","latest_sequence":88}\n\n`)[0]!),
      ...dec.push(`event: event\ndata: not-json\n\nevent: unknown\ndata: {}\n\n`).map(toStreamFrame),
    ]).toEqual([
      { kind: "heartbeat", latestSequence: 42 }, { kind: "heartbeat", latestSequence: 9 }, { kind: "heartbeat", latestSequence: 11 },
      { kind: "reset", reason: "cursor_expired", latestSequence: 88 }, null, null,
    ]);
    expect([streamUrl("http://localhost:8080/", "ws-1", 12), streamUrl("", "ws-1", 0)]).toEqual([
      "http://localhost:8080/api/v1/workspaces/ws-1/events/stream?after_sequence=12",
      "/api/v1/workspaces/ws-1/events/stream?after_sequence=0",
    ]);
  });
});

describe("Tailwind color tokens, alpha modifiers, and WCAG AA contrast", () => {
  type RGB = [number, number, number];
  const tokensCss = readFileSync(resolve(__dirname, "../styles/tokens.css"), "utf8");
  const parseBlock = (prefix: string) => {
    const m = tokensCss.match(new RegExp(`${prefix.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")}\\s*\\{([\\s\\S]*?)\\}`, "m"));
    if (!m?.[1]) throw new Error(`Missing CSS block: ${prefix}`);
    return Object.fromEntries([...m[1].matchAll(/(--[a-z0-9-]+-rgb)\s*:\s*([^;]+);/g)].map((r) => [r[1]!, r[2]!.trim()]));
  };
  const resolveRgb = (name: string, table: Record<string, string>, seen = new Set<string>()): RGB => {
    if (seen.has(name)) throw new Error(`Circular token: ${name}`);
    seen.add(name);
    const raw = table[name];
    if (!raw) throw new Error(`Missing RGB token: ${name}`);
    const ref = raw.match(/^var\((--[a-z0-9-]+-rgb)\)$/);
    if (ref?.[1]) return resolveRgb(ref[1], table, seen);
    const nums = raw.split(/\s+/).map(Number);
    if (nums.length !== 3 || nums.some(Number.isNaN)) throw new Error(`Invalid RGB: ${name}`);
    return nums as RGB;
  };
  const lum = (rgb: RGB) => rgb.reduce((acc, c, i) => acc + [0.2126, 0.7152, 0.0722][i]! * (c / 255 <= 0.03928 ? c / 255 / 12.92 : ((c / 255 + 0.055) / 1.055) ** 2.4), 0);
  const contrast = (fg: RGB, bg: RGB) => (Math.max(lum(fg), lum(bg)) + 0.05) / (Math.min(lum(fg), lum(bg)) + 0.05);
  const blend = (fg: RGB, bg: RGB, a: number): RGB => [0, 1, 2].map((i) => Math.round(fg[i]! * a + bg[i]! * (1 - a))) as RGB;
  const leaves = (obj: Record<string, unknown>, p = ""): Array<[string, string]> =>
    Object.entries(obj).flatMap(([k, v]) => typeof v === "string" ? [[p ? `${p}.${k}` : k, v]] : v && typeof v === "object" ? leaves(v as Record<string, unknown>, p ? `${p}.${k}` : k) : []);

  const derived = parseBlock(':root,\n[data-theme="light"],\n[data-theme="dark"]');
  const lightRgb = { ...parseBlock(':root,\n[data-theme="light"]'), ...derived };
  const darkRgb = { ...lightRgb, ...parseBlock('[data-theme="dark"]'), ...derived };

  it("wires opaque Tailwind colors to RGB vars, compiles opacity utilities, and passes WCAG AA >= 4.5:1", async () => {
    const skip = new Set(["code.add", "code.del", "sidebar.ring"]);
    for (const [name, value] of leaves(tailwindConfig.theme?.extend?.colors as Record<string, unknown>)) {
      if (skip.has(name)) continue;
      const m = value.match(/^rgb\(var\((--[a-z0-9-]+-rgb)\) \/ <alpha-value>\)$/);
      expect(m, `Token ${name}`).not.toBeNull();
      expect(() => resolveRgb(m![1]!, lightRgb)).not.toThrow();
      expect(() => resolveRgb(m![1]!, darkRgb)).not.toThrow();
    }

    const checks: Array<[string, string]> = [
      ["bg-brand/10", "rgb(var(--brand-rgb) / 0.1)"], ["bg-brand/5", "rgb(var(--brand-rgb) / 0.05)"], ["bg-brand/6", "rgb(var(--brand-rgb) / 0.06)"],
      ["hover:bg-brand/15", "rgb(var(--brand-rgb) / 0.15)"], ["border-brand/40", "rgb(var(--brand-rgb) / 0.4)"], ["ring-brand/20", "rgb(var(--brand-rgb) / 0.2)"],
      ["bg-brand-500/12", "rgb(var(--brand-500-rgb) / 0.12)"], ["border-brand-400/50", "rgb(var(--brand-400-rgb) / 0.5)"], ["bg-surface-2/60", "rgb(var(--surface-2-rgb) / 0.6)"],
      ["bg-err-bg/40", "rgb(var(--err-bg-rgb) / 0.4)"], ["bg-warn-bg/60", "rgb(var(--warn-bg-rgb) / 0.6)"], ["bg-primary/10", "rgb(var(--primary-rgb) / 0.1)"],
      ["bg-white/12", "rgb(255 255 255 / 0.12)"], ["border-white/8", "rgb(255 255 255 / 0.08)"],
    ];
    const { css } = await postcss([tailwindcss({ ...tailwindConfig, content: [{ raw: checks.map(([c]) => c).join(" "), extension: "html" }] })]).process("@tailwind utilities;", { from: undefined });
    for (const [, expected] of checks) expect(css).toContain(expected);

    const pick = (mode: "dark" | "light", key: string): RGB => (key === "white" ? [255, 255, 255] : resolveRgb(key, mode === "dark" ? darkRgb : lightRgb));
    const pairs: Array<["dark" | "light", string, string, number?]> = [
      ["dark", "--brand-rgb", "--surface-rgb"], ["dark", "--brand-rgb", "--surface-rgb", 0.1], ["dark", "--brand-rgb", "--surface-rgb", 0.15],
      ["dark", "--brand-600-rgb", "--surface-rgb"], ["dark", "--brand-600-rgb", "--surface-3-rgb"], ["dark", "--brand-600-rgb", "--sage-100-rgb"],
      ["dark", "--brand-500-rgb", "--surface-rgb"], ["dark", "--brand-500-rgb", "--sage-100-rgb"], ["dark", "--brand-400-rgb", "--surface-rgb"],
      ["dark", "--terra-600-rgb", "--surface-rgb"], ["dark", "--terra-600-rgb", "--terra-50-rgb"], ["dark", "--terra-600-rgb", "--terra-100-rgb"],
      ["dark", "--on-brand-rgb", "--brand-solid-rgb"], ["dark", "white", "--brand-solid-rgb"], ["dark", "--on-brand-rgb", "--brand-solid-hover-rgb"],
      ["dark", "white", "--terra-solid-rgb"], ["dark", "white", "--terra-solid-hover-rgb"],
      ["light", "--on-brand-rgb", "--brand-solid-rgb"], ["light", "white", "--brand-solid-rgb"],
      ["light", "white", "--terra-solid-rgb"], ["light", "white", "--terra-solid-hover-rgb"],
    ];
    for (const [mode, fgKey, bgKey, alpha] of pairs) {
      const fg = pick(mode, fgKey);
      const bg = alpha ? blend(fg, pick(mode, bgKey), alpha) : pick(mode, bgKey);
      expect(contrast(fg, bg), `${mode} ${fgKey} on ${bgKey}`).toBeGreaterThanOrEqual(4.5);
    }
  });
});

describe("resourceCache, fileCache, and notifications", () => {
  const scope = notificationScope("ws-1", "u-1");
  const payload: DesktopNotificationPayload = { id: "n-1", title: "Run finished", body: "Ready", link: "topics/t-1", workspaceId: "ws-1" };
  const setBg = (bg: boolean) => {
    Object.defineProperty(document, "visibilityState", { configurable: true, get: () => (bg ? "hidden" : "visible") });
    vi.spyOn(document, "hasFocus").mockReturnValue(!bg);
  };

  beforeEach(() => setBg(true));
  afterEach(() => {
    resetSharedReads();
    Reflect.deleteProperty(document, "visibilityState");
    delete (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop;
  });

  it("deduplicates resourceCache reads, aborts on last release, and caches file blobs across remounts & reloads", async () => {
    const load = vi.fn(async () => "value");
    const [a, b] = [readShared("k", load), readShared("k", load)];
    await expect(Promise.all([a.promise, b.promise])).resolves.toEqual(["value", "value"]);
    a.release(); b.release();
    expect(peekShared<string>("k")).toEqual({ value: "value" });
    const reused = readShared("k", load);
    await expect(reused.promise).resolves.toBe("value");
    expect(load).toHaveBeenCalledTimes(1);
    reused.release();
    invalidateShared("k");
    const again = readShared("k", load);
    await again.promise;
    expect(load).toHaveBeenCalledTimes(2);
    again.release();

    resetSharedReads();
    const fail = readShared("err", async () => { throw new Error("boom"); });
    await expect(fail.promise).rejects.toThrow("boom");
    fail.release();
    expect([peekShared("err"), sharedReadCount()]).toEqual([null, 0]);
    let sig: AbortSignal | undefined;
    const [s1, s2] = [readShared("abort", (s) => { sig = s; return new Promise<string>(() => {}); }), readShared("abort", () => new Promise<string>(() => {}))];
    s1.release(); await flush(); expect(sig?.aborted).toBe(false);
    s2.release(); await flush(); expect(sig?.aborted).toBe(true);

    const buckets = new Map<string, Map<string, Response>>();
    vi.stubGlobal("caches", {
      open: async (name: string) => {
        const map = buckets.get(name) ?? buckets.set(name, new Map()).get(name)!;
        return { put: async (r: Request, res: Response) => { map.set(r.url, res); }, match: async (r: Request) => map.get(r.url)?.clone(), keys: async () => [...map.keys()].map((u) => new Request(u)), delete: async (r: Request) => map.delete(r.url) };
      },
      delete: async (n: string) => buckets.delete(n), has: async (n: string) => buckets.has(n), keys: async () => [...buckets.keys()],
    });
    const urls = mockObjectUrl("blob:file-");
    const net = installFetchMock([["/files/", () => new Response("png", { headers: { "Content-Type": "image/png" } })]]);
    const Thumb = ({ fileId }: { fileId: string }) => createElement("img", { src: useAttachmentUrl(TEST_CONFIG, fileId).url ?? "loading", alt: "thumb" });
    const first = render(createElement(Thumb, { fileId: "f-remount" }));
    await waitFor(() => expect(screen.getByAltText("thumb")).toHaveAttribute("src", "blob:file-1"));
    first.unmount();
    render(createElement(Thumb, { fileId: "f-remount" }));
    await waitFor(() => expect(screen.getByAltText("thumb")).toHaveAttribute("src", "blob:file-1"));
    expect([net.calls.length, urls.createObjectURL.mock.calls.length]).toEqual([1, 1]);

    const retry = vi.fn<() => Promise<Blob>>().mockRejectedValueOnce(new Error("403")).mockResolvedValue(new Blob(["ok"], { type: "image/png" }));
    await expect(loadFileBlob(TEST_CONFIG, "f-retry", retry)).rejects.toThrow("403");
    expect((await loadFileBlob(TEST_CONFIG, "f-retry", retry)).size).toBe(2);
    const dedup = vi.fn(async () => new Blob(["png"], { type: "image/png" }));
    await Promise.all([loadFileBlob(TEST_CONFIG, "f-dedup", dedup), loadFileBlob(TEST_CONFIG, "f-dedup", dedup)]);
    await loadFileBlob({ ...TEST_CONFIG, workspaceId: "ws-2" }, "f-dedup", dedup);
    await vi.waitFor(() => expect((buckets.get("podgents-files-v1")?.size ?? 0) >= 1).toBe(true));
    vi.resetModules();
    expect((await (await import("@/lib/fileCache")).loadFileBlob(TEST_CONFIG, "f-dedup", dedup)).size).toBe(3);
    expect(dedup).toHaveBeenCalledTimes(2);
    await clearFileCache();
    expect(buckets.has("podgents-files-v1")).toBe(false);
    await fileObjectUrl(TEST_CONFIG, "f-dedup", dedup);
    expect(dedup).toHaveBeenCalledTimes(3);
  });

  it("decodes notification frames, maps semantic icons, and handles browser/desktop system notifications", async () => {
    const item = { sequence: 1, id: "n1", category: "run", type: "agent.run_failed", severity: "error", title: "Failed", body: "Topic", link: "topics/t1", created_at: "2026-11-17T12:00:00Z" };
    expect(toNotificationFrame({ event: "notification", id: "42", data: JSON.stringify(item) })).toMatchObject({ kind: "notification", item: { sequence: 42, title: "Failed" } });
    expect([
      toNotificationFrame({ event: "read", data: JSON.stringify({ ids: ["n1"], all: false, unread: 2 }) }),
      toNotificationFrame({ event: "stream.reset", data: JSON.stringify({ reason: "overflow", latest_sequence: 9 }) }),
      toNotificationFrame({ event: "heartbeat", data: JSON.stringify({ latest_sequence: 9 }) }),
      toNotificationFrame({ event: "notification", data: "{}" }), toNotificationFrame({ event: "read", data: "bad" }),
    ]).toEqual([
      { kind: "read", read: { ids: ["n1"], all: false, unread: 2 } }, { kind: "reset", reason: "overflow", latestSequence: 9 },
      { kind: "heartbeat", latestSequence: 9 }, null, null,
    ]);
    expect(SETTINGS_SECTIONS).toContain("notifications");
    expect([
      notificationIcon({ type: "agent.run_succeeded", category: "run" }), notificationIcon({ type: "agent.run_failed", category: "run" }),
      notificationIcon({ type: "ops.incident_completed", category: "ops", metadata: { state: "cancelled" } }),
      notificationIcon({ type: "agent.operation_decided", category: "agent", metadata: { decision: "approved" } }),
      notificationIcon({ type: "agent.operation_decided", category: "agent", metadata: { decision: "rejected" } }),
    ]).toEqual([CircleCheck, CircleX, Ban, ShieldCheck, ShieldX]);

    class FakeNotification {
      static permission: NotificationPermission = "granted";
      static requestPermission = vi.fn(async () => FakeNotification.permission);
      static instances: FakeNotification[] = [];
      static throwOnConstruct = false;
      onclick: (() => void) | null = null;
      close = vi.fn();
      constructor(readonly title: string, readonly options?: NotificationOptions) {
        if (FakeNotification.throwOnConstruct) throw new TypeError("Illegal constructor");
        FakeNotification.instances.push(this);
      }
    }
    vi.stubGlobal("Notification", FakeNotification);
    expect(systemNotificationCapability()).toEqual({ kind: "browser", permission: "granted" });
    expect([systemNotificationsEnabled(scope), isWindowInBackground()]).toEqual([true, true]);
    const onActivate = vi.fn();
    const focus = vi.spyOn(window, "focus").mockImplementation(() => undefined);
    showSystemNotification(scope, payload, onActivate);
    FakeNotification.instances[0]!.onclick?.();
    expect([focus.mock.calls.length, onActivate.mock.calls.length, FakeNotification.instances[0]!.close.mock.calls.length]).toEqual([1, 1, 1]);

    setBg(false);
    showSystemNotification(scope, payload, vi.fn());
    setSystemNotificationsForegroundEnabled(scope, true);
    showSystemNotification(scope, payload, vi.fn());
    setSystemNotificationsEnabled(scope, false);
    showSystemNotification(scope, payload, vi.fn());
    expect([systemNotificationsForegroundEnabled(scope), FakeNotification.instances.length]).toEqual([true, 2]);
    setSystemNotificationsEnabled(scope, true);
    FakeNotification.throwOnConstruct = true;
    expect(() => showSystemNotification(scope, payload, vi.fn())).not.toThrow();

    vi.stubGlobal("isSecureContext", false);
    expect(systemNotificationCapability()).toEqual({ kind: "insecure" });
    await expect(testSystemNotification({ title: "T", body: "B" })).resolves.toEqual({ ok: false, reason: "insecure" });
    vi.stubGlobal("isSecureContext", true);
    FakeNotification.throwOnConstruct = false;
    await expect(testSystemNotification({ title: "Hello", body: "World" })).resolves.toEqual({ ok: true });

    const opens: Array<(p: DesktopNotificationPayload) => void> = [];
    const show = vi.fn(async () => true);
    (window as Window & { podgentsDesktop?: unknown }).podgentsDesktop = {
      version: "0.1.2", platform: "darwin", checkForUpdates: async () => undefined,
      notifications: { show, onOpen: (h: (p: DesktopNotificationPayload) => void) => { opens.push(h); return () => { opens.length = 0; }; } },
    };
    const caps: SystemNotificationCapability[] = [{ kind: "unsupported" }, { kind: "insecure" }, { kind: "browser", permission: "default" }, { kind: "desktop" }];
    expect([caps.length, systemNotificationCapability()]).toEqual([4, { kind: "desktop" }]);
    await expect(requestSystemNotifications()).resolves.toEqual({ kind: "desktop" });
    showSystemNotification(scope, payload, vi.fn());
    const activated = vi.fn();
    const unsub = onSystemNotificationActivated(activated);
    opens[0]!(payload);
    unsub();
    expect([(show.mock.calls as unknown[][])[0]?.[0], activated.mock.calls[0]?.[0], opens.length]).toEqual([payload, payload, 0]);
  });
});

describe("permissions, navigation, docs, terminal, repos, models, icons, and domain helpers", () => {
  it("enforces role presets, nav & settings visibility, notices, terminal tickets, repos, and model helpers", async () => {
    const canWith = (pts: string[]) => (p: string) => pts.includes(p);
    const [memberPts, adminPts] = [presetPermissionPoints("member"), presetPermissionPoints("admin")];
    expect([memberPts.includes("collab.topic.message"), memberPts.includes("infra.machine.connect"), adminPts.includes("infra.cluster.create"), adminPts.includes("workspace.delete")]).toEqual([true, false, true, false]);
    expect([customRoleAllowed("workspace.delete"), customRoleAllowed("workspace.settings.update"), customRoleAllowed("workspace.role.manage"), customRoleAllowed("bad")]).toEqual([false, false, true, false]);
    expect([selectionState(new Set(["a", "b"]), ["a", "b"]), selectionState(new Set(["a"]), ["a", "b"]), selectionState(new Set(), ["a", "b"])]).toEqual([true, "mixed", false]);

    expect(visibleNav(canWith(memberPts)).map((i) => i.key)).toEqual(expect.arrayContaining(["topics", "apps", "infra", "stats", "settings"]));
    expect(visibleNav(canWith(["collab.topic.message"])).map((i) => i.key)).toEqual(["console", "topics", "agents", "settings"]);
    expect(visibleNav(() => false).map((i) => i.key)).not.toContain("topics");
    expect(visibleSettingsSections(canWith([]), { desktop: false })).toEqual(["preferences", "guides", "notifications", "credentials", "connections", "skills", "fields"]);
    expect(visibleSettingsSections(canWith(["workspace.member.invite", "workspace.role.manage", "workspace.repo.read"]), { desktop: false })).toEqual(expect.arrayContaining(["members", "roles", "repositories"]));
    expect([
      visibleSettingsSections(canWith(["workspace.settings.update"]), { desktop: false }).includes("workspace"),
      visibleSettingsSections(canWith(adminPts), { desktop: false }).includes("audit"),
      visibleSettingsSections(canWith(memberPts), { desktop: false }).includes("audit"),
      visibleSettingsSections(canWith([]), { desktop: true }).includes("desktop"),
    ]).toEqual([true, true, false, true]);

    const notice = findDoc("third-party-notices");
    expect([notice.body.en.includes("Copyright (c) 2026 Earendil Inc. (Pi)"), notice.body.en.startsWith("# ")]).toEqual([true, false]);
    expect([
      shellWebSocketUrl({ baseUrl: "https://ctrl.example.test", workspaceId: "ws" }, "/api/v1/shell/web", "t 1"),
      shellWebSocketUrl({ baseUrl: "http://127.0.0.1:8080", workspaceId: "ws" }, "/api/v1/shell/web", "abc"),
      parseRoute("#/settings/repositories"),
    ]).toEqual(["wss://ctrl.example.test/api/v1/shell/web?ticket=t%201", "ws://127.0.0.1:8080/api/v1/shell/web?ticket=abc", { name: "settings", section: "repositories" }]);

    const net = installFetchMock([
      ["/shell/tickets", { ticket: "ticket-1", websocket_path: "/api/v1/shell/web" }],
      ["/repos", [{ id: "r1", url: "https://github.com/podgents/podgents", name: "podgents", default_branch: "main", worktree_count: 2, caches: [], machine_count: 1, created_at: "2026-11-10T00:00:00Z", updated_at: "2026-11-10T00:00:00Z" }]],
    ]);
    expect((await createShellTicket({ baseUrl: "https://ctrl.example.test", workspaceId: "ws-1", token: "tok" }, "machine/m1", 100, 30)).ticket).toBe("ticket-1");
    expect(net.calls[0]).toMatchObject({ url: "https://ctrl.example.test/api/v1/workspaces/ws-1/shell/tickets", body: { target: "machine/m1", cols: 100, rows: 30 } });
    expect((await listRepositories({ baseUrl: "", workspaceId: "w1", token: "t" }, "w1"))[0]).toMatchObject({ name: "podgents", worktree_count: 2 });

    const overrides = [{ user_id: "u-1", token_limit: 500 }];
    expect([memberLimit("per_member", 1000, overrides, "u-1"), memberLimit("per_member", 1000, overrides, "u-2"), memberLimit("shared", 1000, overrides, "u-1"), limitReached(999999, 0), limitShare(999999, 0), limitReached(1000, 1000), limitShare(1500, 1000), limitShare(250, 1000), tokenDigits("1,000,000 tokens")]).toEqual([500, 1000, 0, false, 0, true, 1, 0.25, "1000000"]);

    const merged = mergeDiscoveredModels(
      [{ id: "gpt-5", reasoning: false, vision: false, context_window: 200000 }, { id: "" }],
      [{ id: "gpt-5", name: "GPT-5", reasoning: true, vision: true, context_window: 400000, max_tokens: 128000, thinking_levels: ["low"] }, { id: "claude-sonnet-4-5", name: "Claude", reasoning: true, vision: true, context_window: 200000, thinking_levels: ["low", "max"] }],
    );
    expect(merged.added).toBe(1);
    expect(merged.models[0]).toMatchObject({ id: "gpt-5", name: "GPT-5", reasoning: false, context_window: 200000, max_tokens: 128000, thinking_levels: undefined });
    expect(mergeDiscoveredModels(Array.from({ length: 63 }, (_, i) => ({ id: `m-${i}` })), [{ id: "n1" }, { id: "n2" }]).models).toHaveLength(64);
    expect(mergeDiscoveredModels([{ id: "manual", reasoning: true }], [])).toEqual({ added: 0, models: [{ id: "manual", reasoning: true }] });
  });

  it("validates runtime SVG icons, cluster node counts, baseline route, health draft, trigger popover, and skill groups", () => {
    const runtimeDir = resolve(process.cwd(), "public/runtimes") + "/";
    expect(existsSync(`${runtimeDir}runtime.svg`)).toBe(true);
    for (const tool of AGENT_TOOLS) {
      const asset = RUNTIME_LOGOS[tool]!;
      const filePath = `${runtimeDir}${asset.replace("/runtimes/", "")}`;
      expect(existsSync(filePath), tool).toBe(true);
      if (asset.endsWith(".svg")) {
        const src = readFileSync(filePath, "utf8");
        const doc = new DOMParser().parseFromString(src, "image/svg+xml");
        expect([doc.querySelector("parsererror"), doc.documentElement.getAttribute("xmlns"), /(fill|stroke)="currentColor"/.test(src)]).toEqual([null, "http://www.w3.org/2000/svg", MONOCHROME_LOGOS.has(tool)]);
      }
    }
    const baseCl = (o: Partial<Cluster>): Cluster => ({ id: "c1", name: "k3s", origin: "created", state: "ready", node_count: 3, ready_node_count: 3, version: 1, created_at: "2026-11-01T00:00:00Z", updated_at: "2026-11-01T00:00:00Z", ...o });
    expect([
      nodeCountsCurrent(baseCl({ connectivity: { state: "reachable" } })), nodeCountsCurrent(baseCl({ connectivity: { state: "unreachable" } })),
      nodeCountsCurrent(baseCl({ connectivity: { state: "stale" } })), nodeCountsCurrent(baseCl({ connectivity: { state: "reachable", category: "cluster_fault" } })),
      nodeCountsCurrent(baseCl({ connectivity: { state: "reachable", category: "health_unknown" } })),
    ]).toEqual([true, false, false, false, true]);
    vi.stubEnv("DEV", true); expect(parseRoute("#/__baseline")).toEqual({ name: "baseline" });
    vi.stubEnv("DEV", false); expect(parseRoute("#/__baseline").name).toBe("not-found");
    const savedHttp = { type: "http" as const, path: "/readyz", port: 9091 };
    expect(healthDraftToConfig({ ...healthDraftFromConfig(savedHttp), path: "/healthz" }, savedHttp)).toMatchObject({ type: "http", path: "/healthz", port: 9091 });
    expect(healthDraftToConfig({ type: "http", path: "/readyz", port: "5432", command: "" }, { type: "tcp", port: 5432 })).not.toHaveProperty("port");
    for (const [groupScoped, expectEvent] of [[false, false], [true, true]] as const) {
      const pop = renderApp(createElement(TriggerPopover, { trigger: { kind: "manual" }, groupScoped, onChange: () => undefined }), { locale: "zh-CN", withSession: false });
      fireEvent.click(screen.getByRole("button", { name: /手动触发/ }));
      expect(Boolean(screen.queryByRole("button", { name: "事件" }))).toBe(expectEvent);
      pop.unmount();
    }

    expect([
      skillPackageOf("/home/u/.agents/skills/feishu-cli/documents"), skillPackageOf("/home/u/.agents/skills/plugin/feishu-cli/documents"),
      skillPackageOf("C:\\Users\\u\\.agents\\skills\\feishu-cli\\documents"), skillPackageOf("/home/u/.pi/agent/skills/review"),
      skillPackageOf("skills/feishu-cli/documents/SKILL.md"),
      catalogSkillGroup({ id: "s1", name: "docs", content: "", version: 1, source: "runtime", origin: { path: "/home/u/.agents/skills/feishu-cli/docs" } } as Skill),
      catalogSkillGroup({ id: "s2", name: "review", content: "", version: 1, source: "manual" } as Skill),
    ]).toEqual(["feishu-cli", "feishu-cli", "feishu-cli", "", "feishu-cli", "feishu-cli", ""]);
    const groups = groupSkills(["/skills/solo", "/skills/feishu-cli/a", "/skills/other/b", "/skills/feishu-cli/c"], skillPackageOf);
    expect([groups.map((g) => g.key), groups[1]?.items]).toEqual([["", "feishu-cli", "other"], ["/skills/feishu-cli/a", "/skills/feishu-cli/c"]]);
  });
});
