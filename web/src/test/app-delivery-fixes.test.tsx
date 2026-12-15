import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import {
  buildVarRows,
  findDuplicateVarKeys,
  joinWords,
  splitWords,
} from "@/components/apps/configHelpers";
import { LogsModule } from "@/components/apps/LogsModule";
import { TopologyConfigSection, type TopologyDraft } from "@/components/apps/TopologyConfigSection";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

const mockGetAppInstanceLogs = vi.fn();
const mockInstancesSnapshot = {
  current: {
    app_id: "app-1",
    environment_id: "env-1",
    observed_at: "2026-12-10T10:00:00Z",
    clusters: [
      {
        cluster_id: "c-1",
        cluster: "hk-prod-1",
        namespace: "pg-prod",
        pods: [
          {
            name: "checkout-api-abc",
            cluster_id: "c-1",
            cluster: "hk-prod-1",
            namespace: "pg-prod",
            phase: "Running",
            ready: true,
            restarts: 0,
            containers: [{ name: "app", ready: true, restarts: 0, state: "running" }],
          },
        ],
      },
    ],
  },
};

vi.mock("@/lib/delivery", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/delivery")>();
  return {
    ...actual,
    getAppInstanceLogs: (...args: unknown[]) => mockGetAppInstanceLogs(...args),
  };
});

const mockSessionValue = {
  config: { baseUrl: "", workspaceId: "w1", token: "t" },
  user: { id: "u1", display_name: "Alice" },
  role: "admin",
  can: () => true,
};

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => mockSessionValue,
  };
});

const mockEnvLogsData = { items: [], instances: ["checkout-api-abc"], retention_days: 7, has_more: false };

vi.mock("@/hooks/useDelivery", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useDelivery")>();
  return {
    ...actual,
    useEnvironmentServices: () => ({
      data: { environment_id: "env-1", environment_name: "prod", isolation_policy: "namespace_network_policy", services: [] },
      loading: false,
      failure: null,
      reload: vi.fn(),
    }),
    useDeliveryConnections: () => ({
      data: [],
      loading: false,
      failure: null,
      reload: vi.fn(),
    }),
    useAppInstances: () => ({
      data: mockInstancesSnapshot.current,
      loading: false,
      failure: null,
      reload: vi.fn(),
    }),
    useAppEnvironmentLogs: () => ({
      data: mockEnvLogsData,
      loading: false,
      failure: null,
      reload: vi.fn(),
    }),
  };
});

function wrap(ui: ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
        <ToastProvider>{ui}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

describe("configHelpers quoting, duplicate keys, and secret rotation", () => {
  it("preserves quoted command arguments across splitWords and joinWords", () => {
    const tokens = splitWords(`sh -c "echo 'hello world'" --flag=1`);
    expect(tokens).toEqual(["sh", "-c", "echo 'hello world'", "--flag=1"]);
    expect(splitWords(joinWords(tokens))).toEqual(tokens);
  });

  it("detects duplicate variable keys across plain and secret rows", () => {
    const rows = [
      { id: "1", key: "API_KEY", value: "a", sensitive: false, existingSecret: false, rotating: false },
      { id: "2", key: " API_KEY ", value: "b", sensitive: true, existingSecret: false, rotating: false },
      { id: "3", key: "OTHER", value: "c", sensitive: false, existingSecret: false, rotating: false },
    ];
    expect(findDuplicateVarKeys(rows)).toEqual(["API_KEY"]);
  });

  it("marks pending component secret rotation as existingSecret and rotating", () => {
    const rows = buildVarRows(
      {},
      [{ key: "DB_PASS", secret_id: "s-1", secret_version: 2 }],
      [{ key: "DB_PASS", operation: "set", value: "next-pass" }],
    );
    expect(rows).toEqual([
      {
        id: "sec:DB_PASS",
        key: "DB_PASS",
        value: "next-pass",
        sensitive: true,
        existingSecret: true,
        rotating: true,
      },
    ]);
  });
});

describe("TopologyConfigSection secret clear/rotate and stable input identity", () => {
  it("preserves persisted secret refs while emitting clear secret_op when deleting a component secret", () => {
    const onChange = vi.fn();
    const draft: TopologyDraft = {
      workloadKind: "deployment",
      ports: [],
      cluster: { pod_anti_affinity: "none" },
      volumes: [],
      components: [
        {
          name: "redis",
          workload_kind: "statefulset",
          image_ref: "redis:7",
          service_port: 6379,
          replicas: 1,
          secrets: [{ key: "REDIS_PASSWORD", secret_id: "sec-1", secret_version: 1 }],
        },
      ],
      serviceLinks: [],
    };

    render(
      wrap(
        <TopologyConfigSection
          appId="app-1"
          environmentId="env-1"
          canEdit={true}
          draft={draft}
          onChange={onChange}
        />,
      ),
    );

    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    // Delete the secret row inside the component editor dialog.
    const deleteButtons = screen.getAllByRole("button", { name: "删除" });
    fireEvent.click(deleteButtons.at(-1)!);
    fireEvent.click(screen.getByRole("button", { name: "确认" }));

    expect(onChange).toHaveBeenCalledTimes(1);
    const updated = onChange.mock.calls[0]?.[0] as TopologyDraft;
    expect(updated.components[0]?.secrets).toEqual([{ key: "REDIS_PASSWORD", secret_id: "sec-1", secret_version: 1 }]);
    expect(updated.components[0]?.secret_ops).toEqual([{ key: "REDIS_PASSWORD", operation: "clear" }]);
  });
});

describe("LogsModule live pod polling stability", () => {
  it("does not reload live logs or override user mode when instance polling refreshes object references", async () => {
    mockGetAppInstanceLogs.mockReset();
    mockGetAppInstanceLogs.mockResolvedValue({
      pod: "checkout-api-abc",
      cluster_id: "c-1",
      namespace: "pg-prod",
      container: "app",
      lines: [{ timestamp: "2026-12-10T10:00:01Z", text: "server ready" }],
      returned: 1,
      truncated: false,
      next_since: "2026-12-10T10:00:01Z",
    });

    const app = { id: "app-1", name: "checkout-api", source: "image", owner_id: "u1" } as never;
    const environment = { id: "env-1", name: "prod" } as never;
    const initialTarget = { pod: "checkout-api-abc", clusterId: "c-1" };

    const { rerender } = render(
      wrap(<LogsModule app={app} environment={environment} initialTarget={initialTarget} />),
    );

    await waitFor(() => expect(mockGetAppInstanceLogs).toHaveBeenCalledTimes(1));

    // Simulate a 15-second instance poll returning a new object identity with the same pod.
    mockInstancesSnapshot.current = {
      ...mockInstancesSnapshot.current,
      observed_at: "2026-12-10T10:00:15Z",
      clusters: mockInstancesSnapshot.current.clusters.map((c) => ({
        ...c,
        pods: c.pods.map((p) => ({ ...p, containers: p.containers.map((ct) => ({ ...ct })) })),
      })),
    };
    rerender(wrap(<LogsModule app={app} environment={environment} initialTarget={initialTarget} />));
    await waitFor(() => expect(mockGetAppInstanceLogs).toHaveBeenCalledTimes(1));

    // Switching to history mode must stay in history mode even after another poll refresh.
    const historyRadio = screen.getByRole("radio", { name: "历史日志" });
    fireEvent.click(historyRadio);
    expect(historyRadio).toHaveAttribute("aria-checked", "true");

    mockInstancesSnapshot.current = {
      ...mockInstancesSnapshot.current,
      observed_at: "2026-12-10T10:00:30Z",
      clusters: mockInstancesSnapshot.current.clusters.map((c) => ({
        ...c,
        pods: c.pods.map((p) => ({ ...p, containers: p.containers.map((ct) => ({ ...ct })) })),
      })),
    };
    rerender(wrap(<LogsModule app={app} environment={environment} initialTarget={initialTarget} />));
    expect(screen.getByRole("radio", { name: "历史日志" })).toHaveAttribute("aria-checked", "true");
    expect(mockGetAppInstanceLogs).toHaveBeenCalledTimes(1);
  });

  it("selects non-first initialTarget pod once livePods finish loading asynchronously", async () => {
    mockGetAppInstanceLogs.mockReset();
    mockGetAppInstanceLogs.mockResolvedValue({
      pod: "checkout-api-second",
      cluster_id: "c-1",
      namespace: "pg-prod",
      container: "app",
      lines: [],
      returned: 0,
      truncated: false,
    });

    const prevSnapshot = mockInstancesSnapshot.current;
    mockInstancesSnapshot.current = {
      ...prevSnapshot,
      clusters: [],
    };

    const app = { id: "app-1", name: "checkout-api", source: "image", owner_id: "u1" } as never;
    const environment = { id: "env-1", name: "prod" } as never;
    const initialTarget = { pod: "checkout-api-second", clusterId: "c-1" };

    const { rerender } = render(
      wrap(<LogsModule app={app} environment={environment} initialTarget={initialTarget} />),
    );
    expect(mockGetAppInstanceLogs).not.toHaveBeenCalled();

    // Instances load asynchronously with two pods; initialTarget must pick the second pod, not the first.
    mockInstancesSnapshot.current = {
      ...prevSnapshot,
      clusters: [
        {
          cluster_id: "c-1",
          cluster: "hk-prod-1",
          namespace: "pg-prod",
          pods: [
            {
              name: "checkout-api-first",
              cluster_id: "c-1",
              cluster: "hk-prod-1",
              namespace: "pg-prod",
              phase: "Running",
              ready: true,
              restarts: 0,
              containers: [{ name: "app", ready: true, restarts: 0, state: "running" }],
            },
            {
              name: "checkout-api-second",
              cluster_id: "c-1",
              cluster: "hk-prod-1",
              namespace: "pg-prod",
              phase: "Running",
              ready: true,
              restarts: 0,
              containers: [{ name: "app", ready: true, restarts: 0, state: "running" }],
            },
          ],
        },
      ],
    };
    rerender(wrap(<LogsModule app={app} environment={environment} initialTarget={initialTarget} />));

    await waitFor(() => expect(mockGetAppInstanceLogs).toHaveBeenCalledTimes(1));
    expect(mockGetAppInstanceLogs.mock.calls[0]?.[4]).toBe("checkout-api-second");
    mockInstancesSnapshot.current = prevSnapshot;
  });
});
