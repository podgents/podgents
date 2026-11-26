import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { ClusterDetailPage } from "@/components/infra/ClusterDetail";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";
import type { Cluster } from "@/lib/infra";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

function wrap(node: ReactNode) {
  return render(
    <SessionProvider baseUrl="">
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred="zh-CN">
          <ToastProvider>{node}</ToastProvider>
        </I18nProvider>
      </PreferencesProvider>
    </SessionProvider>,
  );
}

const cluster: Cluster = {
  id: "c-prod",
  name: "hz-prod",
  origin: "created",
  state: "ready",
  api_server: "https://10.0.0.10:6443",
  credential_configured: true,
  distribution: "k3s",
  kubernetes_version: "v1.30.5+k3s1",
  ingress_class: "traefik",
  connectivity: { state: "reachable", checked_at: "2026-11-26T10:00:00Z" },
  node_count: 2,
  ready_node_count: 2,
  version: 1,
  created_at: "2026-11-01T00:00:00Z",
  updated_at: "2026-11-26T10:00:00Z",
};

const summaryPayload = {
  observed_at: "2026-11-26T10:00:00Z",
  metrics_available: true,
  counts: {
    namespaces: 3,
    nodes_total: 2,
    nodes_ready: 2,
    pods_total: 3,
    pods_running: 2,
    pods_pending: 0,
    pods_failed: 1,
    pods_succeeded: 0,
    deployments_total: 2,
    deployments_ready: 2,
    statefulsets_total: 1,
    statefulsets_ready: 1,
    daemonsets_total: 1,
    daemonsets_ready: 1,
    warning_events: 1,
  },
  capacity: { cpu_millicores: 8000, memory_bytes: 16 * 1024 * 1024 * 1024, pods: 220 },
  allocatable: { cpu_millicores: 7600, memory_bytes: 15 * 1024 * 1024 * 1024, pods: 220 },
  usage: { cpu_millicores: 2100, memory_bytes: 6 * 1024 * 1024 * 1024 },
  namespaces: ["default", "kube-system", "prod"],
  nodes: [
    {
      name: "cp-1",
      role: "control_plane",
      ready: true,
      schedulable: true,
      internal_ip: "10.0.0.10",
      kubelet_version: "v1.30.5+k3s1",
      capacity_cpu_millicores: 4000,
      capacity_memory_bytes: 8 * 1024 * 1024 * 1024,
      capacity_pods: 110,
      allocatable_cpu_millicores: 3800,
      allocatable_memory_bytes: 7.5 * 1024 * 1024 * 1024,
      usage_cpu_millicores: 900,
      usage_memory_bytes: 2.5 * 1024 * 1024 * 1024,
      pod_count: 2,
      pods: [
        { name: "api-server-7b9d", namespace: "prod", phase: "Running", ready: true, restarts: 0 },
        { name: "worker-crash-0", namespace: "prod", phase: "Running", ready: false, restarts: 5, waiting_reason: "CrashLoopBackOff" },
      ],
      taint_count: 0,
    },
    {
      name: "worker-1",
      role: "worker",
      ready: true,
      schedulable: true,
      internal_ip: "10.0.0.11",
      kubelet_version: "v1.30.5+k3s1",
      capacity_cpu_millicores: 4000,
      capacity_memory_bytes: 8 * 1024 * 1024 * 1024,
      capacity_pods: 110,
      allocatable_cpu_millicores: 3800,
      allocatable_memory_bytes: 7.5 * 1024 * 1024 * 1024,
      usage_cpu_millicores: 1200,
      usage_memory_bytes: 3.5 * 1024 * 1024 * 1024,
      pod_count: 1,
      pods: [{ name: "web-5f6c", namespace: "prod", phase: "Running", ready: true, restarts: 0 }],
      taint_count: 0,
    },
  ],
  recent_warnings: [
    {
      name: "ev-1",
      namespace: "prod",
      type: "Warning",
      reason: "BackOff",
      message: "Back-off restarting failed container worker",
      involved_kind: "Pod",
      involved_name: "worker-crash-0",
      involved_namespace: "prod",
      count: 5,
      last_timestamp: "2026-11-26T09:59:00Z",
    },
  ],
};

describe("Cluster Kubernetes workbench", () => {
  it("renders live topology, opens pod inspector with YAML and logs, scales workloads, and applies YAML", async () => {
    window.localStorage.setItem("podgents.sessionToken", "tok-1");
    window.localStorage.setItem("podgents.workspaceId", "ws-1");

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/v1/auth/session")) {
        return new Response(
          JSON.stringify({
            user: { id: "u-1", email: "admin@podgents.test", display_name: "Admin" },
            workspaces: [
              {
                id: "ws-1",
                name: "WS",
                role: "admin",
                permissions: [
                  "infra.read",
                  "infra.node.manage",
                  "infra.cluster.adopt",
                  "infra.cluster.pod_exec",
                ],
              },
            ],
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.endsWith("/k8s/summary")) {
        return new Response(JSON.stringify(summaryPayload), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (url.includes("/k8s/resources/pods")) {
        return new Response(
          JSON.stringify({
            kind: "pods",
            metrics_available: true,
            items: [
              {
                name: "api-server-7b9d",
                namespace: "prod",
                phase: "Running",
                ready: true,
                ready_containers: 1,
                total_containers: 1,
                restarts: 0,
                node: "cp-1",
                pod_ip: "10.42.0.12",
                cpu_millicores: 120,
                memory_bytes: 256 * 1024 * 1024,
                containers: [{ name: "api", image: "ghcr.io/podgents/api:v1", ready: true, restarts: 0, state: "running" }],
                created_at: "2026-11-25T10:00:00Z",
              },
            ],
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.includes("/k8s/resources/deployments")) {
        return new Response(
          JSON.stringify({
            kind: "deployments",
            items: [
              {
                name: "api-server",
                namespace: "prod",
                desired_replicas: 2,
                ready_replicas: 2,
                updated_replicas: 2,
                available_replicas: 2,
                strategy: "RollingUpdate",
                images: ["ghcr.io/podgents/api:v1"],
                created_at: "2026-11-25T10:00:00Z",
              },
            ],
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.includes("/k8s/resource?kind=pods")) {
        return new Response(
          JSON.stringify({
            kind: "pods",
            namespace: "prod",
            name: "api-server-7b9d",
            yaml: "apiVersion: v1\nkind: Pod\nmetadata:\n  name: api-server-7b9d\n",
            object: {
              apiVersion: "v1",
              kind: "Pod",
              metadata: { name: "api-server-7b9d", namespace: "prod", labels: { app: "api" } },
              spec: { nodeName: "cp-1", containers: [{ name: "api", image: "ghcr.io/podgents/api:v1" }] },
              status: { phase: "Running", podIP: "10.42.0.12", containerStatuses: [{ name: "api", ready: true, restartCount: 0, state: { running: {} } }] },
            },
            events: [],
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.includes("/k8s/pods/prod/api-server-7b9d/logs")) {
        return new Response(JSON.stringify({ lines: ["2026-11-26T10:00:00Z listening on :8080"], truncated: false }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (url.endsWith("/k8s/workloads/scale") && init?.method === "POST") {
        return new Response(JSON.stringify({ ok: true }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (url.endsWith("/k8s/apply") && init?.method === "POST") {
        return new Response(
          JSON.stringify({
            results: [{ api_version: "v1", kind: "ConfigMap", namespace: "default", name: "app-config", action: "created" }],
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.includes("/ops/objects/")) {
        return new Response(JSON.stringify({ resolved: { assignment: null }, object: null }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      return new Response("[]", { status: 200, headers: { "Content-Type": "application/json" } });
    });
    vi.stubGlobal("fetch", fetchMock);

    wrap(
      <ClusterDetailPage
        cluster={cluster}
        clusters={[cluster]}
        machines={[]}
        environments={[]}
        onBack={() => {}}
        onChanged={() => {}}
      />,
    );

    // Overview shows live topology nodes & interactive pod chips.
    await screen.findByText("cp-1");
    expect(screen.getByText("worker-1")).toBeInTheDocument();
    expect(screen.getByText("api-server-7b9d")).toBeInTheDocument();
    expect(screen.getByText("BackOff")).toBeInTheDocument();

    // Clicking a pod chip opens the Resource Inspector drawer.
    fireEvent.click(screen.getByRole("button", { name: "api-server-7b9d" }));
    await screen.findByText("prod/api-server-7b9d");
    expect(screen.getByText("ghcr.io/podgents/api:v1")).toBeInTheDocument();

    // Switch to Logs tab inside inspector and verify live log snapshot loads.
    const logsTab = screen.getByRole("tab", { name: /日志/ });
    fireEvent.mouseDown(logsTab, { button: 0 });
    fireEvent.click(logsTab);
    await screen.findByText(/listening on :8080/);

    // Close inspector and open Apply YAML modal.
    fireEvent.click(screen.getByRole("button", { name: "关闭" }));
    fireEvent.click(screen.getByRole("button", { name: /部署 YAML/ }));
    await screen.findByText("应用 Kubernetes YAML");
    fireEvent.click(screen.getByRole("button", { name: "ConfigMap" }));
    fireEvent.click(screen.getByRole("button", { name: "应用到集群" }));

    await waitFor(() => {
      const applyCall = fetchMock.mock.calls.find(([u, init]) => String(u).endsWith("/k8s/apply") && init?.method === "POST");
      expect(applyCall).toBeTruthy();
    });

    // Switch to Workloads tab and verify Pods table + Deployments scale action.
    const workloadsTab = screen.getByRole("tab", { name: /工作负载/ });
    fireEvent.mouseDown(workloadsTab, { button: 0 });
    fireEvent.click(workloadsTab);
    await screen.findByText("10.42.0.12");

    fireEvent.click(screen.getByRole("radio", { name: "Deployments" }));
    await screen.findByText("api-server");
    fireEvent.click(screen.getByRole("button", { name: "扩缩容" }));
    await screen.findByText("调整副本数");
    fireEvent.click(screen.getByRole("button", { name: "3" }));
    fireEvent.click(screen.getByRole("button", { name: "确认" }));
    await waitFor(() => {
      const scaleCall = fetchMock.mock.calls.find(
        ([u, init]) => String(u).endsWith("/k8s/workloads/scale") && init?.method === "POST",
      );
      expect(scaleCall).toBeTruthy();
      expect(JSON.parse(String(scaleCall?.[1]?.body)).replicas).toBe(3);
    });
  });
});
