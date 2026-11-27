import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { ClusterDetailPage } from "@/components/infra/ClusterDetail";
import { CreateClusterDialog } from "@/components/infra/ClusterDialogs";
import { ClusterList } from "@/components/infra/ClusterList";
import { ToastProvider } from "@/components/ui/toast";
import { I18nProvider } from "@/lib/i18n";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";
import type { Machine } from "@/lib/catalog";
import type { Cluster, SupportMatrix } from "@/lib/infra";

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

const machines: Machine[] = [
  {
    id: "m-1",
    name: "node-a",
    hostname: "node-a.lan",
    os: "linux",
    arch: "amd64",
    daemon_state: "online",
    created_at: "2026-11-01T00:00:00Z",
  } as Machine,
  {
    id: "m-2",
    name: "node-b",
    hostname: "node-b.lan",
    os: "linux",
    arch: "arm64",
    daemon_state: "online",
    created_at: "2026-11-01T00:00:00Z",
  } as Machine,
];

const support: SupportMatrix = {
  kubernetes: { min: "1.27", max: "1.31", status: "candidate" },
  machines: { min: "linux", os: "linux", arch: "amd64/arm64", status: "candidate" },
  distributions: [
    {
      id: "k3s",
      name: "K3s",
      versions: ["1.29", "1.30", "1.31"],
      default_version: "1.30",
      ingress_classes: ["traefik"],
      default_ingress_class: "traefik",
      supports_multi_control_plane: true,
      status: "candidate",
    },
    {
      id: "rke2",
      name: "RKE2",
      versions: ["1.29", "1.30", "1.31"],
      default_version: "1.30",
      ingress_classes: ["nginx"],
      default_ingress_class: "nginx",
      supports_multi_control_plane: true,
      status: "candidate",
    },
  ],
  note: "",
};

describe("Cluster setup selection, HA, and distribution visibility", () => {
  it("switches distributions, tracks HA control planes, sends precheck payload, and notifies onStarted", async () => {
    window.localStorage.setItem("podgents.sessionToken", "tok-1");
    window.localStorage.setItem("podgents.workspaceId", "ws-1");

    const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/v1/auth/session")) {
        return new Response(
          JSON.stringify({
            user: { id: "u-1", email: "a@b.c", display_name: "Admin" },
            workspaces: [{ id: "ws-1", name: "WS", role: "admin", permissions: ["infra.read", "infra.cluster.create"] }],
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.includes("/clusters/prechecks")) {
        return new Response(
          JSON.stringify({
            operation: {
              id: "op-pre-1",
              kind: "cluster.precheck",
              state: "succeeded",
              progress: 100,
              attempt: 1,
              plan: {
                stages: [
                  { name: "precheck", detail: "检查系统与端口" },
                  { name: "install_control_plane", detail: "初始化 RKE2 高可用主控制面" },
                ],
              },
            },
            plan: {
              stages: [
                { name: "precheck", detail: "检查系统与端口" },
                { name: "install_control_plane", detail: "初始化 RKE2 高可用主控制面" },
              ],
            },
          }),
          { status: 202, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.endsWith("/clusters") && init?.method === "POST") {
        return new Response(
          JSON.stringify({
            cluster: {
              id: "c-new",
              name: "prod-rke2",
              origin: "created",
              state: "installing",
              distribution: "rke2",
              kubernetes_version: "1.30",
              version: 1,
              created_at: "2026-11-23T00:00:00Z",
              updated_at: "2026-11-23T00:00:00Z",
            },
            operation: {
              id: "op-create-1",
              kind: "cluster.create",
              state: "queued",
              progress: 0,
              attempt: 1,
            },
          }),
          { status: 201, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response("[]", { status: 200, headers: { "Content-Type": "application/json" } });
    });
    vi.stubGlobal("fetch", fetchMock);

    const onStarted = vi.fn();
    const onDone = vi.fn();
    wrap(
      <CreateClusterDialog
        open
        onClose={() => {}}
        onStarted={onStarted}
        onDone={onDone}
        machines={machines}
        support={support}
        supportFailure={null}
      />,
    );

    // Switch distribution to RKE2.
    fireEvent.click(screen.getByRole("radio", { name: "RKE2" }));

    // Add two machines and set both as control_plane to trigger HA pill.
    fireEvent.click(screen.getByRole("button", { name: /node-a/ }));
    fireEvent.click(screen.getByRole("button", { name: /node-b/ }));
    const roleTriggers = screen.getAllByRole("combobox", { name: "角色" });
    expect(roleTriggers).toHaveLength(2);

    // Open advanced disclosure and verify RKE2 updated IngressClass to nginx.
    fireEvent.click(screen.getByRole("button", { name: /高级配置/ }));
    expect((screen.getByLabelText("IngressClass") as HTMLInputElement).value).toBe("nginx");

    // Start precheck.
    fireEvent.click(screen.getByRole("button", { name: /开始预检/ }));
    await screen.findByText("初始化 RKE2 高可用主控制面");

    const precheckCall = fetchMock.mock.calls.find(([u]) => String(u).includes("/clusters/prechecks"));
    expect(precheckCall).toBeTruthy();
    const precheckBody = JSON.parse(String(precheckCall?.[1]?.body));
    expect(precheckBody.distribution).toBe("rke2");
    expect(precheckBody.kubernetes_version).toBe("1.30");
    expect(precheckBody.ingress_class).toBe("nginx");

    // Proceed to Step 3 and submit cluster creation with explicit API server.
    fireEvent.click(screen.getByRole("button", { name: /下一步/ }));
    fireEvent.change(screen.getByLabelText(/集群名称/), { target: { value: "prod-rke2" } });
    fireEvent.change(screen.getByLabelText(/控制面 API 地址/), { target: { value: "10.0.0.10:6443" } });
    fireEvent.click(screen.getByRole("button", { name: "创建集群" }));

    await waitFor(() => expect(onStarted).toHaveBeenCalledTimes(1));
    const createCall = fetchMock.mock.calls.find(
      ([u, init]) => String(u).endsWith("/clusters") && init?.method === "POST",
    );
    const createBody = JSON.parse(String(createCall?.[1]?.body));
    expect(createBody).toEqual({
      source: "created",
      name: "prod-rke2",
      precheck_id: "op-pre-1",
      api_server: "10.0.0.10:6443",
    });
  });

  it("renders distribution badge on ClusterList and restricts node join on non-k3s/rke2 ClusterDetail", async () => {
    window.localStorage.setItem("podgents.sessionToken", "tok-1");
    window.localStorage.setItem("podgents.workspaceId", "ws-1");
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith("/api/v1/auth/session")) {
          return new Response(
            JSON.stringify({
              user: { id: "u-1", email: "a@b.c", display_name: "Admin" },
              workspaces: [
                {
                  id: "ws-1",
                  name: "WS",
                  role: "admin",
                  permissions: ["infra.read", "infra.node.manage", "infra.cluster.adopt"],
                },
              ],
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          );
        }
        if (url.includes("/k8s/summary")) {
          return new Response(
            JSON.stringify({
              observed_at: "2026-11-26T10:00:00Z",
              metrics_available: false,
              counts: {
                namespaces: 1, nodes_total: 1, nodes_ready: 1, pods_total: 0, pods_running: 0,
                pods_pending: 0, pods_failed: 0, pods_succeeded: 0, deployments_total: 0,
                deployments_ready: 0, statefulsets_total: 0, statefulsets_ready: 0,
                daemonsets_total: 0, daemonsets_ready: 0, warning_events: 0,
              },
              capacity: { cpu_millicores: 4000, memory_bytes: 8589934592, pods: 110 },
              allocatable: { cpu_millicores: 3800, memory_bytes: 8053063680, pods: 110 },
              namespaces: ["default"], nodes: [], recent_warnings: [],
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          );
        }
        return new Response("[]", { status: 200, headers: { "Content-Type": "application/json" } });
      }),
    );

    const eksCluster: Cluster = {
      id: "c-eks",
      name: "eks-prod",
      origin: "adopted",
      state: "ready",
      distribution: "eks",
      kubernetes_version: "v1.30.1-eks",
      version: 1,
      created_at: "2026-11-01T00:00:00Z",
      updated_at: "2026-11-01T00:00:00Z",
    };

    wrap(<ClusterList clusters={[eksCluster]} environmentNames={new Map()} />);
    expect(screen.getByText("eks")).toBeInTheDocument();
    cleanup();

    wrap(
      <ClusterDetailPage
        cluster={eksCluster}
        clusters={[eksCluster]}
        machines={machines}
        environments={[]}
        onBack={() => {}}
        onChanged={() => {}}
      />,
    );
    await screen.findByRole("heading", { level: 2, name: "节点" });
    expect(screen.getAllByText("eks").length).toBeGreaterThanOrEqual(2);
    expect(screen.queryByRole("button", { name: /加入节点/ })).toBeNull();
    cleanup();

    // Unverified clusters with empty distribution must also disallow node join.
    const emptyDistroCluster: Cluster = { ...eksCluster, id: "c-empty", distribution: "", state: "pending" };
    wrap(
      <ClusterDetailPage
        cluster={emptyDistroCluster}
        clusters={[emptyDistroCluster]}
        machines={machines}
        environments={[]}
        onBack={() => {}}
        onChanged={() => {}}
      />,
    );
    await screen.findByRole("heading", { level: 2, name: "节点" });
    expect(screen.queryByRole("button", { name: /加入节点/ })).toBeNull();
  });

  it("drops stale precheck response when configuration changes before resolution", async () => {
    window.localStorage.setItem("podgents.sessionToken", "tok-1");
    window.localStorage.setItem("podgents.workspaceId", "ws-1");

    let resolvePrecheck: ((resp: Response) => void) | undefined;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith("/api/v1/auth/session")) {
          return new Response(
            JSON.stringify({
              user: { id: "u-1", email: "a@b.c", display_name: "Admin" },
              workspaces: [{ id: "ws-1", name: "WS", role: "admin", permissions: ["infra.read", "infra.cluster.create"] }],
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          );
        }
        if (url.includes("/clusters/prechecks")) {
          return new Promise<Response>((resolve) => {
            resolvePrecheck = resolve;
          });
        }
        return new Response("[]", { status: 200, headers: { "Content-Type": "application/json" } });
      }),
    );

    wrap(
      <CreateClusterDialog
        open
        onClose={() => {}}
        onDone={() => {}}
        machines={machines}
        support={support}
        supportFailure={null}
      />,
    );

    fireEvent.click(screen.getByRole("button", { name: /node-a/ }));
    fireEvent.click(screen.getByRole("button", { name: /开始预检/ }));

    // Switch back to config step and mutate targets while precheck request is still in flight.
    fireEvent.click(screen.getByRole("tab", { name: /选择配置/ }));
    fireEvent.click(screen.getByRole("button", { name: /node-b/ }));

    resolvePrecheck?.(
      new Response(
        JSON.stringify({
          operation: { id: "op-stale", kind: "cluster.precheck", state: "succeeded", progress: 100, attempt: 1 },
        }),
        { status: 202, headers: { "Content-Type": "application/json" } },
      ),
    );
    await waitFor(() => {
      const createTab = screen.getByRole("tab", { name: /命名创建/ });
      expect(createTab).toBeDisabled();
    });
  });

  it("displays credential expiry status and ingress upstreams on ClusterDetailPage", async () => {
    window.localStorage.setItem("podgents.sessionToken", "tok-1");
    window.localStorage.setItem("podgents.workspaceId", "ws-1");
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        if (url.endsWith("/api/v1/auth/session")) {
          return new Response(
            JSON.stringify({
              user: { id: "u-1", email: "a@b.c", display_name: "Admin" },
              workspaces: [{ id: "ws-1", name: "WS", role: "admin", permissions: ["infra.read"] }],
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          );
        }
        if (url.includes("/k8s/summary")) {
          return new Response(
            JSON.stringify({
              observed_at: "2026-11-26T10:00:00Z",
              metrics_available: false,
              counts: {
                namespaces: 1, nodes_total: 1, nodes_ready: 1, pods_total: 0, pods_running: 0,
                pods_pending: 0, pods_failed: 0, pods_succeeded: 0, deployments_total: 0,
                deployments_ready: 0, statefulsets_total: 0, statefulsets_ready: 0,
                daemonsets_total: 0, daemonsets_ready: 0, warning_events: 0,
              },
              capacity: { cpu_millicores: 4000, memory_bytes: 8589934592, pods: 110 },
              allocatable: { cpu_millicores: 3800, memory_bytes: 8053063680, pods: 110 },
              namespaces: ["default"], nodes: [], recent_warnings: [],
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          );
        }
        return new Response("[]", { status: 200, headers: { "Content-Type": "application/json" } });
      }),
    );

    const sharedCluster: Cluster = {
      id: "c-shared",
      name: "shared-nodeport",
      origin: "created",
      state: "ready",
      distribution: "k3s",
      kubernetes_version: "1.30",
      ingress_class: "traefik",
      ingress_mode: "shared",
      ingress_http_port: 30080,
      ingress_https_port: 30443,
      ingress_upstreams: ["10.0.0.1:30080", "10.0.0.1:30443"],
      credential_configured: true,
      credential_state: "expiring",
      credential_expires_at: "2026-12-01T00:00:00Z",
      version: 1,
      created_at: "2026-11-01T00:00:00Z",
      updated_at: "2026-11-01T00:00:00Z",
    };

    wrap(
      <ClusterDetailPage
        cluster={sharedCluster}
        clusters={[sharedCluster]}
        machines={machines}
        environments={[]}
        onBack={() => {}}
        onChanged={() => {}}
      />,
    );
    await screen.findByText("即将过期");
    expect(screen.getByText("共享 NodePort")).toBeInTheDocument();
    expect(screen.getByText("10.0.0.1:30080 · 10.0.0.1:30443")).toBeInTheDocument();
  });
});
