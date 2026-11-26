import { describe, expect, it } from "vitest";

import { isAtLeast, isBelow, machineVersionBadge } from "@/components/infra/DaemonUpdate";
import { translate } from "@/lib/i18n";
import type { Machine } from "@/lib/catalog";

/**
 * Version badge decision rules.
 *
 * Incomparable versions (local builds) are neither shown as up to date nor blocked from explicit pushes.
 * Failure and rollback states take precedence over version comparison, so a just-rolled-back machine is not shown as up to date.
 */

const t = (key: string, params?: Record<string, string | number>) => translate("zh-CN", key, params);

function machine(overrides: Partial<Machine> = {}): Machine {
  return {
    id: "m1",
    name: "node-1",
    os: "linux",
    arch: "amd64",
    daemon_version: "0.4.2",
    daemon_state: "online",
    tools: [],
    runtime_skills: [],
    registrations: [{ workspace_id: "w1", state: "active" }],
    created_at: "2026-11-06T00:00:00Z",
    version: 1,
    update_capabilities: ["update-v1"],
    update_policy: "auto",
    update_state: "idle",
    update_attempts: 0,
    update_deferred_seconds: 0,
    ...overrides,
  };
}

describe("Daemon 版本徽章", () => {
  it("版本比较只对 x.y.z 生效", () => {
    expect(isBelow("0.4.2", "0.4.3")).toBe(true);
    expect(isBelow("0.4.3", "0.4.3")).toBe(false);
    expect(isBelow("dev", "0.4.3")).toBe(false);
    expect(isBelow(undefined, "0.4.3")).toBe(false);
    expect(isAtLeast("0.4.3", "0.4.2")).toBe(true);
    // Incomparable versions do not trigger a below-threshold decision: no evidence means neither block nor claim eligible.
    expect(isAtLeast("dev", "0.4.2")).toBe(true);
  });

  it("支持产品版本加修订号，落后一个修订号也算可更新", () => {
    expect(isBelow("0.1.2", "0.1.2.6")).toBe(true);
    expect(isBelow("0.1.2.5", "0.1.2.6")).toBe(true);
    expect(isBelow("0.1.2.6", "0.1.2")).toBe(false);
    expect(isBelow("0.1.2.0", "0.1.2")).toBe(false);
    expect(isAtLeast("0.1.2.6", "0.1.2")).toBe(true);
    expect(machineVersionBadge(machine({ daemon_version: "0.1.2.5" }), "0.1.2.6", t).tone).toBe("info");
    expect(machineVersionBadge(machine({ daemon_version: "0.1.2.6" }), "0.1.2.6", t).label).toBe(
      t("infra.machine.update.latest"),
    );
  });

  it("落后于目标显示可更新，等于目标显示已最新", () => {
    expect(machineVersionBadge(machine(), "0.4.3", t).label).toContain("0.4.3");
    expect(machineVersionBadge(machine({ daemon_version: "0.4.3" }), "0.4.3", t).label).toBe(
      t("infra.machine.update.latest"),
    );
  });

  it("目标版本未知时不冒充已最新", () => {
    expect(machineVersionBadge(machine(), undefined, t).label).toBe(t("infra.machine.update.unreachable"));
    expect(machineVersionBadge(machine(), "dev", t).label).toBe(t("infra.machine.update.unreachable"));
  });

  it("本地构建不冒充已最新", () => {
    const badge = machineVersionBadge(machine({ daemon_version: "a391377" }), "0.4.3", t);
    expect(badge.label).toBe(t("infra.machine.update.localBuild"));
  });

  it("未迁移安装提示一次性迁移，而不是反复显示可更新", () => {
    const badge = machineVersionBadge(machine({ update_capabilities: [] }), "0.4.3", t);
    expect(badge.label).toBe(t("infra.machine.update.needMigration"));
  });

  it("失败与回退优先于版本比较", () => {
    const failed = machineVersionBadge(
      machine({ update_state: "failed", update_error_code: "update_checksum_mismatch" }),
      "0.4.3",
      t,
    );
    expect(failed.tone).toBe("err");
    expect(failed.label).toBe(t("infra.machine.update.failed"));
    expect(failed.detail).toBe(t("infra.machine.update.error.update_checksum_mismatch"));

    const rolledBack = machineVersionBadge(
      machine({ update_state: "rolled_back", update_target_version: "0.4.3", daemon_version: "0.4.2" }),
      "0.4.3",
      t,
    );
    expect(rolledBack.tone).toBe("err");
    expect(rolledBack.label).toContain("0.4.3");
  });

  it("进行中与推迟各有独立状态，不和失败混在一起", () => {
    expect(machineVersionBadge(machine({ update_state: "downloading" }), "0.4.3", t).tone).toBe("info");
    expect(machineVersionBadge(machine({ update_state: "deferred" }), "0.4.3", t).tone).toBe("warn");
    expect(machineVersionBadge(machine({ update_state: "awaiting_approval" }), "0.4.3", t).tone).toBe("info");
  });
});

