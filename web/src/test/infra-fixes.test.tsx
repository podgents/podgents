import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import type { ReactNode } from "react";

import { DestroyClusterDialog, RotateCredentialDialog } from "@/components/infra/ClusterActions";
import { AdoptClusterDialog } from "@/components/infra/ClusterDialogs";
import { EnvironmentDetailPage } from "@/components/infra/EnvironmentDetail";
import { EnvironmentFormDialog } from "@/components/infra/EnvironmentDialogs";
import { IngressCard } from "@/components/infra/IngressCard";
import { NodeTable } from "@/components/infra/NodeTable";
import { InfraError, OperationProgress } from "@/components/infra/shared";
import { decodeBase64Utf8, ResourceInspectorSheet } from "@/components/infra/kube/ResourceInspectorSheet";
import { ToastProvider } from "@/components/ui/toast";
import { ApiFailure } from "@/lib/errors";
import { I18nProvider } from "@/lib/i18n";
import type { Certificate, Cluster, ClusterNode, ClusterOperation, Environment, IngressRoute } from "@/lib/infra";
import { SessionProvider } from "@/lib/session";
import { PreferencesProvider } from "@/providers/preferences";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

function wrap(node: ReactNode, locale: "zh-CN" | "en" = "zh-CN") {
  return render(
    <SessionProvider baseUrl="">
      <PreferencesProvider>
        <I18nProvider available={["zh-CN", "en"]} preferred={locale}>
          <ToastProvider>{node}</ToastProvider>
        </I18nProvider>
      </PreferencesProvider>
    </SessionProvider>,
  );
}

function mockSessionFetch(permissions: string[], extra?: (url: string, init?: RequestInit) => Response | Promise<Response> | null) {
  window.localStorage.setItem("podgents.sessionToken", "tok-1");
  window.localStorage.setItem("podgents.workspaceId", "ws-1");
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    if (url.endsWith("/api/v1/auth/session")) {
      return new Response(
        JSON.stringify({
          user: { id: "u-1", email: "a@b.c", display_name: "Admin" },
          workspaces: [{ id: "ws-1", name: "WS", role: "admin", permissions }],
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      );
    }
    if (extra) {
      const handled = await extra(url, init);
      if (handled) return handled;
    }
    if (url.includes("/ops/") || url.includes("/alerting/") || url.includes("/responsible-agent")) {
      return new Response("{}", { status: 404, headers: { "Content-Type": "application/json" } });
    }
    return new Response("[]", { status: 200, headers: { "Content-Type": "application/json" } });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

const sampleEnv: Environment = {
  id: "env-1",
  name: "prod",
  clusters: [{ cluster_id: "c-1", cluster_name: "prod-c1", namespace: "ns-prod", state: "active" }],
  cluster_ids: ["c-1"],
  namespace: "ns-prod",
  version: 1,
};

const expiredCert: Certificate = {
  id: "cert-1",
  name: "expired-tls",
  domains: ["app.example.com"],
  not_before: "2024-01-01T00:00:00Z",
  not_after: "2025-01-01T00:00:00Z",
  state: "expired",
  private_key_configured: true,
};

const sampleRoute: IngressRoute = {
  id: "ing-1",
  app_id: "app-1",
  environment_id: "env-1",
  host: "app.example.com",
  path: "/",
  path_type: "prefix",
  service_port: 8080,
  priority: 100,
  tls: true,
  certificate_id: "cert-1",
  certificate: expiredCert,
  status: {
    state: "not_ready",
    dns: { state: "resolved", detail: "resolved to 93.184.216.34" },
    certificate: { state: "expired", detail: "certificate expired" },
    gateway: { state: "synced" },
    gateway_targets: [{ cluster_id: "c-1", cluster: "prod-c1", namespace: "ns-prod", state: "synced" }],
    connectivity: { state: "reachable" },
  },
  version: 1,
};

describe("Infrastructure & Kube Workbench frontend fixes", () => {
  it("IngressCard fires onChanged/toast on sync apply, distinguishes verify retry, and warns on expired certs", async () => {
    let verifyCalls = 0;
    let applyCalls = 0;
    mockSessionFetch(["infra.read", "infra.ingress.manage"], (url) => {
      if (url.endsWith("/ingresses/ing-1/apply")) {
        applyCalls++;
        return new Response(
          JSON.stringify({
            ingress: sampleRoute,
            operation: { id: "op-sync-1", kind: "ingress.apply", state: "succeeded", progress: 100, attempt: 1 },
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.endsWith("/ingresses/ing-1/verify")) {
        verifyCalls++;
        return new Response(
          JSON.stringify({
            error: { code: "unavailable", message_key: "error.unavailable", retryable: true, schema_version: "v1", details: { detail: "probe timed out" } },
          }),
          { status: 503, headers: { "Content-Type": "application/json" } },
        );
      }
      return null;
    });

    const onChanged = vi.fn();
    wrap(
      <IngressCard
        route={sampleRoute}
        environment={sampleEnv}
        certificates={[expiredCert]}
        onChanged={onChanged}
        onEdit={() => {}}
      />,
      "en",
    );

    // Expired cert displays Expired status text instead of a silent green checkmark, and gateway_targets render.
    await screen.findByText("prod-c1");
    expect(screen.getAllByText("Expired").length).toBeGreaterThanOrEqual(1);

    // Sync apply returning already-succeeded op must still call onChanged and toast.
    fireEvent.click(screen.getByRole("button", { name: "Apply to clusters" }));
    await waitFor(() => expect(onChanged).toHaveBeenCalledTimes(1));
    expect(applyCalls).toBe(1);

    // Wait for minimum action spinner duration to clear before verifying.
    const verifyButton = screen.getByRole("button", { name: "Verify status" });
    await waitFor(() => expect(verifyButton).toBeEnabled());

    // Failed verify displays backend detail even in English locale and retry re-runs verify, not apply.
    fireEvent.click(verifyButton);
    await screen.findByText("probe timed out");
    expect(verifyCalls).toBe(1);
    fireEvent.click(screen.getByRole("button", { name: "Retry" }));
    await waitFor(() => expect(verifyCalls).toBe(2));
    expect(applyCalls).toBe(1);
  });

  it("DestroyClusterDialog preserves input across node polling and shows visible checkbox label", async () => {
    mockSessionFetch(["infra.read", "infra.cluster.destroy"]);
    const cluster: Cluster = {
      id: "c-1",
      name: "prod-k3s",
      origin: "created",
      state: "ready",
      version: 1,
      created_at: "2026-11-01T00:00:00Z",
      updated_at: "2026-11-01T00:00:00Z",
    };
    const makeNodes = (): ClusterNode[] => [
      {
        id: "n-1",
        cluster_id: "c-1",
        name: "node-1",
        role: "control_plane",
        state: "ready",
        machine_id: "m-1",
        machine_daemon_state: "online",
        ready: true,
        schedulable: true,
        version: 1,
        created_at: "2026-11-01T00:00:00Z",
        updated_at: "2026-11-01T00:00:00Z",
      },
    ];

    const { rerender } = wrap(
      <DestroyClusterDialog cluster={cluster} nodes={makeNodes()} open onClose={() => {}} onDone={() => {}} />,
      "en",
    );

    const ackLabel = screen.getByText("I acknowledge the downtime and have listed every node");
    expect(ackLabel).toBeInTheDocument();
    const input = screen.getByLabelText(/Type the cluster name/) as HTMLInputElement;
    fireEvent.change(input, { target: { value: "prod-k3s" } });
    fireEvent.click(ackLabel);

    // Simulate 15s polling providing a new array instance of nodes.
    rerender(
      <SessionProvider baseUrl="">
        <PreferencesProvider>
          <I18nProvider available={["zh-CN", "en"]} preferred="en">
            <ToastProvider>
              <DestroyClusterDialog cluster={cluster} nodes={makeNodes()} open onClose={() => {}} onDone={() => {}} />
            </ToastProvider>
          </I18nProvider>
        </PreferencesProvider>
      </SessionProvider>,
    );

    expect((screen.getByLabelText(/Type the cluster name/) as HTMLInputElement).value).toBe("prod-k3s");
    expect(screen.getByRole("button", { name: "Destroy cluster" })).toBeEnabled();
  });

  it("NodeTable drain modal shows visible confirmation checkbox label", async () => {
    mockSessionFetch(["infra.read", "infra.node.manage"]);
    const node: ClusterNode = {
      id: "n-1",
      cluster_id: "c-1",
      name: "worker-1",
      role: "worker",
      state: "ready",
      machine_daemon_state: "online",
      ready: true,
      schedulable: true,
      pods: 3,
      version: 1,
      created_at: "2026-11-01T00:00:00Z",
      updated_at: "2026-11-01T00:00:00Z",
    };
    wrap(<NodeTable nodes={[node]} clusters={[]} onChanged={() => {}} showCluster={false} />, "en");
    const drainBtn = await screen.findByRole("button", { name: "Drain" });
    fireEvent.click(drainBtn);
    expect(screen.getByText("I have reviewed the workload impact")).toBeInTheDocument();
  });

  it("AdoptClusterDialog disables empty credential submission and RotateCredentialDialog submits optional CA PEM", async () => {
    const fetchMock = mockSessionFetch(["infra.read", "infra.cluster.adopt"], (url, init) => {
      if (url.endsWith("/clusters/c-1/credential") && init?.method === "PUT") {
        return new Response(
          JSON.stringify({ id: "c-1", name: "c1", origin: "created", state: "ready", version: 2, created_at: "2026-11-01T00:00:00Z", updated_at: "2026-11-01T00:00:00Z" }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      return null;
    });

    wrap(<AdoptClusterDialog open onClose={() => {}} onDone={() => {}} />, "en");
    fireEvent.change(screen.getByLabelText("Cluster name"), { target: { value: "ext-1" } });
    fireEvent.change(screen.getByLabelText("API server"), { target: { value: "https://10.0.0.1:6443" } });
    expect(screen.getByRole("button", { name: "Adopt and verify" })).toBeDisabled();
    fireEvent.change(screen.getByLabelText("Access token"), { target: { value: "secret-tok" } });
    expect(screen.getByRole("button", { name: "Adopt and verify" })).toBeEnabled();
    cleanup();

    const onDone = vi.fn();
    wrap(
      <RotateCredentialDialog
        cluster={{ id: "c-1", name: "c1", origin: "created", state: "ready", version: 1, created_at: "2026-11-01T00:00:00Z", updated_at: "2026-11-01T00:00:00Z" }}
        open
        onClose={() => {}}
        onDone={onDone}
      />,
      "en",
    );
    fireEvent.change(screen.getByLabelText("Access token"), { target: { value: "new-token" } });
    fireEvent.change(screen.getByLabelText("CA certificate"), { target: { value: "-----BEGIN CERTIFICATE-----\nABC\n-----END CERTIFICATE-----" } });
    fireEvent.click(screen.getByRole("button", { name: "Rotate credential" }));
    await waitFor(() => expect(onDone).toHaveBeenCalledTimes(1));
    const putCall = fetchMock.mock.calls.find(([u, init]) => String(u).endsWith("/clusters/c-1/credential") && init?.method === "PUT");
    expect(JSON.parse(String(putCall?.[1]?.body))).toEqual({
      credential: "new-token",
      ca_cert_pem: "-----BEGIN CERTIFICATE-----\nABC\n-----END CERTIFICATE-----",
    });
  });

  it("EnvironmentDetail gates ingress/cert by specific permissions and EnvironmentFormDialog filters non-deployable clusters", async () => {
    mockSessionFetch(["infra.read", "infra.ingress.manage", "infra.cert.manage"], (url) => {
      if (url.includes("/apps")) {
        return new Response(JSON.stringify([{ id: "app-1", name: "web-app" }]), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      if (url.includes("/services")) {
        return new Response(JSON.stringify({ services: [] }), { status: 200, headers: { "Content-Type": "application/json" } });
      }
      return null;
    });

    wrap(
      <EnvironmentDetailPage
        environment={sampleEnv}
        clusters={[]}
        certificates={[expiredCert]}
        scopes={[]}
        ingresses={[]}
        targets={[]}
        loading={false}
        failure={null}
        onBack={() => {}}
        onRefresh={() => {}}
        onOpenCertificatesChanged={() => {}}
      />,
      "en",
    );

    // Without infra.environment.manage, env edit/delete are hidden, while cert import & top-level add ingress are visible.
    await screen.findByRole("button", { name: "Import certificate" });
    expect(screen.getByRole("button", { name: "Add domain" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete environment" })).toBeNull();
    cleanup();

    const clusters: Cluster[] = [
      { id: "c-ok", name: "ready-cluster", origin: "created", state: "ready", version: 1, created_at: "2026-11-01T00:00:00Z", updated_at: "2026-11-01T00:00:00Z" },
      { id: "c-bad", name: "installing-cluster", origin: "created", state: "installing", version: 1, created_at: "2026-11-01T00:00:00Z", updated_at: "2026-11-01T00:00:00Z" },
      { id: "c-fail", name: "failed-cluster", origin: "created", state: "failed", version: 1, created_at: "2026-11-01T00:00:00Z", updated_at: "2026-11-01T00:00:00Z" },
    ];
    wrap(<EnvironmentFormDialog open environment={null} clusters={clusters} onClose={() => {}} onDone={() => {}} />, "en");
    expect(screen.getByText("ready-cluster")).toBeInTheDocument();
    expect(screen.queryByText("installing-cluster")).toBeNull();
    expect(screen.queryByText("failed-cluster")).toBeNull();
  });

  it("ResourceInspectorSheet decodes UTF-8 secrets, hides delete on kube-system, and avoids multi-container log race", async () => {
    // UTF-8 Chinese + emoji base64 decode without mojibake.
    const utf8Text = "配置密钥-🚀";
    const utf8Bytes = new TextEncoder().encode(utf8Text);
    const b64 = btoa(String.fromCharCode(...utf8Bytes));
    expect(decodeBase64Utf8(b64)).toBe(utf8Text);

    const logCalls: string[] = [];
    mockSessionFetch(["infra.read", "infra.node.manage"], (url) => {
      if (url.includes("/k8s/resource?")) {
        if (url.includes("kind=namespaces")) {
          return new Response(
            JSON.stringify({
              kind: "namespaces",
              name: "kube-system",
              yaml: "kind: Namespace\nmetadata:\n  name: kube-system\n",
              object: { metadata: { name: "kube-system" }, status: { phase: "Active" } },
              events: [],
            }),
            { status: 200, headers: { "Content-Type": "application/json" } },
          );
        }
        return new Response(
          JSON.stringify({
            kind: "pods",
            namespace: "prod",
            name: "multi-pod",
            yaml: "kind: Pod\n",
            object: {
              metadata: { name: "multi-pod", namespace: "prod" },
              spec: { containers: [{ name: "app", image: "app:1" }, { name: "sidecar", image: "envoy:1" }] },
              status: { phase: "Running", containerStatuses: [] },
            },
            events: [],
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (url.includes("/k8s/pods/prod/multi-pod/logs")) {
        logCalls.push(url);
        return new Response(JSON.stringify({ lines: ["hello log"], truncated: false }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      return null;
    });

    // Protected namespace hides Delete button.
    wrap(
      <ResourceInspectorSheet
        clusterId="c-1"
        target={{ kind: "namespaces", name: "kube-system" }}
        canManage
        canReadLogs
        canPodExec
        onClose={() => {}}
        onChanged={() => {}}
        onOpenTerminal={() => {}}
        onOpenScale={() => {}}
        onRequestDelete={() => {}}
        onToggleCordon={() => {}}
      />,
      "en",
    );
    await screen.findByText("kube-system");
    expect(screen.queryByRole("button", { name: "Delete" })).toBeNull();
    cleanup();

    // Multi-container pod opened on summary: clicking sidecar's Logs button queries logs with container=sidecar.
    wrap(
      <ResourceInspectorSheet
        clusterId="c-1"
        target={{ kind: "pods", namespace: "prod", name: "multi-pod" }}
        canManage
        canReadLogs
        canPodExec
        onClose={() => {}}
        onChanged={() => {}}
        onOpenTerminal={() => {}}
        onOpenScale={() => {}}
        onRequestDelete={() => {}}
        onToggleCordon={() => {}}
      />,
      "en",
    );
    await screen.findByText("sidecar");
    const logButtons = screen.getAllByRole("button", { name: "Logs" });
    expect(logButtons[1]).toBeDefined();
    fireEvent.click(logButtons[1]!);
    await waitFor(() => expect(logCalls.length).toBe(1));
    expect(logCalls[0]).toContain("container=sidecar");
  });

  it("OperationProgress renders Cancel for running operations and English InfraError shows detail", () => {
    const onCancel = vi.fn();
    const op: ClusterOperation = { id: "op-1", kind: "cluster.create", state: "running", progress: 30, attempt: 1 };
    wrap(
      <>
        <OperationProgress operation={op} onCancel={onCancel} />
        <InfraError
          failure={
            new ApiFailure({
              code: "precondition_failed",
              message_key: "error.precondition_failed",
              retryable: false,
              schema_version: "v1",
              details: { detail: "explicit backend diagnostic" },
            })
          }
        />
      </>,
      "en",
    );
    expect(screen.getByText("explicit backend diagnostic")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Cancel operation" }));
    expect(onCancel).toHaveBeenCalledTimes(1);
  });
});
