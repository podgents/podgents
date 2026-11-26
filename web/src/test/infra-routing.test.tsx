import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { OperationProgress, formatCountdown, formatBytes, formatMillicores } from "@/components/infra/shared";
import { InfraError } from "@/components/infra/shared";
import { I18nProvider, translate } from "@/lib/i18n";
import { ApiFailure } from "@/lib/errors";
import { isOperationTerminal, type ClusterOperation } from "@/lib/infra";
import { parseRoute } from "@/lib/router";

/**
 * Infrastructure unit and component coverage:
 * - Routes support four infrastructure views; unknown views fall back to machines.
 * - Terminal-state checks and countdowns use server data only; the client never fabricates progress.
 * - The progress component shows real stages/steps, retries failures, and shows waiting-for-machine only while queued.
 * - Infra errors map stable reasons to readable text while preserving error codes.
 */

function wrap(node: React.ReactNode) {
  return (
    <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
      {node}
    </I18nProvider>
  );
}

function operation(partial: Partial<ClusterOperation> = {}): ClusterOperation {
  return {
    id: "op-1",
    kind: "cluster.precheck",
    state: "running",
    progress: 40,
    attempt: 1,
    steps: [],
    ...partial,
  };
}

describe("基础设施路由", () => {
  it("三个视图分别解析，未知视图回落到机器", () => {
    expect(parseRoute("#/infra")).toEqual({ name: "infra", tab: "machines" });
    expect(parseRoute("#/infra/clusters")).toEqual({ name: "infra", tab: "clusters" });
    expect(parseRoute("#/infra/environments")).toEqual({ name: "infra", tab: "environments" });
    expect(parseRoute("#/infra/nodes")).toEqual({ name: "infra", tab: "machines" });
    expect(parseRoute("#/infra/unknown")).toEqual({ name: "infra", tab: "machines" });
  });

  it("详情地址保留对象标识，刷新后仍落在同一对象", () => {
    expect(parseRoute("#/infra/machines/m1")).toEqual({ name: "infra", tab: "machines", id: "m1" });
    expect(parseRoute("#/infra/clusters/c1")).toEqual({ name: "infra", tab: "clusters", id: "c1" });
    expect(parseRoute("#/infra/environments/e1")).toEqual({ name: "infra", tab: "environments", id: "e1" });
  });
});

describe("操作终态与展示格式", () => {
  it("只有服务端终态才停止跟踪", () => {
    expect(isOperationTerminal("queued")).toBe(false);
    expect(isOperationTerminal("running")).toBe(false);
    expect(isOperationTerminal("succeeded")).toBe(true);
    expect(isOperationTerminal("failed")).toBe(true);
    expect(isOperationTerminal("blocked")).toBe(true);
    expect(isOperationTerminal("unknown")).toBe(true);
  });

  it("倒计时由 expires_at 推导，到点归零", () => {
    const now = new Date("2026-11-04T10:00:00Z").getTime();
    expect(formatCountdown("2026-11-04T10:14:52Z", now)).toBe("14:52");
    expect(formatCountdown("2026-11-04T10:00:00Z", now)).toBe("00:00");
    expect(formatCountdown("2026-11-04T09:59:00Z", now)).toBe("00:00");
  });

  it("资源数值缺失显示占位符，不冒充 0", () => {
    expect(formatBytes(null)).toBe("—");
    expect(formatMillicores(null)).toBe("—");
    expect(formatBytes(1024 * 1024)).toBe("1.0 MiB");
    expect(formatMillicores(1500)).toBe("1.50");
  });
});

describe("操作进度", () => {
  it("运行中显示服务端百分比与步骤，排队步骤显示等待机器", () => {
    render(
      wrap(
        <OperationProgress
          operation={operation({
            state: "queued",
            progress: 0,
            steps: [{ id: "s1", name: "precheck_machine", seq: 1, state: "queued", attempt: 1 }],
          })}
        />,
      ),
    );
    expect(screen.getByText("排队中")).toBeInTheDocument();
    expect(screen.getByText("precheck_machine")).toBeInTheDocument();
    expect(screen.getByText("等待机器领取步骤…")).toBeInTheDocument();
    expect(screen.getByText("0%")).toBeInTheDocument();
  });

  it("失败保留阶段与错误码，并给出重试入口", () => {
    const onRetry = vi.fn();
    render(
      wrap(
        <OperationProgress
          onRetry={onRetry}
          operation={operation({
            state: "failed",
            progress: 60,
            stage: "precheck",
            error: { stage: "precheck", code: "precheck_failed", message: "机器不满足要求" },
            steps: [{ id: "s1", name: "precheck_machine", seq: 1, state: "failed", attempt: 1, error: { code: "unsupported" } }],
          })}
        />,
      ),
    );
    expect(screen.getAllByText("失败").length).toBeGreaterThan(0);
    expect(screen.getByText(/precheck_failed/)).toBeInTheDocument();
    expect(screen.getByText("机器不满足要求")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "从失败步骤重试" }));
    expect(onRetry).toHaveBeenCalledTimes(1);
  });

  it("结果未知不显示成成功，提示先核验", () => {
    render(wrap(<OperationProgress operation={operation({ state: "unknown", progress: 100 })} />));
    expect(screen.getByText("结果未知")).toBeInTheDocument();
    expect(screen.getByText("结果未知，请先核验再重试，避免重复副作用。")).toBeInTheDocument();
  });
});

describe("基础设施错误", () => {
  it("依赖阻止解除时显示可读原因与逐项清单", () => {
    const failure = new ApiFailure({
      code: "conflict",
      message_key: "error.conflict",
      retryable: false,
      schema_version: "v1",
      details: {
        reason: "dependencies_present",
        checks: [
          {
            name: "environments",
            state: "blocked",
            detail: "移除集群映射后才能解除",
            items: [{ kind: "environment", id: "e1", name: "staging", state: "active" }],
          },
        ],
      },
    });
    render(wrap(<InfraError failure={failure} />));
    expect(screen.getByText("仍有依赖项阻止操作。")).toBeInTheDocument();
    expect(screen.getByText("环境映射")).toBeInTheDocument();
    expect(screen.getByText("staging")).toBeInTheDocument();
    expect(screen.getByText("conflict")).toBeInTheDocument();
  });

  it("中英文都有基础设施文案，不显示原始 key", () => {
    const keys = [
      "infra.title",
      "infra.connect.waiting",
      "infra.cluster.destroyBody",
      "infra.node.removeBody",
      "infra.ingress.backendMissing",
      "infra.reason.dependencies_present",
    ];
    for (const key of keys) {
      expect(translate("zh-CN", key)).not.toBe("");
      expect(translate("en", key)).not.toBe("");
      expect(translate("zh-CN", key)).not.toBe(key);
    }
  });
});

