import { describe, expect, it } from "vitest";

import { Ban, CircleCheck, CircleX, ShieldCheck, ShieldX } from "lucide-react";

import { translate } from "@/lib/i18n";
import { notificationIcon } from "@/lib/notificationMeta";
import { SETTINGS_SECTIONS } from "@/lib/router";
import { toNotificationFrame } from "@/lib/notifications";

describe("站内信流", () => {
  it("把新通知帧的 id 当作游标", () => {
    const frame = toNotificationFrame({
      event: "notification",
      id: "42",
      data: JSON.stringify({
        sequence: 1,
        id: "n-1",
        category: "run",
        type: "agent.run_failed",
        severity: "error",
        title: "Forge 运行失败",
        body: "发布话题",
        link: "topics/t-1",
        created_at: "2026-11-17T12:00:00Z",
      }),
    });
    expect(frame?.kind).toBe("notification");
    if (frame?.kind !== "notification") return;
    expect(frame.item.sequence).toBe(42);
    expect(frame.item.title).toBe("Forge 运行失败");
  });

  it("同步已读状态和重置信号", () => {
    const read = toNotificationFrame({
      event: "read",
      data: JSON.stringify({ ids: ["n-1"], all: false, unread: 2 }),
    });
    expect(read).toEqual({ kind: "read", read: { ids: ["n-1"], all: false, unread: 2 } });

    const reset = toNotificationFrame({
      event: "stream.reset",
      data: JSON.stringify({ reason: "subscriber_overflow", latest_sequence: 9 }),
    });
    expect(reset).toEqual({ kind: "reset", reason: "subscriber_overflow", latestSequence: 9 });

    const heartbeat = toNotificationFrame({
      event: "heartbeat",
      data: JSON.stringify({ latest_sequence: 9 }),
    });
    expect(heartbeat).toEqual({ kind: "heartbeat", latestSequence: 9 });
  });

  it("忽略未知或缺失字段的帧", () => {
    expect(toNotificationFrame({ event: "notification", data: "{}" })).toBeNull();
    expect(toNotificationFrame({ event: "other", data: "{}" })).toBeNull();
    expect(toNotificationFrame({ event: "read", data: "not-json" })).toBeNull();
  });
});

describe("通知设置入口", () => {
  it("在设置里提供个人通知开关", () => {
    expect(SETTINGS_SECTIONS).toContain("notifications");
    expect(translate("zh-CN", "settings.nav.notifications")).toBe("通知");
    expect(translate("en", "settings.nav.notifications")).toBe("Notifications");
    expect(translate("en", "notifications.emptyUnread")).toBeTruthy();
  });
});

describe("通知图标", () => {
  it("运行完成用完成图标，运行失败用失败图标", () => {
    expect(notificationIcon({ type: "agent.run_succeeded", category: "run" })).toBe(CircleCheck);
    expect(notificationIcon({ type: "agent.run_failed", category: "run" })).toBe(CircleX);
  });

  it("取消的处置结果使用取消图标", () => {
    expect(
      notificationIcon({ type: "ops.incident_completed", category: "ops", metadata: { state: "cancelled" } }),
    ).toBe(Ban);
  });

  it("提权结果跟随决定使用通过或拒绝图标", () => {
    expect(
      notificationIcon({ type: "agent.operation_decided", category: "agent", metadata: { decision: "approved" } }),
    ).toBe(ShieldCheck);
    expect(
      notificationIcon({ type: "agent.operation_decided", category: "agent", metadata: { decision: "rejected" } }),
    ).toBe(ShieldX);
  });
});
