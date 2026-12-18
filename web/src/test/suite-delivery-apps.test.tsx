import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { toast as sonnerToast } from "sonner";

import { VersionHistoryPane } from "@/components/agents/VersionHistoryPane";
import { BuildTargetSheet } from "@/components/apps/BuildTargetSheet";
import { buildVarRows, findDuplicateVarKeys, joinWords, splitWords } from "@/components/apps/configHelpers";
import { ConflictResolverView } from "@/components/apps/ConflictResolverView";
import { DeployDialog } from "@/components/apps/DeployDialog";
import { DeployModule } from "@/components/apps/DeployModule";
import { LogsModule } from "@/components/apps/LogsModule";
import { TopicHealthReceipt } from "@/components/apps/ReleaseHealthCard";
import { deployToneOf, imageTagOf, shortSource, trunkBranchOf } from "@/components/apps/shared";
import { buildReleaseTimeline } from "@/components/apps/timeline";
import { TopologyConfigSection, type TopologyDraft } from "@/components/apps/TopologyConfigSection";
import { CertificateDialog, CertificateRowCard, DnsCredentialsDialog, hasInFlightCertificate } from "@/components/infra/CertificateDialogs";
import { EnvironmentDetailPage } from "@/components/infra/EnvironmentDetail";
import type { AgentConfigVersion, Machine } from "@/lib/catalog";
import type { App, AppDeploy, BuildTarget, GitBranchInfo, GitCommitsResult, ReleaseSummary } from "@/lib/delivery";
import { ApiFailure } from "@/lib/errors";
import { translate } from "@/lib/i18n";
import type { Certificate, DNSCredential, Environment } from "@/lib/infra";
import { parseRoute } from "@/lib/router";
import { makeAgent, makeMachine, TEST_NOW } from "@/test/fixtures";
import { renderApp } from "@/test/harness";

const mocks = vi.hoisted(() => ({
  session: { config: { baseUrl: "", workspaceId: "ws-1", token: "tok" }, user: { id: "u1", display_name: "Alice" }, role: "owner", can: ((_p?: string) => true) as (p?: string) => boolean },
  delivery: {
    getAppInstanceLogs: vi.fn(),
    resolveAppDeployConflict: vi.fn(),
    cancelAppDeploy: vi.fn(),
    setBuildTarget: vi.fn(),
    createAppDeploy: vi.fn(),
    createRelease: vi.fn(),
  },
  catalog: { restoreAgentVersion: vi.fn() },
  infra: {
    issueCertificate: vi.fn(),
    importCertificate: vi.fn(),
    renewCertificate: vi.fn(),
    syncCertificate: vi.fn(),
    createDNSCredential: vi.fn(),
    deleteDNSCredential: vi.fn(),
    listDNSCredentials: vi.fn(),
    listDNSProviders: vi.fn(),
  },
  hooks: {
    reloadBranches: vi.fn(),
    reloadCommits: vi.fn(),
    reloadRelease: vi.fn(),
    noop: vi.fn(),
    empty: [] as unknown[],
    envLogs: { items: [], instances: ["checkout-api-abc"], retention_days: 7, has_more: false },
    connections: [{ id: "reg-1", kind: "registry", name: "ghcr", endpoint: "ghcr.io", config: {}, secret_configured: true, secret_version: 1, version: 1, created_at: "2026-12-10T10:00:00Z", updated_at: "2026-12-10T10:00:00Z" }],
    envServices: { environment_id: "env-dev", environment_name: "dev", isolation_policy: "namespace_network_policy", services: [] as unknown[] },
    machines: [] as Machine[],
    instances: { app_id: "app-1", environment_id: "env-dev", observed_at: "2026-12-10T10:00:00Z", clusters: [] as unknown[] },
    releaseData: null as unknown,
    branches: [] as GitBranchInfo[],
    branchFailure: null as { code: string; message_key: string; retryable: boolean } | null,
    commits: null as GitCommitsResult | null,
    commitsOverride: null as GitCommitsResult | null,
    commitsFailure: null as { code: string; message_key: string; retryable: boolean } | null,
    conflictDeploy: null as AppDeploy | null,
  },
}));

const ok = <T,>(data: T, reload = mocks.hooks.noop) => ({ data, loading: false, failure: null, reload });

vi.mock("@/lib/session", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/session")>()),
  useSession: () => mocks.session,
  useOptionalSession: () => mocks.session,
}));

vi.mock("@/lib/delivery", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/delivery")>()),
  getAppInstanceLogs: (...a: unknown[]) => mocks.delivery.getAppInstanceLogs(...a),
  resolveAppDeployConflict: (...a: unknown[]) => mocks.delivery.resolveAppDeployConflict(...a),
  cancelAppDeploy: (...a: unknown[]) => mocks.delivery.cancelAppDeploy(...a),
  setBuildTarget: (...a: unknown[]) => mocks.delivery.setBuildTarget(...a),
  createAppDeploy: (...a: unknown[]) => mocks.delivery.createAppDeploy(...a),
  createRelease: (...a: unknown[]) => mocks.delivery.createRelease(...a),
}));

vi.mock("@/lib/catalog", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/catalog")>()),
  restoreAgentVersion: (...a: unknown[]) => mocks.catalog.restoreAgentVersion(...a),
}));

vi.mock("@/lib/infra", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/lib/infra")>()),
  issueCertificate: (...a: unknown[]) => mocks.infra.issueCertificate(...a),
  importCertificate: (...a: unknown[]) => mocks.infra.importCertificate(...a),
  renewCertificate: (...a: unknown[]) => mocks.infra.renewCertificate(...a),
  syncCertificate: (...a: unknown[]) => mocks.infra.syncCertificate(...a),
  createDNSCredential: (...a: unknown[]) => mocks.infra.createDNSCredential(...a),
  deleteDNSCredential: (...a: unknown[]) => mocks.infra.deleteDNSCredential(...a),
  listDNSCredentials: (...a: unknown[]) => mocks.infra.listDNSCredentials(...a),
  listDNSProviders: (...a: unknown[]) => mocks.infra.listDNSProviders(...a),
}));

vi.mock("@/hooks/useCatalog", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/hooks/useCatalog")>()),
  useMachines: () => ok(mocks.hooks.machines),
}));

vi.mock("@/hooks/useDelivery", async (importOriginal) => ({
  ...(await importOriginal<typeof import("@/hooks/useDelivery")>()),
  useEnvironmentServices: () => ok(mocks.hooks.envServices),
  useDeliveryConnections: () => ok(mocks.hooks.connections),
  useAppInstances: () => ok(mocks.hooks.instances),
  useAppEnvironmentLogs: () => ok(mocks.hooks.envLogs),
  useAppDeploy: () => ok(mocks.hooks.conflictDeploy),
  useAppDeploys: () => ok(mocks.hooks.empty),
  useAppBuild: () => ok(null),
  useRelease: () => ok(mocks.hooks.releaseData, mocks.hooks.reloadRelease),
  useAppGitBranches: () => ({
    data: mocks.hooks.branches.length > 0 ? mocks.hooks.branches : null,
    loading: false,
    failure: mocks.hooks.branchFailure,
    reload: mocks.hooks.reloadBranches,
  }),
  useAppGitCommits: (_cfg: unknown, _appId: string, branch?: string) => ({
    data: mocks.hooks.commitsOverride ?? (branch === "feature/pay" ? FEATURE_COMMITS : branch === "main" ? mocks.hooks.commits : null),
    loading: false,
    failure: mocks.hooks.commitsFailure,
    reload: mocks.hooks.reloadCommits,
  }),
}));

const APP = {
  id: "app-1", name: "checkout-api", description: "Checkout service", owner_id: "u1", avatar: "", created_by: "u1",
  source: "git", trunk_branch: "main", service_port: 8080, project_ids: [], version: 1, created_at: TEST_NOW, updated_at: TEST_NOW,
  git: { repository: "https://github.com/acme/checkout-api.git", branch: "main", dockerfile_path: "Dockerfile", context_dir: ".", image_repository: "ghcr.io/acme/checkout-api" },
} as App;

const ENV_DEV = { id: "env-dev", name: "dev", clusters: [], cluster_ids: [], version: 1 } as unknown as Environment;

const CONFLICT_DEPLOY: AppDeploy = {
  id: "dep-conflict-1", app_id: "app-1", environment_id: "env-prod", mode: "integration", state: "conflict",
  trunk_branch: "main", merge_branches: ["feat/billing", "feat/refund"], actor_id: "u1", actor_kind: "user",
  conflict: {
    branch: "feat/refund", trunk_branch: "main", merged_branches: ["feat/billing"],
    files: [
      { path: "src/pricing.ts", ours: "export const TAX = 0.06;\n", theirs: "export const TAX = 0.08;\n", conflict_content: "<<<" },
      { path: "src/config.ts", ours: "export const CURRENCY = 'CNY';\n", theirs: "export const CURRENCY = 'USD';\n", conflict_content: "<<<" },
    ],
  },
  created_at: TEST_NOW, updated_at: TEST_NOW,
};

const BRANCHES: GitBranchInfo[] = [
  { name: "main", commit_sha: "a".repeat(40), is_trunk: true },
  { name: "feature/pay", commit_sha: "b".repeat(40), is_trunk: false },
  { name: "release/1.2", commit_sha: "c".repeat(40), is_trunk: false },
];

const MAIN_COMMITS: GitCommitsResult = {
  branch: "main", api_supported: true,
  commits: [{ sha: "a".repeat(40), short_sha: "aaaaaaa", title: "Ship pricing table", author: "Alice", authored_at: TEST_NOW }],
};

const FEATURE_COMMITS: GitCommitsResult = {
  branch: "feature/pay", api_supported: true,
  commits: [
    { sha: "b".repeat(40), short_sha: "bbbbbbb", title: "Add checkout form", author: "Bob", authored_at: TEST_NOW },
    { sha: "d".repeat(40), short_sha: "ddddddd", title: "Wire payment retry", author: "Carol", authored_at: TEST_NOW },
  ],
};

const RELEASE_SUMMARY: ReleaseSummary = {
  id: "release-1", app_id: "app-1", environment_id: "env-dev", state: "succeeded", intent: "deploy",
  app_version_id: "version-1", app_config_version: 1, source: "git", branch: "main", commit_sha: "abc1234567890",
  commit_message: "Deploy checkout fix", commit_author: "Chenpeman", actor: { kind: "user", id: "u1" },
  targets_total: 1, targets_ok: 1, targets_failed: 0, created_at: "2026-11-27T08:00:00Z", finished_at: "2026-11-27T08:01:00Z",
};

const PG_SERVICE = {
  app_id: "app-db", app_name: "Primary DB", service_name: "pg-db", short_dns: "pg-db",
  dns_name: "pg-db.ns-dev.svc.cluster.local", headless_dns: "pg-db-headless.ns-dev.svc.cluster.local",
  workload_kind: "statefulset" as const, namespace: "ns-dev", ports: [{ name: "http", port: 5432, target_port: 5432, protocol: "TCP" }],
  state: "ready", clusters: [{ cluster_id: "c1", cluster_name: "prod-c1", namespace: "ns-dev", state: "succeeded", replicas: 2 }], updated_at: TEST_NOW,
};

const renderZh = (ui: React.ReactElement) => renderApp(ui, { locale: "zh-CN", withSession: false });
const makePod = (name: string) => ({
  name, cluster_id: "c-1", cluster: "hk-prod-1", namespace: "pg-prod", phase: "Running", ready: true, restarts: 0,
  containers: [{ name: "app", ready: true, restarts: 0, state: "running" }],
});

beforeEach(() => {
  mocks.session.config = { baseUrl: "", workspaceId: "ws-1", token: "tok" };
  mocks.session.can = () => true;
  mocks.hooks.envServices = { environment_id: "env-dev", environment_name: "dev", isolation_policy: "namespace_network_policy", services: [PG_SERVICE] };
  mocks.hooks.machines = [
    makeMachine({ id: "runner-a", name: "runner-a", os: "linux", arch: "amd64", daemon_state: "online" }),
    makeMachine({ id: "runner-b", name: "runner-b", os: "linux", arch: "amd64", daemon_state: "online" }),
    makeMachine({ id: "mac-lab", name: "mac-lab", os: "linux", arch: "arm64", daemon_state: "offline" }),
  ];
  mocks.hooks.instances = { app_id: "app-1", environment_id: "env-dev", observed_at: TEST_NOW, clusters: [] };
  mocks.hooks.releaseData = { targets: [{ target_id: "t1", cluster_id: "c1", cluster_name: "cluster-a", state: "succeeded", health: "ready", ingress: "ready" }], reasons: [] };
  mocks.hooks.branches = BRANCHES;
  mocks.hooks.branchFailure = null;
  mocks.hooks.commits = MAIN_COMMITS;
  mocks.hooks.commitsOverride = null;
  mocks.hooks.commitsFailure = null;
  mocks.hooks.conflictDeploy = CONFLICT_DEPLOY;
});

afterEach(() => {
  sonnerToast.dismiss();
  cleanup();
  vi.clearAllMocks();
});

describe("Delivery helpers, routing, and release timeline", () => {
  it("parses five-module app routes, formats labels, and translates bilingual keys", () => {
    expect(parseRoute("#/apps/app-1/profile")).toEqual({ name: "app", id: "app-1", tab: "profile" });
    expect(parseRoute("#/apps/app-1/env-prod/logs")).toEqual({ name: "app", id: "app-1", environment: "env-prod", tab: "logs" });
    expect(parseRoute("#/apps/app-1/env-prod/deploy/conflict/dep-99")).toEqual({ name: "app", id: "app-1", environment: "env-prod", tab: "deploy", conflictDeployId: "dep-99" });
    expect([shortSource("https://github.com/acme/checkout-api.git"), imageTagOf("ghcr.io/acme/checkout:v2.4.1@sha256:abcdef"), trunkBranchOf(APP)]).toEqual([
      "github.com/acme/checkout-api", "v2.4.1", "main",
    ]);
    expect([deployToneOf("conflict"), deployToneOf("succeeded")]).toEqual(["warn", "ok"]);
    for (const key of ["apps.module.profile", "apps.module.deploy", "apps.conflict.continueDeploy", "apps.logs.live", "settings.logs.retentionDays"]) {
      expect(translate("zh-CN", key)).not.toBe(key);
      expect(translate("en", key)).not.toBe(key);
    }
  });

  it("handles quoted words, duplicate keys, secret rotation, and release timeline deduplication", () => {
    const tokens = splitWords(`sh -c "echo 'hello world'" --flag=1`);
    expect(tokens).toEqual(["sh", "-c", "echo 'hello world'", "--flag=1"]);
    expect(splitWords(joinWords(tokens))).toEqual(tokens);
    expect(findDuplicateVarKeys([
      { id: "1", key: "API_KEY", value: "a", sensitive: false, existingSecret: false, rotating: false },
      { id: "2", key: " API_KEY ", value: "b", sensitive: true, existingSecret: false, rotating: false },
    ])).toEqual(["API_KEY"]);
    expect(buildVarRows({}, [{ key: "DB_PASS", secret_id: "s-1", secret_version: 2 }], [{ key: "DB_PASS", operation: "set", value: "next-pass" }])).toEqual([
      { id: "sec:DB_PASS", key: "DB_PASS", value: "next-pass", sensitive: true, existingSecret: true, rotating: true },
    ]);

    const dep = (patch: Partial<AppDeploy>): AppDeploy => ({
      id: "d1", app_id: "app-1", environment_id: "env-dev", mode: "trunk", state: "succeeded",
      actor_id: "u1", actor_kind: "user", created_at: "2026-11-27T08:00:00Z", updated_at: "2026-11-27T08:01:00Z", ...patch,
    });
    expect(buildReleaseTimeline([dep({ release_id: "release-1" })], [RELEASE_SUMMARY, { ...RELEASE_SUMMARY, id: "release-2", created_at: "2026-11-27T09:00:00Z" }]).map((r) => r.kind)).toEqual(["release", "deploy"]);
    expect(
      buildReleaseTimeline(
        [dep({ id: "dep-run", state: "deploying", app_version_id: "v2", created_at: "2026-11-27T10:00:00Z" })],
        [
          { ...RELEASE_SUMMARY, id: "rel-run", app_version_id: "v2", state: "deploying", created_at: "2026-11-27T10:00:05Z" },
          { ...RELEASE_SUMMARY, id: "rel-old", app_version_id: "v2", created_at: "2026-11-27T08:00:00Z" },
        ],
      ).map((r) => r.key),
    ).toEqual(["deploy:dep-run", "release:rel-old"]);
  });
});

describe("Topology, service registry, logs stability, and conflict resolution", () => {
  it("renders StatefulSet volumes/registry and emits component secret set/clear ops", () => {
    const onChange = vi.fn();
    const draft: TopologyDraft = {
      workloadKind: "statefulset", ports: [{ name: "metrics", port: 9090, protocol: "TCP" }],
      cluster: { pod_anti_affinity: "preferred", headless_service: true, pod_management_policy: "OrderedReady", min_available: "1" },
      volumes: [{ name: "pgdata", mount_path: "/var/lib/postgresql/data", size: "20Gi" }],
      components: [{ name: "postgres", workload_kind: "statefulset", image_ref: "postgres:16-alpine", service_port: 5432, replicas: 1, health_check: { type: "tcp", port: 5432 }, secrets: [{ key: "POSTGRES_PASSWORD", secret_id: "s-1", secret_version: 1 }] }],
      serviceLinks: [{ app_id: "app-db", alias: "PRIMARY_DB" }],
    };

    const { unmount } = renderZh(<TopologyConfigSection appId="app-api" environmentId="env-dev" canEdit draft={draft} onChange={onChange} />);
    expect(screen.getByDisplayValue("/var/lib/postgresql/data")).toBeInTheDocument();
    expect(screen.getByText("pg-db")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Add volume|添加存储卷/ }));
    expect((onChange.mock.calls[0]?.[0] as TopologyDraft).volumes).toHaveLength(2);

    onChange.mockClear();
    fireEvent.click(screen.getByRole("button", { name: "编辑" }));
    fireEvent.click(screen.getAllByRole("button", { name: "删除" }).at(-1)!);
    fireEvent.click(screen.getByRole("button", { name: /Add variable|添加变量/ }));
    fireEvent.change(screen.getAllByPlaceholderText("VARIABLE_NAME").at(-1)!, { target: { value: "APP_SECRET" } });
    fireEvent.change(screen.getAllByPlaceholderText(/Value|变量值/).at(-1)!, { target: { value: "demo-pass" } });
    fireEvent.click(screen.getAllByRole("switch", { name: /Sensitive|敏感/ }).at(-1)!);
    fireEvent.click(screen.getByRole("button", { name: /Confirm|确认/ }));
    const updated = onChange.mock.calls[0]?.[0] as TopologyDraft;
    expect(updated.components[0]?.secrets).toHaveLength(1);
    expect(updated.components[0]?.secret_ops).toEqual([
      { key: "APP_SECRET", operation: "set", value: "demo-pass" },
      { key: "POSTGRES_PASSWORD", operation: "clear" },
    ]);
    unmount();

    renderZh(
      <EnvironmentDetailPage
        environment={{ id: "env-dev", name: "dev", description: "", namespace: "ns-dev", clusters: [{ cluster_id: "c1", cluster_name: "c1", cluster_state: "ready", namespace: "ns-dev", state: "active", created_at: TEST_NOW }], cluster_ids: ["c1"], version: 1, created_at: TEST_NOW, updated_at: TEST_NOW }}
        clusters={[{ id: "c1", name: "c1", origin: "created", distribution: "k3s", api_server: "https://127.0.0.1:6443", state: "ready", version: 1, created_at: TEST_NOW, updated_at: TEST_NOW }]}
        certificates={[]} scopes={[]} ingresses={[]} targets={[]} loading={false} failure={null} onBack={vi.fn()} onRefresh={vi.fn()} onOpenCertificatesChanged={vi.fn()}
      />,
    );
    expect(screen.getByText(/Service registry|服务注册与发现/)).toBeInTheDocument();
    expect(screen.getByText("pg-db.ns-dev.svc.cluster.local")).toBeInTheDocument();
    expect(screen.getByText("5432/TCP")).toBeInTheDocument();
  });

  it("keeps LogsModule stable across instance polls and requires full conflict resolution", async () => {
    mocks.delivery.getAppInstanceLogs.mockResolvedValue({ pod: "checkout-api-second", cluster_id: "c-1", namespace: "pg-prod", container: "app", lines: [], returned: 0, truncated: false });
    const target = { pod: "checkout-api-second", clusterId: "c-1" };
    const { rerender, unmount } = renderZh(<LogsModule app={APP} environment={ENV_DEV} initialTarget={target} />);
    expect(mocks.delivery.getAppInstanceLogs).not.toHaveBeenCalled();

    mocks.hooks.instances = { app_id: "app-1", environment_id: "env-dev", observed_at: "2026-12-10T10:00:15Z", clusters: [{ cluster_id: "c-1", cluster: "hk-prod-1", namespace: "pg-prod", pods: [makePod("checkout-api-first"), makePod("checkout-api-second")] }] };
    rerender(<LogsModule app={APP} environment={ENV_DEV} initialTarget={target} />);
    await waitFor(() => expect(mocks.delivery.getAppInstanceLogs).toHaveBeenCalledTimes(1));
    expect(mocks.delivery.getAppInstanceLogs.mock.calls[0]?.[4]).toBe("checkout-api-second");

    fireEvent.click(screen.getByRole("radio", { name: "历史日志" }));
    mocks.hooks.instances = { ...mocks.hooks.instances, observed_at: "2026-12-10T10:00:30Z", clusters: [...mocks.hooks.instances.clusters] };
    rerender(<LogsModule app={APP} environment={ENV_DEV} initialTarget={target} />);
    expect(screen.getByRole("radio", { name: "历史日志" })).toHaveAttribute("aria-checked", "true");
    expect(mocks.delivery.getAppInstanceLogs).toHaveBeenCalledTimes(1);
    unmount();

    mocks.delivery.resolveAppDeployConflict.mockResolvedValue({ ...CONFLICT_DEPLOY, state: "building", conflict: undefined });
    const onResumed = vi.fn();
    renderZh(<ConflictResolverView app={APP} deployId="dep-conflict-1" onBack={vi.fn()} onResumed={onResumed} />);
    const resumeBtn = screen.getByRole("button", { name: /提交并继续发布/ }) as HTMLButtonElement;
    expect(resumeBtn.disabled).toBe(true);
    fireEvent.click(screen.getByRole("button", { name: "采用分支" }));
    fireEvent.click(screen.getByText("src/config.ts"));
    fireEvent.click(screen.getByRole("button", { name: "采用主干" }));
    fireEvent.click(resumeBtn);
    await waitFor(() => expect(onResumed).toHaveBeenCalledTimes(1));
    expect(mocks.delivery.resolveAppDeployConflict.mock.calls[0]?.[4]).toEqual({
      branch: "feat/refund",
      files: { "src/pricing.ts": "export const TAX = 0.08;\n", "src/config.ts": "export const CURRENCY = 'CNY';\n" },
    });
  });
});

describe("Deploy history, ref picker, build targets, health receipt, versions, and ACME", () => {
  it("renders release history, expands target rows, and picks branch/commit via combobox", async () => {
    const failed: ReleaseSummary = { ...RELEASE_SUMMARY, id: "rel-2", state: "failed", commit_message: "Failed release", created_at: "2026-11-27T09:00:00Z", targets_ok: 0, targets_failed: 1 };
    const feature: ReleaseSummary = { ...RELEASE_SUMMARY, id: "rel-3", branch: "feat/release-history", commit_sha: "def5678901234", created_at: "2026-11-27T07:00:00Z" };
    const { unmount } = renderZh(
      <DeployModule app={APP} environment={ENV_DEV} releases={[failed, RELEASE_SUMMARY, feature]} releasesLoading={false} actorNames={new Map()} clusterNames={new Map()} onReloadReleases={vi.fn()} onOpenConflict={vi.fn()} />,
    );
    expect(screen.getAllByText("Deploy checkout fix")).toHaveLength(3);
    expect(screen.getAllByText("· feat/release-history").length).toBeGreaterThan(0);
    fireEvent.click(screen.getAllByText("Deploy checkout fix")[1]!);
    expect(screen.getByText("cluster-a")).toBeInTheDocument();
    unmount();

    mocks.delivery.createAppDeploy.mockResolvedValue({ id: "dep-1" });
    const { unmount: unmountDlg } = renderZh(<DeployDialog open app={APP} environment={ENV_DEV} onClose={vi.fn()} onCreated={vi.fn()} />);
    fireEvent.click(screen.getByText("分支 / Commit"));
    expect(screen.queryByPlaceholderText("main")).toBeNull();
    fireEvent.click(screen.getByRole("combobox", { name: "分支" }));
    fireEvent.change(screen.getByPlaceholderText("搜索分支"), { target: { value: "pay" } });
    fireEvent.click(screen.getByText("feature/pay"));
    fireEvent.click(screen.getByRole("combobox", { name: "Commit" }));
    fireEvent.change(screen.getByPlaceholderText("搜索提交"), { target: { value: "retry" } });
    fireEvent.click(screen.getByText("Wire payment retry"));
    fireEvent.click(screen.getByRole("button", { name: /发布/ }));
    await waitFor(() => expect(mocks.delivery.createAppDeploy.mock.calls[0]?.[3]).toMatchObject({ environment_id: "env-dev", mode: "ref", ref: "feature/pay", commit: "d".repeat(40) }));
    unmountDlg();

    mocks.hooks.branches = [];
    mocks.hooks.branchFailure = { code: "unavailable", message_key: "error.unavailable", retryable: true };
    mocks.hooks.commits = { branch: "main", api_supported: false, commits: [] };
    renderZh(<DeployDialog open app={APP} environment={ENV_DEV} onClose={vi.fn()} onCreated={vi.fn()} />);
    fireEvent.click(screen.getByText("分支 / Commit"));
    expect(screen.queryByRole("combobox", { name: "Commit" })).toBeNull();
    fireEvent.click(screen.getByRole("combobox", { name: "分支" }));
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(mocks.hooks.reloadBranches).toHaveBeenCalledTimes(1);
  });

  it("saves ordered BuildTargetSheet machines and guards TopicHealthReceipt rollback", async () => {
    mocks.delivery.setBuildTarget.mockResolvedValue({ strategy: "preferred", machines: [] });
    const wrapTarget = (data: BuildTarget) => ({ data, loading: false, failure: null, reload: vi.fn() }) as unknown as Parameters<typeof BuildTargetSheet>[0]["target"];
    const { unmount } = renderZh(<BuildTargetSheet open target={wrapTarget({ strategy: "auto", machines: [] })} onClose={vi.fn()} />);
    const sheet = await screen.findByRole("dialog");
    fireEvent.click(within(sheet).getByRole("checkbox", { name: "runner-b" }));
    fireEvent.click(within(sheet).getByRole("checkbox", { name: "runner-a" }));
    fireEvent.click(within(sheet).getByRole("radio", { name: "指定优先" }));
    fireEvent.click(within(sheet).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(mocks.delivery.setBuildTarget).toHaveBeenCalledWith(mocks.session.config, "ws-1", { strategy: "preferred", machine_ids: ["runner-b", "runner-a"] }));
    unmount();

    mocks.hooks.releaseData = {
      app_id: "app-1", environment_id: "env-dev", id: "release",
      health_receipt: { id: "attempt", status: "degraded", app_name: "checkout", environment_name: "prod", started_at: TEST_NOW, ends_at: TEST_NOW, samples: 4, ready: 2, expected: 3, logs: { errors: 4, pod: "checkout-b" }, rollback_release_id: "previous" },
    };
    const { rerender } = renderZh(<TopicHealthReceipt appId="app-1" releaseId="release" receiptId="attempt" fallback="历史回执" />);
    fireEvent.click(screen.getByRole("button", { name: /回滚到 previous/ }));
    expect(mocks.delivery.createRelease).toHaveBeenCalledWith(mocks.session.config, "ws-1", "app-1", { intent: "rollback", environment_id: "env-dev", rollback_of_release_id: "previous", health_receipt_id: "attempt" });
    await waitFor(() => expect(mocks.hooks.reloadRelease).toHaveBeenCalledOnce());

    mocks.session.can = (p?: string) => p === "app.read";
    rerender(<TopicHealthReceipt appId="app-1" releaseId="release" receiptId="attempt" fallback="历史回执" />);
    expect(screen.queryByRole("button", { name: /回滚/ })).toBeNull();
    rerender(<TopicHealthReceipt appId="app-1" releaseId="release" receiptId="original" fallback="历史回执" />);
    expect(screen.getByText("历史回执")).toBeInTheDocument();
  });

  it("restores VersionHistoryPane with precondition and handles ACME cert lifecycle", async () => {
    const agent = makeAgent({ id: "a1", name: "Pi", config_version: 3, visibility: "private", public: false });
    const versions: AgentConfigVersion[] = [
      { version: 3, created_by: "u2", created_at: TEST_NOW, current: true, changes: ["role_prompt", "model"] },
      { version: 2, created_by: "u1", created_at: TEST_NOW, current: false, restored_from: 1, changes: ["skills"] },
      { version: 1, created_by: "u1", created_at: TEST_NOW, current: false, changes: [] },
    ];
    const onRestored = vi.fn();
    mocks.catalog.restoreAgentVersion
      .mockResolvedValueOnce({ ...agent, config_version: 4, unrestored_secrets: ["GITLAB_TOKEN"] })
      .mockRejectedValueOnce(new ApiFailure({ code: "precondition_failed", message_key: "error.precondition_failed", retryable: false, schema_version: "v1", details: {} }));

    const props = { agent, versions: { data: versions, loading: false, failure: null, reload: vi.fn() }, actorName: (id: string) => ({ u1: "陈鹏", u2: "林舟" }[id] ?? id), canManage: true, dirtyChanges: 2, onRestored };
    const { unmount } = renderZh(<VersionHistoryPane {...props} />);
    expect(document.body.textContent).not.toMatch(/\bv[0-9]+\b/);
    fireEvent.click(screen.getAllByRole("button", { name: /恢复/ }).at(-1)!);
    expect(screen.getByText(/未保存的 2 项修改会被丢弃/)).toBeInTheDocument();
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: /恢复/ }));
    await waitFor(() => expect(onRestored).toHaveBeenCalledTimes(1));
    expect(mocks.catalog.restoreAgentVersion.mock.calls[0]?.slice(3, 5)).toEqual([1, 3]);
    expect(await screen.findByText(/GITLAB_TOKEN 的敏感值已不可用/)).toBeInTheDocument();
    unmount();

    const { unmount: unmountConflict } = renderZh(<VersionHistoryPane {...props} />);
    fireEvent.click(screen.getAllByRole("button", { name: /恢复/ }).at(-1)!);
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: /恢复/ }));
    await waitFor(() => expect(mocks.catalog.restoreAgentVersion).toHaveBeenCalledTimes(2));
    expect(screen.getByText("恢复这份配置？")).toBeInTheDocument();
    unmountConflict();

    mocks.infra.renewCertificate.mockResolvedValue({ id: "cert-1", renewal_status: "renewing" });
    mocks.infra.syncCertificate
      .mockResolvedValueOnce({ id: "cert-1", last_sync_status: "synced" })
      .mockResolvedValueOnce({ id: "cert-2", last_sync_status: "failed", last_sync_error: "hk-cluster: connection refused" });
    const cert: Certificate = {
      id: "cert-1", name: "wildcard.cloud", source: "acme", challenge_type: "dns01", dns_provider: "cloudflare",
      auto_renew: true, renew_before_days: 30, renewal_status: "succeeded", last_sync_status: "partial",
      last_sync_error: "hk-cluster: timeout", domains: ["*.example.com"], not_after: "2027-03-10T00:00:00Z",
      state: "valid", private_key_configured: true, bound_route_count: 2,
    };
    expect(hasInFlightCertificate([{ ...cert, last_sync_status: "pending" }])).toBe(true);

    const { unmount: unmountCertCard } = renderZh(<CertificateRowCard certificate={cert} canManage onChanged={vi.fn()} onDelete={vi.fn()} />);
    fireEvent.click(screen.getByRole("button", { name: "立即续签" }));
    await waitFor(() => expect(mocks.infra.renewCertificate).toHaveBeenCalledWith(expect.anything(), "ws-1", "cert-1"));
    fireEvent.click(screen.getByRole("button", { name: "同步网关" }));
    expect(await screen.findByText("已同步到集群网关")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "同步网关" }));
    expect(await screen.findByText("hk-cluster: connection refused")).toBeInTheDocument();
    unmountCertCard();

    mocks.infra.listDNSCredentials.mockResolvedValue([{ id: "cred-cf", name: "CF Prod", provider: "cloudflare", configured: true, bound_certificate_count: 0 }] as DNSCredential[]);
    mocks.infra.listDNSProviders.mockResolvedValue([{ id: "cloudflare", name: "Cloudflare", fields: [{ key: "api_token", label: "API Token", secret: true, required: true }] }]);
    mocks.infra.issueCertificate.mockResolvedValue({ id: "cert-new", name: "wildcard", state: "pending" });
    mocks.infra.createDNSCredential.mockResolvedValue({ id: "cred-2", name: "CF Main", provider: "cloudflare", configured: true, bound_certificate_count: 0 });

    const { unmount: unmountCertDlg } = renderZh(<CertificateDialog open onClose={vi.fn()} onDone={vi.fn()} />);
    fireEvent.change(screen.getByLabelText("证书名称"), { target: { value: "wildcard" } });
    fireEvent.change(screen.getByLabelText("域名"), { target: { value: "*.example.com, example.com" } });
    await waitFor(() => expect(screen.getByRole("button", { name: "自动签发" })).not.toBeDisabled());
    fireEvent.click(screen.getByRole("button", { name: "自动签发" }));
    await waitFor(() => expect(mocks.infra.issueCertificate).toHaveBeenCalledWith(expect.anything(), "ws-1", expect.objectContaining({ name: "wildcard", domains: ["*.example.com", "example.com"], dns_credential_id: "cred-cf", auto_renew: true })));
    unmountCertDlg();

    const onCreated = vi.fn();
    renderZh(<DnsCredentialsDialog open onClose={vi.fn()} onCreated={onCreated} />);
    fireEvent.click(screen.getByRole("button", { name: "新增凭据" }));
    fireEvent.change(screen.getByLabelText("凭据名称"), { target: { value: "CF Main" } });
    fireEvent.change(screen.getByLabelText("API Token"), { target: { value: "cf-tok-secret" } });
    fireEvent.click(screen.getByRole("button", { name: "新增凭据" }));
    await waitFor(() => expect(mocks.infra.createDNSCredential).toHaveBeenCalledWith(expect.anything(), "ws-1", { name: "CF Main", provider: "cloudflare", credentials: { api_token: "cf-tok-secret" } }));
    expect(onCreated).toHaveBeenCalled();
  });
});
