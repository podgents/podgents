import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";

import { TopologyConfigSection, type TopologyDraft } from "@/components/apps/TopologyConfigSection";
import { EnvironmentDetailPage } from "@/components/infra/EnvironmentDetail";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { PreferencesProvider } from "@/providers/preferences";

const mockServicesRegistry = vi.hoisted(() => ({
  environment_id: "env-dev",
  environment_name: "dev",
  isolation_policy: "namespace_network_policy",
  services: [
    {
      app_id: "app-db",
      app_name: "Primary DB",
      service_name: "pg-db",
      short_dns: "pg-db",
      dns_name: "pg-db.ns-dev.svc.cluster.local",
      headless_dns: "pg-db-headless.ns-dev.svc.cluster.local",
      workload_kind: "statefulset" as const,
      namespace: "ns-dev",
      ports: [{ name: "http", port: 5432, target_port: 5432, protocol: "TCP" }],
      state: "ready",
      clusters: [{ cluster_id: "c1", cluster_name: "prod-c1", namespace: "ns-dev", state: "succeeded", replicas: 2 }],
      updated_at: "2026-11-30T00:00:00Z",
    },
  ],
}));

vi.mock("@/lib/session", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/lib/session")>();
  return {
    ...actual,
    useSession: () => ({
      config: { baseUrl: "", workspaceId: "w1", token: "t" },
      user: { id: "u1", display_name: "Alice" },
      role: "owner",
      can: () => true,
    }),
  };
});

vi.mock("@/hooks/useDelivery", async (importOriginal) => {
  const actual = await importOriginal<typeof import("@/hooks/useDelivery")>();
  return {
    ...actual,
    useEnvironmentServices: () => ({
      data: mockServicesRegistry,
      loading: false,
      failure: null,
      reload: vi.fn(),
    }),
    useDeliveryConnections: () => ({
      data: [
        { id: "reg-1", kind: "registry", name: "ghcr", endpoint: "ghcr.io", config: {}, secret_configured: true, secret_version: 1, version: 1, created_at: "2026-11-30T00:00:00Z", updated_at: "2026-11-30T00:00:00Z" },
      ],
      loading: false,
      failure: null,
      reload: vi.fn(),
    }),
  };
});

function wrap(ui: React.ReactNode) {
  return (
    <PreferencesProvider>
      <I18nProvider preferred="zh-CN">
        <ToastProvider>{ui}</ToastProvider>
      </I18nProvider>
    </PreferencesProvider>
  );
}

describe("Cluster topology, StatefulSet storage, and native service registry", () => {
  it("renders StatefulSet PVC volumes, multi-component table, and service links", () => {
    const onChange = vi.fn();
    const draft: TopologyDraft = {
      workloadKind: "statefulset",
      ports: [{ name: "metrics", port: 9090, protocol: "TCP" }],
      cluster: {
        pod_anti_affinity: "preferred",
        headless_service: true,
        pod_management_policy: "OrderedReady",
        min_available: "1",
      },
      volumes: [{ name: "pgdata", mount_path: "/var/lib/postgresql/data", size: "20Gi" }],
      components: [
        { name: "cache", workload_kind: "statefulset", service_port: 6379, replicas: 1 },
      ],
      serviceLinks: [{ app_id: "app-db", alias: "PRIMARY_DB" }],
    };

    render(
      wrap(
        <TopologyConfigSection
          appId="app-api"
          environmentId="env-dev"
          canEdit={true}
          draft={draft}
          onChange={onChange}
        />,
      ),
    );

    expect(screen.getByDisplayValue("/var/lib/postgresql/data")).toBeInTheDocument();
    expect(screen.getByDisplayValue("20Gi")).toBeInTheDocument();
    expect(screen.getByText("cache")).toBeInTheDocument();
    expect(screen.getByText("pg-db")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Add volume|添加存储卷/ }));
    expect(onChange).toHaveBeenCalledTimes(1);
    const updated = onChange.mock.calls[0]?.[0] as TopologyDraft;
    expect(updated.volumes).toHaveLength(2);
  });

  it("renders the environment native service registry with isolation badge", () => {
    render(
      wrap(
        <EnvironmentDetailPage
          environment={{
            id: "env-dev",
            name: "dev",
            description: "",
            namespace: "ns-dev",
            clusters: [{ cluster_id: "c1", cluster_name: "c1", cluster_state: "ready", namespace: "ns-dev", state: "active", created_at: "2026-11-30T00:00:00Z" }],
            cluster_ids: ["c1"],
            version: 1,
            created_at: "2026-11-30T00:00:00Z",
            updated_at: "2026-11-30T00:00:00Z",
          }}
          clusters={[{ id: "c1", name: "c1", origin: "created", distribution: "k3s", api_server: "https://127.0.0.1:6443", state: "ready", version: 1, created_at: "2026-11-30T00:00:00Z", updated_at: "2026-11-30T00:00:00Z" }]}
          certificates={[]}
          scopes={[]}
          ingresses={[]}
          targets={[]}
          loading={false}
          failure={null}
          onBack={vi.fn()}
          onRefresh={vi.fn()}
          onOpenCertificatesChanged={vi.fn()}
        />,
      ),
    );

    expect(screen.getByText(/Service registry|服务注册与发现/)).toBeInTheDocument();
    expect(screen.getByText(/Network isolated|跨环境隔离/)).toBeInTheDocument();
    expect(screen.getByText("pg-db.ns-dev.svc.cluster.local")).toBeInTheDocument();
    expect(screen.getByText("5432/TCP")).toBeInTheDocument();
  });

  it("edits component secrets, tcp health probe, and registry connection in the component dialog", () => {
    const onChange = vi.fn();
    const draft: TopologyDraft = {
      workloadKind: "deployment",
      ports: [],
      cluster: { pod_anti_affinity: "none" },
      volumes: [],
      components: [
        {
          name: "postgres",
          workload_kind: "statefulset",
          image_ref: "postgres:16-alpine",
          service_port: 5432,
          replicas: 1,
          health_check: { type: "tcp", port: 5432 },
          secrets: [{ key: "POSTGRES_PASSWORD", secret_id: "s-1", secret_version: 1 }],
        },
      ],
      serviceLinks: [],
    };

    render(
      wrap(
        <TopologyConfigSection
          appId="app-api"
          environmentId="env-dev"
          canEdit={true}
          draft={draft}
          onChange={onChange}
        />,
      ),
    );

    expect(screen.getByText("postgres")).toBeInTheDocument();
    expect(screen.getByText("tcp")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    expect(screen.getByDisplayValue("POSTGRES_PASSWORD")).toBeInTheDocument();
    expect(screen.getByText("••••••••")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Add variable|添加变量/ }));
    const keyInputs = screen.getAllByPlaceholderText("VARIABLE_NAME");
    const valInputs = screen.getAllByPlaceholderText(/Value|变量值/);
    fireEvent.change(keyInputs.at(-1)!, { target: { value: "APP_SECRET" } });
    fireEvent.change(valInputs.at(-1)!, { target: { value: "demo-pass" } });
    const switches = screen.getAllByRole("switch", { name: /Sensitive|敏感/ });
    fireEvent.click(switches.at(-1)!);

    fireEvent.click(screen.getByRole("button", { name: /Confirm|确认/ }));
    expect(onChange).toHaveBeenCalledTimes(1);
    const updated = onChange.mock.calls[0]?.[0] as TopologyDraft;
    expect(updated.components[0]?.secrets).toHaveLength(1);
    expect(updated.components[0]?.secret_ops).toEqual([
      { key: "APP_SECRET", operation: "set", value: "demo-pass" },
    ]);
  });
});
