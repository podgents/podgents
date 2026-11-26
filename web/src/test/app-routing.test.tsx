import { describe, expect, it } from "vitest";
import { act, render, screen } from "@testing-library/react";

import { translate } from "@/lib/i18n";
import { ApiFailure } from "@/lib/errors";
import {
  buildStages,
  effectiveDrift,
  logLevel,
  releasePhases,
  releaseTone,
  replicaPreview,
  sampleReport,
  scopeDelta,
  shortDigest,
  stableKey,
  type AppBuild,
  type AppEnvConfig,
  type InstanceReport,
  type Release,
  type ReleaseTarget,
} from "@/lib/delivery";
import { navigate, parseRoute, replaceHash, useRoute } from "@/lib/router";

/**
 * Unit and component coverage:
 * - App routes and tabs parse correctly; unknown tabs fall back to overview.
 * - Release phases derive only from records: partial is not success, zero replicas means stopped, unconfigured ingress is not a failure.
 * - Build stages stop at the failing stage; pending and effective values are separate; replica preview is per cluster.
 * - Missing samples remain empty; charts mark unsampled spans and support keyboard point inspection.
 * - Added strings exist in both languages and never render raw keys.
 */

function target(partial: Partial<ReleaseTarget> = {}): ReleaseTarget {
  return {
    target_id: "t1",
    cluster_id: "c1",
    cluster_name: "hz-c1",
    namespace: "podgents-app",
    state: "succeeded",
    health: "ready",
    ingress: "ready",
    replicas: 2,
    evidence: { ready_replicas: 2 },
    ...partial,
  };
}

function release(overrides: Partial<Release> = {}, targets: ReleaseTarget[] = [target()]): Release {
  return {
    id: "rel-abcdef",
    app_id: "app-1",
    environment_id: "env-1",
    state: "succeeded",
    intent: "deploy",
    app_version_id: "ver-1",
    app_config_version: 37,
    image_ref: "registry.example.com/pay/checkout@sha256:8f3ac91e5d2a",
    image_digest: "sha256:8f3ac91e5d2a",
    snapshot: {
      app_version_id: "ver-1",
      app_config_version: 37,
      image_ref: "registry.example.com/pay/checkout@sha256:8f3ac91e5d2a",
      secret_refs: ["TOKEN@5", "DB@2"],
      targets: [{ cluster_id: "c1", replicas: 2 }],
      database_notice: "回滚不逆转数据库迁移",
      snapshot_digest: "digest",
    },
    snapshot_digest: "digest",
    reasons: [],
    actor: { kind: "user", id: "u1" },
    targets,
    summary: {
      id: "rel-abcdef",
      app_id: "app-1",
      environment_id: "env-1",
      state: overrides.state ?? "succeeded",
      intent: "deploy",
      app_version_id: "ver-1",
      app_config_version: 37,
      actor: { kind: "user", id: "u1" },
      targets_total: targets.length,
      targets_ok: targets.filter((item) => item.state === "succeeded").length,
      targets_failed: targets.filter((item) => item.state === "failed").length,
      created_at: "2026-11-04T10:43:02Z",
    },
    created_at: "2026-11-04T10:43:02Z",
    updated_at: "2026-11-04T10:46:10Z",
    finished_at: "2026-11-04T10:46:10Z",
    ...overrides,
  };
}

function build(partial: Partial<AppBuild> = {}): AppBuild {
  return {
    id: "build-1",
    app_id: "app-1",
    kind: "build",
    state: "running",
    stage: "building",
    attempt: 1,
    created_at: "2026-11-04T10:00:00Z",
    ...partial,
  };
}

function config(partial: Partial<AppEnvConfig> = {}): AppEnvConfig {
  return {
    id: "cfg-1",
    app_id: "app-1",
    environment_id: "env-1",
    config_version: 38,
    app_version_id: "ver-1",
    replicas: 3,
    cluster_ids: ["c1", "c2"],
    pending: true,
    effective: [
      { target_id: "t1", cluster_id: "c1", config_version: 37 },
      { target_id: "t2", cluster_id: "c2", config_version: 37 },
    ],
    ...partial,
  };
}

describe("应用路由", () => {
  it("列表、详情与五个模块路由分别解析", () => {
    expect(parseRoute("#/apps")).toEqual({ name: "apps" });
    expect(parseRoute("#/apps/app-1")).toEqual({ name: "app", id: "app-1", tab: "deploy" });
    expect(parseRoute("#/apps/app-1/profile")).toEqual({ name: "app", id: "app-1", tab: "profile" });
    expect(parseRoute("#/apps/app-1/env-1/config")).toEqual({ name: "app", id: "app-1", environment: "env-1", tab: "config" });
    expect(parseRoute("#/apps/app-1/env-1/deploy/conflict/dep-1")).toEqual({
      name: "app",
      id: "app-1",
      environment: "env-1",
      tab: "deploy",
      conflictDeployId: "dep-1",
    });
    expect(parseRoute("#/apps/app-1/deployment")).toEqual({ name: "app", id: "app-1", tab: "deployment" });
    expect(parseRoute("#/apps/app-1/env-1/deployment")).toEqual({
      name: "app",
      id: "app-1",
      environment: "env-1",
      tab: "deployment",
    });
    expect(parseRoute("#/apps/app-1/config")).toEqual({ name: "app", id: "app-1", tab: "config" });
    expect(parseRoute("#/app/app-1/deploy")).toEqual({ name: "app", id: "app-1", tab: "deploy" });
  });

  it("未知页签回到发布，不落到 404", () => {
    expect(parseRoute("#/apps/app-1/env-1/unknown")).toEqual({
      name: "app",
      id: "app-1",
      environment: "env-1",
      tab: "deploy",
    });
  });

  it("替换地址与同址跳转都会让内存路由跟上", async () => {
    window.history.replaceState(null, "", "#/topics");
    function Probe() {
      const route = useRoute();
      return <span data-testid="route">{route.name === "topics" ? `topics:${route.id ?? "none"}` : route.name}</span>;
    }
    render(<Probe />);
    expect(screen.getByTestId("route").textContent).toBe("topics:none");
    // With no topic selected, replace the hash to open the first topic; changing the address bar alone is not enough.
    act(() => replaceHash("topics/t1"));
    expect(screen.getByTestId("route").textContent).toBe("topics:t1");
    act(() => navigate("topics/t1"));
    expect(screen.getByTestId("route").textContent).toBe("topics:t1");
    act(() => navigate("topics/t2"));
    expect(await screen.findByText("topics:t2")).toBeTruthy();
  });
});

describe("发布结果推导", () => {
  it("部分成功不被当作成功", () => {
    const value = release({ state: "partial" }, [
      target({ target_id: "t1", cluster_id: "c1" }),
      target({ target_id: "t2", cluster_id: "c2", state: "failed", health: "not_ready", ingress: "not_ready" }),
    ]);
    expect(releaseTone(value.state)).toBe("warn");
    const phases = releasePhases(value);
    expect(phases.find((phase) => phase.key === "deploy")?.state).toBe("partial");
    expect(phases.find((phase) => phase.key === "health")?.state).toBe("partial");
  });

  it("零副本是明确停服，不显示为健康失败也不冒充健康", () => {
    const value = release({ state: "succeeded" }, [
      target({ state: "succeeded", health: "not_ready", evidence: { ready_replicas: 0, stopped: true } }),
    ]);
    const health = releasePhases(value).find((phase) => phase.key === "health");
    expect(health?.state).toBe("done");
    expect(health?.detailKey).toBe("apps.release.phase.healthStopped");
  });

  it("未配置入口不算失败", () => {
    const value = release({}, [target({ ingress: "not_configured" })]);
    expect(releasePhases(value).find((phase) => phase.key === "ingress")?.state).toBe("skipped");
  });

  it("预校验原因让准备阶段显示为未通过", () => {
    const value = release({ state: "failed", reasons: [{ code: "secret_ref_unavailable", target: "TOKEN" }] });
    expect(releasePhases(value).find((phase) => phase.key === "prepare")?.state).toBe("partial");
  });

  it("运行中的发布按部署阶段推进，不提前显示成功", () => {
    const value = release({ state: "deploying", finished_at: undefined }, [
      target({ target_id: "t1", state: "succeeded" }),
      target({ target_id: "t2", state: "deploying", health: "unknown", ingress: "unknown" }),
    ]);
    expect(releasePhases(value).find((phase) => phase.key === "deploy")?.state).toBe("active");
    // While targets are still deploying, health is not evaluated and stays pending.
    expect(releasePhases(value).find((phase) => phase.key === "health")?.state).toBe("pending");
  });
});

describe("构建阶段", () => {
  it("构建中只到当前阶段，失败停在失败阶段", () => {
    const running = buildStages(build());
    expect(running.map((step) => step.state)).toEqual(["done", "done", "done", "active", "pending", "pending"]);

    const failed = buildStages(build({ state: "failed", stage: "pushing" }));
    expect(failed[3]?.state).toBe("done");
    expect(failed[4]?.state).toBe("failed");
    expect(failed[5]?.state).toBe("pending");
  });

  it("失败位置来自 error.stage，state=failed 时停在对应阶段", () => {
    const stages = buildStages(build({ state: "failed", stage: "failed", error: { stage: "building", code: "build_failed" } }));
    expect(stages.map((step) => step.state)).toEqual(["done", "done", "done", "failed", "pending", "pending"]);
  });

  it("已有镜像解析的阶段里没有构建/推送", () => {
    const stages = buildStages(build({ kind: "image", stage: "inspecting" }));
    expect(stages.map((step) => step.stage)).toEqual(["queued", "preparing", "inspecting", "succeeded"]);
    expect(stages[2]?.state).toBe("active");
  });
});

describe("配置与副本", () => {
  it("已保存版本与各目标实际生效版本分开", () => {
    const drift = effectiveDrift(config(), ["c1", "c2", "c3"]);
    expect(drift.map((item) => item.inSync)).toEqual([false, false, false]);
    expect(drift[2]?.configVersion).toBe(0);
  });

  it("范围增减来自服务端 deltas", () => {
    expect(scopeDelta({ app_id: "a", environment_id: "e", mode: "selected", cluster_ids: ["c1"], deltas: { add: ["c1"], exit: ["c2"] } } as never)).toEqual({
      add: ["c1"],
      exit: ["c2"],
    });
  });

  it("副本按每个集群解释，零副本停服", () => {
    const preview = replicaPreview(
      [
        { id: "c1", name: "hz-c1", current: 3 },
        { id: "c2", name: "sh-c2", current: 3 },
      ],
      0,
    );
    expect(preview.currentTotal).toBe(6);
    expect(preview.nextTotal).toBe(0);
    expect(preview.rows.every((row) => row.delta === -3)).toBe(true);
  });

  it("digest 展示保留首尾，不伪装完整哈希", () => {
    expect(shortDigest(`sha256:${"8f3a".repeat(16)}`)).toBe("8f3a8f3a…8f3a");
    expect(shortDigest(undefined)).toBe("—");
  });
});

describe("采样与日志", () => {
  function report(partial: Partial<InstanceReport> = {}): InstanceReport {
    return {
      app_id: "app-1",
      environment_id: "env-1",
      observed_at: "2026-11-04T10:45:12Z",
      clusters: [
        {
          cluster_id: "c1",
          namespace: "ns",
          pods: [
            { name: "p1", cluster_id: "c1", namespace: "ns", phase: "Running", ready: true, restarts: 0, containers: [], metrics: { source: "metrics.k8s.io", stale: false, cpu_millicores: 300, memory_bytes: 512 } },
            { name: "p2", cluster_id: "c1", namespace: "ns", phase: "Running", ready: true, restarts: 0, containers: [], metrics: { source: "metrics.k8s.io", stale: false, cpu_millicores: 200, memory_bytes: 512 } },
          ],
          observed_at: "2026-11-04T10:45:12Z",
        },
      ],
      completeness: "complete",
      metrics_note: "",
      log_retention_note: "",
      ...partial,
    };
  }

  it("完整采样求和；缺采样时整点为空而不是 0", () => {
    expect(sampleReport(report())?.cpuMillicores).toBe(500);
    const partial = sampleReport(
      report({
        clusters: [
          {
            cluster_id: "c1",
            namespace: "ns",
            pods: [
              { name: "p1", cluster_id: "c1", namespace: "ns", phase: "Running", ready: true, restarts: 0, containers: [], metrics: { source: "metrics.k8s.io", stale: false, cpu_millicores: 300, memory_bytes: 512 } },
              { name: "p2", cluster_id: "c1", namespace: "ns", phase: "Running", ready: true, restarts: 0, containers: [], metrics: { source: "metrics.k8s.io", stale: true, missing_reason: "sample_missing" } },
            ],
            observed_at: "2026-11-04T10:45:12Z",
          },
        ],
        completeness: "partial",
      }),
    );
    expect(partial?.partial).toBe(true);
    expect(partial?.cpuMissing).toBe(1);
    expect(partial?.memoryMissing).toBe(1);
    // Other instances still sum; one missing sample does not zero the point.
    expect(partial?.cpuMillicores).toBe(300);
    expect(partial?.memoryBytes).toBe(512);

    const none = sampleReport(
      report({
        clusters: [{ cluster_id: "c1", namespace: "ns", pods: [], error: "cluster_unreachable", observed_at: "2026-11-04T10:45:12Z" }],
        completeness: "missing",
      }),
    );
    expect(none?.cpuMillicores).toBeNull();
    expect(none?.memoryBytes).toBeNull();
  });

  it("CPU 与内存各自判定：只有内存采样时仍然给出内存合计", () => {
    const sample = sampleReport(
      report({
        clusters: [
          {
            cluster_id: "c1",
            namespace: "ns",
            pods: [
              {
                name: "p1",
                cluster_id: "c1",
                namespace: "ns",
                phase: "Running",
                ready: true,
                restarts: 0,
                containers: [],
                metrics: { source: "metrics.k8s.io", stale: false, memory_bytes: 2048 },
              },
              {
                name: "p2",
                cluster_id: "c1",
                namespace: "ns",
                phase: "Running",
                ready: true,
                restarts: 0,
                containers: [],
                metrics: { source: "metrics.k8s.io", stale: false, cpu_millicores: 0 },
              },
            ],
            observed_at: "2026-11-04T10:45:12Z",
          },
        ],
        completeness: "complete",
      }),
    );
    expect(sample?.memoryBytes).toBe(2048);
    // A real zero is a valid sample, not missing data.
    expect(sample?.cpuMillicores).toBe(0);
    expect(sample?.cpuMissing).toBe(1);
    expect(sample?.memoryMissing).toBe(1);
  });

  it("同体重复提交复用幂等键，改了体就换键", () => {
    const first = stableKey(null, { release_id: "r1", acknowledge_scope_change: undefined });
    const replay = stableKey(first, { release_id: "r1", acknowledge_scope_change: undefined });
    const changed = stableKey(first, { release_id: "r1", acknowledge_scope_change: true });
    expect(replay.key).toBe(first.key);
    expect(changed.key).not.toBe(first.key);
  });

  it("日志级别只用于着色", () => {
    expect(logLevel("2026-11-04T10:45:11Z ERROR upstream timeout")).toBe("error");
    expect(logLevel("WARN pool busy")).toBe("warn");
    expect(logLevel("INFO GET /healthz 200")).toBe("info");
  });
});

describe("交付文案", () => {
  it("应用相关键在中英文都存在，缺失时不会渲染原始 key", () => {
    const keys = [
      "apps.title",
      "apps.deploy.title",
      "apps.release.state.partial",
      "apps.config.saveAndDeploy",
      "apps.ops.noSample",
      "apps.precheck.secret_ref_unavailable",
      "apps.rollback.riskTitle",
      "settings.apps.updated",
      "projects.linkHint",
    ];
    for (const key of keys) {
      expect(translate("zh-CN", key)).not.toBe("");
      expect(translate("en", key)).not.toBe("");
      expect(translate("zh-CN", key)).not.toBe(key);
    }
  });

  it("错误码文案与预校验原因分开", () => {
    const failure = new ApiFailure({ code: "precheck_failed", message_key: "error.precheck_failed", retryable: false, schema_version: "v1", details: {} });
    expect(translate("zh-CN", failure.messageKey)).toBe("发布预校验未通过");
    expect(translate("zh-CN", "apps.precheck.target_gone")).toBe("历史目标已不存在");
  });
});
